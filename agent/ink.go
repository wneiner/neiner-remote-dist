//go:build windows

package main

// Drawing on the person's screen: "click this one". Strokes from the viewer show up on a
// see-through window that clicks pass straight through, and fade out by themselves.

import (
	"log"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSetLayeredAttr = user32.NewProc("SetLayeredWindowAttributes")
	procPolyline       = gdi32.NewProc("Polyline")
)

const (
	inkKeep  = 6 * time.Second
	inkKey   = 0x00010203 // the one color that is see-through
	inkMsg   = wmApp + 60
	inkMax   = 400 // strokes at once
	inkMaxPt = 4000
)

type inkStroke struct {
	color uint32
	pts   []winPoint // relative to the window
	at    time.Time
}

type Ink struct {
	mu      sync.Mutex
	hwnd    uintptr
	mon     monRect
	placed  monRect
	order   []int
	strokes map[int]*inkStroke
	shown   bool
	dpi     int
}

var theInk *Ink

func NewInk() *Ink {
	k := &Ink{strokes: map[int]*inkStroke{}, dpi: 96}
	theInk = k
	go k.loop()
	return k
}

// Add puts more points on a stroke. pts are x, y pairs, 0..65535 over the monitor.
func (k *Ink) Add(id int, color uint32, pts []int, mon monRect) {
	if k == nil || len(pts) < 2 || mon.W <= 0 || mon.H <= 0 {
		return
	}
	k.mu.Lock()
	k.mon = mon
	s := k.strokes[id]
	if s == nil {
		if len(k.order) >= inkMax {
			k.mu.Unlock()
			return
		}
		s = &inkStroke{color: color>>16&255 | color&0xff00 | color&255<<16} // RGB -> COLORREF
		if s.color == inkKey {
			s.color++
		}
		k.strokes[id] = s
		k.order = append(k.order, id)
	}
	for i := 0; i+1 < len(pts) && len(s.pts) < inkMaxPt; i += 2 {
		x, y := min(max(pts[i], 0), 65535), min(max(pts[i+1], 0), 65535)
		s.pts = append(s.pts, winPoint{int32(x * mon.W / 65536), int32(y * mon.H / 65536)})
	}
	s.at = time.Now()
	h := k.hwnd
	k.mu.Unlock()
	if h != 0 {
		procPostMessageW.Call(h, inkMsg, 0, 0)
	}
}

func (k *Ink) loop() {
	runtime.LockOSThread()
	if d, _, _ := procOpenDesktopW.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Default"))), 0, 0, 0x10000000); d != 0 {
		if r, _, _ := procSetThreadDesktop.Call(d); r == 0 {
			procCloseDesktop.Call(d)
		}
	}
	if r, _, _ := procGetDpiForSystem.Call(); r != 0 {
		k.dpi = int(r)
	}
	hinst, _, _ := procGetModuleHandleW.Call(0)
	cls := windows.StringToUTF16Ptr("NeinerRemoteInk")
	brush, _, _ := procCreateSolidBrush.Call(inkKey)
	wc := wndClassEx{WndProc: windows.NewCallback(inkProc), Instance: hinst, ClassName: cls, Background: brush}
	wc.Size = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, err := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|0x00080000|0x00000020, /* layered, clicks pass through */
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neiner//remote"))), wsPopup, 0, 0, 10, 10, 0, 0, hinst, 0)
	if hwnd == 0 {
		log.Printf("ink: CreateWindowEx: %v", err)
		return
	}
	procSetLayeredAttr.Call(hwnd, inkKey, 0, 1 /*LWA_COLORKEY*/)
	k.mu.Lock()
	k.hwnd = hwnd
	k.mu.Unlock()
	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// refresh shows new points. Points only ever add to the picture, so nothing is erased first.
func (k *Ink) refresh(hwnd uintptr) {
	k.mu.Lock()
	mon, moved, first := k.mon, k.placed != k.mon, !k.shown
	k.placed, k.shown = k.mon, true
	k.mu.Unlock()
	if moved || first {
		procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(mon.X), uintptr(mon.Y), uintptr(mon.W), uintptr(mon.H), swpNoActivate|swpShowWindow)
	}
	procInvalidateRect.Call(hwnd, 0, 0)
	procSetTimer.Call(hwnd, 1, 250, 0) // runs as long as something is drawn there
}

// expire removes strokes whose time is up and hides the window when none are left.
func (k *Ink) expire(hwnd uintptr) {
	k.mu.Lock()
	if !k.shown {
		k.mu.Unlock()
		return
	}
	keep := k.order[:0]
	gone := false
	for _, id := range k.order {
		if time.Since(k.strokes[id].at) > inkKeep {
			delete(k.strokes, id)
			gone = true
		} else {
			keep = append(keep, id)
		}
	}
	k.order = keep
	empty := len(keep) == 0
	k.shown = !empty
	k.mu.Unlock()
	if gone {
		procInvalidateRect.Call(hwnd, 0, 1)
	}
	if empty {
		procShowWindow.Call(hwnd, swHide)
		procKillTimer.Call(hwnd, 1)
	}
}

func (k *Ink) paint(hwnd uintptr) {
	var ps paintStruct
	dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, id := range k.order {
		s := k.strokes[id]
		pts := s.pts
		if len(pts) == 1 {
			pts = []winPoint{pts[0], {pts[0].X + 1, pts[0].Y}}
		}
		// a dark edge keeps the line visible on any background
		for _, pass := range [2]struct {
			w int
			c uint32
		}{{9, 0x00202020}, {5, s.color}} {
			pen, _, _ := procCreatePen.Call(0, uintptr(pass.w*k.dpi/96), uintptr(pass.c))
			old, _, _ := procSelectObject.Call(dc, pen)
			procPolyline.Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
			procSelectObject.Call(dc, old)
			procDeleteObject.Call(pen)
		}
	}
}

func inkProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	if k := theInk; k != nil {
		switch msg {
		case inkMsg:
			k.refresh(hwnd)
			return 0
		case wmTimer:
			k.expire(hwnd)
			return 0
		case wmPaint:
			k.paint(hwnd)
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}
