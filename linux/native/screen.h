#pragma once
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
// ---- the picture on the screen, straight from the kernel: the desktop, the sign-in screen and the text console alike
typedef struct { int card, crtc, w, h; char name[32]; } nr_mon;
int nr_monitors(nr_mon *out, int max); // -1: there is one, but it is switched off
typedef struct {
  int w, h;             // of the screen
  int curW, curH;       // pointer drawn by the graphics card, 0 when there is none
  int curX, curY, curHot; // top left; curHot: hotX | hotY<<16
  uint32_t curId;       // changes with its shape
  int text;             // a text console rather than a desktop
} nr_info;
// Opens monitor n. 0 or an error text in nr_error().
int nr_open(int n);
void nr_close(void);
// Looks at the screen. 1: something changed, 0: nothing did, -1: error, -2: another size, open again.
int nr_grab(nr_info *info);
int nr_cursor(uint8_t *rgba, int max); // RGBA of the pointer from the last grab, bytes written
const char *nr_error(void);
const char *nr_how(void);
int nr_peek(uint8_t *rgb, int w, int h); // the last picture, smaller, as RGB

// ---- H.264
int nr_enc_open(int w, int h, int outw, int outh, int fps, int kbps, int threads);
int nr_enc_frame(int key, uint8_t **out, int *isKey); // the last grabbed picture; bytes, 0 when skipped, <0 on error
void nr_enc_bitrate(int kbps);
void nr_enc_close(void);

// ---- keyboard and mouse
int nr_input_open(void);
void nr_input_close(void);
void nr_key(int code, int down);
void nr_button(int code, int down);
void nr_abs(int x, int y);
void nr_rel(int dx, int dy);
void nr_wheel(int dy, int dx);
int nr_leds(void); // bit 0 num, bit 1 caps; -1 unknown
#ifdef __cplusplus
}
#endif
