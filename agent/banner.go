//go:build windows

package main

import (
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The banner is a small always-on-top strip at the top of the user's screen, shown while
// somebody is connected: "<helper> is connected to this PC  [Disconnect]". It is excluded from
// screen capture so the viewer never sees it, and what they can't see must not be in their way:
// their clicks go straight through it (LetThrough), only the person at the PC can press it or drag
// it somewhere else. The same thread keeps the PC awake while viewers are connected.

var (
	gdi32                    = windows.NewLazySystemDLL("gdi32.dll")
	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procPostMessageW         = user32.NewProc("PostMessageW")
	procShowWindow           = user32.NewProc("ShowWindow")
	procSetWindowPos         = user32.NewProc("SetWindowPos")
	procInvalidateRect       = user32.NewProc("InvalidateRect")
	procBeginPaint           = user32.NewProc("BeginPaint")
	procEndPaint             = user32.NewProc("EndPaint")
	procFillRect             = user32.NewProc("FillRect")
	procDrawTextW            = user32.NewProc("DrawTextW")
	procGetClientRect        = user32.NewProc("GetClientRect")
	procSetTimer             = user32.NewProc("SetTimer")
	procGetDC                = user32.NewProc("GetDC")
	procReleaseDC            = user32.NewProc("ReleaseDC")
	procLoadCursorW          = user32.NewProc("LoadCursorW")
	procSetCursor            = user32.NewProc("SetCursor")
	procGetCursorPos         = user32.NewProc("GetCursorPos")
	procScreenToClient       = user32.NewProc("ScreenToClient")
	procSetWindowRgn         = user32.NewProc("SetWindowRgn")
	procGetDpiForSystem      = user32.NewProc("GetDpiForSystem")
	procGetWindowLongPtrW    = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW    = user32.NewProc("SetWindowLongPtrW")
	procGetWindowRect        = user32.NewProc("GetWindowRect")
	procSendMessageTimeoutW  = user32.NewProc("SendMessageTimeoutW")
	procKillTimer            = user32.NewProc("KillTimer")
	procSetDisplayAffinity   = user32.NewProc("SetWindowDisplayAffinity")
	procMessageBeep          = user32.NewProc("MessageBeep")
	procOpenDesktopW         = user32.NewProc("OpenDesktopW")
	procSystemParamsInfo     = user32.NewProc("SystemParametersInfoW")
	procCreateFontW          = gdi32.NewProc("CreateFontW")
	procCreateSolidBrush     = gdi32.NewProc("CreateSolidBrush")
	procCreatePen            = gdi32.NewProc("CreatePen")
	procSelectObject         = gdi32.NewProc("SelectObject")
	procDeleteObject         = gdi32.NewProc("DeleteObject")
	procSetTextColor         = gdi32.NewProc("SetTextColor")
	procSetBkMode            = gdi32.NewProc("SetBkMode")
	procRoundRect            = gdi32.NewProc("RoundRect")
	procCreateRoundRectRgn   = gdi32.NewProc("CreateRoundRectRgn")
	procGetTextExtentPoint32 = gdi32.NewProc("GetTextExtentPoint32W")
	procSetThreadExecState   = kernel32.NewProc("SetThreadExecutionState")
	procGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmDestroy       = 0x0002
	wmPaint         = 0x000F
	wmEraseBkgnd    = 0x0014
	wmSetCursor     = 0x0020
	wmMouseActivate = 0x0021
	wmTimer         = 0x0113
	wmLButtonDown   = 0x0201
	wmDisplayChange = 0x007E
	wmNcHitTest     = 0x0084
	wmExitSizeMove  = 0x0232
	wmDpiChanged    = 0x02E0
	wmSettingChange = 0x001A
	wmApp           = 0x8000

	wsPopup          = 0x80000000
	wsExTopmost      = 0x00000008
	wsExTransparent  = 0x00000020 // with wsExLayered: the mouse goes through to whatever is below
	wsExLayered      = 0x00080000
	wsExToolWindow   = 0x00000080
	wsExNoActivate   = 0x08000000
	swHide           = 0
	swShowNoActive   = 4
	swpNoActivate    = 0x0010
	swpShowWindow    = 0x0040
	maNoActivate     = 3
	esContinuous     = 0x80000000
	esSystemReq      = 0x00000001
	esDisplayReq     = 0x00000002
	wdaExcludeCapt   = 0x11
	dtCenter         = 0x0001
	dtVCenter        = 0x0004
	dtSingleLine     = 0x0020
	dtNoPrefix       = 0x0800
	dtEndEllipsis    = 0x8000
	idcArrow         = 32512
	idcHand          = 32649
	spiGetWorkArea   = 0x0030
	colBackground    = 0x001c1714 // #14171c as COLORREF (0x00BBGGRR)
	colText          = 0x00eeeae7 // #e7eaee
	colAccent        = 0x00a0e04d // #4de0a0
	colButtonText    = 0x001c1714
	hwndTopmost      = ^uintptr(0) // (HWND)-1
	bannerUpdateMsg  = wmApp + 1
	bannerThroughMsg = wmApp + 2
	bannerThroughFor = 700 * time.Millisecond
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winRect struct{ Left, Top, Right, Bottom int32 }

type winPoint struct{ X, Y int32 }

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
	Private uint32
}

type paintStruct struct {
	Hdc       uintptr
	Erase     int32
	RcPaint   winRect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type Banner struct {
	mu           sync.Mutex
	helper       string
	viewers      int
	shown        bool
	hwnd         uintptr
	font         uintptr
	dpi          int
	btn          winRect // client coords of the Disconnect button
	rgnW, rgnH   int32   // size the current window region was built for
	onDisconnect func()

	through      atomic.Bool  // the mouse goes through it right now
	throughUntil atomic.Int64 // unix nanoseconds
	moved        bool         // the person dragged it, to at
	at           winPoint
}

var theBanner *Banner // the window procedure has no context pointer; there is only one banner

// NewBanner starts the banner thread. onDisconnect runs on its own goroutine.
func NewBanner(helper string, onDisconnect func()) *Banner {
	b := &Banner{helper: helper, onDisconnect: onDisconnect, dpi: 96}
	theBanner = b
	ready := make(chan struct{})
	go b.loop(ready)
	<-ready
	return b
}

// SetViewers shows/hides the banner. Safe from any goroutine.
func (b *Banner) SetViewers(n int) {
	b.mu.Lock()
	b.viewers = n
	h := b.hwnd
	b.mu.Unlock()
	if h != 0 {
		procPostMessageW.Call(h, bannerUpdateMsg, 0, 0)
	}
}

// LetThrough is told where the viewer's mouse is about to act, in screen pixels. If the banner is
// there, it steps aside for a moment, before the click is sent.
func (b *Banner) LetThrough(x, y int32) {
	if b == nil {
		return
	}
	b.mu.Lock()
	h, shown := b.hwnd, b.shown
	b.mu.Unlock()
	if h == 0 || !shown {
		return
	}
	var r winRect
	if ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 || x < r.Left || x >= r.Right || y < r.Top || y >= r.Bottom {
		return
	}
	b.throughUntil.Store(time.Now().Add(bannerThroughFor).UnixNano())
	if !b.through.Load() {
		procSendMessageTimeoutW.Call(h, bannerThroughMsg, 0, 0, 2 /*SMTO_ABORTIFHUNG*/, 200, 0)
	}
}

// setThrough runs on the banner's own thread.
func (b *Banner) setThrough(on bool) {
	const exStyle = ^uintptr(19) // GWL_EXSTYLE, -20
	ex, _, _ := procGetWindowLongPtrW.Call(b.hwnd, exStyle)
	if on {
		ex |= wsExTransparent
		procSetTimer.Call(b.hwnd, 2, 150, 0)
	} else {
		ex &^= wsExTransparent
		procKillTimer.Call(b.hwnd, 2)
	}
	procSetWindowLongPtrW.Call(b.hwnd, exStyle, ex)
	b.through.Store(on)
}

func (b *Banner) loop(ready chan struct{}) {
	runtime.LockOSThread() // window + message loop + execution state all belong to this thread
	// Make sure the window lands on the user's normal desktop, not the secure one.
	if d, _, _ := procOpenDesktopW.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Default"))), 0, 0, 0x10000000); d != 0 {
		if r, _, _ := procSetThreadDesktop.Call(d); r == 0 {
			procCloseDesktop.Call(d)
		}
	}
	if r, _, _ := procGetDpiForSystem.Call(); r != 0 {
		b.dpi = int(r)
	}
	hinst, _, _ := procGetModuleHandleW.Call(0)
	cls := windows.StringToUTF16Ptr("NeinerRemoteBanner")
	arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassEx{WndProc: windows.NewCallback(bannerProc), Instance: hinst, ClassName: cls, Cursor: arrow}
	wc.Size = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, err := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered,
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neiner//remote"))),
		wsPopup, 0, 0, 10, 10, 0, 0, hinst, 0)
	if hwnd == 0 {
		log.Printf("banner: CreateWindowEx: %v", err)
		ready <- struct{}{}
		b.messageLoopless()
		return
	}
	procSetLayeredAttr.Call(hwnd, 0, 255, 2 /*LWA_ALPHA*/)
	if r, _, e := procSetDisplayAffinity.Call(hwnd, wdaExcludeCapt); r == 0 {
		log.Printf("banner: SetWindowDisplayAffinity: %v (banner may be visible to the viewer)", e)
	}
	b.mu.Lock()
	b.hwnd = hwnd
	b.mu.Unlock()
	b.makeFont()
	ready <- struct{}{}

	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// messageLoopless keeps the wake lock working when the window could not be created.
func (b *Banner) messageLoopless() {
	for {
		b.mu.Lock()
		n := b.viewers
		b.mu.Unlock()
		keepAwake(n > 0)
		time.Sleep(2 * time.Second)
	}
}

func keepAwake(on bool) {
	if on {
		procSetThreadExecState.Call(esContinuous | esSystemReq | esDisplayReq)
	} else {
		procSetThreadExecState.Call(esContinuous)
	}
}

func (b *Banner) scale(v int) int32 { return int32(v * b.dpi / 96) }

func (b *Banner) makeFont() {
	if b.font != 0 {
		procDeleteObject.Call(b.font)
	}
	b.font, _, _ = procCreateFontW.Call(uintptr(-b.scale(15)), 0, 0, 0, 600, 0, 0, 0, 1 /*DEFAULT_CHARSET*/, 0, 0,
		5 /*CLEARTYPE_QUALITY*/, 0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Segoe UI"))))
}

func (b *Banner) text() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.helper + " is connected to this PC"
}

func textWidth(font uintptr, s string) int32 {
	dc, _, _ := procGetDC.Call(0)
	if dc == 0 {
		return int32(len(s) * 8)
	}
	defer procReleaseDC.Call(0, dc)
	old, _, _ := procSelectObject.Call(dc, font)
	defer procSelectObject.Call(dc, old)
	u, _ := windows.UTF16FromString(s)
	var sz struct{ CX, CY int32 }
	if len(u) > 1 {
		procGetTextExtentPoint32.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	}
	return sz.CX
}

// layout sizes and places the window at the top center of the primary monitor's work area.
func (b *Banner) layout() {
	pad, gap, h := b.scale(16), b.scale(14), b.scale(44)
	btnW := textWidth(b.font, "Disconnect") + b.scale(28)
	w := pad + textWidth(b.font, b.text()) + gap + btnW + b.scale(6)
	var wa winRect
	procSystemParamsInfo.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	if wa.Right <= wa.Left {
		wa = winRect{0, 0, metric(0), metric(1)}
	}
	if maxW := wa.Right - wa.Left - b.scale(20); w > maxW {
		w = maxW
	}
	x := wa.Left + (wa.Right-wa.Left-w)/2
	y := wa.Top + b.scale(8)
	if b.moved { // where the person put it, as long as that is still on a screen
		vx, vy, vw, vh := metric(76), metric(77), metric(78), metric(79)
		x, y = max(vx, min(b.at.X, vx+vw-w)), max(vy, min(b.at.Y, vy+vh-h))
	}
	b.btn = winRect{w - b.scale(6) - btnW, b.scale(7), w - b.scale(6), h - b.scale(7)}
	procSetWindowPos.Call(b.hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoActivate)
	// Only rebuild the rounded-corner region when the size actually changed: SetWindowRgn hands
	// the region to the OS, and rebuilding it on every connect would slowly leak GDI regions.
	if w != b.rgnW || h != b.rgnH {
		rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(b.scale(12)), uintptr(b.scale(12)))
		procSetWindowRgn.Call(b.hwnd, rgn, 1) // the system owns rgn now
		b.rgnW, b.rgnH = w, h
	}
}

