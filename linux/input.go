//go:build linux

package main

import (
	"encoding/binary"
	"fmt"
	"log"
	"sync"
	"time"

	"neinerlinux/native"
)

// Injector turns the viewer's messages into a keyboard and a mouse of this machine. The kernel makes them, so they work
// in every desktop, at the sign-in screen and in the text console. The messages are those of agent/input.go.
type Injector struct {
	ch      chan func()
	mu      sync.Mutex
	x, y    int // where the viewer last put the pointer, 0..65535 over the screen
	mon     int
	err     string
	pressed map[int]bool
	buttons map[int]bool
}

func NewInjector() *Injector {
	in := &Injector{ch: make(chan func(), 512), pressed: map[int]bool{}, buttons: map[int]bool{}, x: 32768, y: 32768}
	in.open()
	go func() {
		t := time.NewTicker(20 * time.Second)
		for {
			select {
			case f := <-in.ch:
				f()
			case <-t.C:
				if in.status() != "" {
					in.open()
				}
			}
		}
	}()
	return in
}

func (in *Injector) open() {
	e := ""
	if n := native.InputOpen(); n != 0 {
		sh("modprobe", "uinput")
		if n = native.InputOpen(); n != 0 {
			e = fmt.Sprintf("no virtual keyboard (error %d)", n)
		}
	}
	in.mu.Lock()
	if e != in.err {
		log.Printf("input: %q", e)
	}
	in.err = e
	in.mu.Unlock()
}

func (in *Injector) status() string      { in.mu.Lock(); defer in.mu.Unlock(); return in.err }
func (in *Injector) Pointer() (int, int) { in.mu.Lock(); defer in.mu.Unlock(); return in.x, in.y }
func (in *Injector) SetScreen(n int)     { in.mu.Lock(); in.mon = n; in.mu.Unlock() }

// Wake lights up a screen that went dark.
func (in *Injector) Wake() {
	select {
	case in.ch <- func() { native.Rel(1, 0); native.Rel(-1, 0) }:
	default:
	}
}

// WakeUp does it for a screen a desktop switched off: some only listen to keys. Shift alone types nothing.
func (in *Injector) WakeUp(key bool) {
	select {
	case in.ch <- func() {
		native.Rel(9, 0)
		native.Rel(-9, 0)
		if key {
			native.Key(42, true)
			native.Key(42, false)
		}
	}:
	default:
	}
}

func (in *Injector) Handle(b []byte) {
	if len(b) == 0 {
		return
	}
	m := append([]byte(nil), b...)
	f := func() { in.handle(m) }
	select {
	case in.ch <- f:
		return
	default:
	}
	if b[0] == 1 || b[0] == 2 {
		return // one move less does no harm
	}
	select {
	case in.ch <- f:
	case <-time.After(3 * time.Second):
	}
}

func (in *Injector) move(x, y uint16) {
	in.mu.Lock()
	in.x, in.y = int(x), int(y)
	n := in.mon
	in.mu.Unlock()
	ax, ay := int(x), int(y)
	if ms := native.MonitorsCached(); len(ms) > 1 && n < len(ms) { // screens stand side by side unless someone arranged them otherwise
		left, all, high := 0, 0, 0
		for i, m := range ms {
			if i < n {
				left += m.W
			}
			all += m.W
			high = max(high, m.H)
		}
		ax, ay = (left*65536+int(x)*ms[n].W)/all, int(y)*ms[n].H/high
	}
	native.Abs(min(ax, 65535), min(ay, 65535))
}

var linButtons = [5]int{0x110, 0x112, 0x111, 0x113, 0x114}

func (in *Injector) key(c int, down bool) {
	if c == 0 {
		return
	}
	native.Key(c, down)
	in.pressed[c] = down
	if !down {
		delete(in.pressed, c)
	}
}

