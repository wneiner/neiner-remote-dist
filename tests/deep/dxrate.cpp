// How many pictures a second does Windows hand over, depending on how you ask? Prints one line per way.
#include <windows.h>
#include <d3d11.h>
#include <dxgi1_2.h>
#include <mmsystem.h>
#include <stdio.h>
static double ms() { LARGE_INTEGER f, c; QueryPerformanceFrequency(&f); QueryPerformanceCounter(&c); return c.QuadPart * 1000.0 / f.QuadPart; }
static void spin(double t) { double e = ms() + t; while (ms() < e) YieldProcessor(); }
int main() {
    timeBeginPeriod(1);
    IDXGIFactory1* fac; CreateDXGIFactory1(IID_PPV_ARGS(&fac));
    IDXGIAdapter1* ad; IDXGIOutput* o = nullptr;
    for (UINT i = 0; !o && fac->EnumAdapters1(i, &ad) == S_OK; i++) { DXGI_ADAPTER_DESC1 d; ad->GetDesc1(&d); printf("   adapter %ls\n", d.Description); if (ad->EnumOutputs(0, &o) != S_OK) o = nullptr; if (o) break; }
    if (!o) { printf("   no screen\n"); return 1; }
    ID3D11Device* dev; ID3D11DeviceContext* ctx; D3D11CreateDevice(ad, D3D_DRIVER_TYPE_UNKNOWN, nullptr, 0, nullptr, 0, D3D11_SDK_VERSION, &dev, nullptr, &ctx);
    IDXGIOutput1* o1; o->QueryInterface(IID_PPV_ARGS(&o1)); IDXGIOutputDuplication* dup; HRESULT hr = o1->DuplicateOutput(dev, &dup); if (FAILED(hr)) { printf("   duplicate %08lx\n", hr); return 1; }
    DXGI_OUTDUPL_DESC dd; dup->GetDesc(&dd); printf("   mode %u/%u Hz\n", dd.ModeDesc.RefreshRate.Numerator, dd.ModeDesc.RefreshRate.Denominator);
    D3D11_TEXTURE2D_DESC td{}; td.Width = dd.ModeDesc.Width; td.Height = dd.ModeDesc.Height; td.MipLevels = td.ArraySize = 1; td.Format = DXGI_FORMAT_B8G8R8A8_UNORM; td.SampleDesc.Count = 1; td.Usage = D3D11_USAGE_DEFAULT; td.BindFlags = D3D11_BIND_RENDER_TARGET | D3D11_BIND_SHADER_RESOURCE; ID3D11Texture2D* mine; dev->CreateTexture2D(&td, nullptr, &mine);
    td.Usage = D3D11_USAGE_STAGING; td.BindFlags = 0; td.CPUAccessFlags = D3D11_CPU_ACCESS_READ; ID3D11Texture2D* st; dev->CreateTexture2D(&td, nullptr, &st);
    struct { const char* n; bool copy, read, hold; double work; } way[] = { {"nothing else", 0, 0, 0, 0}, {"copy", 1, 0, 0, 0}, {"copy, read back", 1, 1, 0, 0}, {"copy, let go, 12 ms work", 1, 0, 0, 12}, {"copy, 12 ms work, let go last", 1, 0, 1, 12}, {"copy, read back, let go, 6 ms work", 1, 1, 0, 6}, {"copy, read back, 6 ms work, let go last", 1, 1, 1, 6} };
    for (auto& w : way) {
        int got = 0, acc = 0, empty = 0; bool held = false; double wait = 0, gapMax = 0, last = ms(), end = last + 3000;
        while (ms() < end) {
            if (held) { dup->ReleaseFrame(); held = false; }
            DXGI_OUTDUPL_FRAME_INFO fi{}; IDXGIResource* r = nullptr; double a = ms(); hr = dup->AcquireNextFrame(100, &fi, &r); wait += ms() - a;
            if (hr == DXGI_ERROR_WAIT_TIMEOUT) continue; if (FAILED(hr)) { printf("   acquire %08lx\n", hr); return 1; }
            held = true; bool fresh = fi.LastPresentTime.QuadPart != 0;
            if (fresh) { got++; acc += fi.AccumulatedFrames; double n = ms(); if (n - last > gapMax) gapMax = n - last; last = n; } else empty++;
            if (fresh && w.copy) { ID3D11Texture2D* t; r->QueryInterface(IID_PPV_ARGS(&t)); ctx->CopyResource(mine, t); t->Release(); }
            r->Release();
            if (!w.hold) { dup->ReleaseFrame(); held = false; }
            if (fresh && w.read) { ctx->CopyResource(st, mine); D3D11_MAPPED_SUBRESOURCE m; ctx->Map(st, 0, D3D11_MAP_READ, 0, &m); ctx->Unmap(st, 0); }
            if (fresh && w.work) spin(w.work);
        }
        if (held) dup->ReleaseFrame();
        printf("   %-42s %3d of %3d a second, %d without news, waited %3.0f ms/s, longest gap %.0f ms\n", w.n, got / 3, acc / 3, empty / 3, wait / 3, gapMax);
    }
}
