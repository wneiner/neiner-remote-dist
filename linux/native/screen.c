#define _GNU_SOURCE
#include "screen.h"
#include <drm/drm.h>
#include <drm/drm_fourcc.h>
#include <drm/drm_mode.h>
#include <errno.h>
#include <fcntl.h>
#include <linux/dma-buf.h>
#include <linux/fb.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

static char err[256], how[96];
const char *nr_error(void) { return err; }
const char *nr_how(void) { return how; }
static int fail(const char *what) { snprintf(err, sizeof err, "%s: %s", what, strerror(errno)); return -1; }
static int io(int fd, unsigned long req, void *arg) { int r; do r = ioctl(fd, req, arg); while (r < 0 && (errno == EINTR || errno == EAGAIN)); return r; }

static int card_open(int n) {
  char p[32]; snprintf(p, sizeof p, "/dev/dri/card%d", n);
  int fd = open(p, O_RDWR | O_CLOEXEC); if (fd < 0) return -1;
  io(fd, DRM_IOCTL_DROP_MASTER, 0); // whoever opens it first becomes its master, and then no desktop could start
  struct drm_set_client_cap c = {DRM_CLIENT_CAP_UNIVERSAL_PLANES, 1}; io(fd, DRM_IOCTL_SET_CLIENT_CAP, &c);
  c.capability = DRM_CLIENT_CAP_ATOMIC; io(fd, DRM_IOCTL_SET_CLIENT_CAP, &c);
  return fd;
}

static const char *conn_name(int t) {
  static const char *n[] = {"Screen","VGA","DVI","DVI","DVI","Composite","S-Video","LVDS","Component","DIN","DisplayPort","HDMI","HDMI","TV","Built-in","Virtual","DSI","DPI","Writeback","SPI","USB"};
  return t >= 0 && t < (int)(sizeof n / sizeof *n) ? n[t] : "Screen";
}

int nr_monitors(nr_mon *out, int max) {
  int got = 0, there = 0;
  for (int c = 0; c < 16 && got < max; c++) {
    int fd = card_open(c); if (fd < 0) continue;
    uint32_t crtcs[32], conns[64];
    struct drm_mode_card_res r = {0}; r.crtc_id_ptr = (uintptr_t)crtcs; r.connector_id_ptr = (uintptr_t)conns; r.count_crtcs = 32; r.count_connectors = 64;
    if (io(fd, DRM_IOCTL_MODE_GETRESOURCES, &r) == 0) {
      for (unsigned i = 0; i < r.count_crtcs && i < 32 && got < max; i++) {
        struct drm_mode_crtc k = {.crtc_id = crtcs[i]};
        if (io(fd, DRM_IOCTL_MODE_GETCRTC, &k) || !k.mode_valid || !k.mode.hdisplay) continue;
        nr_mon *m = &out[got++]; *m = (nr_mon){c, (int)crtcs[i], k.mode.hdisplay, k.mode.vdisplay, "Screen"};
        for (unsigned j = 0; j < r.count_connectors && j < 64; j++) {
          struct drm_mode_get_connector o = {.connector_id = conns[j]}; struct drm_mode_modeinfo one; o.count_modes = 1; o.modes_ptr = (uintptr_t)&one; // asking for none makes the kernel probe the display
          if (io(fd, DRM_IOCTL_MODE_GETCONNECTOR, &o) || !o.encoder_id) continue;
          struct drm_mode_get_encoder e = {.encoder_id = o.encoder_id};
          if (io(fd, DRM_IOCTL_MODE_GETENCODER, &e) == 0 && e.crtc_id == crtcs[i]) snprintf(m->name, sizeof m->name, "%s %u", conn_name(o.connector_type), o.connector_type_id);
        }
      }
      for (unsigned j = 0; !got && j < r.count_connectors && j < 64; j++) {
        struct drm_mode_get_connector o = {.connector_id = conns[j]}; struct drm_mode_modeinfo one; o.count_modes = 1; o.modes_ptr = (uintptr_t)&one;
        if (io(fd, DRM_IOCTL_MODE_GETCONNECTOR, &o) == 0 && o.connection == 1 && o.connector_type != DRM_MODE_CONNECTOR_WRITEBACK) there = 1;
      }
    }
    close(fd);
  }
  if (!got && there) return -1; // a desktop switched it off. The plain framebuffer would show an old text console now
  if (!got) { // no modern driver: the plain framebuffer
    int fd = open("/dev/fb0", O_RDWR | O_CLOEXEC); struct fb_var_screeninfo v;
    if (fd >= 0) { if (io(fd, FBIOGET_VSCREENINFO, &v) == 0 && v.xres) out[got++] = (nr_mon){-1, 0, v.xres, v.yres, "Screen"}; close(fd); }
  }
  return got;
}

