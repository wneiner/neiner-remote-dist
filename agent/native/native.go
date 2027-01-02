//go:build windows

// Package native wraps the C++ capture/encode and audio core.
package native

/*
#cgo CXXFLAGS: -std=c++17 -O2 -I${SRCDIR}/../third_party/opus
#cgo LDFLAGS: -L${SRCDIR}/../third_party/opus -lopus -ld3d11 -ldxgi -lmfplat -lmfuuid -lmf -lole32 -loleaut32 -lwinmm -lavrt -luuid -lgdi32 -luser32 -lstdc++
#include <stdlib.h>
#include "capture.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"unsafe"
)

type Monitor struct {
	Index   int    `json:"i"`
	Name    string `json:"name"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Primary bool   `json:"primary"`
}

type Info struct {
	SrcW, SrcH, OutW, OutH int
	Left, Top              int
	Hardware               bool
	Encoder                string
	Desktop                string
	GDI                    bool
}

type Cursor struct {
	X, Y, Visible    int
	Serial           int
	W, H, HotX, HotY int
	RGBA             []byte
}

var ErrRetry = errors.New("desktop in transition")
var ErrReopen = errors.New("capture must be reopened")

func Monitors() []Monitor {
	buf := make([]byte, 8192)
	n := C.nr_list_monitors((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	if n <= 0 {
		return nil
	}
	var m []Monitor
	json.Unmarshal(buf[:n], &m)
	return m
}

func lastErr() string { return C.GoString(C.nr_last_error()) }

// Open must be called from the locked capture thread.
func Open(monitor, fps, kbps, maxW, maxH int) (Info, error) {
	var ci C.nr_info
	r := C.nr_open(C.int(monitor), C.int(fps), C.int(kbps), C.int(maxW), C.int(maxH), &ci)
	if r == -3 {
		return Info{}, fmt.Errorf("%w: %s", ErrRetry, lastErr())
	}
	if r != 0 {
		return Info{}, errors.New(lastErr())
	}
	return Info{
		SrcW: int(ci.src_w), SrcH: int(ci.src_h), OutW: int(ci.out_w), OutH: int(ci.out_h),
		Left: int(ci.left), Top: int(ci.top), Hardware: ci.hw != 0,
		Encoder: C.GoString(&ci.encoder[0]), Desktop: C.GoString(&ci.desktop[0]),
		GDI: ci.gdi != 0,
	}, nil
}

// Frame returns an encoded H.264 access unit (copied), or nil when nothing new.
func Frame(timeoutMs int) ([]byte, bool, error) {
	var p *C.uint8_t
	var l, k C.int
	r := C.nr_frame(C.int(timeoutMs), &p, &l, &k)
	switch {
	case r == 1:
		return C.GoBytes(unsafe.Pointer(p), l), k != 0, nil
	case r == 0:
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("%w: %s", ErrReopen, lastErr())
	}
}

func Close() { C.nr_close() }

// GrabTest grabs one frame of whatever is on screen right now (lock screen
// included, via the secure-desktop grabber thread) and describes it.
func GrabTest() string {
	buf := make([]byte, 512)
	C.nr_grab_test((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	return C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}

// DXGITest does the same through Desktop Duplication, on a thread of its own that
// is thrown away afterwards (it switches desktops).
func DXGITest() string {
	ch := make(chan string, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: Go retires the thread
		buf := make([]byte, 512)
		C.nr_dxgi_test((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
		ch <- C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
	}()
	return <-ch
}

// PlayMute makes fast capture deliver nothing, as on a PC whose monitor is off. Only for tests.
func PlaySync(m int) { C.nr_play_sync(C.int(m)) }

// PlaySpots turns the second look off (tests), and says how many spots it has caught since it was last asked.
func PlaySpots(off int) int { return int(C.nr_play_spots(C.int(off))) }

// Watch (tests) says why bars were let through in a part of the picture.
func Watch(l, t, r, b int) string {
	var out [400]C.char
	C.nr_watch(C.int(l), C.int(t), C.int(r), C.int(b), &out[0], 400)
	return C.GoString(&out[0])
}

// Region reads a part of the picture (BGRA), for the tests.
func Region(x, y, w, h int) []byte {
	b := make([]byte, w*h*4)
	if C.nr_region(C.int(x), C.int(y), C.int(w), C.int(h), (*C.uint8_t)(unsafe.Pointer(&b[0]))) != 0 {
		return nil
	}
	return b
}

// Look counts the dots in a part of the picture that aren't the color they should be, for the tests.
func Look(x, y, w, h, r, g, b, tol int) (n int, box [4]int, seen int) {
	var x0, y0, x1, y1, s C.int
	n = int(C.nr_look(C.int(x), C.int(y), C.int(w), C.int(h), C.int(r), C.int(g), C.int(b), C.int(tol), &x0, &y0, &x1, &y1, &s))
	return n, [4]int{int(x0), int(y0), int(x1), int(y1)}, int(s)
}

func PlayMute(on int) { C.nr_play_mute(C.int(on)) }

// Status says which capture method is in use and whether its picture is real.
func Status() string {
	buf := make([]byte, 256)
	C.nr_status((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	return C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}
func ForceKeyframe() { C.nr_force_key() }

// Kick says that a viewer does something, so the screen is about to change.
func Kick() { C.nr_kick() }

// Perf tells, since the last call: pictures Windows drew, picked up, encoded, and the milliseconds spent
// encoding, waiting for the next picture and copying it.
func Perf() (o [6]float64) {
	var c [6]C.double
	C.nr_perf(&c[0])
	for i := range o {
		o[i] = float64(c[i])
	}
	return
}

func SetBitrate(kbps int) { C.nr_set_bitrate(C.int(kbps)) }

// GetCursor returns the cursor position (top-left of the shape, monitor pixels) and,
// withShape, an exact-size copy of the RGBA shape.
func GetCursor(withShape bool) Cursor {
	var c C.nr_cursor
	cur := Cursor{}
	n := int(C.nr_get_cursor(&c, nil, 0))
	if withShape {
		// The shape can change between the size query and the copy; retry a few times.
		for i := 0; i < 3 && n > 0; i++ {
			buf := make([]byte, n)
			m := int(C.nr_get_cursor(&c, (*C.uint8_t)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
			if m == n {
				cur.RGBA = buf
				break
			}
			n = m
		}
	}
	cur.X, cur.Y, cur.Visible = int(c.x), int(c.y), int(c.visible)
	cur.Serial, cur.W, cur.H, cur.HotX, cur.HotY = int(c.shape_serial), int(c.w), int(c.h), int(c.hot_x), int(c.hot_y)
	return cur
}

func AudioOpen(kbps int) error {
	if r := C.nr_audio_open(C.int(kbps)); r != 0 {
		return fmt.Errorf("audio open failed (%d)", int(r))
	}
	return nil
}

// AudioRead returns one 10 ms Opus packet, nil on timeout, or how many packets of silence went by that needn't be sent.
func AudioRead(buf []byte, timeoutMs int) (pkt []byte, silent int, err error) {
	n := C.nr_audio_read((*C.uint8_t)(unsafe.Pointer(&buf[0])), C.int(len(buf)), C.int(timeoutMs))
	if n < -100 {
		return nil, int(-100 - n), nil
	}
	if n < 0 {
		return nil, 0, errors.New("audio device lost")
	}
	if n == 0 {
		return nil, 0, nil
	}
	return buf[:n], 0, nil
}

func AudioClose() { C.nr_audio_close() }

// Peek returns the primary screen averaged down to fit maxW x maxH, as RGBA pixels.
func Peek(maxW, maxH int) (pix []byte, w, h int, err error) {
	buf := make([]byte, maxW*maxH*4)
	var cw, ch C.int
	if r := C.nr_peek((*C.uchar)(unsafe.Pointer(&buf[0])), C.int(maxW), C.int(maxH), &cw, &ch); r != 0 {
		return nil, 0, 0, fmt.Errorf("couldn't read the screen (error %d)", int(r))
	}
	w, h = int(cw), int(ch)
	return buf[:w*h*4], w, h, nil
}

// TileSize is the side of one exact-pixel tile.
const TileSize = C.NR_TILE

// Tile is a part of the screen that is holding still, as untouched RGBA pixels.
type Tile struct {
	Idx, W, H int
	Pix       []byte // TileSize pixels per row
}

// SharpStale lists tiles handed out earlier that have changed since. Capture thread only.
func SharpStale() []int {
	var idx [1024]C.uint16_t
	n := int(C.nr_sharp_stale(&idx[0], C.int(len(idx))))
	out := make([]int, n)
	for i := range out {
		out[i] = int(idx[i])
	}
	return out
}

// SharpNext returns up to max tiles that have held still and weren't handed out yet.
func SharpNext(stillMs, max int) []Tile {
	const sz = TileSize * TileSize * 4
	var t [16]C.nr_tile
	buf := make([]byte, max*sz)
	n := int(C.nr_sharp_next(C.int(stillMs), C.int(max), &t[0], (*C.uint8_t)(unsafe.Pointer(&buf[0]))))
	out := make([]Tile, n)
	for i := range out {
		out[i] = Tile{int(t[i].idx), int(t[i].w), int(t[i].h), buf[i*sz : (i+1)*sz]}
	}
	return out
}

// SharpReset forgets what was handed out, so a new viewer gets every tile.
func SharpReset() { C.nr_sharp_reset() }

// GrabRect copies part of the desktop (virtual desktop pixels) as RGBA.
func GrabRect(x, y, w, h int) ([]byte, error) {
	buf := make([]byte, w*h*4)
	if r := C.nr_grab_rect(C.int(x), C.int(y), C.int(w), C.int(h), (*C.uint8_t)(unsafe.Pointer(&buf[0]))); r != 0 {
		return nil, fmt.Errorf("couldn't read the screen (error %d)", int(r))
	}
	return buf, nil
}

// Editing tells whether what was just clicked can be typed into. It can take most of a second.
func Editing(desk uintptr) bool { return C.nr_editing(unsafe.Pointer(desk)) == 1 }

// KeyOn tells whether a lock key (Caps Lock, Num Lock) is on.
func KeyOn(desk, vk uintptr) bool { return C.nr_key_on(unsafe.Pointer(desk), C.int(vk)) != 0 }
