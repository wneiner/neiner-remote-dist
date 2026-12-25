//go:build windows

package main

// A persistent system-tray icon on the user's desktop, so the person at the PC
// can always see neiner//remote is there, who can help them, and what it's doing,
// including when it updates itself. Runs in the console-session agent (as SYSTEM
// on the Default desktop), the same place the connect banner lives.

import (
	"math"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32                 = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
	procCreateIcon          = user32.NewProc("CreateIcon")
	procRegisterWindowMsg   = user32.NewProc("RegisterWindowMessageW")
	procChangeMsgFilter     = user32.NewProc("ChangeWindowMessageFilterEx")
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
	color  uint32
	helper string
	status string
}

var theTray *Tray

const trayClass = "NeinerRemoteTray" // the desktop icon looks for this window

var taskbarCreated uintptr // registered message id, set before the message loop starts

// NewTray starts the tray thread and adds the icon. Safe to call once per agent.
// Set once there is something to stop. The banner has the same button, but it can be in the way of the viewer's mouse or fail to show.
var (
	stopHelp func()
	viewing  func() bool
)

func NewTray(helper string) *Tray {
	t := &Tray{helper: helper, status: "Starting"}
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

const trayRemoved = "Not set up any more. This PC was removed from the list"

// Tray colors: the right half of the pill shows the state, the left half stays white.
const (
	trayStarting = 0xF5B83D // amber: starting up
	trayReady    = 0x5CF797 // green: this PC can be reached
	trayOffline  = 0xF0524F // red: no connection to the server
)

// pillInside and arrowInside describe the logo on a 32x32 grid: a pill with a mouse
// arrow cut out of it.
func pillInside(x, y float64) bool {
	const l, r, t, b, rad = 0.5, 31.5, 8.5, 23.5, 6.0
	if x < l || x > r || y < t || y > b {
		return false
	}
	cx, cy := math.Min(math.Max(x, l+rad), r-rad), math.Min(math.Max(y, t+rad), b-rad)
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= rad*rad
}

var arrowPts = [][2]float64{{12.6, 8.0}, {23.6, 17.6}, {19.2, 18.7}, {21.6, 24.5}, {17.6, 24.5}, {16.0, 20.6}, {12.6, 24.0}}

func arrowInside(x, y float64) bool {
	in := false
	for i, j := 0, len(arrowPts)-1; i < len(arrowPts); j, i = i, i+1 {
		a, b := arrowPts[i], arrowPts[j]
		if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

// makeTrayIcon draws the logo in the given state color, antialiased by 8x8 sampling.
func makeTrayIcon(rgb uint32) uintptr {
	const n, sub = 32, 8
	xor := make([]byte, n*n*4) // BGRA, top row first
	and := make([]byte, n*4)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			white, color := 0, 0
			for sy := 0; sy < sub; sy++ {
				for sx := 0; sx < sub; sx++ {
					fx, fy := float64(x)+(float64(sx)+.5)/sub, float64(y)+(float64(sy)+.5)/sub
					if !pillInside(fx, fy) || arrowInside(fx, fy) {
						continue
					}
					if fx < 12.6 || (fy > 20 && fx < 17.6) {
						white++
					} else {
						color++
					}
				}
			}
			o, tot := (y*n+x)*4, white+color
			if tot == 0 {
				and[y*4+x/8] |= 1 << (7 - uint(x%8))
				continue
			}
			mix := func(shift uint) byte { return byte((255*white + int(rgb>>shift&255)*color) / tot) }
			xor[o], xor[o+1], xor[o+2], xor[o+3] = mix(0), mix(8), mix(16), byte(255*tot/(sub*sub))
		}
	}
	h, _, _ := procCreateIcon.Call(0, n, n, 1, 32, uintptr(unsafe.Pointer(&and[0])), uintptr(unsafe.Pointer(&xor[0])))
	return h
}

// SetOnline recolors the icon: green when the server answers, red when it doesn't.
func (t *Tray) SetOnline(on bool) {
	if t == nil {
		return
	}
	want := uint32(trayOffline)
	if on {
		want = trayReady
	}
	t.mu.Lock()
	if t.hwnd == 0 || t.color == want {
		t.mu.Unlock()
		return
	}
	old := t.icon
	t.icon, t.color = makeTrayIcon(want), want
	status := t.status
	t.mu.Unlock()
	switch {
	case !on && status == "Ready":
		status = "No internet connection"
	case on && (status == "No internet connection" || status == "Starting" || status == trayRemoved):
		status = "Ready"
	}
	t.SetStatus(status)
	if old != 0 {
		procDestroyIcon.Call(old)
	}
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
	cls := windows.StringToUTF16Ptr(trayClass)
	wc := wndClassEx{WndProc: windows.NewCallback(trayProc), Instance: hinst, ClassName: cls}
	wc.Size = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neiner//remote"))), wsPopup, 0, 0, 0, 0, 0, 0, hinst, 0)
	t.mu.Lock()
	t.hwnd = hwnd
	t.icon, t.color = makeTrayIcon(trayStarting), trayStarting
	t.mu.Unlock()
	if hwnd == 0 {
		ready <- struct{}{}
		return
	}
	// Explorer announces a new taskbar after sign-in (and after it crashes). The agent often
	// starts before anyone signs in, so without this the icon would never appear.
	r1, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	taskbarCreated = r1
	procChangeMsgFilter.Call(hwnd, r1, 1 /*MSGFLT_ALLOW*/, 0)
	helpAsked, _, _ = procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(helpMsgName))))
	procChangeMsgFilter.Call(hwnd, helpAsked, 1, 0) // it comes from a program without our rights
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
	setU16(nid.SzTip[:], "neiner//remote: "+t.status)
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
	setU16(nid.SzTip[:], "neiner//remote: "+s)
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

func (t *Tray) helperName() string {
	if t == nil || t.helper == "" {
		return "Your helper"
	}
	return t.helper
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
	if viewing != nil && viewing() {
		add(4, 0, "Disconnect "+t.helperName()+" now")
	}
	add(3, 0, "Ask "+t.helperName()+" for help")
	add(2, 0, "Chat with "+t.helperName())
	add(1, 0, "What is this?")
	var p winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	procSetForegroundWindow.Call(hwnd) // so the menu closes when clicked away
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmRightBtn|tpmReturnCmd, uintptr(p.X), uintptr(p.Y), 0, hwnd, 0)
	if cmd == 4 && stopHelp != nil {
		go stopHelp()
	}
	if cmd == 3 && theChat != nil {
		askForHelp()
	}
	if cmd == 2 && theChat != nil {
		theChat.post(2)
	}
	if cmd == 1 {
		who := helper
		if who == "" {
			who = "the person who set this up"
		}
		t.Balloon("neiner//remote", who+" can see and control this PC to help you, and you always see it when they're connected. It keeps itself up to date automatically. You'll see a note here whenever that happens.")
	}
}

func trayProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	t := theTray
	if t == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	if taskbarCreated != 0 && msg == taskbarCreated {
		t.add()
		return 0
	}
	if helpAsked != 0 && msg == helpAsked {
		if theChat != nil {
			askForHelp()
		}
		return 0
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
