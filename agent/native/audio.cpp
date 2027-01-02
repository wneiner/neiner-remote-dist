// NEINER//REMOTE audio: WASAPI loopback of the default output device -> 48 kHz stereo -> Opus (10 ms frames).
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <mmdeviceapi.h>
#include <audioclient.h>
#include <ksmedia.h>
#include <vector>
#include <deque>
#include <string.h>
#include <opus/opus.h>
#include "capture.h"

static const CLSID NR_CLSID_MMDeviceEnumerator = {0xBCDE0395, 0xE52F, 0x467C, {0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}};
static const IID NR_IID_IMMDeviceEnumerator = {0xA95664D2, 0x9614, 0x4F35, {0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}};
static const IID NR_IID_IAudioClient = {0x1CB9AD4C, 0xDBFA, 0x4c32, {0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}};
static const IID NR_IID_IAudioCaptureClient = {0xC8ADBD64, 0xE71E, 0x48a0, {0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}};
static const GUID NR_KSDATAFORMAT_SUBTYPE_IEEE_FLOAT = {0x00000003, 0x0000, 0x0010, {0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}};

static struct {
    IMMDevice* dev = nullptr;
    IAudioClient* client = nullptr;
    IAudioCaptureClient* cap = nullptr;
    OpusEncoder* enc = nullptr;
    int rate = 48000, ch = 2, bits = 32;
    bool isFloat = true;
    double resPos = 0;          // resampler position
    float lastL = 0, lastR = 0;
    std::vector<float> pcm;     // 48 kHz interleaved stereo pending
    std::vector<float> gainL, gainR;  // per input channel downmix gains
    ULONGLONG lastData = 0;     // tick of the last captured packet (or inserted silence)
    int quiet = 0;              // packets of silence in a row
} A;

// Speaker position bits (ksmedia.h SPEAKER_*), in channel order.
static void setup_downmix(DWORD mask) {
    const float H = 0.7071f;
    A.gainL.assign(A.ch, 0.0f);
    A.gainR.assign(A.ch, 0.0f);
    if (A.ch == 1) { A.gainL[0] = A.gainR[0] = 1.0f; return; }
    if (mask == 0) {
        switch (A.ch) {
        case 2: mask = 0x3; break;                     // FL FR
        case 4: mask = 0x33; break;                    // FL FR BL BR
        case 6: mask = 0x3F; break;                    // 5.1
        case 8: mask = 0x63F; break;                   // 7.1 (FL FR FC LFE BL BR SL SR)
        default: mask = 0x3; break;
        }
    }
    int c = 0;
    for (int bit = 0; bit < 32 && c < A.ch; bit++) {
        DWORD b = 1u << bit;
        if (!(mask & b)) continue;
        float l = 0, r = 0;
        switch (b) {
        case 0x1: l = 1; break;                        // front left
        case 0x2: r = 1; break;                        // front right
        case 0x4: l = r = H; break;                    // front center
        case 0x8: break;                               // LFE: dropped
        case 0x10: l = H; break;                       // back left
        case 0x20: r = H; break;                       // back right
        case 0x40: l = H; break;                       // front left of center
        case 0x80: r = H; break;                       // front right of center
        case 0x100: l = r = H; break;                  // back center
        case 0x200: l = H; break;                      // side left
        case 0x400: r = H; break;                      // side right
        default: break;                                // top speakers etc.
        }
        A.gainL[c] = l; A.gainR[c] = r;
        c++;
    }
    // channels beyond the mask stay silent; plain stereo without a mask is handled above
}

extern "C" void nr_audio_close(void) {
    if (A.client) A.client->Stop();
    if (A.cap) { A.cap->Release(); A.cap = nullptr; }
    if (A.client) { A.client->Release(); A.client = nullptr; }
    if (A.dev) { A.dev->Release(); A.dev = nullptr; }
    if (A.enc) { opus_encoder_destroy(A.enc); A.enc = nullptr; }
    A.pcm.clear();
}

extern "C" int nr_audio_open(int kbps) {
    nr_audio_close();
    CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    IMMDeviceEnumerator* en = nullptr;
    HRESULT hr = CoCreateInstance(NR_CLSID_MMDeviceEnumerator, nullptr, CLSCTX_ALL, NR_IID_IMMDeviceEnumerator, (void**)&en);
    if (FAILED(hr)) return -1;
    hr = en->GetDefaultAudioEndpoint(eRender, eConsole, &A.dev);
    en->Release();
    if (FAILED(hr)) return -2;
    hr = A.dev->Activate(NR_IID_IAudioClient, CLSCTX_ALL, nullptr, (void**)&A.client);
    if (FAILED(hr)) return -3;
    WAVEFORMATEX* wf = nullptr;
    hr = A.client->GetMixFormat(&wf);
    if (FAILED(hr) || !wf) return -7; // the device went away this very moment
    A.rate = wf->nSamplesPerSec;
    A.ch = wf->nChannels;
    A.bits = wf->wBitsPerSample;
    A.isFloat = wf->wFormatTag == WAVE_FORMAT_IEEE_FLOAT ||
                (wf->wFormatTag == WAVE_FORMAT_EXTENSIBLE && IsEqualGUID(((WAVEFORMATEXTENSIBLE*)wf)->SubFormat, NR_KSDATAFORMAT_SUBTYPE_IEEE_FLOAT));
    setup_downmix(wf->wFormatTag == WAVE_FORMAT_EXTENSIBLE ? ((WAVEFORMATEXTENSIBLE*)wf)->dwChannelMask : 0);
    A.resPos = 0;
    A.lastL = A.lastR = 0;
    A.pcm.clear();
    hr = A.client->Initialize(AUDCLNT_SHAREMODE_SHARED, AUDCLNT_STREAMFLAGS_LOOPBACK, 200000, 0, wf, nullptr);
    CoTaskMemFree(wf);
    if (FAILED(hr)) return -4;
    hr = A.client->GetService(NR_IID_IAudioCaptureClient, (void**)&A.cap);
    if (FAILED(hr)) return -5;
    int err = 0;
    A.enc = opus_encoder_create(48000, 2, OPUS_APPLICATION_RESTRICTED_LOWDELAY, &err);
    if (!A.enc) return -6;
    opus_encoder_ctl(A.enc, OPUS_SET_BITRATE(kbps * 1000));
    opus_encoder_ctl(A.enc, OPUS_SET_COMPLEXITY(5));
    opus_encoder_ctl(A.enc, OPUS_SET_SIGNAL(OPUS_SIGNAL_MUSIC));
    if (FAILED(A.client->Start())) return -8;
    A.lastData = GetTickCount64(); A.quiet = 0;
    return 0;
}