func (in *Injector) handle(b []byte) {
	le := binary.LittleEndian
	switch b[0] {
	case 1:
		if len(b) >= 5 {
			in.move(le.Uint16(b[1:]), le.Uint16(b[3:]))
		}
	case 2:
		if len(b) >= 5 {
			native.Rel(int(int16(le.Uint16(b[1:]))), int(int16(le.Uint16(b[3:]))))
		}
	case 3:
		if len(b) >= 4 && b[1] < 5 {
			if b[3] == 1 && len(b) >= 8 {
				in.move(le.Uint16(b[4:]), le.Uint16(b[6:]))
				time.Sleep(4 * time.Millisecond) // some desktops take a click before the move that came with it
			}
			c := linButtons[b[1]]
			native.Button(c, b[2] == 1)
			in.buttons[c] = b[2] == 1
		}
	case 4:
		if len(b) >= 5 {
			native.Wheel(int(int16(le.Uint16(b[1:]))), int(int16(le.Uint16(b[3:]))))
		}
	case 5:
		if len(b) >= 4 {
			in.key(linKey(le.Uint16(b[2:])), b[1] == 1)
		}
	case 6:
		in.text(string(b[1:]))
	case 7:
		for c := range in.pressed {
			native.Key(c, false)
		}
		for c, d := range in.buttons {
			if d {
				native.Button(c, false)
			}
		}
		in.pressed, in.buttons = map[int]bool{}, map[int]bool{}
	case 8:
		if len(b) >= 3 {
			bit, code := 2, 58
			if b[1] == 2 {
				bit, code = 1, 69
			}
			if l := native.Leds(); l >= 0 && (l&bit != 0) != (b[2] == 1) {
				native.Key(code, true)
				native.Key(code, false)
			}
		}
	}
}

// linKey: the first 88 keys have the same numbers in Linux as on the wire (PC scancodes).
func linKey(sc uint16) int {
	if sc < 0x59 && sc != 0x54 && sc != 0x55 {
		return int(sc)
	}
	return map[uint16]int{0xE01C: 96, 0xE01D: 97, 0xE035: 98, 0xE037: 99, 0x54: 99, 0xE038: 100, 0xE047: 102, 0xE048: 103, 0xE049: 104, 0xE04B: 105, 0xE04D: 106, 0xE04F: 107, 0xE050: 108, 0xE051: 109,
		0xE052: 110, 0xE053: 111, 0xE020: 113, 0xE02E: 114, 0xE030: 115, 0xE05E: 116, 0x45: 69, 0xE045: 69, 0xE046: 119, 0xE11D: 119, 0xE05B: 125, 0xE05C: 126, 0xE05D: 127, 0xE05F: 142,
		0xE022: 164, 0xE024: 166, 0xE010: 165, 0xE019: 163, 0x64: 183, 0x65: 184, 0x66: 185, 0x67: 186, 0x68: 187, 0x69: 188, 0x6A: 189, 0x6B: 190, 0x6C: 191, 0x6D: 192, 0x6E: 193, 0x76: 194, 0x73: 89, 0x7D: 124, 0x70: 93, 0x79: 92, 0x7B: 94}[sc]
}

var usKeys = func() map[rune][2]int {
	m := map[rune][2]int{' ': {57, 0}, '\n': {28, 0}, '\r': {28, 0}, '\t': {15, 0}}
	for _, r := range []struct {
		c          int
		low, shift string
	}{{2, "1234567890-=", "!@#$%^&*()_+"}, {16, "qwertyuiop[]", "QWERTYUIOP{}"}, {30, "asdfghjkl;'`", "ASDFGHJKL:\"~"}, {43, "\\zxcvbnm,./", "|ZXCVBNM<>?"}} {
		for i := range r.low {
			m[rune(r.low[i])], m[rune(r.shift[i])] = [2]int{r.c + i, 0}, [2]int{r.c + i, 1}
		}
	}
	return m
}()

// text types what isn't a key press: from a phone's keyboard or its suggestions.
func (in *Injector) text(s string) {
	tap := func(c int) { native.Key(c, true); native.Key(c, false) }
	for i, r := range []rune(s) {
		if i > 0 { // the kernel keeps 64 events for the desktop, about 12 characters. What comes on top while it is busy would be lost
			time.Sleep(6 * time.Millisecond)
		}
		if k, ok := usKeys[r]; ok {
			if k[1] == 1 {
				native.Key(42, true)
			}
			tap(k[0])
			if k[1] == 1 {
				native.Key(42, false)
			}
			if r == '\n' { // a new line starts something
				time.Sleep(25 * time.Millisecond)
			}
			continue
		}
		if onTextConsole() {
			continue // it couldn't show most of them anyway
		}
		native.Key(29, true) // Ctrl+Shift+U, the number and Enter: how Linux desktops take any character
		native.Key(42, true)
		tap(22)
		native.Key(42, false)
		native.Key(29, false)
		time.Sleep(15 * time.Millisecond)
		for _, d := range fmt.Sprintf("%x", r) {
			tap(usKeys[d][0])
		}
		tap(28)
		time.Sleep(15 * time.Millisecond)
	}
}
