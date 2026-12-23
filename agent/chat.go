//go:build windows

package main

// The chat window on the PC: a small dark window that opens when the helper writes, with a
// box to answer in. It never takes the keyboard away from what the person is doing. It lives
// on the user's normal desktop, like the tray icon, and stays hidden until it's needed.

import (
	"log"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSendMessageW    = user32.NewProc("SendMessageW")
	procMoveWindow      = user32.NewProc("MoveWindow")
	procSetFocus        = user32.NewProc("SetFocus")
	procIsWindowVisible = user32.NewProc("IsWindowVisible")
	procFlashWindow     = user32.NewProc("FlashWindow")
	procSetBkColor      = gdi32.NewProc("SetBkColor")
	dwmapi              = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetAttr      = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	chatMaxText  = 1000 // characters in one message
	chatShowMsg  = wmApp + 40
	chatInputBg  = 0x00342b26
	wmSize       = 0x0005
	wmClose      = 0x0010
	wmSetFont    = 0x0030
	wmGetText    = 0x000D
	wmSetText    = 0x000C
	wmCommand    = 0x0111
	wmKeyDown    = 0x0100
	wmRBtnDown   = 0x0204
	wmCtlEdit    = 0x0133
	wmCtlStatic  = 0x0138
	emSetSel     = 0x00B1
	emScroll     = 0x00B7
	emReplaceSel = 0x00C2
	emLimitText  = 0x00C5
	chatIDLog    = 101
	chatIDInput  = 102
	chatIDSend   = 103
)

// ChatWin is the one chat window. Every window call happens on its own thread.
type ChatWin struct {
	mu                       sync.Mutex
	helper                   string
	pending                  []string // lines waiting to be written into the log
	hwnd, log, input, button uintptr
	font, bg, inputBg        uintptr
	dpi                      int
	send                     func(text string) error
}

var theChat *ChatWin

// NewChat starts the chat thread. send posts the person's reply to the helper.
func NewChat(helper string, send func(string) error) *ChatWin {
	c := &ChatWin{helper: helper, dpi: 96, send: send}
	theChat = c
	go c.loop()
	return c
}

func (c *ChatWin) who() string {
	if c.helper == "" {
		return "Your helper"
	}
	return c.helper
}

// Show adds a message from the helper and brings the window up without taking focus.
func (c *ChatWin) Show(text string) bool {
	if c == nil {
		return false
	}
	c.push(c.who(), text)
	return c.post(1)
}

func (c *ChatWin) push(who, text string) {
	line := time.Now().Format("3:04 PM") + "  " + who + ":\r\n" + strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n") + "\r\n\r\n"
	c.mu.Lock()
	c.pending = append(c.pending, line)
	c.mu.Unlock()
}

func (c *ChatWin) post(raise uintptr) bool {
	c.mu.Lock()
	h := c.hwnd
	c.mu.Unlock()
	if h == 0 {
		return false
	}
	r, _, _ := procPostMessageW.Call(h, chatShowMsg, raise, 0)
	return r != 0
}

func (c *ChatWin) px(v int) int32 { return int32(v * c.dpi / 96) }

