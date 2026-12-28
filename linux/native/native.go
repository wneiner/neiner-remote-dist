//go:build linux

// Package native is the part that talks to the kernel and the video encoder. Screen and encoder belong to one goroutine.
package native

/*
#cgo CFLAGS: -O3
#cgo CXXFLAGS: -O3 -std=c++17 -I${SRCDIR}/../third_party
#cgo LDFLAGS: ${SRCDIR}/../third_party/libopenh264.a -lstdc++ -lm -lpthread
#include "screen.h"
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"sync"
	"time"
	"unsafe"
)

type Monitor struct {
	I    int    `json:"i"`
	W    int    `json:"w"`
	H    int    `json:"h"`
	Name string `json:"name"`
}

// Monitors lists the screens. While they are switched off it is the list from before.
func Monitors() []Monitor {
	var m [16]C.nr_mon
	n := int(C.nr_monitors(&m[0], 16))
	last.Lock()
	defer last.Unlock()
	if n < 0 {
		if last.m == nil {
			return []Monitor{{0, 1024, 768, "Screen"}}
		}
		return last.m
	}
	out := make([]Monitor, n)
	for i := range out {
		out[i] = Monitor{i, int(m[i].w), int(m[i].h), C.GoString(&m[i].name[0])}
	}
	last.m = out
	return out
}

var last struct {
	sync.Mutex
	m []Monitor
}

// ErrAsleep: a desktop switched the screen off to save power. A key press brings it back.
var ErrAsleep = errors.New("the screen is asleep")

func lastErr() error { return errors.New(C.GoString(C.nr_error())) }

func Open(n int) error {
	switch C.nr_open(C.int(n)) {
	case 0:
		return nil
	case -3:
		return ErrAsleep
	}
	return lastErr()
}
func Close()      { C.nr_close() }
func How() string { return C.GoString(C.nr_how()) }

type Info struct {
	W, H                   int
	CurW, CurH, CurX, CurY int
	HotX, HotY             int
	CurID                  uint32
	Text                   bool
}

var ErrSize = errors.New("the screen has another size now")

func Grab() (Info, bool, error) {
	var in C.nr_info
	r := C.nr_grab(&in)
	i := Info{W: int(in.w), H: int(in.h), CurW: int(in.curW), CurH: int(in.curH), CurX: int(in.curX), CurY: int(in.curY),
		HotX: int(int16(in.curHot & 0xffff)), HotY: int(int16(in.curHot >> 16)), CurID: uint32(in.curId), Text: in.text != 0}
	switch r {
	case -2:
		return i, false, ErrSize
	case -3:
		return i, false, ErrAsleep
	case -1:
		return i, false, lastErr()
	}
	return i, r == 1, nil
}

func Cursor(w, h int) []byte {
	if w <= 0 || h <= 0 {
		return nil
	}
	b := make([]byte, w*h*4)
	if int(C.nr_cursor((*C.uint8_t)(&b[0]), C.int(len(b)))) != len(b) {
		return nil
	}
	return b
}

func Peek(w, h int) []byte {
	b := make([]byte, w*h*3)
	if C.nr_peek((*C.uint8_t)(&b[0]), C.int(w), C.int(h)) == 0 {
		return nil
	}
	return b
}

func EncOpen(w, h, ow, oh, fps, kbps, threads int) error {
	if r := C.nr_enc_open(C.int(w), C.int(h), C.int(ow), C.int(oh), C.int(fps), C.int(kbps), C.int(threads)); r != 0 {
		return errors.New("the video encoder didn't start")
	}
	return nil
}
func EncClose()        { C.nr_enc_close() }
func EncBitrate(k int) { C.nr_enc_bitrate(C.int(k)) }

func Encode(key bool) ([]byte, bool, error) {
	var p *C.uint8_t
	var k, f C.int
	if key {
		f = 1
	}
	n := int(C.nr_enc_frame(f, &p, &k))
	if n < 0 {
		return nil, false, errors.New("the video encoder failed")
	}
	return C.GoBytes(unsafe.Pointer(p), C.int(n)), k != 0, nil
}

func InputOpen() int       { return int(C.nr_input_open()) }
func InputClose()          { C.nr_input_close() }
func Key(c int, d bool)    { C.nr_key(C.int(c), b2i(d)) }
func Button(c int, d bool) { C.nr_button(C.int(c), b2i(d)) }
func Abs(x, y int)         { C.nr_abs(C.int(x), C.int(y)) }
func Rel(x, y int)         { C.nr_rel(C.int(x), C.int(y)) }
func Wheel(dy, dx int)     { C.nr_wheel(C.int(dy), C.int(dx)) }
func Leds() int            { return int(C.nr_leds()) }

func b2i(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

var cached struct {
	sync.Mutex
	at time.Time
	m  []Monitor
}

// MonitorsCached is for the mouse, which asks hundreds of times a second.
func MonitorsCached() []Monitor {
	cached.Lock()
	defer cached.Unlock()
	if time.Since(cached.at) > 3*time.Second {
		cached.m, cached.at = Monitors(), time.Now()
	}
	return cached.m
}
