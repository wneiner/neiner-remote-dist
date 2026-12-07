//go:build windows

package main

import (
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procGetClipboardData = user32.NewProc("GetClipboardData")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procClipSeq          = user32.NewProc("GetClipboardSequenceNumber")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalSize       = kernel32.NewProc("GlobalSize")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
)

const cfUnicodeText = 13

// Clipboard syncs text both ways. It owns a message-only window on its own
// thread (SetClipboardData needs an owner window).
type Clipboard struct {
	set     chan string
	OnLocal func(string)
	active  func() bool
}

func NewClipboard(active func() bool, onLocal func(string)) *Clipboard {
	c := &Clipboard{set: make(chan string, 4), OnLocal: onLocal, active: active}
	go c.loop()
	return c
}

func (c *Clipboard) Set(s string) {
	if len(s) > 4<<20 { // clamp before it reaches GlobalAlloc; matches the read clamp
		s = s[:4<<20]
	}
	select {
	case c.set <- s:
	default:
	}
}

func (c *Clipboard) loop() {
	runtime.LockOSThread()
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("STATIC"))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neinerremote-clip"))), 0, 0, 0, 0, 0,
		^uintptr(2) /* HWND_MESSAGE = -3 */, 0, 0, 0)
	seq, _, _ := procClipSeq.Call()
	last := ""
	tick := time.NewTicker(600 * time.Millisecond)
	for {
		select {
		case s := <-c.set:
			if c.write(hwnd, s) {
				last = s
				seq, _, _ = procClipSeq.Call()
			}
		case <-tick.C:
			if !c.active() {
				continue
			}
			n, _, _ := procClipSeq.Call()
			if n == seq {
				continue
			}
			seq = n
			if s, ok := c.read(hwnd); ok && s != last && s != "" {
				last = s
				c.OnLocal(s)
			}
		}
	}
}

// globalPtr converts a GlobalLock address (memory outside the Go heap) to a pointer.
func globalPtr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func openClip(hwnd uintptr) bool {
	for i := 0; i < 10; i++ {
		if r, _, _ := procOpenClipboard.Call(hwnd); r != 0 {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func (c *Clipboard) read(hwnd uintptr) (string, bool) {
	if !openClip(hwnd) {
		return "", false
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(h)
	size, _, _ := procGlobalSize.Call(h)
	n := int(size / 2)
	if n > 4<<20 {
		n = 4 << 20
	}
	u := unsafe.Slice((*uint16)(globalPtr(p)), n)
	return windows.UTF16ToString(u), true
}

func (c *Clipboard) write(hwnd uintptr, s string) bool {
	// UTF16FromString rejects strings containing NUL; browsers can hand us those.
	s = strings.ReplaceAll(s, "\x00", "")
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return false
	}
	if !openClip(hwnd) {
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	h, _, _ := procGlobalAlloc.Call(0x0002 /*GMEM_MOVEABLE*/, uintptr(len(u)*2))
	if h == 0 {
		return false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return false
	}
	copy(unsafe.Slice((*uint16)(globalPtr(p)), len(u)), u)
	procGlobalUnlock.Call(h)
	// On success the clipboard owns h; on failure we still own it and must free it.
	if r, _, _ := procSetClipboardData.Call(cfUnicodeText, h); r != 0 {
		return true
	}
	procGlobalFree.Call(h)
	return false
}