typedef struct { uint64_t id; uint8_t *p; size_t len; int fd; unsigned used; } map_t;
static struct {
  int fd, crtc, w, h, on; uint8_t *cur, *seen; // cur: this picture, BGRX, w*4 a line
  map_t maps[8]; unsigned tick;
  uint32_t curPlane, pX, pY, pFb, pCrtc, pHX, pHY; uint32_t curFb; uint8_t curPix[256 * 256 * 4]; int curW, curH; uint32_t curHash;
  uint8_t *fb; size_t fbLen; int fbStride, fbBpp;
} S = {.fd = -1};

static void unmap(map_t *m) { if (m->p) munmap(m->p, m->len); if (m->fd > 0) close(m->fd); memset(m, 0, sizeof *m); }
void nr_close(void) {
  for (int i = 0; i < 8; i++) unmap(&S.maps[i]);
  if (S.fb) munmap(S.fb, S.fbLen);
  if (S.fd >= 0) close(S.fd);
  free(S.cur); free(S.seen); memset(&S, 0, sizeof S); S.fd = -1;
}

static uint64_t prop(uint32_t obj, uint32_t type, const char *name, uint32_t *id) {
  uint32_t ids[64]; uint64_t vals[64]; struct drm_mode_obj_get_properties q = {.props_ptr = (uintptr_t)ids, .prop_values_ptr = (uintptr_t)vals, .count_props = 64, .obj_id = obj, .obj_type = type};
  if (id) *id = 0;
  if (io(S.fd, DRM_IOCTL_MODE_OBJ_GETPROPERTIES, &q)) return 0;
  for (unsigned i = 0; i < q.count_props && i < 64; i++) {
    struct drm_mode_get_property g = {.prop_id = ids[i]};
    if (io(S.fd, DRM_IOCTL_MODE_GETPROPERTY, &g) == 0 && !strcmp(g.name, name)) { if (id) *id = ids[i]; return vals[i]; }
  }
  return 0;
}