func (b *Banner) update() {
	b.mu.Lock()
	n := b.viewers
	wasShown := b.shown
	b.shown = n > 0
	b.mu.Unlock()
	keepAwake(n > 0)
	if n > 0 {
		b.layout()
		procShowWindow.Call(b.hwnd, swShowNoActive)
		procSetWindowPos.Call(b.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoActivate|0x0001|0x0002 /*NOSIZE|NOMOVE*/)
		procInvalidateRect.Call(b.hwnd, 0, 1)
		if !wasShown {
			procMessageBeep.Call(0) // MB_OK
		}
	} else if wasShown {
		procShowWindow.Call(b.hwnd, swHide)
	}
}

func (b *Banner) paint(hwnd uintptr) {
	var ps paintStruct
	dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	bg, _, _ := procCreateSolidBrush.Call(colBackground)
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&rc)), bg)
	procDeleteObject.Call(bg)

	oldFont, _, _ := procSelectObject.Call(dc, b.font)
	procSetBkMode.Call(dc, 1 /*TRANSPARENT*/)

	// status dot + text
	dot := b.scale(8)
	cy := (rc.Bottom - rc.Top) / 2
	acc, _, _ := procCreateSolidBrush.Call(colAccent)
	pen, _, _ := procCreatePen.Call(0, 1, colAccent)
	oldBrush, _, _ := procSelectObject.Call(dc, acc)
	oldPen, _, _ := procSelectObject.Call(dc, pen)
	x0 := b.scale(14)
	procRoundRect.Call(dc, uintptr(x0), uintptr(cy-dot/2), uintptr(x0+dot), uintptr(cy+dot/2), uintptr(dot), uintptr(dot))

	tr := winRect{x0 + dot + b.scale(8), rc.Top, b.btn.Left - b.scale(10), rc.Bottom}
	procSetTextColor.Call(dc, colText)
	drawText(dc, b.text(), &tr, dtSingleLine|dtVCenter|dtNoPrefix|dtEndEllipsis)

	// button
	r := b.scale(8)
	procRoundRect.Call(dc, uintptr(b.btn.Left), uintptr(b.btn.Top), uintptr(b.btn.Right), uintptr(b.btn.Bottom), uintptr(r), uintptr(r))
	procSetTextColor.Call(dc, colButtonText)
	br := b.btn
	drawText(dc, "Disconnect", &br, dtSingleLine|dtVCenter|dtCenter|dtNoPrefix)

	procSelectObject.Call(dc, oldBrush)
	procSelectObject.Call(dc, oldPen)
	procSelectObject.Call(dc, oldFont)
	procDeleteObject.Call(acc)
	procDeleteObject.Call(pen)
}

