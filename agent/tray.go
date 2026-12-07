//go:build windows

package main

// A persistent system-tray icon on the user's desktop, so the person at the PC
// can always see neiner//remote is there, who can help them, and what it's doing,
// including when it updates itself. Runs in the console-session agent (as SYSTEM
// on the Default desktop), the same place the connect banner lives.

import (
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32                 = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
	procCreateIcon          = user32.NewProc("CreateIcon")
	procLoadImageW          = user32.NewProc("LoadImageW")
	procDestroyIcon         = user32.NewProc("DestroyIcon")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
)

const (
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nifMessage    = 0x01
	nifIcon       = 0x02
	nifTip        = 0x04
	nifInfo       = 0x10
	nifShowtip    = 0x80
	niifInfo      = 0x01
	trayCallback  = wmApp + 20
	wmLButtonUp   = 0x0202
	wmLButtonDblk = 0x0203
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B
	mfGrayed      = 0x0001
	mfSeparator   = 0x0800
	tpmRightBtn   = 0x0002
	tpmReturnCmd  = 0x0100
)

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

type Tray struct {
	mu     sync.Mutex
	hwnd   uintptr
	icon   uintptr
	helper string
	status string
}

var theTray *Tray

// NewTray starts the tray thread and adds the icon. Safe to call once per agent.
func NewTray(helper string) *Tray {
	t := &Tray{helper: helper, status: "Ready"}
	theTray = t
	ready := make(chan struct{})
	go t.loop(ready)
	<-ready
	return t
}

func setU16(dst []uint16, s string) {
	for i := range dst {
		dst[i] = 0
	}
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	n := len(u)
	if n > len(dst) {
		n = len(dst)
	}
	copy(dst[:n], u[:n])
	dst[len(dst)-1] = 0 // always null-terminated
}

// makeTrayIcon prefers the exe's embedded brand icon (resource id 1) so the
// tray matches the app icon shown in Explorer and Task Manager. If that can't be
// loaded it falls back to a drawn green circle.
func makeTrayIcon() uintptr {
	hinst, _, _ := procGetModuleHandleW.Call(0)
	const imageIcon, lrDefault = 1, 0
	if h, _, _ := procLoadImageW.Call(hinst, 1 /* MAKEINTRESOURCE(1) */, imageIcon, 16, 16, lrDefault); h != 0 {
		return h
	}
	return drawnTrayIcon()
}

// drawnTrayIcon is the fallback: a 32x32 green circle (brand accent). A centred
// circle looks the same whichever way Windows orients the bitmap, so it can't
// come out upside down.
func drawnTrayIcon() uintptr {
	const n = 32
	xor := make([]byte, n*n*4) // BGRA color
	and := make([]byte, n*4)   // 1bpp mask, 4 bytes/row
	for i := range and {
		and[i] = 0xFF // transparent by default
	}
	cx, cy, r2 := 15.5, 15.5, 14.0*14.0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			if dx*dx+dy*dy <= r2 {
				o := (y*n + x) * 4
				xor[o+0] = 0xa0                       // B
				xor[o+1] = 0xe0                       // G
				xor[o+2] = 0x4d                       // R  -> #4de0a0 accent
				xor[o+3] = 0xff                       // A
				and[y*4+x/8] &^= 1 << (7 - uint(x%8)) // opaque here
			}
		}
	}
	h, _, _ := procCreateIcon.Call(0, n, n, 1, 32, uintptr(unsafe.Pointer(&and[0])), uintptr(unsafe.Pointer(&xor[0])))
	return h
}

