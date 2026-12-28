#include "screen.h"
#include <errno.h>
#include <fcntl.h>
#include <linux/uinput.h>
#include <stdio.h>
#include <string.h>
#include <sys/ioctl.h>
#include <unistd.h>
static int kb = -1, abs_ = -1, rel = -1, leds = -1, accY, accX;
static void put(int fd, int t, int c, int v) { struct input_event e = {0}; e.type = t; e.code = c; e.value = v; if (fd >= 0 && write(fd, &e, sizeof e) < 0) {} }
static void syn(int fd) { put(fd, EV_SYN, SYN_REPORT, 0); }
static int make(const char *name, int prod) {
  int fd = open("/dev/uinput", O_RDWR | O_NONBLOCK | O_CLOEXEC); if (fd < 0) return -1;
  struct uinput_setup s = {.id = {BUS_VIRTUAL, 0x4e52, prod, 1}}; snprintf(s.name, sizeof s.name, "%s", name);
  ioctl(fd, UI_SET_EVBIT, EV_SYN); ioctl(fd, UI_SET_EVBIT, EV_KEY);
  if (prod == 1) {
    ioctl(fd, UI_SET_EVBIT, EV_REP); ioctl(fd, UI_SET_EVBIT, EV_LED); ioctl(fd, UI_SET_LEDBIT, LED_NUML); ioctl(fd, UI_SET_LEDBIT, LED_CAPSL); ioctl(fd, UI_SET_LEDBIT, LED_SCROLLL);
    for (int i = 1; i < 249; i++) ioctl(fd, UI_SET_KEYBIT, i);
  } else {
    for (int i = BTN_LEFT; i <= BTN_EXTRA; i++) ioctl(fd, UI_SET_KEYBIT, i);
    ioctl(fd, UI_SET_EVBIT, EV_REL); ioctl(fd, UI_SET_RELBIT, REL_WHEEL); ioctl(fd, UI_SET_RELBIT, REL_HWHEEL); ioctl(fd, UI_SET_RELBIT, REL_WHEEL_HI_RES); ioctl(fd, UI_SET_RELBIT, REL_HWHEEL_HI_RES);
    if (prod == 2) { ioctl(fd, UI_SET_EVBIT, EV_ABS); for (int a = ABS_X; a <= ABS_Y; a++) { struct uinput_abs_setup b = {.code = a, .absinfo = {.minimum = 0, .maximum = 65535}}; ioctl(fd, UI_SET_ABSBIT, a); ioctl(fd, UI_ABS_SETUP, &b); } }
    else { ioctl(fd, UI_SET_RELBIT, REL_X); ioctl(fd, UI_SET_RELBIT, REL_Y); }
  }
  if (ioctl(fd, UI_DEV_SETUP, &s) || ioctl(fd, UI_DEV_CREATE)) { int e = errno; close(fd); errno = e; return -1; }
  return fd;
}
int nr_input_open(void) {
  nr_input_close(); kb = make("neiner remote keyboard", 1); abs_ = make("neiner remote pointer", 2); rel = make("neiner remote mouse", 3);
  return kb < 0 || abs_ < 0 ? (errno ? errno : 1) : 0;
}
void nr_input_close(void) { int *f[] = {&kb, &abs_, &rel}; for (int i = 0; i < 3; i++) if (*f[i] >= 0) { ioctl(*f[i], UI_DEV_DESTROY); close(*f[i]); *f[i] = -1; } }
void nr_key(int c, int d) { put(kb, EV_KEY, c, d); syn(kb); }
void nr_button(int c, int d) { put(abs_, EV_KEY, c, d); syn(abs_); }
void nr_abs(int x, int y) { static int f; put(abs_, EV_ABS, ABS_X, x); put(abs_, EV_ABS, ABS_Y, y); (void)f; syn(abs_); }
void nr_rel(int x, int y) { if (x) put(rel, EV_REL, REL_X, x); if (y) put(rel, EV_REL, REL_Y, y); syn(rel); }
static void turn(int v, int *acc, int hi, int lo) { if (!v) return; if ((v > 0) != (*acc > 0)) *acc = 0; put(abs_, EV_REL, hi, v); *acc += v; int n = *acc / 120; if (n) { put(abs_, EV_REL, lo, n); *acc -= n * 120; } }
void nr_wheel(int dy, int dx) { turn(dy, &accY, REL_WHEEL_HI_RES, REL_WHEEL); turn(dx, &accX, REL_HWHEEL_HI_RES, REL_HWHEEL); syn(abs_); }
int nr_leds(void) { struct input_event e; while (kb >= 0 && read(kb, &e, sizeof e) == sizeof e) if (e.type == EV_LED) { if (leds < 0) leds = 0; int b = e.code == LED_NUML ? 1 : e.code == LED_CAPSL ? 2 : 0; if (e.value) leds |= b; else leds &= ~b; } return leds; }