int nr_open(int n) {
  nr_close(); nr_mon m[16]; int c = nr_monitors(m, 16);
  if (c < 0) { snprintf(err, sizeof err, "the screen is asleep"); return -3; }
  if (!c) { snprintf(err, sizeof err, "this machine has no screen switched on"); return -1; }
  if (n >= c) n = c - 1;
  S.w = m[n].w; S.h = m[n].h; S.crtc = m[n].crtc;
  if (!(S.cur = calloc(4, (size_t)S.w * S.h)) || !(S.seen = calloc(4, (size_t)S.w * S.h))) return fail("memory");
  if (m[n].card < 0) {
    S.fd = open("/dev/fb0", O_RDWR | O_CLOEXEC); struct fb_var_screeninfo v; struct fb_fix_screeninfo f;
    if (S.fd < 0 || io(S.fd, FBIOGET_VSCREENINFO, &v) || io(S.fd, FBIOGET_FSCREENINFO, &f)) return fail("framebuffer");
    S.fbLen = f.smem_len; S.fbStride = f.line_length; S.fbBpp = v.bits_per_pixel;
    S.fb = mmap(0, S.fbLen, PROT_READ, MAP_SHARED, S.fd, 0); if (S.fb == MAP_FAILED) { S.fb = 0; return fail("framebuffer"); }
    if ((S.fbBpp != 32 && S.fbBpp != 16) || (size_t)S.fbStride * S.h > S.fbLen) { snprintf(err, sizeof err, "framebuffer with %d bits", S.fbBpp); return -1; }
    snprintf(how, sizeof how, "framebuffer"); S.on = 1; return 0;
  }
  if ((S.fd = card_open(m[n].card)) < 0) return fail("graphics card");
  uint32_t planes[64]; struct drm_mode_get_plane_res pr = {.plane_id_ptr = (uintptr_t)planes, .count_planes = 64};
  uint32_t crtcs[32]; struct drm_mode_card_res r = {0}; r.crtc_id_ptr = (uintptr_t)crtcs; r.count_crtcs = 32; io(S.fd, DRM_IOCTL_MODE_GETRESOURCES, &r);
  unsigned ix = 0; while (ix < r.count_crtcs && crtcs[ix] != (uint32_t)S.crtc) ix++;
  if (io(S.fd, DRM_IOCTL_MODE_GETPLANERESOURCES, &pr) == 0)
    for (unsigned i = 0; i < pr.count_planes && i < 64 && !S.curPlane; i++) {
      struct drm_mode_get_plane g = {.plane_id = planes[i]};
      if (io(S.fd, DRM_IOCTL_MODE_GETPLANE, &g) || !(g.possible_crtcs >> ix & 1)) continue;
      if (prop(planes[i], DRM_MODE_OBJECT_PLANE, "type", 0) != 2) continue;
      S.curPlane = planes[i];
    }
  S.on = 1; return 0;
}

// Maps the picture with this id for reading. The same few buffers come round again and again, so their mappings are kept.
static uint8_t *map_fb(uint32_t fb, struct drm_mode_fb_cmd2 *f, int *dma) {
  memset(f, 0, sizeof *f); f->fb_id = fb; *dma = -1;
  if (io(S.fd, DRM_IOCTL_MODE_GETFB2, f)) { // before Linux 5.7
    struct drm_mode_fb_cmd o = {.fb_id = fb}; if (io(S.fd, DRM_IOCTL_MODE_GETFB, &o)) { fail("reading the screen"); return 0; }
    f->width = o.width; f->height = o.height; f->pitches[0] = o.pitch; f->handles[0] = o.handle; f->pixel_format = o.bpp == 16 ? DRM_FORMAT_RGB565 : DRM_FORMAT_XRGB8888;
  }
  if (!f->handles[0]) { snprintf(err, sizeof err, "the kernel doesn't hand out the picture"); return 0; }
  uint8_t *p = 0; size_t len = f->offsets[0] + (size_t)f->pitches[0] * f->height;
  struct drm_prime_handle ph = {.handle = f->handles[0], .flags = DRM_CLOEXEC | DRM_RDWR, .fd = -1};
  if (io(S.fd, DRM_IOCTL_PRIME_HANDLE_TO_FD, &ph)) { ph.flags = DRM_CLOEXEC; ph.fd = -1; io(S.fd, DRM_IOCTL_PRIME_HANDLE_TO_FD, &ph); }
  struct stat st; uint64_t id = 0;
  if (ph.fd >= 0 && fstat(ph.fd, &st) == 0) id = (uint64_t)st.st_ino;
  map_t *slot = &S.maps[0];
  for (int i = 0; i < 8; i++) { map_t *m = &S.maps[i]; if (id && m->id == id && m->len >= len) { m->used = ++S.tick; p = m->p; *dma = m->fd; } if (m->used < slot->used) slot = m; }
  if (p) close(ph.fd);
  else {
    void *q = MAP_FAILED; int fd = ph.fd;
    if (fd >= 0) q = mmap(0, len, PROT_READ, MAP_SHARED, fd, 0);
    if (q != MAP_FAILED) snprintf(how, sizeof how, "shared buffer");
    else {
      if (fd >= 0) { close(fd); fd = -1; } id = 0;
      struct drm_mode_map_dumb d = {.handle = f->handles[0]};
      if (io(S.fd, DRM_IOCTL_MODE_MAP_DUMB, &d) == 0) q = mmap(0, len, PROT_READ, MAP_SHARED, S.fd, d.offset);
      snprintf(how, sizeof how, "plain buffer");
    }
    if (q == MAP_FAILED) snprintf(err, sizeof err, "this graphics driver keeps its picture to itself (%s)", strerror(errno));
    else { unmap(slot); *slot = (map_t){id, q, len, fd, ++S.tick}; p = q; *dma = fd; }
  }
  struct drm_gem_close gc = {.handle = f->handles[0]}; io(S.fd, DRM_IOCTL_GEM_CLOSE, &gc);
  for (int i = 1; i < 4; i++) if (f->handles[i] && f->handles[i] != f->handles[0]) { gc.handle = f->handles[i]; io(S.fd, DRM_IOCTL_GEM_CLOSE, &gc); }
  return p;
}
static void sync_dma(int fd, int end) { if (fd > 0) { struct dma_buf_sync s = {DMA_BUF_SYNC_READ | (end ? DMA_BUF_SYNC_END : DMA_BUF_SYNC_START)}; io(fd, DMA_BUF_IOCTL_SYNC, &s); } }