static float sample_at(const BYTE* p, int idx) {
    if (A.isFloat && A.bits == 32) return ((const float*)p)[idx];
    if (A.bits == 16) return ((const short*)p)[idx] / 32768.0f;
    if (A.bits == 32) return ((const int*)p)[idx] / 2147483648.0f;
    if (A.bits == 24) { const BYTE* b = p + idx * 3; int v = (b[0] << 8) | (b[1] << 16) | (b[2] << 24); return v / 2147483648.0f; }
    return 0;
}

static void push_frames(const BYTE* data, UINT32 frames, bool silent) {
    double step = (double)A.rate / 48000.0;
    for (UINT32 i = 0; i < frames; i++) {
        float l = 0, r = 0;
        if (!silent) {
            for (int c = 0; c < A.ch; c++) {
                float gl = A.gainL[c], gr = A.gainR[c];
                if (gl == 0 && gr == 0) continue;
                float v = sample_at(data, i * A.ch + c);
                l += v * gl; r += v * gr;
            }
            l = l > 1.0f ? 1.0f : (l < -1.0f ? -1.0f : l);
            r = r > 1.0f ? 1.0f : (r < -1.0f ? -1.0f : r);
        }
        if (A.rate == 48000) { A.pcm.push_back(l); A.pcm.push_back(r); continue; }
        // linear resample between previous and current input sample
        while (A.resPos <= 1.0) {
            float t = (float)A.resPos;
            A.pcm.push_back(A.lastL + (l - A.lastL) * t);
            A.pcm.push_back(A.lastR + (r - A.lastR) * t);
            A.resPos += step;
        }
        A.resPos -= 1.0;
        A.lastL = l; A.lastR = r;
    }
}

extern "C" int nr_audio_read(uint8_t* out, int cap, int timeout_ms) {
    if (!A.cap) return -1;
    const size_t FRAME = 480 * 2;  // 10 ms stereo
    ULONGLONG start = GetTickCount64();
    while (A.pcm.size() < FRAME) {
        UINT32 n = 0;
        HRESULT hr = A.cap->GetNextPacketSize(&n);
        if (FAILED(hr)) return -2;  // device changed: caller reopens
        if (n == 0) {
            // Loopback delivers nothing while the PC is silent. Keep the RTP clock moving with
            // 10 ms of silence per 10 ms of wall time once nothing arrived for 30 ms.
            ULONGLONG now = GetTickCount64();
            if (A.quiet > 20 && A.pcm.empty()) {     // silence that lasts: look fifty times a second, and count what went by
                int due = (int)((now - A.lastData) / 10) - 2;
                if (due <= 0) {
                    if ((int)(now - start) >= timeout_ms) return 0;
                    Sleep(20);
                    continue;
                }
                if (due > 50) { A.lastData = now - 30; due = 1; }
                if (A.quiet / 40 == (A.quiet + due) / 40) { A.quiet += due; A.lastData += due * 10; return -100 - due; }
                if (due > 1) { A.quiet += 40 - A.quiet % 40 - 1; A.lastData += (due - 1) * 10; return -100 - (due - 1); } // the next one goes out
            }
            if (now - A.lastData >= 30) {
                A.pcm.insert(A.pcm.end(), FRAME, 0.0f);
                A.lastData += 10;
                if (now - A.lastData > 100) A.lastData = now - 30;  // don't build up a backlog
                continue;
            }
            if ((int)(now - start) >= timeout_ms) return 0;
            Sleep(3);
            continue;
        }
        A.lastData = GetTickCount64();
        BYTE* data = nullptr; UINT32 frames = 0; DWORD flags = 0;
        hr = A.cap->GetBuffer(&data, &frames, &flags, nullptr, nullptr);
        if (FAILED(hr)) return -2;
        push_frames(data, frames, (flags & AUDCLNT_BUFFERFLAGS_SILENT) != 0);
        A.cap->ReleaseBuffer(frames);
    }
    // Silence: after a fifth of a second only one packet in forty goes out, as Opus itself does it. The player stays quiet by itself.
    bool sound = false;
    for (size_t i = 0; i < FRAME && !sound; i++) sound = A.pcm[i] != 0.0f;
    if (sound) A.quiet = 0;
    else if (++A.quiet > 20 && A.quiet % 40) { A.pcm.erase(A.pcm.begin(), A.pcm.begin() + FRAME); return -101; }
    int len = opus_encode_float(A.enc, A.pcm.data(), 480, out, cap);
    A.pcm.erase(A.pcm.begin(), A.pcm.begin() + FRAME);
    return len < 0 ? 0 : len;
}
