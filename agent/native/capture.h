// neiner//remote native core: DXGI capture + GPU color convert + Media Foundation H.264,
// and WASAPI loopback + Opus audio. Each nr_open..nr_close must run on one fresh OS thread.
#pragma once
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif

typedef struct {
    int src_w, src_h;      // captured monitor size (physical pixels)
    int out_w, out_h;      // encoded size
    int left, top;         // monitor position on the virtual desktop
    int hw;                // 1 = hardware encoder, 0 = software
    char encoder[128];     // encoder friendly name
    char desktop[64];      // current input desktop name (Default / Winlogon)
    int gdi;               // 1 = GDI BitBlt fallback (secure desktop), 0 = DXGI
} nr_info;

typedef struct {
    int x, y;              // cursor position relative to monitor, source pixels
    int visible;
    int shape_serial;      // increments when the shape changes
    int w, h, hot_x, hot_y;
} nr_cursor;

// Writes a JSON array of monitors into buf. Returns length or <0.
int nr_list_monitors(char* buf, int buflen);

// Opens capture+encoder. Returns 0 on success, <0 on error (see nr_last_error).
// -3 means "desktop in transition, retry shortly".
int nr_open(int monitor, int fps, int kbps, int max_w, int max_h, nr_info* info);

// Captures and encodes. Returns 1 with a packet (valid until next call),
// 0 if nothing new, -2 if capture must be reopened (desktop switch, mode change).
int nr_frame(int timeout_ms, uint8_t** data, int* len, int* key);
int nr_grab_test(char* out, int outlen);
#define NR_TILE 128
typedef struct { int idx, w, h; } nr_tile;
int nr_sharp_stale(uint16_t* idx, int cap);
int nr_sharp_next(int still_ms, int max, nr_tile* out, uint8_t* rgba);
void nr_sharp_reset(void);
int nr_grab_rect(int x, int y, int w, int h, uint8_t* rgba);
int nr_editing(void* desk); // can the place that has the focus be typed into: 1 or 0, -1 unknown
int nr_key_on(void* desk, int vk); // is a lock key (Caps Lock, Num Lock) on: 1 or 0
int nr_peek(unsigned char* rgba, int maxw, int maxh, int* w, int* h);
int nr_dxgi_test(char* out, int outlen);   // fresh thread only
void nr_status(char* out, int n);          // thread safe: method in use and whether the picture is real

void nr_force_key(void);
void nr_play_sync(int m);
int nr_look(int x, int y, int w, int h, int r, int g, int b, int tol, int* x0, int* y0, int* x1, int* y1, int* seen);
int nr_region(int x, int y, int w, int h, uint8_t* out);
long long nr_play_spots(int off);
void nr_watch(int l, int t, int r, int b, char* out, int n);
void nr_kick(void); // a viewer does something: the screen is about to change
void nr_play_mute(int on); // for the tests           // thread safe
void nr_set_bitrate(int kbps);     // thread safe
// since the last call: pictures Windows drew, picked up, encoded; milliseconds spent encoding, waiting for
// the next one, copying it
void nr_perf(double out[6]);       // capture thread only
int  nr_get_cursor(nr_cursor* c, uint8_t* rgba, int cap);  // copies shape if cap large enough
void nr_close(void);
const char* nr_last_error(void);

// Audio (separate thread)
int  nr_audio_open(int kbps);
int  nr_audio_read(uint8_t* out, int cap, int timeout_ms); // returns bytes of one 10ms Opus packet, 0 none, <0 error
void nr_audio_close(void);

#ifdef __cplusplus
}
#endif
