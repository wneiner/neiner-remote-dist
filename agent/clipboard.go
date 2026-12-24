//go:build windows

package main

import (
	"bytes"
	"image/png"
	"log"
	"runtime"
	"strconv"
	"strings"
	"sync"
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
	procHasClipFormat    = user32.NewProc("IsClipboardFormatAvailable")
	procRegClipFormat    = user32.NewProc("RegisterClipboardFormatW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalSize       = kernel32.NewProc("GlobalSize")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDrop       = 15
	maxClipPic    = 48 << 20 // bytes of a picture as it crosses the line
)

var (
	cfPNG  = sync.OnceValue(func() uintptr { return clipFormat("PNG") }) // what browsers and Office use, keeps see-through parts
	cfDrop = sync.OnceValue(func() uintptr { return clipFormat("Preferred DropEffect") })
	// Password managers mark what they copy with this, so nothing keeps it. Neither do we send it anywhere.
	cfPrivate = sync.OnceValue(func() uintptr { return clipFormat("ExcludeClipboardContentFromMonitorProcessing") })
)

func clipFormat(name string) uintptr {
	r, _, _ := procRegClipFormat.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(name))))
	return r
}

// clipItem is one thing to put on the clipboard: a text, or anything else as Windows wants it.
type clipItem struct {
	text string
	data map[uintptr][]byte
	done chan bool
}

// Clipboard syncs text, pictures and files both ways. It owns a message-only window on its own
// thread (SetClipboardData needs an owner window).
type Clipboard struct {
	set       chan clipItem
	OnLocal   func(string)
	OnPicture func(png []byte, w, h int)
	OnFiles   func(paths []string)
	active    func() bool
	rich      func() bool // someone is watching who can take pictures and files
}

func NewClipboard(active, rich func() bool, onLocal func(string), onPicture func([]byte, int, int), onFiles func([]string)) *Clipboard {
	c := &Clipboard{set: make(chan clipItem, 4), OnLocal: onLocal, OnPicture: onPicture, OnFiles: onFiles, active: active, rich: rich}
	go c.loop()
	return c
}

func (c *Clipboard) Set(s string) {
	if len(s) > 4<<20 { // clamp before it reaches GlobalAlloc; matches the read clamp
		s = s[:4<<20]
	}
	select {
	case c.set <- clipItem{text: s}:
	default:
	}
}

func (c *Clipboard) put(data map[uintptr][]byte) bool {
	it := clipItem{data: data, done: make(chan bool, 1)}
	select {
	case c.set <- it:
	case <-time.After(3 * time.Second):
		return false
	}
	select {
	case ok := <-it.done:
		return ok
	case <-time.After(5 * time.Second):
		return false
	}
}

// SetPicture takes a PNG and offers it in the two ways programs ask for.
func (c *Clipboard) SetPicture(b []byte) bool {
	if _, _, ok := pngInfo(b); !ok {
		return false
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return false
	}
	return c.put(map[uintptr][]byte{cfPNG(): b, cfDIB: encodeDIB(img)})
}

// SetFiles puts files on the clipboard as if they had been copied in Explorer.
func (c *Clipboard) SetFiles(paths []string) bool {
	return c.put(map[uintptr][]byte{cfHDrop: dropFiles(paths), cfDrop(): {1, 0, 0, 0}}) // a copy, not a move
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
		case it := <-c.set:
			ok := false
			if it.data != nil {
				if ok = c.writeData(hwnd, it.data); ok {
					last = ""
				}
				it.done <- ok
			} else if ok = c.write(hwnd, it.text); ok {
				last = it.text
			}
			if ok {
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
			// A program puts things on the clipboard one by one. Look once it has finished, or the mark that says
			// "leave this alone" may still be missing.
			for i := 0; i < 20; i++ {
				time.Sleep(60 * time.Millisecond)
				m, _, _ := procClipSeq.Call()
				if m == n {
					break
				}
				n = m
			}
			seq = n
			log.Printf("clipdebug: seq %d private %v (%d) files %v dib %v text %v rich %v offered %s", n, has(cfPrivate()), cfPrivate(), has(cfHDrop), has(cfDIB), has(cfUnicodeText), c.rich(), clipdebug(hwnd))
			if has(cfPrivate()) {
				continue
			}
			if s, ok := c.read(hwnd); ok && s != "" {
				if s != last {
					last = s
					c.OnLocal(s)
				}
				continue
			}
			if c.rich() {
				last = ""
				c.readRich(hwnd)
			}
		}
	}
}

