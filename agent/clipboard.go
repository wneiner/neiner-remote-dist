//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"image/png"
	"log"
	"runtime"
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
	procDestroyWindow    = user32.NewProc("DestroyWindow")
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

// Clipboard syncs text, pictures and files both ways, on a thread of its own.
type Clipboard struct {
	set       chan clipItem
	OnLocal   func(s string, old bool) // old: it was there before anyone was watching
	OnPicture func(png []byte, w, h int, old bool)
	OnFiles   func(paths []string, old bool)
	active    func() bool
	rich      func() bool // someone is watching who can take pictures and files
	user      clipUser
	look      chan struct{}
}

func NewClipboard(active, rich func() bool, onLocal func(string, bool), onPicture func([]byte, int, int, bool), onFiles func([]string, bool)) *Clipboard {
	c := &Clipboard{set: make(chan clipItem, 4), OnLocal: onLocal, OnPicture: onPicture, OnFiles: onFiles, active: active, rich: rich, user: clipUser{seen: make(chan clipSeen)}, look: make(chan struct{}, 1)}
	go c.loop()
	return c
}

// Look: somebody came or went.
func (c *Clipboard) Look() {
	select {
	case c.look <- struct{}{}:
	default:
	}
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

// SetNow is Set, and says whether it is there.
func (c *Clipboard) SetNow(s string) bool {
	if len(s) > 4<<20 {
		s = s[:4<<20]
	}
	return c.do(clipItem{text: s, done: make(chan bool, 1)})
}

func (c *Clipboard) put(data map[uintptr][]byte) bool {
	return c.do(clipItem{data: data, done: make(chan bool, 1)})
}

func (c *Clipboard) do(it clipItem) bool {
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
	seq := clipSeq()
	own := seq // what we put there ourselves, and all before it, is old news
	last, lastOld, on, from := "", false, false, seq
	tell := func(s clipSeen) {
		old, key := int32(s.Seq-from) <= 0, ""
		switch {
		case s.Text != "":
			key = "t" + s.Text
		case s.Files != nil:
			key = "f" + strings.Join(s.Files, "\n")
		case s.pic != nil:
			h := sha256.Sum256(s.pic)
			key = "p" + string(h[:])
		default:
			return
		}
		// Many programs copy in two steps, and one is enough. But what was there before the session and is
		// copied again now is news.
		if key == last && (old || !lastOld) {
			return
		}
		last, lastOld = key, old
		switch key[0] {
		case 't':
			c.OnLocal(s.Text, old)
		case 'f':
			go c.OnFiles(s.Files, old)
		case 'p':
			go func() { // unpacking and packing a picture takes a moment
				if b, w, h := s.png(); b != nil {
					c.OnPicture(b, w, h, old)
				}
			}()
		}
	}
	tick := time.NewTicker(300 * time.Millisecond) // only runs while somebody is here
	for {
		select {
		case <-c.look:
			tick.Reset(300 * time.Millisecond)
		case it := <-c.set:
			ok := false
			if it.data != nil {
				if ok = c.writeData(it.data); ok {
					last = ""
				}
			} else if ok = c.write(it.text); ok {
				last, lastOld = "t"+it.text, false
			}
			if it.done != nil {
				it.done <- ok
			}
			if ok {
				seq = clipSeq()
				own = seq
			}
		case s := <-c.user.seen:
			if int32(s.Seq-own) > 0 {
				seq = s.Seq
				tell(s)
			}
		case <-tick.C:
			if !c.active() {
				c.user.stop()
				on = false
				tick.Stop()
				continue
			}
			if !on {
				on, from = true, clipSeq()
			}
			if c.user.running(seq, c.rich()) {
				continue // it looks for us
			}
			if s, ok := clipLook(&seq, c.rich()); ok {
				tell(s)
			}
		}
	}
}

// clipOwn opens the clipboard to put something on it, which takes a window. The window goes as soon as that is done:
// whoever copies something next has to tell the owner, and a window nobody reads messages for makes them wait 5 seconds.
func clipOwn() (done func(), ok bool) {
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("STATIC"))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neinerremote-clip"))), 0, 0, 0, 0, 0,
		^uintptr(2) /* HWND_MESSAGE = -3 */, 0, 0, 0)
	if !openClip(hwnd) {
		procDestroyWindow.Call(hwnd)
		return nil, false
	}
	procEmptyClipboard.Call()
	return func() { procCloseClipboard.Call(); procDestroyWindow.Call(hwnd) }, true
}

