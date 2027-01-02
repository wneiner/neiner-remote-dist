// NEINER//REMOTE video core.
// Pipeline: DXGI Desktop Duplication -> GPU copy -> D3D11 VideoProcessor (BGRA->NV12 + scale)
//           -> Media Foundation H.264 (hardware async MFT, software sync fallback) -> Annex B.
// Follows the input desktop so UAC prompts / lock screen / login screen are captured
// (requires running as SYSTEM inside the console session).

#define WIN32_LEAN_AND_MEAN
#define COBJMACROS
#include <algorithm>
#include <cstdarg>
#include <windows.h>
#include <timeapi.h>
#include <d3d11.h>
#include <dxgi1_2.h>
#include <mfapi.h>
#include <mfidl.h>
#include <mferror.h>
#include <mftransform.h>
#include <codecapi.h>
#include <strmif.h>
#include <stdio.h>
#include <string.h>
#include <vector>
#include <deque>
#include <string>
#include <atomic>
#include <mutex>
#include <avrt.h>
#include "capture.h"

// Exported by mfplat but not declared in the MinGW headers. 100 ns units, QPC based.
extern "C" LONGLONG WINAPI MFGetSystemTime(void);
static inline LONGLONG now_hns() { return MFGetSystemTime(); }
static const LONGLONG HNS_PER_MS = 10000;

#ifndef MF_E_NO_EVENTS_AVAILABLE
#define MF_E_NO_EVENTS_AVAILABLE ((HRESULT)0xC00D3E80L)
#endif

template <class T> static void SafeRelease(T*& p) { if (p) { p->Release(); p = nullptr; } }

// {1D39518C-E220-4DA8-A07F-BA172552D6B1}
static const GUID NR_MFT_ENUM_ADAPTER_LUID = {0x1d39518c, 0xe220, 0x4da8, {0xa0, 0x7f, 0xba, 0x17, 0x25, 0x52, 0xd6, 0xb1}};
static const IID NR_IID_ICodecAPI = {0x901db4c7, 0x31ce, 0x41a2, {0x85, 0xdc, 0x8f, 0xa0, 0xbf, 0x41, 0xb8, 0xda}};
typedef HRESULT(WINAPI* PFN_MFTEnum2)(GUID, UINT32, const MFT_REGISTER_TYPE_INFO*, const MFT_REGISTER_TYPE_INFO*,
                                      IMFAttributes*, IMFActivate***, UINT32*);

static char g_err[512];
static void seterr(const char* what, HRESULT hr) { snprintf(g_err, sizeof g_err, "%s (hr=0x%08lx)", what, (unsigned long)hr); }
extern "C" const char* nr_last_error(void) { return g_err; }

struct Packet { std::vector<uint8_t> data; bool key; };

static struct State {
    bool com = false, mf = false;
    HDESK desk = nullptr;
    char deskname[64] = {0};

    ID3D11Device* dev = nullptr;
    ID3D11DeviceContext* ctx = nullptr;
    ID3D11VideoDevice* vdev = nullptr;
    ID3D11VideoContext* vctx = nullptr;
    ID3D11VideoProcessorEnumerator* vpe = nullptr;
    ID3D11VideoProcessor* vp = nullptr;
    IDXGIOutputDuplication* dup = nullptr;
    // Exact pixels for the parts of the screen that hold still (see nr_sharp_next).
    ID3D11Texture2D* tileTex = nullptr;
    int tcols = 0, trows = 0;
    std::vector<LONGLONG> tileAt;                   // when each tile last changed
    std::vector<uint8_t> tileSent;                  // the viewers have this tile's exact pixels
    std::vector<uint16_t> tileStale;                // sent tiles that have changed since
    std::vector<uint8_t> meta;
    ID3D11Texture2D* bgra = nullptr;                // our copy of the desktop (texture orientation)
    int texW = 0, texH = 0;                         // duplicated texture size (panel orientation)
    bool rotated = false;
    bool gdi = false;                               // secure-desktop GDI BitBlt fallback (no DXGI dup)
    HBITMAP gdiBmp = nullptr;                        // top-down BGRA DIB for the GDI path
    void* gdiBits = nullptr;
    std::vector<uint8_t> gdiLast;                    // the last picture that way, to see whether anything changed
    LONGLONG lastGrabHns = 0, grabCost = 0;
    int gdiCur = 0;                                  // the pointer shape that was taken over from the grabber
    bool cpu = false;                                // no GPU video support: convert on the CPU
    std::vector<uint8_t> cpuNv12;
    ID3D11Texture2D* look = nullptr;                 // see steady_copy
    std::vector<uint8_t> held;                       // spots whose change waits for the next picture
    bool heldPlain = false;                          // and nearly all of it is of a single color
    LONGLONG heldAt = 0;                             // since when, 0 = none
    std::vector<LONGLONG> moved;                     // when each spot last was part of a wide change
    std::vector<uint8_t> seen;                       // the picture as it was last taken, same as bgra
    std::vector<uint32_t> spots;
    bool secure = false;                             // opened on a desktop other than Default
    bool nomon = false;                              // opened with no monitor attached (display asleep)
    bool muted = false;                              // duplication delivers nothing here: GDI on the normal desktop
    int vw = 0, vh = 0;                              // size of all screens together when that began
    LONGLONG lastEar = 0;
    bool lookDone = false;                           // black check settled for this open
    LONGLONG openedHns = 0, lastLookHns = 0;
    char openDesk[64] = {0};                         // input desktop name at open, to detect a switch
    ID3D11VideoProcessorInputView* inView = nullptr;
    static const int RING = 4;
    ID3D11Texture2D* nv12[RING] = {};
    ID3D11VideoProcessorOutputView* outView[RING] = {};
    ID3D11Texture2D* staging = nullptr;              // software path readback
    int ringPos = 0, lastNv12 = -1;
    LUID luid{};

    IMFDXGIDeviceManager* devmgr = nullptr;
    UINT devToken = 0;
    IMFTransform* mft = nullptr;
    IMFMediaEventGenerator* events = nullptr;
    ICodecAPI* codec = nullptr;
    bool async = false, hw = false, providesSamples = false;
    DWORD outBufSize = 0;
    IMFSample* outSample = nullptr;                  // reused output sample (software / sync path)
    IMFMediaBuffer* outBuf = nullptr;
    int needInput = 0;
    ULONG maxQp = 0; bool maxQpOk = false;
    std::vector<uint8_t> seqHeader;

    int srcW = 0, srcH = 0, outW = 0, outH = 0, fps = 60, kbps = 8000;
    int left = 0, top = 0;
    // Timing, all in 100 ns units from MFGetSystemTime.
    LONGLONG t0 = 0;                // stream epoch (reset in nr_open)
    LONGLONG lastTs = -1;           // last input sample time (relative to t0)
    LONGLONG wantTs = -1;           // sample time of the frame we are waiting to come out
    LONGLONG lastOutTs = -1;        // sample time of the newest output
    LONGLONG lastEncHns = 0, lastNewFrameHns = 0;
    LONGLONG settle = 0;            // how long after the last picture it goes out once more, sharper
    LONGLONG changedPx = 0;         // how much of the screen the picture just taken has changed
    LONGLONG slotHns = 0;           // when the next picture is due, see due()
    double perf[6] = {};            // see nr_perf
    bool dirty = false;             // bgra holds a frame that has not been encoded yet

    bool timerPeriod = false;       // timeBeginPeriod(1) active
    HANDLE mmTask = nullptr;        // MMCSS registration of the capture thread
    std::deque<Packet> queue;
    Packet current;
    char encName[128] = {0};
    bool open = false;

    // cursor
    std::mutex curMu;
    nr_cursor cur{};
    std::vector<uint8_t> curRGBA;
    std::vector<uint8_t> shapeBuf;
} S;

static std::atomic<int> g_forceKey{0};
static std::atomic<int> g_newKbps{0};

static std::atomic<int> g_sync{0};
// ---------------------------------------------------------------- desktop

// ---------------------------------------------------------------- secure-desktop grabber
// The lock / sign-in / UAC screen lives on the Winlogon desktop. The capture thread is
// started fresh for every open, attaches to whatever desktop has input, and duplicates
// it with DXGI (allowed there for SYSTEM). This GDI thread is the second method, used
// when DXGI refuses or only delivers black.
static struct Grab {
    CRITICAL_SECTION cs;
    HANDLE th = nullptr, req = nullptr, done = nullptr;
    HBITMAP bmp = nullptr;
    int left = 0, top = 0, w = 0, h = 0;
    BOOL ok = FALSE;
    DWORD err = 0;
    int cx = 0, cy = 0, cvis = 0;
    HCURSOR cur = nullptr;                           // the pointer whose shape is in rgba
    std::vector<uint8_t> rgba; int cw = 0, ch = 0, hx = 0, hy = 0, serial = 0;
    char note[120] = {0};                            // for the test on a real PC
    char desk[64] = {0};
} G;

static std::atomic<bool> g_playMuteLook{false};
// A PC without a mouse says its pointer is hidden. Whoever looks from afar needs it anyway.
static int cursor_visible(bool says) { return says || !GetSystemMetrics(SM_MOUSEPRESENT) ? 1 : 0; }

// bitmap32 reads a bitmap as 32-bit rows from the top.
static bool bitmap32(HDC dc, HBITMAP b, std::vector<uint32_t>& px, int& w, int& h) {
    BITMAP m{};
    if (!b || !GetObject(b, sizeof m, &m) || m.bmWidth <= 0 || m.bmHeight <= 0 || m.bmWidth > 256 || m.bmHeight > 512) return false;
    w = m.bmWidth; h = m.bmHeight; px.assign((size_t)w * h, 0);
    BITMAPINFO bi{}; bi.bmiHeader.biSize = sizeof bi.bmiHeader; bi.bmiHeader.biWidth = w; bi.bmiHeader.biHeight = -h;
    bi.bmiHeader.biPlanes = 1; bi.bmiHeader.biBitCount = 32; bi.bmiHeader.biCompression = BI_RGB;
    return GetDIBits(dc, b, 0, h, px.data(), &bi, DIB_RGB_COLORS) == h;
}

// read_cursor gets the shape of the pointer from Windows itself: BitBlt has no pointer in it, and duplication, which
// brings the shape along, isn't running then.
// Some pointers turn the colors under them around, the text beam above all. A picture can't do that, and plain black can't
// be seen on a dark window, so those dots become black with a white edge.
static void edge(std::vector<uint8_t>& px, const std::vector<uint8_t>& inv, int w, int h) {
    for (int y = 0; y < h; y++) for (int x = 0; x < w; x++) {
        uint8_t* d = &px[((size_t)y * w + x) * 4];
        if (d[3]) continue;
        bool by = false;
        for (int j = y ? y - 1 : 0; j <= y + 1 && j < h; j++) for (int i = x ? x - 1 : 0; i <= x + 1 && i < w; i++) by |= inv[(size_t)j * w + i] != 0;
        if (by) d[0] = d[1] = d[2] = d[3] = 255;
    }
}

static void read_cursor(HDC dc, HCURSOR c) {
    HICON own = CopyIcon(c);                         // its program may throw it away meanwhile
    ICONINFO ii{};
    if (!GetIconInfo(own ? own : c, &ii)) snprintf(G.note, sizeof G.note, "pointer: no info, copy %p, error %lu", (void*)own, GetLastError());
    else {
        std::vector<uint32_t> mask, col; int w = 0, h = 0, cw = 0, chh = 0;
        bool m = bitmap32(dc, ii.hbmMask, mask, w, h), k = bitmap32(dc, ii.hbmColor, col, cw, chh);
        if (!k) h /= 2;                              // black and white: two masks on top of each other
        if (m && w > 0 && h > 0 && h <= 256 && (!k || (cw == w && chh == h))) {
            bool alpha = false;
            if (k) for (uint32_t v : col) if (v >> 24) { alpha = true; break; }
            std::vector<uint8_t> out((size_t)w * h * 4, 0), inv((size_t)w * h, 0);
            for (int i = 0; i < w * h; i++) {
                uint8_t* d = &out[(size_t)i * 4]; bool see = (mask[i] & 0xffffff) != 0;
                if (!k) {
                    bool x = (mask[(size_t)i + (size_t)w * h] & 0xffffff) != 0;
                    if (see && !x) continue;         // transparent
                    d[0] = d[1] = d[2] = !see && x ? 255 : 0; d[3] = 255; inv[i] = see;
                } else {
                    uint32_t v = col[i];
                    if (alpha ? !(v >> 24) : see && !(v & 0xffffff)) continue;
                    if (!alpha && see) { d[3] = 255; inv[i] = 1; continue; }
                    d[0] = (uint8_t)(v >> 16); d[1] = (uint8_t)(v >> 8); d[2] = (uint8_t)v; d[3] = alpha ? (uint8_t)(v >> 24) : 255;
                }
            }
            edge(out, inv, w, h);
            G.rgba.swap(out); G.cw = w; G.ch = h; G.hx = (int)ii.xHotspot; G.hy = (int)ii.yHotspot; G.serial++;
        }
        else snprintf(G.note, sizeof G.note, "pointer: mask %d (%dx%d), color %d (%dx%d)", m, w, h, k, cw, chh);
        if (ii.hbmMask) DeleteObject(ii.hbmMask);
        if (ii.hbmColor) DeleteObject(ii.hbmColor);
    }
    if (own) DestroyIcon(own);
}

// Which method to use on the secure desktop: flips when a method only shows black.
static std::atomic<int> g_secGdi{0};
static std::atomic<int> g_secFlips{0};

// A PC whose monitor is off or unplugged can still list one (1024x768 mostly). Duplicating that works without an
// error and then never delivers a single picture. While mute is set, the normal desktop is captured with GDI too.
static std::atomic<int> g_mute{0};
// For the tests: swallow what duplication delivers, as such a PC does. 2 does it only until the first look back.
static std::atomic<int> g_playMute{0};
extern "C" void nr_play_mute(int on) { g_playMute = on; g_playMuteLook = on != 0; if (!on) g_mute = 0; }
static std::mutex g_statMu;
static char g_stat[300] = {0};
static void set_stat(const char* f, ...) {
    char b[300]; va_list ap; va_start(ap, f); vsnprintf(b, sizeof b, f, ap); va_end(ap);
    std::lock_guard<std::mutex> lk(g_statMu); memcpy(g_stat, b, sizeof b);
}
extern "C" void nr_status(char* out, int n) {
    std::lock_guard<std::mutex> lk(g_statMu); snprintf(out, n, "%s", g_stat);
}