func (t *Tray) loop(ready chan struct{}) {
	runtime.LockOSThread()
	// land on the user's normal desktop, not the secure one
	if d, _, _ := procOpenDesktopW.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Default"))), 0, 0, 0x10000000); d != 0 {
		if r, _, _ := procSetThreadDesktop.Call(d); r == 0 {
			procCloseDesktop.Call(d)
		}
	}
	hinst, _, _ := procGetModuleHandleW.Call(0)
	cls := windows.StringToUTF16Ptr("NeinerRemoteTray")
	wc := wndClassEx{WndProc: windows.NewCallback(trayProc), Instance: hinst, ClassName: cls}
	wc.Size = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neiner//remote"))), wsPopup, 0, 0, 0, 0, 0, 0, hinst, 0)
	t.mu.Lock()
	t.hwnd = hwnd
	t.icon = makeTrayIcon()
	t.mu.Unlock()
	if hwnd == 0 {
		ready <- struct{}{}
		return
	}
	t.add()
	ready <- struct{}{}
	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	t.remove()
}

func (t *Tray) add() {
	t.mu.Lock()
	defer t.mu.Unlock()
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = t.hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifIcon | nifTip | nifShowtip
	nid.UCallbackMessage = trayCallback
	nid.HIcon = t.icon
	setU16(nid.SzTip[:], "neiner//remote — "+t.status)
	procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

// remove deletes the tray icon. Idempotent and safe from any goroutine, so the
// clean-shutdown path can call it (which also covers the update restart) without
// leaving a ghost icon behind.
func (t *Tray) remove() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hwnd == 0 {
		return
	}
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = t.hwnd
	nid.UID = 1
	procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	if t.icon != 0 {
		procDestroyIcon.Call(t.icon)
		t.icon = 0
	}
	t.hwnd = 0
}

// SetStatus updates the hover tooltip. Safe from any goroutine.
func (t *Tray) SetStatus(s string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.status = s
	hwnd, icon := t.hwnd, t.icon
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = 1
	nid.UFlags = nifTip | nifIcon
	nid.HIcon = icon
	setU16(nid.SzTip[:], "neiner//remote — "+s)
	procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// Balloon pops a notification bubble over the tray icon. Safe from any goroutine.
func (t *Tray) Balloon(title, text string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	hwnd, icon := t.hwnd, t.icon
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = 1
	nid.UFlags = nifInfo | nifIcon
	nid.HIcon = icon
	nid.DwInfoFlags = niifInfo
	setU16(nid.SzInfoTitle[:], title)
	setU16(nid.SzInfo[:], text)
	procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// Connected updates the tray to reflect the viewer count.
func (t *Tray) Connected(n int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	helper := t.helper
	t.mu.Unlock()
	if n > 0 {
		who := helper
		if who == "" {
			who = "Someone"
		}
		t.SetStatus(who + " is connected")
	} else {
		t.SetStatus("Ready")
	}
}

func (t *Tray) statusText() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	helper := t.helper
	if helper == "" {
		helper = "Your helper"
	}
	switch {
	case t.status == "Ready":
		return helper + " can connect to help you with this PC. Nothing is being shared right now."
	default:
		return t.status + "."
	}
}

func (t *Tray) showMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	add := func(id, flags uintptr, s string) {
		procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(s))))
	}
	t.mu.Lock()
	status, helper := t.status, t.helper
	t.mu.Unlock()
	add(0, mfGrayed, "neiner//remote  v"+version)
	add(0, mfGrayed, "Status: "+status)
	if helper != "" {
		add(0, mfGrayed, helper+" can help you")
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(1, 0, "What is this?")
	var p winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	procSetForegroundWindow.Call(hwnd) // so the menu closes when clicked away
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmRightBtn|tpmReturnCmd, uintptr(p.X), uintptr(p.Y), 0, hwnd, 0)
	if cmd == 1 {
		who := helper
		if who == "" {
			who = "the person who set this up"
		}
		t.Balloon("neiner//remote", who+" can see and control this PC to help you, only while you're connected. It keeps itself up to date automatically. You'll see a note here whenever that happens.")
	}
}

func trayProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	t := theTray
	if t == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	switch msg {
	case trayCallback:
		switch lparam {
		case wmRButtonUp, wmContextMenu:
			t.showMenu(hwnd)
		case wmLButtonUp, wmLButtonDblk:
			t.Balloon("neiner//remote", t.statusText())
		}
		return 0
	case wmDestroy:
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}