func clipSeq() uint32 {
	n, _, _ := procClipSeq.Call()
	return uint32(n)
}

// clipSeen is what somebody at the PC copied: a text, files or a picture.
type clipSeen struct {
	Seq   uint32   `json:"seq"`
	Text  string   `json:"text,omitempty"`
	Files []string `json:"files,omitempty"`
	pic   []byte
	isPNG bool
}

// clipLook reads the clipboard if it changed after *seq.
func clipLook(seq *uint32, rich bool) (s clipSeen, ok bool) {
	n := clipSeq()
	if n == *seq {
		return s, false
	}
	// A program puts things on the clipboard one by one. Look once it has finished, or the mark that says
	// "leave this alone" may still be missing.
	for i := 0; i < 20; i++ {
		time.Sleep(50 * time.Millisecond)
		m := clipSeq()
		if m == n {
			break
		}
		n = m
	}
	s.Seq = n
	if has(cfPrivate()) {
		*seq = n
		return s, false
	}
	if !openClip(0) {
		return s, false // somebody has it open for long: next time
	}
	defer procCloseClipboard.Call()
	*seq = n
	if s.Text = clipText(); s.Text != "" {
		return s, true
	}
	if !rich {
		return s, false
	}
	if has(cfHDrop) {
		b := globalBytes(cfHDrop, 4<<20)
		if s.Files = parseDropFiles(b); s.Files == nil {
			log.Printf("clipboard: files that can't be read (%d bytes)", len(b))
		}
		return s, s.Files != nil
	}
	if s.isPNG = has(cfPNG()); s.isPNG {
		s.pic = globalBytes(cfPNG(), maxClipPic)
	} else if has(cfDIB) {
		s.pic = globalBytes(cfDIB, maxPicPixels*4+4096)
	}
	return s, s.pic != nil
}

// png is the picture as it crosses the line, nil when it makes no sense or is too big.
func (s clipSeen) png() (b []byte, w, h int) {
	b = s.pic
	if !s.isPNG {
		img, err := decodeDIB(b)
		if err != nil {
			log.Printf("clipboard picture: %v (%d bytes)", err, len(b))
			return nil, 0, 0
		}
		var out bytes.Buffer
		if (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img) != nil {
			return nil, 0, 0
		}
		b = out.Bytes()
	}
	w, h, ok := pngInfo(b)
	if !ok || len(b) > maxClipPic {
		return nil, 0, 0
	}
	return b, w, h
}

func has(format uintptr) bool {
	r, _, _ := procHasClipFormat.Call(format)
	return r != 0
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

// clipText is the text on the open clipboard, "" when there is none.
func clipText() string {
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(h)
	size, _, _ := procGlobalSize.Call(h)
	return windows.UTF16ToString(unsafe.Slice((*uint16)(globalPtr(p)), min(int(size/2), 4<<20)))
}

func (c *Clipboard) write(s string) bool {
	// UTF16FromString rejects strings containing NUL; browsers can hand us those.
	s = strings.ReplaceAll(s, "\x00", "")
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return false
	}
	done, ok := clipOwn()
	if !ok {
		return false
	}
	defer done()
	return setGlobal(cfUnicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2))
}

func (c *Clipboard) writeData(data map[uintptr][]byte) bool {
	done, ok := clipOwn()
	if !ok {
		return false
	}
	defer done()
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