static void line_to_bgrx(uint8_t *restrict d, const uint8_t *restrict s, int w, uint32_t fmt) {
  uint32_t *o = (uint32_t *)d; const uint32_t *q = (const uint32_t *)s; const uint16_t *h = (const uint16_t *)s;
  switch (fmt) {
  case DRM_FORMAT_XBGR8888: case DRM_FORMAT_ABGR8888: for (int i = 0; i < w; i++) o[i] = (q[i] & 0xff00) | (q[i] & 0xff) << 16 | (q[i] >> 16 & 0xff); break;
  case DRM_FORMAT_XRGB2101010: case DRM_FORMAT_ARGB2101010: for (int i = 0; i < w; i++) o[i] = (q[i] >> 22 & 0xff) << 16 | (q[i] >> 12 & 0xff) << 8 | (q[i] >> 2 & 0xff); break;
  case DRM_FORMAT_XBGR2101010: case DRM_FORMAT_ABGR2101010: for (int i = 0; i < w; i++) o[i] = (q[i] >> 2 & 0xff) << 16 | (q[i] >> 12 & 0xff) << 8 | (q[i] >> 22 & 0xff); break;
  case DRM_FORMAT_RGB565: for (int i = 0; i < w; i++) { uint32_t v = h[i], r = v >> 11, g = v >> 5 & 63, b = v & 31; o[i] = (r << 3 | r >> 2) << 16 | (g << 2 | g >> 4) << 8 | (b << 3 | b >> 2); } break;
  default: memcpy(d, s, (size_t)w * 4);
  }
}
static int bytes_of(uint32_t f) {
  switch (f) {
  case DRM_FORMAT_XRGB8888: case DRM_FORMAT_ARGB8888: case DRM_FORMAT_XBGR8888: case DRM_FORMAT_ABGR8888:
  case DRM_FORMAT_XRGB2101010: case DRM_FORMAT_ARGB2101010: case DRM_FORMAT_XBGR2101010: case DRM_FORMAT_ABGR2101010: return 4;
  case DRM_FORMAT_RGB565: return 2;
  }
  return 0;
}