// Share (percent) of sampled pixels that are visibly not black. pitch in bytes.
static double visible_pct(const uint8_t* px, int w, int h, int pitch) {
    long long hit = 0, n = 0;
    int sy = h / 135 + 1, sx = w / 240 + 1;
    for (int y = 0; y < h; y += sy) {
        const uint32_t* row = (const uint32_t*)(px + (size_t)y * pitch);
        for (int x = 0; x < w; x += sx) {
            uint32_t c = row[x];
            if (((c >> 16) & 255) + ((c >> 8) & 255) + (c & 255) > 24) hit++;
            n++;
        }
    }
    return n ? 100.0 * hit / n : 0;
}

static double texture_visible_pct(ID3D11Device* dev, ID3D11DeviceContext* ctx, ID3D11Texture2D* tex) {
    D3D11_TEXTURE2D_DESC d; tex->GetDesc(&d);
    d.MipLevels = 1; d.ArraySize = 1; d.Usage = D3D11_USAGE_STAGING; d.BindFlags = 0; d.MiscFlags = 0; d.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
    ID3D11Texture2D* st = nullptr;
    if (FAILED(dev->CreateTexture2D(&d, nullptr, &st))) return -1;
    ctx->CopyResource(st, tex);
    D3D11_MAPPED_SUBRESOURCE m{};
    double v = -1;
    if (SUCCEEDED(ctx->Map(st, 0, D3D11_MAP_READ, 0, &m))) { v = visible_pct((const uint8_t*)m.pData, d.Width, d.Height, m.RowPitch); ctx->Unmap(st, 0); }
    st->Release();
    return v;
}

static void input_desk_name(char* out, int n) {
    out[0] = 0;
    HDESK d = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (!d) return;
    DWORD l = 0;
    GetUserObjectInformationA(d, UOI_NAME, out, n - 1, &l);
    CloseDesktop(d);
}

static DWORD WINAPI grab_thread(LPVOID) {
    HDESK cur = nullptr;
    char curName[64] = {0};
    for (;;) {
        WaitForSingleObject(G.req, INFINITE);
        G.ok = FALSE; G.err = 0;
        HDESK d = OpenInputDesktop(0, FALSE, GENERIC_ALL);
        if (!d) {
            G.err = GetLastError();
        } else {
            char name[64] = {0}; DWORD l = 0;
            GetUserObjectInformationA(d, UOI_NAME, name, sizeof name - 1, &l);
            if (cur && strcmp(name, curName) == 0) {
                CloseDesktop(d);
            } else if (SetThreadDesktop(d)) {
                if (cur) CloseDesktop(cur);
                cur = d; strncpy(curName, name, sizeof curName - 1);
            } else {
                G.err = GetLastError(); CloseDesktop(d);
            }
        }
        strncpy(G.desk, curName, sizeof G.desk - 1);
        if (!G.err && G.bmp) {
            HDC scr = GetDC(nullptr);
            if (scr) {
                HDC mem = CreateCompatibleDC(scr);
                HGDIOBJ o = SelectObject(mem, G.bmp);
                G.ok = BitBlt(mem, 0, 0, G.w, G.h, scr, G.left, G.top, SRCCOPY | CAPTUREBLT);
                if (!G.ok) G.err = GetLastError();
                CURSORINFO ci{}; ci.cbSize = sizeof ci;
                G.cvis = cursor_visible(GetCursorInfo(&ci) && ci.flags != 0); // 2: put away because of a touch
                // Put away or without a mouse, it has no shape either: then it is the arrow.
                HCURSOR hc = ci.hCursor || !G.cvis ? ci.hCursor : LoadCursor(nullptr, IDC_ARROW);
                if (g_playMuteLook && !G.serial) snprintf(G.note, sizeof G.note, "pointer: flags %lu, shape %p, mouse %d, taken %p", ci.flags, (void*)ci.hCursor, GetSystemMetrics(SM_MOUSEPRESENT), (void*)hc);
                if (hc && hc != G.cur) { G.cur = hc; read_cursor(scr, hc); }
                G.cx = ci.ptScreenPos.x; G.cy = ci.ptScreenPos.y;
                SelectObject(mem, o);
                DeleteDC(mem);
                ReleaseDC(nullptr, scr);
            } else {
                G.err = GetLastError();
            }
        }
        SetEvent(G.done);
    }
    return 0;
}

// grab_secure copies the current input desktop (any desktop) into bmp.
// Returns TRUE on success; err/desk report what happened.
static BOOL grab_secure(HBITMAP bmp, int left, int top, int w, int h, DWORD* err, char* desk, int deskn) {
    static std::once_flag once;                      // a quick look and a session may start at the same moment
    std::call_once(once, [] {
        InitializeCriticalSection(&G.cs);
        G.req = CreateEventW(nullptr, FALSE, FALSE, nullptr);
        G.done = CreateEventW(nullptr, FALSE, FALSE, nullptr);
        G.th = CreateThread(nullptr, 0, grab_thread, nullptr, 0, nullptr);
    });
    EnterCriticalSection(&G.cs);
    G.bmp = bmp; G.left = left; G.top = top; G.w = w; G.h = h;
    ResetEvent(G.done);
    SetEvent(G.req);
    DWORD wr = WaitForSingleObject(G.done, 2000);
    BOOL ok = wr == WAIT_OBJECT_0 && G.ok;
    if (err) *err = wr == WAIT_OBJECT_0 ? G.err : WAIT_TIMEOUT;
    if (desk) strncpy(desk, G.desk, deskn - 1);
    LeaveCriticalSection(&G.cs);
    return ok;
}

// nr_grab_test grabs one frame of whatever is on screen right now (lock screen
// included) and reports whether it is real or black. Used by the "captest" tile command.
extern "C" int nr_grab_test(char* out, int outlen) {
    char in[64]; input_desk_name(in, sizeof in);
    int w = GetSystemMetrics(SM_CXVIRTUALSCREEN), h = GetSystemMetrics(SM_CYVIRTUALSCREEN);
    int x = GetSystemMetrics(SM_XVIRTUALSCREEN), y = GetSystemMetrics(SM_YVIRTUALSCREEN);
    if (w <= 0 || h <= 0) { w = 1920; h = 1080; x = y = 0; }
    BITMAPINFO bi = {};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = w; bi.bmiHeader.biHeight = -h;
    bi.bmiHeader.biPlanes = 1; bi.bmiHeader.biBitCount = 32; bi.bmiHeader.biCompression = BI_RGB;
    void* bits = nullptr;
    HBITMAP bmp = CreateDIBSection(nullptr, &bi, DIB_RGB_COLORS, &bits, nullptr, 0);
    if (!bmp) { snprintf(out, outlen, "input=%s dib failed", in); return -1; }
    DWORD err = 0; char gd[64] = {0};
    BOOL ok = grab_secure(bmp, x, y, w, h, &err, gd, sizeof gd);
    long long sum = 0, nonblack = 0, n = (long long)w * h, step = n / 20000 + 1, samples = 0;
    const uint32_t* px = (const uint32_t*)bits;
    for (long long i = 0; ok && i < n; i += step) {
        uint32_t c = px[i];
        int lum = ((c >> 16) & 255) + ((c >> 8) & 255) + (c & 255);
        sum += lum; if (lum > 24) nonblack++; samples++;
    }
    DeleteObject(bmp);
    snprintf(out, outlen, "input_desktop=%s grabber_desktop=%s ok=%d err=%lu size=%dx%d nonblack=%.1f%% avg=%.0f",
             in, gd, ok ? 1 : 0, (unsigned long)err, w, h,
             samples ? 100.0 * nonblack / samples : 0.0, samples ? (double)sum / samples / 3 : 0.0);
    return ok ? 0 : -1;
}

// nr_peek copies the primary screen (sign-in screen included), averaged down to fit
// maxw x maxh, into rgba. The dashboard's small preview; nothing is encoded or kept here.
// Windows gives every thread its own copy of the keyboard's state and brings it up to date only when the thread reads
// messages. A thread that is brand new starts with a fresh one, so ask that way.
struct KeyAsk { HDESK desk; int vk; };
static DWORD WINAPI key_thread(void* p) {
    KeyAsk a = *(KeyAsk*)p;
    delete (KeyAsk*)p;
    if (a.desk) SetThreadDesktop(a.desk);
    return GetKeyState(a.vk) & 1;
}
extern "C" int nr_key_on(void* desk, int vk) {
    KeyAsk* a = new KeyAsk{(HDESK)desk, vk};
    HANDLE t = CreateThread(nullptr, 0, key_thread, a, 0, nullptr);
    if (!t) { delete a; return 0; }
    DWORD r = 0;
    if (WaitForSingleObject(t, 1000) == WAIT_OBJECT_0) GetExitCodeThread(t, &r);
    CloseHandle(t);
    return r == 1;
}

extern "C" int nr_peek(unsigned char* rgba, int maxw, int maxh, int* ow, int* oh) {
    int w = GetSystemMetrics(SM_CXSCREEN), h = GetSystemMetrics(SM_CYSCREEN);
    if (w <= 0 || h <= 0) return -1;
    double k = (std::max)((std::max)((double)w / maxw, (double)h / maxh), 1.0);
    int tw = (std::min)((int)(w / k), maxw), th = (std::min)((int)(h / k), maxh);
    if (tw < 1 || th < 1) return -1;
    BITMAPINFO bi = {};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = w; bi.bmiHeader.biHeight = -h;
    bi.bmiHeader.biPlanes = 1; bi.bmiHeader.biBitCount = 32; bi.bmiHeader.biCompression = BI_RGB;
    void* bits = nullptr;
    HBITMAP bmp = CreateDIBSection(nullptr, &bi, DIB_RGB_COLORS, &bits, nullptr, 0);
    if (!bmp) return -2;
    DWORD err = 0;
    if (!grab_secure(bmp, 0, 0, w, h, &err, nullptr, 0)) { DeleteObject(bmp); return err ? (int)err : -3; }
    const uint32_t* px = (const uint32_t*)bits;
    for (int y = 0; y < th; y++) {
        int y0 = (int)((long long)y * h / th), y1 = (std::max)((int)((long long)(y + 1) * h / th), y0 + 1);
        for (int x = 0; x < tw; x++) {
            int x0 = (int)((long long)x * w / tw), x1 = (std::max)((int)((long long)(x + 1) * w / tw), x0 + 1);
            unsigned r = 0, g = 0, b = 0, n = 0;
            for (int j = y0; j < y1; j++) for (int i = x0; i < x1; i++) {
                uint32_t c = px[(size_t)j * w + i];
                r += (c >> 16) & 255; g += (c >> 8) & 255; b += c & 255; n++;
            }
            unsigned char* o = rgba + ((size_t)y * tw + x) * 4;
            o[0] = (unsigned char)(r / n); o[1] = (unsigned char)(g / n); o[2] = (unsigned char)(b / n); o[3] = 255;
        }
    }
    DeleteObject(bmp);
    *ow = tw; *oh = th;
    return 0;
}

// nr_grab_rect copies one part of the desktop (virtual desktop pixels) into rgba, untouched.
extern "C" int nr_grab_rect(int x, int y, int w, int h, uint8_t* rgba) {
    BITMAPINFO bi = {};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = w; bi.bmiHeader.biHeight = -h;
    bi.bmiHeader.biPlanes = 1; bi.bmiHeader.biBitCount = 32; bi.bmiHeader.biCompression = BI_RGB;
    void* bits = nullptr;
    HBITMAP bmp = CreateDIBSection(nullptr, &bi, DIB_RGB_COLORS, &bits, nullptr, 0);
    if (!bmp) return -2;
    DWORD err = 0;
    BOOL ok = grab_secure(bmp, x, y, w, h, &err, nullptr, 0);
    const uint8_t* s = (const uint8_t*)bits;
    if (ok) for (size_t i = 0; i < (size_t)w * h; i++, s += 4, rgba += 4) { rgba[0] = s[2]; rgba[1] = s[1]; rgba[2] = s[0]; rgba[3] = 255; }
    DeleteObject(bmp);
    return ok ? 0 : (err ? (int)err : -3);
}

struct Mon;
extern "C" int nr_dxgi_test(char* out, int outlen);

static bool attach_input_desktop() {
    HDESK d = OpenInputDesktop(0, FALSE, GENERIC_ALL);
    if (!d) return false;
    char name[64] = {0};
    DWORD n = 0;
    GetUserObjectInformationA(d, UOI_NAME, name, sizeof name - 1, &n);
    if (!SetThreadDesktop(d)) {
        CloseDesktop(d);
        return false;
    }
    if (S.desk) CloseDesktop(S.desk);
    S.desk = d;
    strncpy(S.deskname, name, sizeof S.deskname - 1);
    return true;
}

// ---------------------------------------------------------------- monitors

struct Mon { IDXGIAdapter1* adapter; IDXGIOutput* output; DXGI_OUTPUT_DESC desc; };

static void enum_monitors(std::vector<Mon>& out) {
    IDXGIFactory1* f = nullptr;
    if (FAILED(CreateDXGIFactory1(__uuidof(IDXGIFactory1), (void**)&f))) return;
    IDXGIAdapter1* a = nullptr;
    for (UINT i = 0; f->EnumAdapters1(i, &a) != DXGI_ERROR_NOT_FOUND; i++) {
        IDXGIOutput* o = nullptr;
        bool used = false;
        for (UINT j = 0; a->EnumOutputs(j, &o) != DXGI_ERROR_NOT_FOUND; j++) {
            DXGI_OUTPUT_DESC d;
            o->GetDesc(&d);
            if (d.AttachedToDesktop) {
                a->AddRef();
                out.push_back({a, o, d});
                used = true;
            } else {
                o->Release();
            }
        }
        (void)used;
        a->Release();
    }
    f->Release();
    // primary monitor (contains 0,0) first
    for (size_t i = 0; i < out.size(); i++) {
        RECT r = out[i].desc.DesktopCoordinates;
        if (r.left == 0 && r.top == 0 && i != 0) { std::swap(out[0], out[i]); break; }
    }
}

static void free_monitors(std::vector<Mon>& v) {
    for (auto& m : v) { m.output->Release(); m.adapter->Release(); }
    v.clear();
}

extern "C" int nr_list_monitors(char* buf, int buflen) {
    std::vector<Mon> mons;
    enum_monitors(mons);
    std::string s = "[";
    for (size_t i = 0; i < mons.size(); i++) {
        RECT r = mons[i].desc.DesktopCoordinates;
        char name[64];
        WideCharToMultiByte(CP_UTF8, 0, mons[i].desc.DeviceName, -1, name, sizeof name, nullptr, nullptr);
        std::string esc;
        for (char* p = name; *p; p++) { if (*p == '\\' || *p == '"') esc += '\\'; esc += *p; }
        char item[320];
        snprintf(item, sizeof item, "%s{\"i\":%d,\"name\":\"%s\",\"x\":%ld,\"y\":%ld,\"w\":%ld,\"h\":%ld,\"primary\":%s}", i ? "," : "",
                 (int)i, esc.c_str(), r.left, r.top, r.right - r.left, r.bottom - r.top,
                 (r.left == 0 && r.top == 0) ? "true" : "false");
        s += item;
    }
    s += "]";
    free_monitors(mons);
    if ((int)s.size() + 1 > buflen) return -1;
    memcpy(buf, s.c_str(), s.size() + 1);
    return (int)s.size();
}