func (c *ChatWin) loop() {
	runtime.LockOSThread()
	if d, _, _ := procOpenDesktopW.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Default"))), 0, 0, 0x10000000); d != 0 {
		if r, _, _ := procSetThreadDesktop.Call(d); r == 0 {
			procCloseDesktop.Call(d)
		}
	}
	if r, _, _ := procGetDpiForSystem.Call(); r != 0 {
		c.dpi = int(r)
	}
	c.bg, _, _ = procCreateSolidBrush.Call(colBackground)
	c.inputBg, _, _ = procCreateSolidBrush.Call(chatInputBg)
	hinst, _, _ := procGetModuleHandleW.Call(0)
	arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
	cls := windows.StringToUTF16Ptr("NeinerRemoteChat")
	icon := makeTrayIcon(trayReady)
	wc := wndClassEx{WndProc: windows.NewCallback(chatProc), Instance: hinst, ClassName: cls, Cursor: arrow, Background: c.bg, Icon: icon, IconSm: icon}
	wc.Size = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	var wa winRect
	procSystemParamsInfo.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	if wa.Right <= wa.Left {
		wa = winRect{0, 0, metric(0), metric(1)}
	}
	w, h := c.px(380), c.px(440)
	// caption, close box, resizable
	hwnd, _, err := procCreateWindowExW.Call(wsExTopmost, uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Chat with "+c.who()))),
		0x00C00000|0x00080000|0x00040000|0x00020000, uintptr(wa.Right-w-c.px(16)), uintptr(wa.Bottom-h-c.px(16)), uintptr(w), uintptr(h), 0, 0, hinst, 0)
	if hwnd == 0 {
		log.Printf("chat: CreateWindowEx: %v", err)
		return
	}
	dark := int32(1)
	procDwmSetAttr.Call(hwnd, 20 /*USE_IMMERSIVE_DARK_MODE*/, uintptr(unsafe.Pointer(&dark)), 4)
	c.font, _, _ = procCreateFontW.Call(uintptr(-c.px(16)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Segoe UI"))))
	child := func(class, text string, style, id uintptr) uintptr {
		ch, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(class))),
			uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(text))), 0x40000000|0x10000000|style, 0, 0, 10, 10, hwnd, id, hinst, 0)
		procSendMessageW.Call(ch, wmSetFont, c.font, 1)
		return ch
	}
	c.log = child("EDIT", "", 0x00200000|0x0004|0x0040|0x0800, chatIDLog) // scroll bar, multiline, read-only
	c.input = child("EDIT", "", 0x00010000|0x0080, chatIDInput)
	c.button = child("BUTTON", "Send", 0x00010000, chatIDSend)
	procSendMessageW.Call(c.input, emLimitText, chatMaxText, 0)
	procSendMessageW.Call(c.log, emLimitText, 0x7FFFFFFE, 0) // or it stops taking text after about 30,000 characters
	c.layout(hwnd)
	c.mu.Lock()
	c.hwnd = hwnd
	c.mu.Unlock()

	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		if m.Hwnd == c.input && m.Message == wmKeyDown && m.WParam == 0x0D {
			c.submit()
			continue
		}
		// This process is SYSTEM, so keep Windows' own text menus out of the window.
		if m.Hwnd != hwnd && (m.Message == wmRBtnDown || m.Message == wmRButtonUp || m.Message == wmContextMenu) {
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (c *ChatWin) layout(hwnd uintptr) {
	if c.log == 0 {
		return
	}
	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	p, ih, bw := c.px(12), c.px(30), c.px(76)
	move := func(h uintptr, x, y, w, hh int32) {
		procMoveWindow.Call(h, uintptr(x), uintptr(y), uintptr(max(w, 1)), uintptr(max(hh, 1)), 1)
	}
	move(c.log, p, p, rc.Right-2*p, rc.Bottom-3*p-ih)
	move(c.input, p, rc.Bottom-p-ih, rc.Right-3*p-bw, ih)
	move(c.button, rc.Right-p-bw, rc.Bottom-p-ih, bw, ih)
}

// flush writes waiting lines at the end of the log.
func (c *ChatWin) flush() {
	c.mu.Lock()
	lines := c.pending
	c.pending = nil
	c.mu.Unlock()
	for _, l := range lines {
		end := ^uintptr(0) >> 1
		procSendMessageW.Call(c.log, emSetSel, end, end)
		u, err := windows.UTF16PtrFromString(l)
		if err != nil {
			continue
		}
		procSendMessageW.Call(c.log, emReplaceSel, 0, uintptr(unsafe.Pointer(u)))
	}
	procSendMessageW.Call(c.log, emScroll, 7 /*SB_BOTTOM*/, 0)
}

func (c *ChatWin) submit() {
	buf := make([]uint16, chatMaxText+1)
	procSendMessageW.Call(c.input, wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	text := strings.TrimSpace(windows.UTF16ToString(buf))
	if text == "" {
		return
	}
	empty := [1]uint16{}
	procSendMessageW.Call(c.input, wmSetText, 0, uintptr(unsafe.Pointer(&empty[0])))
	c.push("You", text)
	c.flush()
	go func() {
		var err error
		for i := 0; i < 3; i++ {
			if err = c.send(text); err == nil {
				return
			}
			time.Sleep(2 * time.Second)
		}
		log.Printf("chat: reply not sent: %v", err)
		c.push("neiner//remote", "That message didn't go through. Check the internet connection and try again.")
		c.post(0)
	}()
}

func chatProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	c := theChat
	if c != nil {
		switch msg {
		case chatShowMsg:
			c.flush()
			if wparam == 1 {
				vis, _, _ := procIsWindowVisible.Call(hwnd)
				if vis == 0 {
					procShowWindow.Call(hwnd, swShowNoActive)
				}
				procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoActivate|0x0001|0x0002)
				procFlashWindow.Call(hwnd, 1)
				procMessageBeep.Call(0x40)
			} else if wparam == 2 { // opened from the tray by the person: take focus
				procShowWindow.Call(hwnd, 5)
				procSetForegroundWindow.Call(hwnd)
				procSetFocus.Call(c.input)
			}
			return 0
		case wmSize:
			c.layout(hwnd)
			return 0
		case wmClose:
			procShowWindow.Call(hwnd, swHide)
			return 0
		case wmCommand:
			if wparam&0xffff == chatIDSend && wparam>>16 == 0 {
				c.submit()
				procSetFocus.Call(c.input)
			}
			return 0
		case wmCtlEdit, wmCtlStatic:
			procSetTextColor.Call(wparam, colText)
			if lparam == c.input {
				procSetBkColor.Call(wparam, chatInputBg)
				return c.inputBg
			}
			procSetBkColor.Call(wparam, colBackground)
			return c.bg
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}