func drawText(dc uintptr, s string, r *winRect, flags uintptr) {
	u, _ := windows.UTF16FromString(s)
	procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(r)), flags)
}

func (b *Banner) inButton(hwnd uintptr) bool {
	var p winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&p)))
	return p.X >= b.btn.Left && p.X < b.btn.Right && p.Y >= b.btn.Top && p.Y < b.btn.Bottom
}

func bannerProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	b := theBanner
	if b == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	switch msg {
	case bannerUpdateMsg:
		b.update()
		b.mu.Lock()
		shown := b.shown
		b.mu.Unlock()
		keepAwake(shown)
		if shown {
			procSetTimer.Call(hwnd, 1, 2000, 0)
		} else {
			procKillTimer.Call(hwnd, 1) // nothing to look after while nobody is here
		}
		return 0
	case bannerThroughMsg:
		b.setThrough(true)
		return 0
	case wmNcHitTest:
		if !b.inButton(hwnd) {
			return 2 // HTCAPTION: Windows lets you drag it
		}
	case wmExitSizeMove:
		var r winRect
		if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 {
			b.moved, b.at = true, winPoint{r.Left, r.Top}
		}
		return 0
	case wmPaint:
		b.paint(hwnd)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmMouseActivate:
		return maNoActivate
	case wmSetCursor:
		if b.inButton(hwnd) {
			c, _, _ := procLoadCursorW.Call(0, idcHand)
			procSetCursor.Call(c)
			return 1
		}
	case wmLButtonDown:
		x, y := int32(int16(lparam&0xffff)), int32(int16((lparam>>16)&0xffff))
		if x >= b.btn.Left && x < b.btn.Right && y >= b.btn.Top && y < b.btn.Bottom && b.onDisconnect != nil {
			go b.onDisconnect()
		}
		return 0
	case wmTimer:
		if wparam == 2 {
			if time.Now().UnixNano() > b.throughUntil.Load() {
				b.setThrough(false)
			}
			return 0
		}
		// re-assert topmost (other topmost windows can cover us)
		b.mu.Lock()
		shown := b.shown
		b.mu.Unlock()
		if shown {
			procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoActivate|0x0001|0x0002)
		}
		keepAwake(shown)
		return 0
	case wmDisplayChange, wmSettingChange, wmDpiChanged:
		if r, _, _ := procGetDpiForSystem.Call(); r != 0 {
			b.dpi = int(r)
		}
		if msg == wmDpiChanged {
			b.dpi = int(wparam & 0xffff)
		}
		b.makeFont()
		b.mu.Lock()
		shown := b.shown
		b.mu.Unlock()
		if shown {
			b.layout()
			procInvalidateRect.Call(hwnd, 0, 1)
		}
	case wmDestroy:
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}