// nr_dxgi_test duplicates the current input desktop for up to a second and says whether
// the picture is real. Must run on a fresh thread (it switches desktops).
extern "C" int nr_dxgi_test(char* out, int outlen) {
    CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    HDESK d = OpenInputDesktop(0, FALSE, GENERIC_ALL);
    char name[64] = {0}; DWORD l = 0;
    if (!d) { snprintf(out, outlen, "dxgi: can't open the input desktop, err=%lu", GetLastError()); return -1; }
    GetUserObjectInformationA(d, UOI_NAME, name, sizeof name - 1, &l);
    if (!SetThreadDesktop(d)) { snprintf(out, outlen, "dxgi: can't switch to %s, err=%lu", name, GetLastError()); CloseDesktop(d); return -1; }
    std::vector<Mon> mons; enum_monitors(mons);
    if (mons.empty()) { snprintf(out, outlen, "dxgi: on %s, no monitors", name); return -1; }
    ID3D11Device* dev = nullptr; ID3D11DeviceContext* ctx = nullptr; IDXGIOutput1* o1 = nullptr; IDXGIOutputDuplication* dup = nullptr;
    HRESULT hr = D3D11CreateDevice(mons[0].adapter, D3D_DRIVER_TYPE_UNKNOWN, nullptr, D3D11_CREATE_DEVICE_BGRA_SUPPORT, nullptr, 0, D3D11_SDK_VERSION, &dev, nullptr, &ctx);
    const char* step = "device";
    if (SUCCEEDED(hr)) { step = "output1"; hr = mons[0].output->QueryInterface(IID_PPV_ARGS(&o1)); }
    if (SUCCEEDED(hr)) { step = "duplicate"; hr = o1->DuplicateOutput(dev, &dup); }
    double best = -1; int frames = 0;
    if (SUCCEEDED(hr)) {
        step = "ok";
        for (DWORD t0 = GetTickCount(); GetTickCount() - t0 < 1000;) {
            DXGI_OUTDUPL_FRAME_INFO fi{}; IDXGIResource* res = nullptr;
            HRESULT h2 = dup->AcquireNextFrame(100, &fi, &res);
            if (h2 == DXGI_ERROR_WAIT_TIMEOUT) continue;
            if (FAILED(h2)) { hr = h2; step = "acquire"; break; }
            ID3D11Texture2D* tex = nullptr;
            if (res && fi.LastPresentTime.QuadPart && SUCCEEDED(res->QueryInterface(IID_PPV_ARGS(&tex)))) {
                double v = texture_visible_pct(dev, ctx, tex); if (v > best) best = v;
                frames++; tex->Release();
            }
            if (res) res->Release();
            dup->ReleaseFrame();
            if (best > 1) break;
        }
    }
    snprintf(out, outlen, "dxgi: on %s, monitors=%d, %s hr=0x%08lx frames=%d visible=%.1f%%", name, (int)mons.size(), step, (unsigned long)hr, frames, best);
    SafeRelease(dup); SafeRelease(o1); SafeRelease(ctx); SafeRelease(dev);
    free_monitors(mons);
    return best > 1 ? 0 : -1;
}

// ---------------------------------------------------------------- encoder

static HRESULT set_var_u4(const GUID& g, ULONG v) {
    if (!S.codec) return E_NOINTERFACE;
    VARIANT var; VariantInit(&var); var.vt = VT_UI4; var.ulVal = v;
    return S.codec->SetValue(&g, &var);
}
static HRESULT set_var_bool(const GUID& g, bool v) {
    if (!S.codec) return E_NOINTERFACE;
    VARIANT var; VariantInit(&var); var.vt = VT_BOOL; var.boolVal = v ? VARIANT_TRUE : VARIANT_FALSE;
    return S.codec->SetValue(&g, &var);
}

// How much one frame may take. A desktop is still most of the time and then changes all at once
// (a new window, a page turn), so a single frame may use a quarter second of the rate: with a cap
// of a frame or two every such change arrives as blocks. The quantizer limit keeps text readable
// on top of that; if the network can't take it, the agent sends fewer frames, not blurrier ones.
static void apply_buffer_size() {
    unsigned long long b = (unsigned long long)S.kbps * 1000ULL / 8ULL / 4ULL;
    if (b < 65536) b = 65536;
    set_var_u4(CODECAPI_AVEncCommonBufferSize, (ULONG)b);
    ULONG qp = S.kbps >= 4000 ? 34 : S.kbps >= 1500 ? 40 : 46;
    if (qp != S.maxQp) { S.maxQp = qp; S.maxQpOk = SUCCEEDED(set_var_u4(CODECAPI_AVEncVideoMaxQP, qp)); }
}

static HRESULT configure_types(IMFTransform* t, UINT32 profile) {
    HRESULT hr;
    IMFMediaType* out = nullptr;
    MFCreateMediaType(&out);
    out->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    out->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_H264);
    out->SetUINT32(MF_MT_AVG_BITRATE, S.kbps * 1000);
    MFSetAttributeSize(out, MF_MT_FRAME_SIZE, S.outW, S.outH);
    MFSetAttributeRatio(out, MF_MT_FRAME_RATE, S.fps, 1);
    MFSetAttributeRatio(out, MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
    out->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    out->SetUINT32(MF_MT_MPEG2_PROFILE, profile);
    hr = t->SetOutputType(0, out, 0);
    out->Release();
    if (FAILED(hr)) return hr;

    IMFMediaType* in = nullptr;
    MFCreateMediaType(&in);
    in->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    in->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_NV12);
    MFSetAttributeSize(in, MF_MT_FRAME_SIZE, S.outW, S.outH);
    MFSetAttributeRatio(in, MF_MT_FRAME_RATE, S.fps, 1);
    MFSetAttributeRatio(in, MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
    in->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    hr = t->SetInputType(0, in, 0);
    in->Release();
    if (SUCCEEDED(hr)) return hr;

    // Some encoders insist on one of their own advertised input types.
    for (DWORD i = 0;; i++) {
        IMFMediaType* av = nullptr;
        if (FAILED(t->GetInputAvailableType(0, i, &av))) break;
        GUID sub{};
        av->GetGUID(MF_MT_SUBTYPE, &sub);
        if (sub == MFVideoFormat_NV12) {
            MFSetAttributeSize(av, MF_MT_FRAME_SIZE, S.outW, S.outH);
            MFSetAttributeRatio(av, MF_MT_FRAME_RATE, S.fps, 1);
            hr = t->SetInputType(0, av, 0);
            av->Release();
            if (SUCCEEDED(hr)) return hr;
        } else {
            av->Release();
        }
    }
    return hr;
}

static HRESULT setup_mft(IMFTransform* t, bool hardware) {
    HRESULT hr;
    if (hardware) {
        IMFAttributes* attrs = nullptr;
        if (SUCCEEDED(t->GetAttributes(&attrs)) && attrs) {
            UINT32 isAsync = 0;
            attrs->GetUINT32(MF_TRANSFORM_ASYNC, &isAsync);
            if (isAsync) attrs->SetUINT32(MF_TRANSFORM_ASYNC_UNLOCK, TRUE);
            S.async = isAsync != 0;
            attrs->SetUINT32(MF_LOW_LATENCY, TRUE);
            attrs->Release();
        }
        hr = t->ProcessMessage(MFT_MESSAGE_SET_D3D_MANAGER, (ULONG_PTR)S.devmgr);
        if (FAILED(hr)) return hr;
    } else {
        S.async = false;
        IMFAttributes* attrs = nullptr;
        if (SUCCEEDED(t->GetAttributes(&attrs)) && attrs) { attrs->SetUINT32(MF_LOW_LATENCY, TRUE); attrs->Release(); }
    }

    // Codec settings must be applied before media types on several drivers.
    S.maxQp = 0; S.maxQpOk = false;
    t->QueryInterface(NR_IID_ICodecAPI, (void**)&S.codec);
    set_var_bool(CODECAPI_AVLowLatencyMode, true);
    set_var_u4(CODECAPI_AVEncCommonRateControlMode, eAVEncCommonRateControlMode_CBR);
    set_var_u4(CODECAPI_AVEncCommonMeanBitRate, S.kbps * 1000);
    apply_buffer_size();
    set_var_u4(CODECAPI_AVEncMPVGOPSize, S.fps * 120);   // keyframes on demand (PLI) instead
    set_var_u4(CODECAPI_AVEncMPVDefaultBPictureCount, 0);
    // Single reference frame: smallest decoded-picture buffer, no multi-ref
    // lookahead on the encoder, and the decoder can output each frame the
    // instant it arrives. Lowest-latency choice for screen/game streaming.
    // (Ignored harmlessly by encoders that don't expose it.)
    set_var_u4(CODECAPI_AVEncVideoMaxNumRefFrame, 1);

    hr = configure_types(t, eAVEncH264VProfile_ConstrainedBase);
    if (FAILED(hr)) hr = configure_types(t, eAVEncH264VProfile_Base);
    if (FAILED(hr)) hr = configure_types(t, eAVEncH264VProfile_Main);
    if (FAILED(hr)) return hr;

    MFT_OUTPUT_STREAM_INFO si{};
    t->GetOutputStreamInfo(0, &si);
    S.providesSamples = (si.dwFlags & (MFT_OUTPUT_STREAM_PROVIDES_SAMPLES | MFT_OUTPUT_STREAM_CAN_PROVIDE_SAMPLES)) != 0;
    S.outBufSize = si.cbSize ? si.cbSize : (DWORD)(S.outW * S.outH * 3 / 2);

    if (S.async) {
        hr = t->QueryInterface(IID_PPV_ARGS(&S.events));
        if (FAILED(hr)) return hr;
    }
    t->ProcessMessage(MFT_MESSAGE_COMMAND_FLUSH, 0);
    t->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
    t->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);
    return S_OK;
}

static void teardown_mft() {
    if (S.mft) {
        S.mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
        S.mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_STREAMING, 0);
        IMFShutdown* sh = nullptr;
        if (SUCCEEDED(S.mft->QueryInterface(IID_PPV_ARGS(&sh)))) { sh->Shutdown(); sh->Release(); }
    }
    SafeRelease(S.events);
    SafeRelease(S.codec);
    SafeRelease(S.mft);
    SafeRelease(S.outBuf);
    SafeRelease(S.outSample);
    S.needInput = 0;
}

static bool try_encoders(bool hardware) {
    MFT_REGISTER_TYPE_INFO in = {MFMediaType_Video, MFVideoFormat_NV12};
    MFT_REGISTER_TYPE_INFO out = {MFMediaType_Video, MFVideoFormat_H264};
    IMFActivate** acts = nullptr;
    UINT32 n = 0;
    UINT32 flags = (hardware ? MFT_ENUM_FLAG_HARDWARE : MFT_ENUM_FLAG_SYNCMFT) | MFT_ENUM_FLAG_SORTANDFILTER;

    if (hardware) {
        // Prefer the encoder on the same GPU as the captured monitor (hybrid laptops).
        HMODULE m = GetModuleHandleA("mfplat.dll");
        PFN_MFTEnum2 enum2 = m ? (PFN_MFTEnum2)GetProcAddress(m, "MFTEnum2") : nullptr;
        if (enum2) {
            IMFAttributes* a = nullptr;
            MFCreateAttributes(&a, 1);
            a->SetBlob(NR_MFT_ENUM_ADAPTER_LUID, (const UINT8*)&S.luid, sizeof S.luid);
            if (FAILED(enum2(MFT_CATEGORY_VIDEO_ENCODER, flags, &in, &out, a, &acts, &n))) { acts = nullptr; n = 0; }
            a->Release();
        }
    }
    if (n == 0) {
        if (FAILED(MFTEnumEx(MFT_CATEGORY_VIDEO_ENCODER, flags, &in, &out, &acts, &n))) return false;
    }

    bool ok = false;
    for (UINT32 i = 0; i < n && !ok; i++) {
        IMFTransform* t = nullptr;
        if (FAILED(acts[i]->ActivateObject(IID_PPV_ARGS(&t)))) continue;
        WCHAR* wname = nullptr; UINT32 wl = 0;
        acts[i]->GetAllocatedString(MFT_FRIENDLY_NAME_Attribute, &wname, &wl);
        S.mft = t;
        HRESULT hr = setup_mft(t, hardware);
        if (SUCCEEDED(hr)) {
            ok = true;
            S.hw = hardware;
            if (wname) WideCharToMultiByte(CP_UTF8, 0, wname, -1, S.encName, sizeof S.encName, nullptr, nullptr);
            else strcpy(S.encName, hardware ? "Hardware H.264" : "Software H.264");
        } else {
            seterr("encoder setup failed", hr);
            teardown_mft();
            acts[i]->ShutdownObject();
        }
        if (wname) CoTaskMemFree(wname);
    }
    for (UINT32 i = 0; i < n; i++) acts[i]->Release();
    CoTaskMemFree(acts);
    return ok;
}

// ---------------------------------------------------------------- output handling

static bool has_nal(const uint8_t* p, size_t n, int type) {
    for (size_t i = 0; i + 4 < n; i++) {
        if (p[i] == 0 && p[i + 1] == 0 && (p[i + 2] == 1 || (p[i + 2] == 0 && p[i + 3] == 1))) {
            size_t h = p[i + 2] == 1 ? i + 3 : i + 4;
            if (h < n && (p[h] & 0x1f) == type) return true;
            i = h;
        }
    }
    return false;
}

static void grab_seq_header() {
    if (!S.seqHeader.empty() || !S.mft) return;
    IMFMediaType* t = nullptr;
    if (FAILED(S.mft->GetOutputCurrentType(0, &t))) return;
    UINT32 sz = 0;
    if (SUCCEEDED(t->GetBlobSize(MF_MT_MPEG_SEQUENCE_HEADER, &sz)) && sz > 0) {
        S.seqHeader.resize(sz);
        t->GetBlob(MF_MT_MPEG_SEQUENCE_HEADER, S.seqHeader.data(), sz, nullptr);
    }
    t->Release();
}