func has(format uintptr) bool {
	r, _, _ := procHasClipFormat.Call(format)
	return r != 0
}

// readRich looks for files or a picture. Unpacking and packing a picture takes a moment, so that happens on the side.
func (c *Clipboard) readRich(hwnd uintptr) {
	files, pic := has(cfHDrop), has(cfPNG())
	if !files && !pic && !has(cfDIB) || !openClip(hwnd) {
		return
	}
	var b []byte
	switch {
	case files:
		b = globalBytes(cfHDrop, 4<<20)
	case pic:
		b = globalBytes(cfPNG(), maxClipPic)
	default:
		b = globalBytes(cfDIB, maxPicPixels*4+4096)
	}
	procCloseClipboard.Call()
	if files {
		if l := parseDropFiles(b); len(l) > 0 {
			go c.OnFiles(l)
		} else {
			log.Printf("clipboard: files that can't be read (%d bytes)", len(b))
		}
		return
	}
	go func() {
		if !pic {
			img, err := decodeDIB(b)
			if err != nil {
				log.Printf("clipboard picture: %v (%d bytes)", err, len(b))
				return
			}
			var out bytes.Buffer
			if (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img) != nil {
				return
			}
			b = out.Bytes()
		}
		if w, h, ok := pngInfo(b); ok && len(b) <= maxClipPic {
			c.OnPicture(b, w, h)
		}
	}()
}

// globalBytes copies one format off the open clipboard, nil when there is none or it is bigger than most.
func globalBytes(format uintptr, most int) []byte {
	h, _, _ := procGetClipboardData.Call(format)
	if h == 0 {
		return nil
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return nil
	}
	defer procGlobalUnlock.Call(h)
	n, _, _ := procGlobalSize.Call(h)
	if n == 0 || int(n) > most {
		return nil
	}
	return append([]byte(nil), unsafe.Slice((*byte)(globalPtr(p)), int(n))...)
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
	return setGlobal(cfUnicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2))
}

func (c *Clipboard) writeData(hwnd uintptr, data map[uintptr][]byte) bool {
	if !openClip(hwnd) {
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	ok := true
	for f, b := range data {
		ok = f != 0 && setGlobal(f, b) && ok
	}
	return ok
}

// setGlobal hands a copy of b to the open clipboard.
func setGlobal(format uintptr, b []byte) bool {
	h, _, _ := procGlobalAlloc.Call(0x0002 /*GMEM_MOVEABLE*/, uintptr(len(b)))
	if h == 0 {
		return false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return false
	}
	copy(unsafe.Slice((*byte)(globalPtr(p)), len(b)), b)
	procGlobalUnlock.Call(h)
	// On success the clipboard owns h; on failure we still own it and must free it.
	if r, _, _ := procSetClipboardData.Call(format, h); r != 0 {
		return true
	}
	procGlobalFree.Call(h)
	return false
}

func clipdebug(hwnd uintptr) string {
	var l []string
	if !openClip(hwnd) {
		return "can't open"
	}
	defer procCloseClipboard.Call()
	enum, name := user32.NewProc("EnumClipboardFormats"), user32.NewProc("GetClipboardFormatNameW")
	for f, _, _ := enum.Call(0); f != 0; f, _, _ = enum.Call(f) {
		var b [80]uint16
		n, _, _ := name.Call(f, uintptr(unsafe.Pointer(&b[0])), 80)
		l = append(l, windows.UTF16ToString(b[:n])+"="+strconv.Itoa(int(f)))
	}
	return strings.Join(l, ", ")
}