static void pointer(nr_info *in) {
  if (!S.curPlane) return;
  struct drm_mode_get_plane g = {.plane_id = S.curPlane};
  if (io(S.fd, DRM_IOCTL_MODE_GETPLANE, &g) || !g.fb_id || g.crtc_id != (uint32_t)S.crtc) return;
  if (g.fb_id != S.curFb || S.tick % 16 == 0) {
    struct drm_mode_fb_cmd2 f; int dma; uint8_t *p = map_fb(g.fb_id, &f, &dma);
    if (p && (f.pixel_format == DRM_FORMAT_ARGB8888 || f.pixel_format == DRM_FORMAT_ABGR8888) && f.width <= 256 && f.height <= 256) {
      sync_dma(dma, 0); int sw = f.pixel_format == DRM_FORMAT_ARGB8888; uint32_t h = 2166136261u; uint8_t *o = S.curPix; int any = 0;
      for (unsigned y = 0; y < f.height; y++) for (unsigned x = 0; x < f.width; x++, o += 4) {
        const uint8_t *q = p + f.offsets[0] + y * f.pitches[0] + x * 4; int a = q[3], r = sw ? q[2] : q[0], G = q[1], b = sw ? q[0] : q[2];
        if (a && a < 255) { r = r * 255 / a; G = G * 255 / a; b = b * 255 / a; }
        o[0] = r > 255 ? 255 : r; o[1] = G > 255 ? 255 : G; o[2] = b > 255 ? 255 : b; o[3] = a; any |= a; h = (h ^ (o[0] | o[1] << 8 | o[2] << 16 | (uint32_t)a << 24)) * 16777619u;
      }
      sync_dma(dma, 1); S.curW = any ? f.width : 0; S.curH = any ? f.height : 0; S.curHash = h | 1; S.curFb = g.fb_id;
    }
  }
  if (!S.curW) return;
  uint32_t ids[64]; uint64_t vals[64]; struct drm_mode_obj_get_properties q = {.props_ptr = (uintptr_t)ids, .prop_values_ptr = (uintptr_t)vals, .count_props = 64, .obj_id = S.curPlane, .obj_type = DRM_MODE_OBJECT_PLANE};
  if (!S.pX) { prop(S.curPlane, DRM_MODE_OBJECT_PLANE, "CRTC_X", &S.pX); prop(S.curPlane, DRM_MODE_OBJECT_PLANE, "CRTC_Y", &S.pY); prop(S.curPlane, DRM_MODE_OBJECT_PLANE, "HOTSPOT_X", &S.pHX); prop(S.curPlane, DRM_MODE_OBJECT_PLANE, "HOTSPOT_Y", &S.pHY); }
  if (!S.pX || io(S.fd, DRM_IOCTL_MODE_OBJ_GETPROPERTIES, &q)) return;
  int hx = 0, hy = 0;
  for (unsigned i = 0; i < q.count_props && i < 64; i++) { if (ids[i] == S.pX) in->curX = (int)(int64_t)vals[i]; if (ids[i] == S.pY) in->curY = (int)(int64_t)vals[i]; if (S.pHX && ids[i] == S.pHX) hx = (int)vals[i]; if (S.pHY && ids[i] == S.pHY) hy = (int)vals[i]; }
  in->curW = S.curW; in->curH = S.curH; in->curId = S.curHash; in->curHot = (hx & 0xffff) | hy << 16;
}
int nr_cursor(uint8_t *rgba, int max) { int n = S.curW * S.curH * 4; if (n > max) return 0; memcpy(rgba, S.curPix, n); return n; }