static HRESULT pull_output() {
    MFT_OUTPUT_DATA_BUFFER odb{};
    IMFSample* own = nullptr;
    if (!S.providesSamples) {
        // One sample/buffer reused for every call; the data is copied out below.
        if (!S.outSample) {
            if (FAILED(MFCreateSample(&S.outSample))) return E_OUTOFMEMORY;
            if (FAILED(MFCreateMemoryBuffer(S.outBufSize, &S.outBuf))) { SafeRelease(S.outSample); return E_OUTOFMEMORY; }
            S.outSample->AddBuffer(S.outBuf);
        }
        S.outBuf->SetCurrentLength(0);
        own = S.outSample;
        odb.pSample = own;
    }
    DWORD status = 0;
    HRESULT hr = S.mft->ProcessOutput(0, 1, &odb, &status);
    if (odb.pEvents) odb.pEvents->Release();
    if (hr == MF_E_TRANSFORM_STREAM_CHANGE) {
        IMFMediaType* t = nullptr;
        if (SUCCEEDED(S.mft->GetOutputAvailableType(0, 0, &t))) { S.mft->SetOutputType(0, t, 0); t->Release(); }
        S.seqHeader.clear();
        return hr;
    }
    if (FAILED(hr)) return hr;

    IMFSample* smp = odb.pSample;
    if (smp) {
        LONGLONG st = 0;
        if (SUCCEEDED(smp->GetSampleTime(&st))) { if (st > S.lastOutTs) S.lastOutTs = st; }
        else S.lastOutTs = S.wantTs;  // encoder does not stamp outputs: assume it is the newest
        IMFMediaBuffer* buf = nullptr;
        if (SUCCEEDED(smp->ConvertToContiguousBuffer(&buf))) {
            BYTE* p = nullptr; DWORD len = 0;
            if (SUCCEEDED(buf->Lock(&p, nullptr, &len))) {
                Packet pk;
                UINT32 clean = 0;
                smp->GetUINT32(MFSampleExtension_CleanPoint, &clean);
                pk.key = clean != 0 || has_nal(p, len, 5);
                if (pk.key) {
                    grab_seq_header();
                    if (!has_nal(p, len, 7) && !S.seqHeader.empty())
                        pk.data.insert(pk.data.end(), S.seqHeader.begin(), S.seqHeader.end());
                }
                pk.data.insert(pk.data.end(), p, p + len);
                buf->Unlock();
                S.queue.push_back(std::move(pk));
            }
            buf->Release();
        }
        if (smp != own) smp->Release();
    }
    return S_OK;
}

// Async MFT event pump. Drains all pending events; with wantOutput it keeps waiting until the
// output for the most recently submitted frame (S.wantTs) arrived, or maxWaitMs expired.
static void pump(bool wantOutput, int maxWaitMs) {
    if (!S.events) return;
    LONGLONG start = now_hns();
    for (;;) {
        IMFMediaEvent* ev = nullptr;
        HRESULT hr = S.events->GetEvent(MF_EVENT_FLAG_NO_WAIT, &ev);
        if (hr == MF_E_NO_EVENTS_AVAILABLE) {
            if (!wantOutput || S.lastOutTs >= S.wantTs) break;
            if (now_hns() - start >= (LONGLONG)maxWaitMs * HNS_PER_MS) break;
            Sleep(1);
            continue;
        }
        if (FAILED(hr)) break;
        MediaEventType t = MEUnknown;
        ev->GetType(&t);
        ev->Release();
        if (t == METransformNeedInput) S.needInput++;
        else if (t == METransformHaveOutput) pull_output();
    }
}

static void apply_pending() {
    int k = g_newKbps.exchange(0);
    if (k > 0 && k != S.kbps) {
        S.kbps = k;
        set_var_u4(CODECAPI_AVEncCommonMeanBitRate, k * 1000);
        apply_buffer_size();
    }
    if (g_forceKey.exchange(0)) set_var_u4(CODECAPI_AVEncVideoForceKeyFrame, 1);
}

static HRESULT encode_texture(int idx) {
    apply_pending();
    IMFMediaBuffer* buf = nullptr;
    IMFSample* smp = nullptr;
    HRESULT hr;

    if (S.hw) {
        hr = MFCreateDXGISurfaceBuffer(__uuidof(ID3D11Texture2D), S.nv12[idx], 0, FALSE, &buf);
        if (FAILED(hr)) return hr;
        IMF2DBuffer* b2 = nullptr;
        DWORD len = 0;
        if (SUCCEEDED(buf->QueryInterface(IID_PPV_ARGS(&b2)))) { b2->GetContiguousLength(&len); b2->Release(); }
        buf->SetCurrentLength(len);
    } else {
    if (S.cpu) {
        BYTE* dst = nullptr;
        DWORD size = (DWORD)S.cpuNv12.size();
        MFCreateMemoryBuffer(size, &buf);
        buf->Lock(&dst, nullptr, nullptr);
        memcpy(dst, S.cpuNv12.data(), size);
        buf->Unlock();
        buf->SetCurrentLength(size);
    } else {
        // Software encoder: read NV12 back to system memory.
        S.ctx->CopyResource(S.staging, S.nv12[idx]);
        D3D11_MAPPED_SUBRESOURCE m;
        hr = S.ctx->Map(S.staging, 0, D3D11_MAP_READ, 0, &m);
        if (FAILED(hr)) return hr;
        DWORD size = S.outW * S.outH * 3 / 2;
        MFCreateMemoryBuffer(size, &buf);
        BYTE* dst = nullptr;
        buf->Lock(&dst, nullptr, nullptr);
        const BYTE* src = (const BYTE*)m.pData;
        for (int y = 0; y < S.outH; y++) memcpy(dst + y * S.outW, src + y * m.RowPitch, S.outW);
        const BYTE* uv = src + m.RowPitch * S.outH;
        for (int y = 0; y < S.outH / 2; y++) memcpy(dst + S.outW * S.outH + y * S.outW, uv + y * m.RowPitch, S.outW);
        buf->Unlock();
        buf->SetCurrentLength(size);
        S.ctx->Unmap(S.staging, 0);
    }
    }

    MFCreateSample(&smp);
    smp->AddBuffer(buf);
    buf->Release();
    // Real capture timestamps (strictly increasing) so the encoder's rate control sees true pacing.
    LONGLONG ts = now_hns() - S.t0;
    if (ts <= S.lastTs) ts = S.lastTs + 1;
    LONGLONG dur = S.lastTs < 0 ? 10000000LL / S.fps : ts - S.lastTs;
    S.lastTs = ts;
    smp->SetSampleTime(ts);
    smp->SetSampleDuration(dur);

    S.lastEncHns = now_hns();
    if (S.async) {
        if (S.needInput == 0) pump(false, 0);
        LONGLONG w0 = now_hns();
        while (S.needInput == 0 && now_hns() - w0 < 40 * HNS_PER_MS) { Sleep(1); pump(false, 0); }
        if (S.needInput == 0) { smp->Release(); return S_FALSE; }  // encoder busy: drop frame
        S.wantTs = ts;
        hr = S.mft->ProcessInput(0, smp, 0);
        smp->Release();
        if (FAILED(hr)) return hr;
        S.needInput--;
        pump(true, 33);
    } else {
        S.wantTs = ts;
        hr = S.mft->ProcessInput(0, smp, 0);
        smp->Release();
        if (FAILED(hr)) return hr;
        while (SUCCEEDED(pull_output())) {}
    }
    return S_OK;
}

// ---------------------------------------------------------------- cursor

static void update_cursor(const DXGI_OUTDUPL_FRAME_INFO& fi) {
    std::lock_guard<std::mutex> lk(S.curMu);
    if (fi.LastMouseUpdateTime.QuadPart != 0) {
        S.cur.x = fi.PointerPosition.Position.x;
        S.cur.y = fi.PointerPosition.Position.y;
        S.cur.visible = cursor_visible(fi.PointerPosition.Visible != 0);
    }
    if (fi.PointerShapeBufferSize == 0) return;
    if (S.shapeBuf.size() < fi.PointerShapeBufferSize) S.shapeBuf.resize(fi.PointerShapeBufferSize);
    UINT req = 0;
    DXGI_OUTDUPL_POINTER_SHAPE_INFO si{};
    if (FAILED(S.dup->GetFramePointerShape((UINT)S.shapeBuf.size(), S.shapeBuf.data(), &req, &si))) return;
    int w = si.Width, h = si.Height;
    const uint8_t* src = S.shapeBuf.data();
    if (si.Type == DXGI_OUTDUPL_POINTER_SHAPE_TYPE_MONOCHROME) h /= 2;
    if (w <= 0 || h <= 0 || w > 256 || h > 256) return;
    S.curRGBA.assign((size_t)w * h * 4, 0);
    std::vector<uint8_t> inv((size_t)w * h, 0);
    for (int y = 0; y < h; y++) {
        for (int x = 0; x < w; x++) {
            uint8_t* d = &S.curRGBA[((size_t)y * w + x) * 4];
            if (si.Type == DXGI_OUTDUPL_POINTER_SHAPE_TYPE_MONOCHROME) {
                int andBit = (src[y * si.Pitch + x / 8] >> (7 - x % 8)) & 1;
                int xorBit = (src[(y + h) * si.Pitch + x / 8] >> (7 - x % 8)) & 1;
                if (andBit && !xorBit) continue;                 // transparent
                uint8_t c = (!andBit && xorBit) ? 255 : 0;       // white, black, or invert->black
                d[0] = d[1] = d[2] = c; d[3] = 255; inv[(size_t)y * w + x] = andBit;
            } else {
                const uint8_t* s = src + y * si.Pitch + x * 4;   // BGRA
                if (si.Type == DXGI_OUTDUPL_POINTER_SHAPE_TYPE_COLOR) {
                    d[0] = s[2]; d[1] = s[1]; d[2] = s[0]; d[3] = s[3];
                } else {                                          // masked color
                    bool xorPix = s[3] == 0xFF;
                    if (xorPix && (s[0] | s[1] | s[2]) == 0) continue;
                    d[0] = xorPix ? 0 : s[2]; d[1] = xorPix ? 0 : s[1]; d[2] = xorPix ? 0 : s[0]; d[3] = 255; inv[(size_t)y * w + x] = xorPix;
                }
            }
        }
    }
    edge(S.curRGBA, inv, w, h);
    S.cur.w = w; S.cur.h = h;
    S.cur.hot_x = si.HotSpot.x; S.cur.hot_y = si.HotSpot.y;
    S.cur.shape_serial++;
}

extern "C" int nr_get_cursor(nr_cursor* c, uint8_t* rgba, int cap) {
    std::lock_guard<std::mutex> lk(S.curMu);
    *c = S.cur;
    int need = (int)S.curRGBA.size();
    if (rgba && need > 0 && cap >= need) memcpy(rgba, S.curRGBA.data(), need);
    return need;
}

// ---------------------------------------------------------------- open/close

static void release_video() {
    teardown_mft();
    if (S.devmgr) SafeRelease(S.devmgr);
    for (int i = 0; i < State::RING; i++) { SafeRelease(S.outView[i]); SafeRelease(S.nv12[i]); }
    SafeRelease(S.staging);
    SafeRelease(S.inView);
    SafeRelease(S.bgra);
    SafeRelease(S.look);
    S.seen.clear(); S.held.clear(); S.heldAt = 0;
    SafeRelease(S.tileTex);
    S.tcols = S.trows = 0; S.tileAt.clear(); S.tileSent.clear(); S.tileStale.clear();
    SafeRelease(S.vp);
    SafeRelease(S.vpe);
    SafeRelease(S.vctx);
    SafeRelease(S.vdev);
    if (S.dup) { S.dup->ReleaseFrame(); SafeRelease(S.dup); }
    if (S.gdiBmp) { DeleteObject(S.gdiBmp); S.gdiBmp = nullptr; S.gdiBits = nullptr; }
    S.gdi = false; S.openDesk[0] = 0; S.gdiLast.clear(); S.lastGrabHns = S.grabCost = 0; S.gdiCur = 0;
    SafeRelease(S.ctx);
    SafeRelease(S.dev);
    S.queue.clear();
    S.seqHeader.clear();
    S.lastNv12 = -1;
    S.dirty = false;
    S.open = false;
    S.cpu = false;
}

// Windows 11 slows down programs without a visible window: slow cores, and timers that fire up to
// 15 ms late. Not while somebody is watching.
static void full_speed(bool on) {
    typedef BOOL (WINAPI *SPI)(HANDLE, int, LPVOID, DWORD);
    static SPI spi = (SPI)(void*)GetProcAddress(GetModuleHandleW(L"kernel32.dll"), "SetProcessInformation");
    struct { ULONG version, control, state; } t = { 1, on ? 5u : 0u, 0 }; // 1: speed, 4: timers; state 0: never throttle
    if (spi) spi(GetCurrentProcess(), 4 /*ProcessPowerThrottling*/, &t, sizeof t);
}

// Windows' clock runs faster while pictures are on their way. That keeps every program on the PC busier, so not while nothing moves.
static void quick_clock(bool on) {
    if (on == S.timerPeriod || !S.open) return;
    if (on) timeBeginPeriod(1); else timeEndPeriod(1);
    S.timerPeriod = on;
}

extern "C" void nr_close(void) {
    release_video();
    if (S.mmTask) { AvRevertMmThreadCharacteristics(S.mmTask); S.mmTask = nullptr; }
    if (S.timerPeriod) { timeEndPeriod(1); S.timerPeriod = false; }
    full_speed(false);
}

// For 90/270 rotation we assume the duplicated texture is the transpose of the desktop size.
// If a driver hands us the other layout, flip the assumption once and reopen.
static bool g_flipTex = false;

static HRESULT encode_dirty(); // defined after nr_open

// After something changed, the same picture goes out a few more times, each time sharper, and then less and less often: until
// it is as good as it gets, and so that a viewer who lost the last one gets it. Something tiny, like a text cursor that blinks,
// is sharp right away. It doesn't start all that over, or a screen with a blinking cursor would be encoded ten times a second forever.
static void unsettle(LONGLONG px) {
    bool big = px * 25 > (LONGLONG)S.texW * S.texH;
    LONGLONG first = (big ? 100 : 600) * HNS_PER_MS;
    if (!S.settle || S.settle > first) S.settle = first;
}
static void settled() { S.settle = S.settle * 2 > 4000 * HNS_PER_MS ? 4000 * HNS_PER_MS : S.settle * 2; }

static std::atomic<long long> g_kick{0};   // when a viewer last did something
extern "C" void nr_kick(void) { g_kick = now_hns(); }

// gdi_setup allocates a top-down 32-bit BGRA DIB the size of the secure desktop,
// so the GDI BitBlt fallback can copy the sign-in screen into it and reuse the
// existing D3D11/encoder pipeline.
static bool gdi_setup(int w, int h) {
    if (S.gdiBmp) { DeleteObject(S.gdiBmp); S.gdiBmp = nullptr; S.gdiBits = nullptr; }
    BITMAPINFO bi = {};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = w;
    bi.bmiHeader.biHeight = -h; // negative -> top-down, matching the D3D texture
    bi.bmiHeader.biPlanes = 1;
    bi.bmiHeader.biBitCount = 32;
    bi.bmiHeader.biCompression = BI_RGB;
    HDC scr = GetDC(nullptr);
    S.gdiBmp = CreateDIBSection(scr, &bi, DIB_RGB_COLORS, &S.gdiBits, nullptr, 0);
    if (scr) ReleaseDC(nullptr, scr);
    return S.gdiBmp && S.gdiBits;
}

// black_check watches the first two seconds on the secure desktop. If a method only
// delivers black, it switches to the other one (at most twice, a sleeping display is
// black either way). Returns true when capture must be reopened.
static bool black_check(double pct) {
    if (!S.secure || S.lookDone) return false;
    const char* how = S.gdi ? "gdi" : "dxgi";
    if (pct > 0.3) {
        S.lookDone = true; g_secFlips = 0;
        set_stat("%s on %s, picture ok (%.0f%% visible)", how, S.openDesk, pct);
        return false;
    }
    set_stat("%s on %s, black so far", how, S.openDesk);
    if (now_hns() - S.openedHns < 20000000LL) return false;
    S.lookDone = true;
    if (g_secFlips.load() >= 2) { set_stat("%s on %s, black with both methods (display asleep?)", how, S.openDesk); return false; }
    g_secFlips++; g_secGdi = S.gdi ? 0 : 1;
    seterr("secure desktop is black with this method, trying the other", 0);
    return true;
}

// speaks_again finds out whether duplication delivers pictures by now: the first one comes at once where it works.
static bool speaks_again() {
    if (g_playMute.load() == 1) return false;
    g_playMute = 0;
    std::vector<Mon> v; enum_monitors(v);
    bool ok = false;
    for (Mon& m : v) {
        if (ok || m.desc.DesktopCoordinates.left != S.left || m.desc.DesktopCoordinates.top != S.top) continue;
        IDXGIOutput1* o1 = nullptr; IDXGIOutputDuplication* d = nullptr;
        if (SUCCEEDED(m.output->QueryInterface(IID_PPV_ARGS(&o1)))) { if (FAILED(o1->DuplicateOutput(S.dev, &d))) d = nullptr; o1->Release(); }
        for (int i = 0; d && !ok && i < 3; i++) {
            DXGI_OUTDUPL_FRAME_INFO fi{}; IDXGIResource* res = nullptr;
            HRESULT hr = d->AcquireNextFrame(40, &fi, &res);
            if (SUCCEEDED(hr)) { ok = res && fi.LastPresentTime.QuadPart != 0; if (res) res->Release(); d->ReleaseFrame(); }
            else if (hr != DXGI_ERROR_WAIT_TIMEOUT) break;
        }
        SafeRelease(d);
    }
    free_monitors(v);
    return ok;
}

// gdi_tick captures the current (secure) desktop with BitBlt, uploads it into the
// bgra texture and encodes one frame. Returns 1 if a frame was produced, 0 on a
// transient miss, or -2 to request a reopen (e.g. the user signed in and the
// desktop switched back to Default, where the faster DXGI path works again).
static int gdi_tick() {
    char in[64]; input_desk_name(in, sizeof in);
    if (in[0] && strncmp(in, S.openDesk, sizeof S.openDesk) != 0) { seterr("desktop switched", 0); return -2; }
    DWORD err = 0; char gd[64] = {0};
    S.lastGrabHns = now_hns();
    if (!grab_secure(S.gdiBmp, S.left, S.top, S.texW, S.texH, &err, gd, sizeof gd) || !S.gdiBits) {
        char m[96]; snprintf(m, sizeof m, "secure grab on %s failed", in[0] ? in : "?");
        seterr(m, HRESULT_FROM_WIN32(err ? err : ERROR_GEN_FAILURE));
        return 0;
    }
    if (S.muted) {                                   // back to the fast way once it works, and at once when the screen changes
        LONGLONG t = now_hns();
        bool other = GetSystemMetrics(SM_CXVIRTUALSCREEN) != S.vw || GetSystemMetrics(SM_CYVIRTUALSCREEN) != S.vh;
        if (other || t - S.lastEar > 300000000LL) {
            S.lastEar = t;
            if (other || speaks_again()) { g_mute = 0; seterr(other ? "the screen changed" : "fast capture works again", 0); return -2; }
        }
    }
    if (S.nomon) {                                   // a monitor woke up: use it
        static LONGLONG lastMon = 0;
        if (now_hns() - lastMon > 20000000LL) {
            lastMon = now_hns();
            std::vector<Mon> v; enum_monitors(v); bool have = !v.empty(); free_monitors(v);
            if (have) { seterr("monitor is back", 0); return -2; }
        }
    }
    {
        std::lock_guard<std::mutex> lk(S.curMu);     // BitBlt has no pointer, so report it like DXGI does
        if (S.gdiCur != G.serial && !G.rgba.empty()) {
            S.gdiCur = G.serial; S.curRGBA = G.rgba; S.cur.w = G.cw; S.cur.h = G.ch; S.cur.hot_x = G.hx; S.cur.hot_y = G.hy; S.cur.shape_serial++;
        }
        S.cur.x = G.cx - S.left - S.cur.hot_x; S.cur.y = G.cy - S.top - S.cur.hot_y; S.cur.visible = G.cvis;
    }
    if (black_check(visible_pct((const uint8_t*)S.gdiBits, S.texW, S.texH, S.texW * 4))) return -2;
    LONGLONG t = now_hns(), cost = t - S.lastGrabHns;
    S.grabCost = S.grabCost ? (S.grabCost * 7 + cost) / 8 : cost;
    size_t bytes = (size_t)S.texW * S.texH * 4;
    const size_t row = (size_t)S.texW * 4;
    const uint8_t *was = S.gdiLast.data(), *is = (const uint8_t*)S.gdiBits;
    int from = 0, to = S.texH;                       // the rows that changed
    bool all = S.gdiLast.size() != bytes;
    if (!all) {
        while (from < to && !memcmp(was + from * row, is + from * row, row)) from++;
        while (to > from && !memcmp(was + (to - 1) * row, is + (to - 1) * row, row)) to--;
    }
    if (from < to) {
        if (g_playMute.load() && S.gdiLast.size() == bytes) { // the test on a real PC wants to know what moved
            const uint32_t *a = (const uint32_t*)S.gdiLast.data(), *b = (const uint32_t*)S.gdiBits; int n = 0, x0 = S.texW, y0 = S.texH, x1 = 0, y1 = 0; uint32_t was = 0, is = 0;
            for (int y = 0; y < S.texH; y++) for (int x = 0; x < S.texW; x++, a++, b++) if (*a != *b) { if (!n++) { was = *a; is = *b; } if (x < x0) x0 = x; if (x > x1) x1 = x; if (y < y0) y0 = y; y1 = y; }
            set_stat("gdi on %s, moved: %d dots in %d,%d-%d,%d (%08x to %08x), %d ms a picture; %s", S.openDesk, n, x0, y0, x1, y1, was, is, (int)(S.grabCost / 10000), G.note);
        }
        if (all) S.gdiLast.assign(is, is + bytes); else memcpy(S.gdiLast.data() + from * row, is + from * row, (to - from) * row);
        S.lastNewFrameHns = t;
        unsettle((LONGLONG)(to - from) * S.texW);
    } else if (!g_forceKey.load()) {
        if (S.lastEncHns && t - S.lastEncHns < S.settle) return 0;
        settled();
    }
    S.ctx->UpdateSubresource(S.bgra, 0, nullptr, S.gdiBits, S.texW * 4, 0);
    if (FAILED(encode_dirty())) return -2;
    S.lastEncHns = now_hns();
    return 1;
}