int nr_grab(nr_info *in) {
  memset(in, 0, sizeof *in); in->w = S.w; in->h = S.h;
  if (!S.on) return -1;
  S.tick++;
  const uint8_t *src; int stride, bpp, dma = -1; uint32_t fmt = DRM_FORMAT_XRGB8888; int vw = S.w, vh = S.h; int tiled = 0;
  if (S.fb) {
    struct fb_var_screeninfo v; if (io(S.fd, FBIOGET_VSCREENINFO, &v)) return fail("framebuffer");
    if ((int)v.xres != S.w || (int)v.yres != S.h) return -2;
    src = S.fb + (size_t)v.yoffset * S.fbStride; stride = S.fbStride; bpp = S.fbBpp / 8; if (bpp == 2) fmt = DRM_FORMAT_RGB565; in->text = 1;
    if (((size_t)v.yoffset + S.h) * stride > S.fbLen) src = S.fb;
  } else {
    struct drm_mode_crtc k = {.crtc_id = S.crtc};
    if (io(S.fd, DRM_IOCTL_MODE_GETCRTC, &k)) return fail("screen");
    if (!k.mode_valid || !k.fb_id) { snprintf(err, sizeof err, "the screen is asleep"); return -3; }
    if (k.mode.hdisplay != S.w || k.mode.vdisplay != S.h) return -2;
    struct drm_mode_fb_cmd2 f; uint8_t *p = map_fb(k.fb_id, &f, &dma); if (!p) return -1;
    fmt = f.pixel_format; bpp = bytes_of(fmt); stride = f.pitches[0];
    if (!bpp) { snprintf(err, sizeof err, "picture in a format I don't know (%.4s)", (char *)&fmt); return -1; }
    if (f.flags & DRM_MODE_FB_MODIFIERS && f.modifier[0] != DRM_FORMAT_MOD_LINEAR && f.modifier[0] != DRM_FORMAT_MOD_INVALID) {
      if (f.modifier[0] == I915_FORMAT_MOD_X_TILED && bpp == 4) tiled = 1;
      else { snprintf(err, sizeof err, "this graphics card stores its picture in a way that can't be read (%#llx)", (unsigned long long)f.modifier[0]); return -1; }
    }
    src = p + f.offsets[0]; int ox = k.x, oy = k.y;
    if (ox + vw > (int)f.width) { if (ox >= (int)f.width) ox = 0; vw = f.width - ox < (unsigned)vw ? (int)f.width - ox : vw; }
    if (oy + vh > (int)f.height) { if (oy >= (int)f.height) oy = 0; vh = f.height - oy < (unsigned)vh ? (int)f.height - oy : vh; }
    if (!tiled) src += (size_t)oy * stride + (size_t)ox * bpp;
  }
  sync_dma(dma, 0);
  int changed = 0; size_t row = (size_t)S.w * 4; static __thread uint8_t *tmp; static __thread size_t tmpn;
  if (tmpn < row + 4096) { free(tmp); tmp = malloc(tmpn = row + 4096); }
  for (int y = 0; y < vh; y++) {
    const uint8_t *s = src + (size_t)y * stride; uint8_t *d = S.cur + (size_t)y * row;
    if (tiled) { // blocks of 512 bytes by 8 lines
      const uint8_t *b = src + (size_t)(y / 8) * 8 * stride + (y % 8) * 512;
      for (int x = 0; x * 512 < vw * 4; x++) memcpy(tmp + x * 512, b + (size_t)x * 4096, 512);
      s = tmp;
    }
    if (fmt == DRM_FORMAT_XRGB8888 || fmt == DRM_FORMAT_ARGB8888) { if (memcmp(d, s, (size_t)vw * 4)) { memcpy(d, s, (size_t)vw * 4); changed = 1; } }
    else { uint8_t *l = tmp + (tiled ? 0 : 0); if (tiled) { memcpy(S.seen, s, (size_t)vw * 4); s = S.seen; } line_to_bgrx(l, s, vw, fmt); if (memcmp(d, l, (size_t)vw * 4)) { memcpy(d, l, (size_t)vw * 4); changed = 1; } }
  }
  sync_dma(dma, 1);
  if (!S.fb) pointer(in);
  return changed;
}

int nr_peek(uint8_t *rgb, int w, int h) {
  if (!S.on || w < 1 || h < 1) return 0;
  for (int y = 0; y < h; y++) for (int x = 0; x < w; x++) { // average over the area each point stands for
    int x0 = x * S.w / w, x1 = (x + 1) * S.w / w, y0 = y * S.h / h, y1 = (y + 1) * S.h / h, n = 0; unsigned r = 0, g = 0, b = 0;
    if (x1 <= x0) x1 = x0 + 1; if (y1 <= y0) y1 = y0 + 1;
    for (int v = y0; v < y1; v++) for (int u = x0; u < x1; u++) { const uint8_t *q = S.cur + ((size_t)v * S.w + u) * 4; b += q[0]; g += q[1]; r += q[2]; n++; }
    *rgb++ = r / n; *rgb++ = g / n; *rgb++ = b / n;
  }
  return 1;
}
const uint8_t *nr_pixels(int *w, int *h) { *w = S.w; *h = S.h; return S.cur; }