extern "C" int nr_open(int monitor, int fps, int kbps, int max_w, int max_h, nr_info* info) {
    release_video();
    g_err[0] = 0;
    bool attached = attach_input_desktop();
    static thread_local bool comInit = false;
    if (!comInit) { CoInitializeEx(nullptr, COINIT_MULTITHREADED); comInit = true; }
    if (!S.timerPeriod) { timeBeginPeriod(1); full_speed(true); S.timerPeriod = true; }
    if (!S.mmTask) { DWORD ti = 0; S.mmTask = AvSetMmThreadCharacteristicsW(L"Capture", &ti); }
    if (!S.mf) { if (FAILED(MFStartup(MF_VERSION, MFSTARTUP_NOSOCKET))) { seterr("MFStartup", E_FAIL); return -1; } S.mf = true; }

    // Attach before anything else touches this (fresh) thread: Windows refuses to move a
    // thread that already owns a window, and COM/D3D/MF create hidden ones.
    char inDesk[64]; input_desk_name(inDesk, sizeof inDesk);
    bool secure = inDesk[0] && _stricmp(inDesk, "Default") != 0;
    S.secure = secure; S.lookDone = false; S.lastLookHns = 0; S.nomon = false;
    S.muted = !secure && g_mute.load(); S.lastEar = now_hns();
    S.vw = GetSystemMetrics(SM_CXVIRTUALSCREEN); S.vh = GetSystemMetrics(SM_CYVIRTUALSCREEN);
    if (!secure) { g_secGdi = 0; g_secFlips = 0; }

    S.fps = fps < 5 ? 5 : (fps > 240 ? 240 : fps);
    S.kbps = kbps < 300 ? 300 : kbps;
    S.t0 = S.openedHns = now_hns();
    S.lastTs = S.wantTs = S.lastOutTs = -1;

    std::vector<Mon> mons;
    enum_monitors(mons);
    static LONGLONG noMonSince = 0;
    if (mons.empty()) {
        // Normal for a moment during a switch. If it lasts, the display is asleep or
        // unplugged: carry on with GDI and the default adapter instead of giving up.
        if (!noMonSince) noMonSince = now_hns();
        if (now_hns() - noMonSince < 20000000LL) { seterr("no monitors (desktop in transition?)", E_FAIL); return -3; }
        S.nomon = true;
    } else {
        noMonSince = 0;
    }
    if (monitor < 0 || monitor >= (int)mons.size()) monitor = 0;
    const UINT devFlags = D3D11_CREATE_DEVICE_BGRA_SUPPORT | D3D11_CREATE_DEVICE_VIDEO_SUPPORT;
    D3D_FEATURE_LEVEL fl;
    HRESULT hr;
    int deskW, deskH;
    if (S.nomon) {
        S.left = S.top = 0;
        deskW = GetSystemMetrics(SM_CXSCREEN); deskH = GetSystemMetrics(SM_CYSCREEN);
        if (deskW <= 0 || deskH <= 0) { deskW = 1280; deskH = 720; }
        S.luid = LUID{};
        hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, devFlags, nullptr, 0, D3D11_SDK_VERSION, &S.dev, &fl, &S.ctx);
        if (FAILED(hr)) hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_WARP, nullptr, devFlags, nullptr, 0, D3D11_SDK_VERSION, &S.dev, &fl, &S.ctx);
    } else {
        Mon& m = mons[monitor];
        DXGI_ADAPTER_DESC1 ad;
        m.adapter->GetDesc1(&ad);
        S.luid = ad.AdapterLuid;
        RECT r = m.desc.DesktopCoordinates;
        S.left = r.left; S.top = r.top;
        deskW = r.right - r.left; deskH = r.bottom - r.top;
        hr = D3D11CreateDevice(m.adapter, D3D_DRIVER_TYPE_UNKNOWN, nullptr, devFlags, nullptr, 0, D3D11_SDK_VERSION, &S.dev, &fl, &S.ctx);
    }
    if (FAILED(hr)) {
        // PCs without a real GPU (VMs, basic display adapter) have no video device at all.
        // Capture still works there, so convert on the CPU and use the software encoder.
        S.cpu = true;
        const UINT plain = D3D11_CREATE_DEVICE_BGRA_SUPPORT;
        if (!S.nomon) hr = D3D11CreateDevice(mons[monitor].adapter, D3D_DRIVER_TYPE_UNKNOWN, nullptr, plain, nullptr, 0, D3D11_SDK_VERSION, &S.dev, &fl, &S.ctx);
        else hr = D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_WARP, nullptr, plain, nullptr, 0, D3D11_SDK_VERSION, &S.dev, &fl, &S.ctx);
    }
    if (FAILED(hr)) { free_monitors(mons); seterr("D3D11CreateDevice", hr); return -1; }
    ID3D10Multithread* mt = nullptr;
    if (SUCCEEDED(S.dev->QueryInterface(IID_PPV_ARGS(&mt)))) { mt->SetMultithreadProtected(TRUE); mt->Release(); }
    IDXGIDevice* dxd = nullptr;
    if (SUCCEEDED(S.dev->QueryInterface(IID_PPV_ARGS(&dxd)))) { dxd->SetGPUThreadPriority(7); dxd->Release(); }

    hr = E_ACCESSDENIED;
    if (!S.nomon && !S.muted && !(secure && (!attached || g_secGdi.load()))) {
        IDXGIOutput1* o1 = nullptr;
        hr = mons[monitor].output->QueryInterface(IID_PPV_ARGS(&o1));
        if (SUCCEEDED(hr)) { hr = o1->DuplicateOutput(S.dev, &S.dup); o1->Release(); }
    }
    HRESULT dupHr = hr;
    free_monitors(mons);
    D3D11_VIDEO_PROCESSOR_ROTATION rot = D3D11_VIDEO_PROCESSOR_ROTATION_IDENTITY;
    if (FAILED(hr)) {
        // No duplication here (some VMs and basic adapters, a sleeping display, or the
        // black check chose GDI). GDI works with any device; gdi_tick asks for a reopen
        // (-2) the moment the desktop switches.
        if (deskW <= 0 || deskH <= 0 || !gdi_setup(deskW, deskH)) {
            seterr("GDI fallback setup", hr); release_video(); return -3;
        }
        S.gdi = true; S.rotated = false;
        S.srcW = deskW; S.srcH = deskH; S.texW = deskW; S.texH = deskH;
    } else {
        DXGI_OUTDUPL_DESC dd;
        S.dup->GetDesc(&dd);
        // Cap capture/encode fps at the panel's refresh rate.
        if (dd.ModeDesc.RefreshRate.Denominator > 0) {
            int refresh = (int)((dd.ModeDesc.RefreshRate.Numerator + dd.ModeDesc.RefreshRate.Denominator / 2) / dd.ModeDesc.RefreshRate.Denominator);
            if (refresh >= 24 && refresh < S.fps) S.fps = refresh;
        }
        S.srcW = dd.ModeDesc.Width; S.srcH = dd.ModeDesc.Height;
        if (deskW > 0 && deskH > 0 && S.srcW == deskH && S.srcH == deskW && deskW != deskH) { S.srcW = deskW; S.srcH = deskH; }
        S.texW = S.srcW; S.texH = S.srcH;
        switch (dd.Rotation) {
        case DXGI_MODE_ROTATION_ROTATE90: rot = D3D11_VIDEO_PROCESSOR_ROTATION_90; break;
        case DXGI_MODE_ROTATION_ROTATE180: rot = D3D11_VIDEO_PROCESSOR_ROTATION_180; break;
        case DXGI_MODE_ROTATION_ROTATE270: rot = D3D11_VIDEO_PROCESSOR_ROTATION_270; break;
        default: break;
        }
        S.rotated = rot == D3D11_VIDEO_PROCESSOR_ROTATION_90 || rot == D3D11_VIDEO_PROCESSOR_ROTATION_270;
        if (S.rotated && !g_flipTex) std::swap(S.texW, S.texH);
    }
    strncpy(S.openDesk, inDesk[0] ? inDesk : S.deskname, sizeof S.openDesk - 1);
    strncpy(S.deskname, S.openDesk, sizeof S.deskname - 1);

    // output size: fit inside max, keep aspect, even dimensions
    double sc = 1.0;
    if (max_w > 0 && S.srcW > max_w) sc = (double)max_w / S.srcW;
    if (max_h > 0 && S.srcH * sc > max_h) sc = (double)max_h / S.srcH;
    S.outW = ((int)(S.srcW * sc)) & ~1;
    S.outH = ((int)(S.srcH * sc)) & ~1;
    if (S.outW < 2) S.outW = 2;
    if (S.outH < 2) S.outH = 2;

    // textures
    D3D11_TEXTURE2D_DESC td{};
    td.Width = S.texW; td.Height = S.texH; td.MipLevels = 1; td.ArraySize = 1;
    td.Format = DXGI_FORMAT_B8G8R8A8_UNORM; td.SampleDesc.Count = 1;
    td.Usage = D3D11_USAGE_DEFAULT; td.BindFlags = D3D11_BIND_RENDER_TARGET | D3D11_BIND_SHADER_RESOURCE;
    if (FAILED(hr = S.dev->CreateTexture2D(&td, nullptr, &S.bgra))) { seterr("bgra texture", hr); release_video(); return -1; }

    D3D11_TEXTURE2D_DESC nd{};
    auto setupVideoProcessor = [&]() -> bool {
        if (FAILED(hr = S.dev->QueryInterface(IID_PPV_ARGS(&S.vdev))) || FAILED(hr = S.ctx->QueryInterface(IID_PPV_ARGS(&S.vctx)))) {
            seterr("video device", hr); return false;
        }
        D3D11_VIDEO_PROCESSOR_CONTENT_DESC cd{};
        cd.InputFrameFormat = D3D11_VIDEO_FRAME_FORMAT_PROGRESSIVE;
        cd.InputFrameRate = {(UINT)S.fps, 1}; cd.InputWidth = S.texW; cd.InputHeight = S.texH;
        cd.OutputFrameRate = {(UINT)S.fps, 1}; cd.OutputWidth = S.outW; cd.OutputHeight = S.outH;
        cd.Usage = D3D11_VIDEO_USAGE_OPTIMAL_SPEED;
        if (FAILED(hr = S.vdev->CreateVideoProcessorEnumerator(&cd, &S.vpe)) || FAILED(hr = S.vdev->CreateVideoProcessor(S.vpe, 0, &S.vp))) {
            seterr("video processor", hr); return false;
        }
        D3D11_VIDEO_PROCESSOR_COLOR_SPACE inCs{};  inCs.RGB_Range = 0;             // full range RGB
        D3D11_VIDEO_PROCESSOR_COLOR_SPACE outCs{}; outCs.YCbCr_Matrix = 1;         // BT.709
        outCs.Nominal_Range = D3D11_VIDEO_PROCESSOR_NOMINAL_RANGE_16_235;
        S.vctx->VideoProcessorSetStreamColorSpace(S.vp, 0, &inCs);
        S.vctx->VideoProcessorSetOutputColorSpace(S.vp, &outCs);
        S.vctx->VideoProcessorSetStreamFrameFormat(S.vp, 0, D3D11_VIDEO_FRAME_FORMAT_PROGRESSIVE);
        S.vctx->VideoProcessorSetStreamAutoProcessingMode(S.vp, 0, FALSE);
        if (rot != D3D11_VIDEO_PROCESSOR_ROTATION_IDENTITY) S.vctx->VideoProcessorSetStreamRotation(S.vp, 0, TRUE, rot);

        D3D11_VIDEO_PROCESSOR_INPUT_VIEW_DESC ivd{};
        ivd.ViewDimension = D3D11_VPIV_DIMENSION_TEXTURE2D;
        if (FAILED(hr = S.vdev->CreateVideoProcessorInputView(S.bgra, S.vpe, &ivd, &S.inView))) { seterr("input view", hr); return false; }

        nd.Width = S.outW; nd.Height = S.outH; nd.MipLevels = 1; nd.ArraySize = 1;
        nd.Format = DXGI_FORMAT_NV12; nd.SampleDesc.Count = 1; nd.Usage = D3D11_USAGE_DEFAULT;
        nd.BindFlags = D3D11_BIND_RENDER_TARGET;
        for (int i = 0; i < State::RING; i++) {
            if (FAILED(hr = S.dev->CreateTexture2D(&nd, nullptr, &S.nv12[i]))) { seterr("nv12 texture", hr); return false; }
            D3D11_VIDEO_PROCESSOR_OUTPUT_VIEW_DESC ovd{};
            ovd.ViewDimension = D3D11_VPOV_DIMENSION_TEXTURE2D;
            if (FAILED(hr = S.vdev->CreateVideoProcessorOutputView(S.nv12[i], S.vpe, &ovd, &S.outView[i]))) { seterr("output view", hr); return false; }
        }
        return true;
    };
    if (!S.cpu && !setupVideoProcessor()) {
        for (int i = 0; i < State::RING; i++) { SafeRelease(S.outView[i]); SafeRelease(S.nv12[i]); }
        SafeRelease(S.inView); SafeRelease(S.vp); SafeRelease(S.vpe); SafeRelease(S.vctx); SafeRelease(S.vdev);
        S.cpu = true;
    }
    if (S.cpu) {
        if (rot != D3D11_VIDEO_PROCESSOR_ROTATION_IDENTITY) { seterr("rotated screen needs GPU video support", E_FAIL); release_video(); return -1; }
        if (S.fps > 30) S.fps = 30;
        td.Usage = D3D11_USAGE_STAGING; td.BindFlags = 0; td.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
        if (FAILED(hr = S.dev->CreateTexture2D(&td, nullptr, &S.staging))) { seterr("readback texture", hr); release_video(); return -1; }
        S.cpuNv12.assign((size_t)S.outW * S.outH * 3 / 2, 0);
    }

    // encoder
    S.encName[0] = 0;
    if (S.cpu) {
        if (!try_encoders(false)) {
            if (!g_err[0]) seterr("no usable H.264 encoder", E_FAIL);
            release_video();
            return -1;
        }
    } else if (FAILED(MFCreateDXGIDeviceManager(&S.devToken, &S.devmgr)) || !S.devmgr || FAILED(S.devmgr->ResetDevice(S.dev, S.devToken)) || !try_encoders(true)) {
        D3D11_TEXTURE2D_DESC sd = nd;
        sd.Usage = D3D11_USAGE_STAGING; sd.BindFlags = 0; sd.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
        if (FAILED(hr = S.dev->CreateTexture2D(&sd, nullptr, &S.staging)) || !try_encoders(false)) {
            if (!g_err[0]) seterr("no usable H.264 encoder", hr);
            release_video();
            return -1;
        }
    }

    set_stat("%s on %s%s, dup hr=0x%08lx", S.gdi ? "gdi" : "dxgi", S.openDesk, S.nomon ? " (no monitor)" : S.muted ? " (the fast way delivers nothing, is the monitor off?)" : "", (unsigned long)dupHr);
    S.open = true;
    S.lastEncHns = S.slotHns = 0;
    S.settle = 0; unsettle((LONGLONG)S.texW * S.texH);
    S.lastNewFrameHns = now_hns();
    S.dirty = false;
    g_forceKey = 1;
    if (info) {
        info->src_w = S.srcW; info->src_h = S.srcH; info->out_w = S.outW; info->out_h = S.outH;
        info->left = S.left; info->top = S.top; info->hw = S.hw ? 1 : 0;
        strncpy(info->encoder, S.encName, sizeof info->encoder - 1);
        strncpy(info->desktop, S.deskname, sizeof info->desktop - 1);
        info->gdi = S.gdi ? 1 : 0;
    }
    return 0;
}

extern "C" void nr_force_key(void) { g_forceKey = 1; }
extern "C" void nr_set_bitrate(int kbps) { if (kbps >= 200) g_newKbps = kbps; }

extern "C" void nr_perf(double out[6]) { for (int i = 0; i < 6; i++) { out[i] = S.perf[i]; S.perf[i] = 0; } }

static int pop_packet(uint8_t** data, int* len, int* key) {
    if (S.queue.empty()) return 0;
    S.current = std::move(S.queue.front());
    S.queue.pop_front();
    *data = S.current.data.data();
    *len = (int)S.current.data.size();
    *key = S.current.key ? 1 : 0;
    return 1;
}

// CPU version of the GPU video processor: scales BGRA to outW x outH and writes BT.709
// limited range NV12.
static void bgra_to_nv12(const uint8_t* src, int sw, int sh, int pitch, uint8_t* dst, int w, int h) {
    std::vector<int> x0(w), x1(w);
    for (int x = 0; x < w; x++) {
        x0[x] = (int)((long long)x * sw / w) * 4;
        int e = (int)(((long long)x * 2 + 1) * sw / (2LL * w));
        x1[x] = (e < sw ? e : sw - 1) * 4;
    }
    uint8_t* uv = dst + (size_t)w * h;
    std::vector<int> acc((size_t)w / 2 * 3);
    for (int y = 0; y < h; y++) {
        const uint8_t* a = src + (size_t)((long long)y * sh / h) * pitch;
        int e = (int)(((long long)y * 2 + 1) * sh / (2LL * h));
        const uint8_t* b = src + (size_t)(e < sh ? e : sh - 1) * pitch;
        uint8_t* Y = dst + (size_t)y * w;
        if (!(y & 1)) std::fill(acc.begin(), acc.end(), 0);
        for (int x = 0; x < w; x++) {                // average up to 2x2 source pixels
            int i = x0[x], j = x1[x];
            int B = (a[i] + a[j] + b[i] + b[j]) >> 2, Gr = (a[i + 1] + a[j + 1] + b[i + 1] + b[j + 1]) >> 2, R = (a[i + 2] + a[j + 2] + b[i + 2] + b[j + 2]) >> 2;
            Y[x] = (uint8_t)(16 + ((47 * R + 157 * Gr + 16 * B + 128) >> 8));
            int* c = &acc[(size_t)(x >> 1) * 3];
            c[0] += B; c[1] += Gr; c[2] += R;
        }
        if (y & 1) {
            uint8_t* o = uv + (size_t)(y >> 1) * w;
            for (int x = 0; x < w / 2; x++) {
                int B = acc[x * 3] >> 2, Gr = acc[x * 3 + 1] >> 2, R = acc[x * 3 + 2] >> 2;
                o[x * 2] = (uint8_t)(128 + ((-26 * R - 86 * Gr + 112 * B + 128) >> 8));
                o[x * 2 + 1] = (uint8_t)(128 + ((112 * R - 102 * Gr - 10 * B + 128) >> 8));
            }
        }
    }
}

// Converts the pending desktop copy (S.bgra) into a fresh NV12 ring slot and encodes it.
// Keeps to S.fps pictures a second on average. The clock runs on from slot to slot, not from the
// moment the last picture was ready: converting one takes a while, and counting from there made
// every other picture of a 60 Hz screen come "too early", which halved the speed. A quarter of a
// slot of slack swallows the unevenness of real screens.
static LONGLONG slot_len() { return 10000000LL / S.fps; }
static LONGLONG due() { return S.slotHns - slot_len() / 4; }

static HRESULT encode_dirty_now();
static HRESULT encode_dirty() {
    LONGLONG t0 = now_hns();
    S.slotHns = (S.slotHns > t0 - slot_len() ? S.slotHns : t0) + slot_len(); // after a pause the count starts anew
    HRESULT hr = encode_dirty_now();
    S.perf[2]++; S.perf[3] += (double)(now_hns() - t0) / HNS_PER_MS;
    return hr;
}
static HRESULT encode_dirty_now() {
    if (S.cpu) {
        S.dirty = false;
        HRESULT hr = S_OK;
        if (!S.seen.empty()) bgra_to_nv12(S.seen.data(), S.texW, S.texH, S.texW * 4, S.cpuNv12.data(), S.outW, S.outH);
        else {
        S.ctx->CopyResource(S.staging, S.bgra);
        D3D11_MAPPED_SUBRESOURCE m{};
        hr = S.ctx->Map(S.staging, 0, D3D11_MAP_READ, 0, &m);
        if (FAILED(hr)) { seterr("readback", hr); return hr; }
        bgra_to_nv12((const uint8_t*)m.pData, S.texW, S.texH, m.RowPitch, S.cpuNv12.data(), S.outW, S.outH);
        S.ctx->Unmap(S.staging, 0);
        }
        S.lastNv12 = 0;
        hr = encode_texture(0);
        if (FAILED(hr)) seterr("encode", hr);
        return hr;
    }
    int idx = S.ringPos;
    S.ringPos = (S.ringPos + 1) % State::RING;
    D3D11_VIDEO_PROCESSOR_STREAM st{};
    st.Enable = TRUE;
    st.pInputSurface = S.inView;
    HRESULT hr = S.vctx->VideoProcessorBlt(S.vp, S.outView[idx], 0, 1, &st);
    S.dirty = false;
    if (FAILED(hr)) { seterr("VideoProcessorBlt", hr); return hr; }
    S.lastNv12 = idx;
    hr = encode_texture(idx);
    if (FAILED(hr)) seterr("encode", hr);
    return hr;
}

// ---------------------------------------------------------------- exact pixels
// H.264 keeps color at a quarter of the resolution, which smears small colored text. Parts of
// the screen that hold still are therefore also handed out as untouched pixels, tile by tile.
static const int TILE = NR_TILE;

static void mark_tiles(const RECT& r, LONGLONG now) {
    S.changedPx += (LONGLONG)(r.right - r.left) * (r.bottom - r.top);
    int x0 = r.left < 0 ? 0 : r.left / TILE, y0 = r.top < 0 ? 0 : r.top / TILE;
    int x1 = (r.right + TILE - 1) / TILE, y1 = (r.bottom + TILE - 1) / TILE;
    if (x1 > S.tcols) x1 = S.tcols;
    if (y1 > S.trows) y1 = S.trows;
    for (int y = y0; y < y1; y++) for (int x = x0; x < x1; x++) {
        int i = y * S.tcols + x;
        S.tileAt[i] = now;
        if (S.tileSent[i]) { S.tileSent[i] = 0; S.tileStale.push_back((uint16_t)i); }
    }
}

// Notes which tiles the frame just acquired has changed. Call before ReleaseFrame.
static void note_changes(const DXGI_OUTDUPL_FRAME_INFO& fi, LONGLONG now) {
    if (S.rotated || S.gdi) return;
    RECT all{0, 0, S.texW, S.texH};
    if (!S.tcols) {
        S.tcols = (S.texW + TILE - 1) / TILE; S.trows = (S.texH + TILE - 1) / TILE;
        S.tileAt.assign((size_t)S.tcols * S.trows, now);
        S.tileSent.assign((size_t)S.tcols * S.trows, 0);
        return;
    }
    if (!fi.TotalMetadataBufferSize) { mark_tiles(all, now); return; }
    if (S.meta.size() < fi.TotalMetadataBufferSize) S.meta.resize(fi.TotalMetadataBufferSize);
    UINT n = 0;
    S.changedPx = 0;
    if (FAILED(S.dup->GetFrameMoveRects((UINT)S.meta.size(), (DXGI_OUTDUPL_MOVE_RECT*)S.meta.data(), &n))) { mark_tiles(all, now); return; }
    for (UINT i = 0; i < n / sizeof(DXGI_OUTDUPL_MOVE_RECT); i++) mark_tiles(((DXGI_OUTDUPL_MOVE_RECT*)S.meta.data())[i].DestinationRect, now);
    if (FAILED(S.dup->GetFrameDirtyRects((UINT)S.meta.size(), (RECT*)S.meta.data(), &n))) { mark_tiles(all, now); return; }
    for (UINT i = 0; i < n / sizeof(RECT); i++) mark_tiles(((RECT*)S.meta.data())[i], now);
}

// ---------------------------------------------------------------- a steady look
// Without a graphics card Windows paints the screen on the processor, back to front, and now and
// then it hands out a picture that isn't finished: what lies behind a window shows through it, a
// strip of some title bar across the words in front of it. The next picture is right again. So on
// such PCs a wide change in a window that stands still only counts once the next picture still has it, or once no next picture
// came for a moment. Small changes (typing) count at once, and so does what has just been
// changing anyway (scrolling, a video) and windows that are being moved.
static const int SPOT_W = 64, SPOT_H = 8;            // in dots
static const int SPOT_WIDE = 3;                      // so many changed spots side by side are wide
static const LONGLONG SPOT_FREE = 300 * 10000LL;     // how long what moves goes through at once
static std::atomic<int> g_spotOff{0};                // for the tests
static std::atomic<long long> g_spotCaught{0}, g_spotHolds{0};

// The windows on the screen from front to back, and since when each has been where it is.
struct Pane { HWND w; RECT r; LONGLONG since; };
static BOOL CALLBACK one_pane(HWND w, LPARAM p) {
    typedef HRESULT (WINAPI *Get)(HWND, DWORD, PVOID, DWORD);
    static Get get = [] { HMODULE m = LoadLibraryW(L"dwmapi.dll"); return m ? (Get)(void*)GetProcAddress(m, "DwmGetWindowAttribute") : nullptr; }();
    if (!IsWindowVisible(w) || IsIconic(w) || (GetWindowLongW(w, GWL_EXSTYLE) & WS_EX_TRANSPARENT)) return TRUE;
    RECT r; DWORD cloaked = 0;
    if (!GetWindowRect(w, &r) || r.right - r.left < SPOT_W || r.bottom - r.top < SPOT_H) return TRUE;
    if (get && SUCCEEDED(get(w, 14 /* DWMWA_CLOAKED */, &cloaked, sizeof cloaked)) && cloaked) return TRUE;
    OffsetRect(&r, -S.left, -S.top);
    ((std::vector<Pane>*)p)->push_back({w, r, 0});
    return TRUE;
}
static std::vector<Pane> g_panes;
static void look_at_panes(LONGLONG now) {
    std::vector<Pane> v; v.reserve(64);
    EnumWindows(one_pane, (LPARAM)&v);
    size_t last = 0;                                  // a window that is further front than before counts as moved
    for (auto& n : v) {
        n.since = now;
        for (size_t i = 0; i < g_panes.size(); i++) if (g_panes[i].w == n.w) {
            if (EqualRect(&g_panes[i].r, &n.r) && i >= last) { n.since = g_panes[i].since; last = i; }
            break;
        }
    }
    g_panes.swap(v);
}
static int pane_at(int x, int y) {
    for (size_t i = 0; i < g_panes.size(); i++) if (PtInRect(&g_panes[i].r, POINT{x, y})) return (int)i;
    return -1;
}

static RECT g_watch{}; static long long g_why[7]; static char g_whyName[64];
extern "C" void nr_watch(int l, int t, int r, int b, char* out, int n) { snprintf(out, n, "confirmed %lld, not looked %lld, no window %lld, narrow %lld, window moved %lld (%s), changing anyway %lld, timeout %lld", g_why[0], g_why[1], g_why[2], g_why[3], g_why[4], g_whyName, g_why[5], g_why[6]); memset(g_why, 0, sizeof g_why); g_watch = RECT{l, t, r, b}; }
// Takes over the spots listed in S.spots from the picture in S.look.
static LONGLONG take_spots(const D3D11_MAPPED_SUBRESOURCE& m, LONGLONG now) {
    const size_t pitch = (size_t)S.texW * 4;
    LONGLONG changed = 0; int y0 = S.texH, y1 = 0;
    for (uint32_t s : S.spots) {
        int x = s & 0xffff, y = s >> 16, w = S.texW - x < SPOT_W ? S.texW - x : SPOT_W, h = S.texH - y < SPOT_H ? S.texH - y : SPOT_H;
        for (int i = y; i < y + h; i++) memcpy(&S.seen[i * pitch + (size_t)x * 4], (const uint8_t*)m.pData + (size_t)i * m.RowPitch + (size_t)x * 4, (size_t)w * 4);
        if (y < y0) y0 = y;
        if (y + h > y1) y1 = y + h;
        if (S.tcols) mark_tiles(RECT{x, y, x + w, y + h}, now);
        changed += (LONGLONG)w * h;
    }
    S.spots.clear();
    if (y1 > y0) { D3D11_BOX b{0, (UINT)y0, 0, (UINT)S.texW, (UINT)y1, 1}; S.ctx->UpdateSubresource(S.bgra, 0, &b, &S.seen[y0 * pitch], (UINT)pitch, 0); }
    return changed;
}

// Whether the middle line of a spot has a single color.
static bool one_color(const uint8_t* px, UINT pitch, int x, int y) {
    int i = y + SPOT_H / 2 < S.texH ? y + SPOT_H / 2 : S.texH - 1, w = S.texW - x < SPOT_W ? S.texW - x : SPOT_W;
    const uint32_t* q = (const uint32_t*)(px + (size_t)i * pitch) + x;
    for (int k = 1; k < w; k++) if (q[k] != q[0]) return false;
    return true;
}

// Brings S.bgra and S.seen up to date. Returns how many dots changed, or -1 if it can't be done this way.
static LONGLONG steady_copy(ID3D11Texture2D* tex, LONGLONG now) {
    const int W = S.texW, H = S.texH, cols = (W + SPOT_W - 1) / SPOT_W; const size_t pitch = (size_t)W * 4;
    if (!S.look) {
        D3D11_TEXTURE2D_DESC d{}; d.Width = W; d.Height = H; d.MipLevels = d.ArraySize = 1; d.Format = DXGI_FORMAT_B8G8R8A8_UNORM;
        d.SampleDesc.Count = 1; d.Usage = D3D11_USAGE_STAGING; d.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
        if (FAILED(S.dev->CreateTexture2D(&d, nullptr, &S.look))) return -1;
    }
    D3D11_MAPPED_SUBRESOURCE m{};
    S.ctx->CopyResource(S.look, tex);
    if (FAILED(S.ctx->Map(S.look, 0, D3D11_MAP_READ, 0, &m))) return -1;
    const uint8_t* px = (const uint8_t*)m.pData;
    if (S.seen.empty()) {
        S.seen.resize(pitch * H); S.held.assign((size_t)cols * ((H + SPOT_H - 1) / SPOT_H), 0); S.heldAt = 0;
        S.moved.assign(S.held.size(), 0);
        for (int y = 0; y < H; y++) memcpy(&S.seen[y * pitch], px + (size_t)y * m.RowPitch, pitch);
        S.ctx->Unmap(S.look, 0);
        S.ctx->UpdateSubresource(S.bgra, 0, nullptr, S.seen.data(), (UINT)pitch, 0);
        if (S.tcols) mark_tiles(RECT{0, 0, W, H}, now);
        return (LONGLONG)W * H;
    }
    S.spots.clear();
    bool off = g_spotOff.load() != 0;
    bool looked = false;
    RECT hold{W, H, 0, 0};
    for (int y = 0, r = 0; y < H; y += SPOT_H, r++) {
        int h = H - y < SPOT_H ? H - y : SPOT_H;
        uint8_t* held = &S.held[(size_t)r * cols]; LONGLONG* moved = &S.moved[(size_t)r * cols];
        auto same = [&](int x, int w) {
            for (int i = y; i < y + h; i++) if (memcmp(px + (size_t)i * m.RowPitch + (size_t)x * 4, &S.seen[i * pitch + (size_t)x * 4], (size_t)w * 4)) return false;
            return true;
        };
        if (same(0, W)) {
            if (S.heldAt) for (int c = 0; c < cols; c++) if (held[c]) { held[c] = 0; g_spotCaught++; }
            continue;
        }
        for (int c = 0, from = 0; c <= cols; c++) {    // from: where the run of changed spots began
            int x = c * SPOT_W;
            if (c < cols && !same(x, W - x < SPOT_W ? W - x : SPOT_W)) continue;
            if (c < cols && held[c]) { held[c] = 0; g_spotCaught++; }
            if (c - from >= SPOT_WIDE && !off && !looked) { look_at_panes(now); looked = true; }
            for (int a = from, e; a < c; a = e) {     // the run, window by window
                int pane = -1;
                e = c;
                if (looked) {
                    pane = pane_at(a * SPOT_W + SPOT_W / 2, y);
                    for (e = a + 1; e < c && pane_at(e * SPOT_W + SPOT_W / 2, y) == pane; e++) {}
                }
                bool wide = looked && e - a >= SPOT_WIDE && pane >= 0 && now - g_panes[pane].since >= SPOT_FREE;
                int free = 0;
                if (wide) for (int k = a; k < e; k++) if (held[k] || moved[k] > now - SPOT_FREE) free++;   // it has been changing just now
                bool pass = !wide || free * 2 >= e - a;
                for (int k = a; k < e; k++) {
                    bool again = held[k] == 1 && S.heldPlain;   // plain bars have to be there once more
                    bool go = !again && (pass || held[k]);
                    if (wide && go) moved[k] = now;
                    if (go && g_watch.right && k * SPOT_W >= g_watch.left && k * SPOT_W < g_watch.right && y >= g_watch.top && y < g_watch.bottom && one_color(px, m.RowPitch, k * SPOT_W, y)) {
                        int why = held[k] ? 0 : !looked ? 1 : pane < 0 ? 2 : e - a < SPOT_WIDE ? 3 : now - g_panes[pane].since < SPOT_FREE ? 4 : 5;
                        g_why[why]++;
                        if (why == 4) { char t[40] = ""; GetWindowTextA(g_panes[pane].w, t, 39); snprintf(g_whyName, sizeof g_whyName, "%s/%d", t, pane); }
                    }
                    if (!go) {
                        if (k < hold.left) hold.left = k;
                        if (k >= hold.right) hold.right = k + 1;
                        if (r < hold.top) hold.top = r;
                        if (r >= hold.bottom) hold.bottom = r + 1;
                    }
                    S.spots.push_back(((uint32_t)y << 16) | (uint32_t)(k * SPOT_W) | (go ? 1u : 0u) | (again ? 2u : 0u) | (wide && !go ? 4u : 0u));
                    held[k] = 0;
                }
            }
            from = c + 1;
        }
    }
    LONGLONG since = S.heldAt; S.heldAt = 0;
    if (hold.right > hold.left) {                     // hold everything new in there, so that it comes in one piece
        size_t n = 0, plain = 0, all = 0;
        for (uint32_t s : S.spots) {
            int c = (int)((s & 0xffc0) / SPOT_W), r = (int)(s >> 16) / SPOT_H;
            if (!(s & 1) && c >= hold.left && c < hold.right && r >= hold.top && r < hold.bottom) {
                S.held[(size_t)r * cols + c] = s & 2 ? 2 : 1;
                S.heldAt = since ? since : now;
                if (s & 4) { all++; plain += one_color(px, m.RowPitch, c * SPOT_W, r * SPOT_H); }
            } else S.spots[n++] = s;
        }
        S.spots.resize(n);
        S.heldPlain = plain * 10 >= all * 6;
        if (S.heldAt) g_spotHolds++;
    }
    for (uint32_t& s : S.spots) s &= ~7u;
    LONGLONG changed = take_spots(m, now);
    S.ctx->Unmap(S.look, 0);
    return changed;
}

// No next picture came: then what is held back is how the screen looks now.
// Plain bars wait longer, as the strips come just when Windows is stuck for a moment. What follows
// on something the viewer did (a row lights up, a page turns) has to feel immediate.
static LONGLONG held_wait(LONGLONG now) { return (now - g_kick.load() < 3000000LL ? 25 : S.heldPlain ? 250 : 40) * HNS_PER_MS; }
static bool held_due(LONGLONG now) {
    if (!S.heldAt || now - S.heldAt < held_wait(now) || !S.look || S.seen.empty()) return false;
    S.heldAt = 0;
    D3D11_MAPPED_SUBRESOURCE m{};
    if (FAILED(S.ctx->Map(S.look, 0, D3D11_MAP_READ, 0, &m))) { S.seen.clear(); return false; }
    const int cols = (S.texW + SPOT_W - 1) / SPOT_W;
    S.spots.clear();
    for (size_t i = 0; i < S.held.size(); i++) if (S.held[i]) { S.held[i] = 0; if (g_watch.right && (int)(i % cols * SPOT_W) >= g_watch.left && (int)(i % cols * SPOT_W) < g_watch.right && (int)(i / cols * SPOT_H) >= g_watch.top && (int)(i / cols * SPOT_H) < g_watch.bottom) g_why[6]++; S.spots.push_back(((uint32_t)(i / cols * SPOT_H) << 16) | (uint32_t)(i % cols * SPOT_W)); }
    LONGLONG changed = take_spots(m, now);
    S.ctx->Unmap(S.look, 0);
    if (changed) { S.changedPx = changed; unsettle(changed); S.dirty = true; S.lastNewFrameHns = now; }
    return changed != 0;
}
extern "C" long long nr_play_spots(int off) { if (off == 2) return g_spotHolds.exchange(0); g_spotOff = off; return g_spotCaught.exchange(0); }

// Tiles sent earlier that have changed since; clears the list. Capture thread only.
extern "C" int nr_sharp_stale(uint16_t* idx, int cap) {
    int n = 0;
    while (n < cap && !S.tileStale.empty()) { idx[n++] = S.tileStale.back(); S.tileStale.pop_back(); }
    return n;
}

extern "C" void nr_sharp_reset(void) { std::fill(S.tileSent.begin(), S.tileSent.end(), 0); S.tileStale.clear(); }

// Copies up to max tiles that have held still for still_ms and were not sent yet. rgba gets
// max blocks of TILE*TILE*4 bytes; edge tiles fill only their top-left part. Capture thread only.
extern "C" int nr_sharp_next(int still_ms, int max, nr_tile* out, uint8_t* rgba) {
    if (!S.open || !S.tcols || S.rotated || S.gdi) return 0;
    if (max > 16) max = 16;
    if (!S.tileTex) {
        D3D11_TEXTURE2D_DESC d{};
        d.Width = TILE * 16; d.Height = TILE; d.MipLevels = d.ArraySize = 1;
        d.Format = DXGI_FORMAT_B8G8R8A8_UNORM; d.SampleDesc.Count = 1;
        d.Usage = D3D11_USAGE_STAGING; d.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
        if (FAILED(S.dev->CreateTexture2D(&d, nullptr, &S.tileTex))) return 0;
    }
    LONGLONG limit = now_hns() - (LONGLONG)still_ms * HNS_PER_MS;
    int n = 0;
    for (int i = 0; i < (int)S.tileAt.size() && n < max; i++) {
        if (S.tileSent[i] || S.tileAt[i] > limit) continue;
        int x = i % S.tcols * TILE, y = i / S.tcols * TILE;
        int w = S.texW - x < TILE ? S.texW - x : TILE, h = S.texH - y < TILE ? S.texH - y : TILE;
        D3D11_BOX b{(UINT)x, (UINT)y, 0, (UINT)(x + w), (UINT)(y + h), 1};
        S.ctx->CopySubresourceRegion(S.tileTex, 0, n * TILE, 0, 0, S.bgra, 0, &b);
        S.tileSent[i] = 1;
        out[n++] = {i, w, h};
    }
    if (!n) return 0;
    D3D11_MAPPED_SUBRESOURCE m{};
    if (FAILED(S.ctx->Map(S.tileTex, 0, D3D11_MAP_READ, 0, &m))) { for (int k = 0; k < n; k++) S.tileSent[out[k].idx] = 0; return 0; }
    for (int k = 0; k < n; k++) for (int y = 0; y < out[k].h; y++) {
        const uint8_t* s = (const uint8_t*)m.pData + (size_t)y * m.RowPitch + (size_t)k * TILE * 4;
        uint8_t* o = rgba + ((size_t)k * TILE * TILE + (size_t)y * TILE) * 4;
        for (int x = 0; x < out[k].w; x++, s += 4, o += 4) { o[0] = s[2]; o[1] = s[1]; o[2] = s[0]; o[3] = 255; }
    }
    S.ctx->Unmap(S.tileTex, 0);
    return n;
}

extern "C" void nr_play_sync(int m) { g_sync = m; }
extern "C" int nr_region(int x, int y, int w, int h, uint8_t* out) {
    if (!S.open || !S.bgra || x + w > S.texW || y + h > S.texH) return -1;
    D3D11_TEXTURE2D_DESC d; S.bgra->GetDesc(&d); d.Width = w; d.Height = h; d.MipLevels = d.ArraySize = 1; d.Usage = D3D11_USAGE_STAGING; d.BindFlags = 0; d.MiscFlags = 0; d.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
    ID3D11Texture2D* t = nullptr; if (FAILED(S.dev->CreateTexture2D(&d, nullptr, &t))) return -2;
    D3D11_BOX bx{(UINT)x, (UINT)y, 0, (UINT)(x + w), (UINT)(y + h), 1}; S.ctx->CopySubresourceRegion(t, 0, 0, 0, 0, S.bgra, 0, &bx);
    D3D11_MAPPED_SUBRESOURCE m{}; int r = -3;
    if (SUCCEEDED(S.ctx->Map(t, 0, D3D11_MAP_READ, 0, &m))) { for (int j = 0; j < h; j++) memcpy(out + (size_t)j * w * 4, (const uint8_t*)m.pData + (size_t)j * m.RowPitch, (size_t)w * 4); S.ctx->Unmap(t, 0); r = 0; }
    t->Release(); return r;
}
// For the test: how many dots of a part of the picture are not the color they should be.
extern "C" int nr_look(int x, int y, int w, int h, int r, int g, int b, int tol, int* x0, int* y0, int* x1, int* y1, int* seen) {
    if (!S.open || !S.bgra) return -1;
    D3D11_TEXTURE2D_DESC d; S.bgra->GetDesc(&d); d.Width = w; d.Height = h; d.MipLevels = d.ArraySize = 1; d.Usage = D3D11_USAGE_STAGING; d.BindFlags = 0; d.MiscFlags = 0; d.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
    ID3D11Texture2D* t = nullptr; if (FAILED(S.dev->CreateTexture2D(&d, nullptr, &t))) return -2;
    D3D11_BOX bx{(UINT)x, (UINT)y, 0, (UINT)(x + w), (UINT)(y + h), 1}; S.ctx->CopySubresourceRegion(t, 0, 0, 0, 0, S.bgra, 0, &bx);
    D3D11_MAPPED_SUBRESOURCE m{}; int n = 0; *x0 = *y0 = 99999; *x1 = *y1 = -1; *seen = 0;
    if (SUCCEEDED(S.ctx->Map(t, 0, D3D11_MAP_READ, 0, &m))) {
        for (int j = 0; j < h; j++) { const uint8_t* p = (const uint8_t*)m.pData + (size_t)j * m.RowPitch; for (int i = 0; i < w; i++, p += 4)
            if (abs(p[2] - r) > tol || abs(p[1] - g) > tol || abs(p[0] - b) > tol) { if (!n++) *seen = p[2] << 16 | p[1] << 8 | p[0]; if (i < *x0) *x0 = i; if (i > *x1) *x1 = i; if (j < *y0) *y0 = j; *y1 = j; } }
        S.ctx->Unmap(t, 0);
    }
    t->Release(); return n;
}

extern "C" int nr_frame(int timeout_ms, uint8_t** data, int* len, int* key) {
    if (!S.open) return -2;
    // Collect anything the async encoder finished in the meantime, and hand out queued packets first.
    if (S.async) pump(false, 0);
    if (pop_packet(data, len, key)) return 1;

    // Secure-desktop GDI fallback: BitBlt the sign-in screen at a modest rate
    // (it is nearly static) and reuse the encoder.
    if (S.gdi) {
        LONGLONG gnow = now_hns();
        // The normal desktop deserves more than the sign-in screen, as long as copying it is cheap.
        int most = !S.secure && S.grabCost < 120000 ? 30 : 15, gfps = S.fps < most ? S.fps : most;
        // Nothing moves and nobody does anything: looking ten times a second is enough. What a viewer does brings it back at once.
        LONGLONG busy = S.lastNewFrameHns > g_kick.load() ? S.lastNewFrameHns : g_kick.load();
        if (gnow - busy > 15000000LL && gfps > 10) gfps = 10;
        LONGLONG ginterval = 10000000LL / (gfps > 0 ? gfps : 10);
        if (gnow - S.lastGrabHns < ginterval && !g_forceKey.load()) {
            int sl = timeout_ms > 50 ? 50 : timeout_ms, left = (int)((ginterval - (gnow - S.lastGrabHns)) / HNS_PER_MS) + 1;
            if (sl > left) sl = left;
            if (sl > 0) Sleep(sl);
            if (S.async) pump(false, 0);
            return pop_packet(data, len, key) ? 1 : 0;
        }
        int r = gdi_tick();
        if (r < 0) return r;
        if (S.async) pump(false, 0);
        return pop_packet(data, len, key) ? 1 : 0;
    }

    // Lock / sign-in / UAC: switch to the grabber path within half a second.
    {
        static LONGLONG lastDeskCheck = 0;
        LONGLONG t = now_hns();
        if (t - lastDeskCheck > 5000000LL) {
            lastDeskCheck = t;
            char in[64]; input_desk_name(in, sizeof in);
            if (in[0] && _stricmp(in, S.openDesk) != 0) { seterr("desktop switched", 0); return -2; }
        }
    }

    LONGLONG nextSlot = due();
    LONGLONG now = now_hns();
    { LONGLONG busy = S.lastNewFrameHns > g_kick.load() ? S.lastNewFrameHns : g_kick.load(); quick_clock(now - busy < 30000000LL); }
    if (S.dirty) {
        LONGLONG waitMs = (nextSlot - now + HNS_PER_MS - 1) / HNS_PER_MS;
        if (waitMs < 0) waitMs = 0;
        if (waitMs < timeout_ms) timeout_ms = (int)waitMs;
    }
    if (S.heldAt) {
        LONGLONG w = (S.heldAt + held_wait(now) - now + HNS_PER_MS - 1) / HNS_PER_MS;
        if (w < timeout_ms) timeout_ms = (int)w;
    }
    if (timeout_ms < 0) timeout_ms = 0;

    DXGI_OUTDUPL_FRAME_INFO fi{};
    IDXGIResource* res = nullptr;
    HRESULT hr = S.dup->AcquireNextFrame(timeout_ms, &fi, &res);
    S.perf[4] -= (double)now / HNS_PER_MS; now = now_hns(); S.perf[4] += (double)now / HNS_PER_MS;
    if (S.secure && !S.lookDone && now - S.openedHns > 20000000LL && S.lastNv12 < 0 && black_check(0)) {
        if (res) res->Release();
        if (SUCCEEDED(hr)) S.dup->ReleaseFrame();
        return -2;                                   // two seconds without a single frame
    }
    if (g_playMute.load() && !S.secure) {
        if (res) { res->Release(); res = nullptr; }
        if (SUCCEEDED(hr)) S.dup->ReleaseFrame();
        hr = DXGI_ERROR_WAIT_TIMEOUT;
    }
    if (!S.secure && !S.dirty && S.lastNv12 < 0 && now - S.openedHns > 10000000LL && (hr == DXGI_ERROR_WAIT_TIMEOUT || (SUCCEEDED(hr) && !fi.LastPresentTime.QuadPart))) {
        if (res) res->Release();
        if (SUCCEEDED(hr)) S.dup->ReleaseFrame();
        g_mute = 1;
        seterr("fast capture delivers nothing here, going on without it", 0);
        return -2;                                   // the first picture comes at once where it works
    }
    if (S.heldAt && (hr == DXGI_ERROR_WAIT_TIMEOUT || (SUCCEEDED(hr) && !fi.LastPresentTime.QuadPart))) held_due(now);
    if (hr == DXGI_ERROR_WAIT_TIMEOUT) {
        if (S.dirty) {
            if (now >= nextSlot || g_forceKey.load()) {
                if (FAILED(encode_dirty())) return -2;
            }
        } else if (S.lastNv12 >= 0) {
            // Static screen: re-send the last frame now and then so quality converges and
            // keyframe requests are honored without new desktop activity.
            if (g_forceKey.load()) encode_texture(S.lastNv12);
            else if (now - S.lastEncHns >= S.settle) { settled(); encode_texture(S.lastNv12); }
        }
        return pop_packet(data, len, key);
    }
    if (hr == DXGI_ERROR_ACCESS_LOST || hr == DXGI_ERROR_INVALID_CALL || hr == DXGI_ERROR_DEVICE_REMOVED ||
        hr == DXGI_ERROR_DEVICE_RESET || hr == DXGI_ERROR_SESSION_DISCONNECTED) {
        seterr("duplication lost", hr);
        return -2;
    }
    if (FAILED(hr)) { seterr("AcquireNextFrame", hr); return -2; }

    update_cursor(fi);
    bool fresh = false;
    LONGLONG steady = -1;
    if (fi.LastPresentTime.QuadPart != 0 && res) {
        ID3D11Texture2D* tex = nullptr;
        if (SUCCEEDED(res->QueryInterface(IID_PPV_ARGS(&tex)))) {
            D3D11_TEXTURE2D_DESC d;
            tex->GetDesc(&d);
            if ((int)d.Width == S.texW && (int)d.Height == S.texH) {
                if (S.cpu && !S.gdi) steady = steady_copy(tex, now);
                if (steady < 0) { S.ctx->CopyResource(S.bgra, tex); S.seen.clear(); }
                fresh = steady != 0;
            } else if (S.rotated && (int)d.Width == S.texH && (int)d.Height == S.texW) {
                tex->Release();
                res->Release();
                S.dup->ReleaseFrame();
                g_flipTex = !g_flipTex;
                seterr("rotated surface layout differs, reopening", E_FAIL);
                return -2;
            } else {
                // Unexpected size (mode change in flight): copy what overlaps, the reopen follows.
                D3D11_BOX box{0, 0, 0, (UINT)(d.Width < (UINT)S.texW ? d.Width : S.texW), (UINT)(d.Height < (UINT)S.texH ? d.Height : S.texH), 1};
                S.ctx->CopySubresourceRegion(S.bgra, 0, 0, 0, 0, tex, 0, &box);
                S.seen.clear();
                fresh = true;
            }
            tex->Release();
        }
    }
    if (res) res->Release();
    if (fresh) { S.changedPx = (LONGLONG)S.texW * S.texH; if (steady <= 0 || !S.tcols) note_changes(fi, now); else S.changedPx = steady; unsettle(S.changedPx); S.perf[0] += fi.AccumulatedFrames; S.perf[1]++; }
    S.dup->ReleaseFrame();
    S.perf[5] += (double)(now_hns() - now) / HNS_PER_MS;

    if (fresh) {
        S.dirty = true;
        S.lastNewFrameHns = now;
        quick_clock(true);
    }
    if (S.secure && !S.lookDone && (fresh || S.lastNv12 >= 0) && now - S.lastLookHns > 3000000LL) {
        S.lastLookHns = now;
        double v = texture_visible_pct(S.dev, S.ctx, S.bgra);
        if (v < 0) S.lookDone = true;                // can't tell: leave it alone
        else if (black_check(v)) return -2;
    }
    if (S.dirty) {
        if (now >= nextSlot || g_forceKey.load()) {
            if (FAILED(encode_dirty())) return -2;
        }
    } else if (g_forceKey.load() && S.lastNv12 >= 0) {
        encode_texture(S.lastNv12);
    }
    return pop_packet(data, len, key);
}
