//go:build windows

package main

import (
	"encoding/binary"
	"log"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"neinerremote/native"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	procSendInput         = user32.NewProc("SendInput")
	procOpenInputDesktop  = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop  = user32.NewProc("SetThreadDesktop")
	procCloseDesktop      = user32.NewProc("CloseDesktop")
	procGetUserObjectInfo = user32.NewProc("GetUserObjectInformationW")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	procSetProcessDpiCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	procLockWorkStation   = user32.NewProc("LockWorkStation")
	procBlockInput        = user32.NewProc("BlockInput")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mMove       = 0x0001
	mLeftDown   = 0x0002
	mLeftUp     = 0x0004
	mRightDown  = 0x0008
	mRightUp    = 0x0010
	mMiddleDown = 0x0020
	mMiddleUp   = 0x0040
	mXDown      = 0x0080
	mXUp        = 0x0100
	mWheel      = 0x0800
	mHWheel     = 0x1000
	mVirtual    = 0x4000
	mAbsolute   = 0x8000

	kExtended = 0x0001
	kUp       = 0x0002
	kUnicode  = 0x0004
	kScancode = 0x0008
)

type rawInput struct {
	typ  uint32
	_    uint32
	data [32]byte
}

type mouseData struct {
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	_         uint32
	extra     uintptr
}

type keyData struct {
	vk, scan uint16
	flags    uint32
	time     uint32
	_        uint32
	extra    uintptr
}

func mouseIn(dx, dy int32, data uint32, flags uint32) rawInput {
	r := rawInput{typ: inputMouse}
	*(*mouseData)(unsafe.Pointer(&r.data[0])) = mouseData{dx: dx, dy: dy, mouseData: data, flags: flags}
	return r
}

func keyIn(vk, scan uint16, flags uint32) rawInput {
	r := rawInput{typ: inputKeyboard}
	*(*keyData)(unsafe.Pointer(&r.data[0])) = keyData{vk: vk, scan: scan, flags: flags}
	return r
}

// Rect of the monitor currently being streamed, in virtual-desktop pixels.
type monRect struct{ X, Y, W, H int }

type Injector struct {
	ch           chan func()
	mu           sync.Mutex
	mon          monRect
	pressed      map[uint16]bool
	buttons      map[byte]bool
	desk         uintptr
	blocked      bool      // local keyboard/mouse blocked (guarded by mu)
	blockedBy    string    // peer sid that asked for the block
	lastBlockLog time.Time // throttles the "injection blocked" log
	curDesk      string    // desktop input is attached to (mu)
	attachErr    string    // last desktop-attach failure (mu)
	lastRespawn  time.Time // rate-limits fresh-thread restarts (mu)
	ownSAS       time.Time // when a viewer last sent Ctrl+Alt+Del (mu)
	locks        [2]lockWish
	refused      time.Time   // when keys last wouldn't go through at all (injector thread)
	watched      atomic.Bool // somebody is connected
	onUnblock    func()      // the person at the PC got their mouse and keyboard back
}

func NewInjector(onUnblock func()) *Injector {
	in := &Injector{onUnblock: onUnblock, ch: make(chan func(), 512), pressed: map[uint16]bool{}, buttons: map[byte]bool{}}
	go in.loop()
	return in
}

// Watched says whether somebody is connected.
func (in *Injector) Watched(on bool) {
	in.watched.Store(on)
	select {
	case in.ch <- func() { in.attach() }: // and looks where things are right now
	default:
	}
}

// Wake nudges the mouse one pixel and back, which turns on a sleeping display.
func (in *Injector) Wake() {
	select {
	case in.ch <- func() {
		in.attach()
		in.send(mouseIn(1, 0, 0, mMove))
		in.send(mouseIn(-1, 0, 0, mMove))
	}:
	default:
	}
}

func (in *Injector) SetMonitor(r monRect) { in.mu.Lock(); in.mon = r; in.mu.Unlock() }
func (in *Injector) monitor() monRect     { in.mu.Lock(); defer in.mu.Unlock(); return in.mon }

// All injection happens on one OS thread that follows the input desktop
// (Default <-> Winlogon for UAC / lock screen).
func (in *Injector) loop() {
	runtime.LockOSThread()
	// No UnlockOSThread: if this goroutine returns (to respawn), Go retires the OS
	// thread, and the replacement loop starts on a clean thread.
	in.attach()
	// Twice a second while somebody is here. Otherwise it's only for what the dashboard says.
	every := func() time.Duration {
		if in.watched.Load() {
			return 500 * time.Millisecond
		}
		return 15 * time.Second
	}
	pace := every()
	tick := time.NewTicker(pace)
	defer tick.Stop()
	for {
		if n := every(); n != pace {
			pace = n
			tick.Reset(n)
		}
		select {
		case f := <-in.ch:
			f()
		case <-tick.C:
			in.checkBlock()
			if !in.attach() && in.respawnOK() {
				log.Printf("input: can't switch to the %s desktop (%s); restarting input on a fresh thread", in.inputDesk(), in.status())
				if in.desk != 0 {
					procCloseDesktop.Call(in.desk)
					in.desk = 0 // the new thread must attach for itself
				}
				go in.loop()
				return
			}
		}
	}
}

// checkBlock notices when Windows lifted the block: Ctrl+Alt+Del always does, it is how the person
// at the PC gets out. If the viewer sent it, or locked the PC, the block goes back on. Injector thread.
func (in *Injector) checkBlock() {
	if on, _ := in.Blocked(); !on {
		return
	}
	if r, _, _ := procBlockInput.Call(1); r == 0 {
		return // still blocked
	}
	in.mu.Lock()
	ours := time.Since(in.ownSAS) < 15*time.Second
	if ours && time.Since(in.ownSAS) < 12*time.Second { // it goes back on for ours; soon after that it is the person there who wants out
		in.ownSAS = time.Now().Add(-12 * time.Second)
	}
	if !ours {
		in.blocked, in.blockedBy = false, ""
	}
	in.mu.Unlock()
	if ours {
		return
	}
	procBlockInput.Call(0)
	log.Printf("input: Windows lifted the block")
	if in.onUnblock != nil {
		go in.onUnblock()
	}
}

// OwnSAS notes that the viewer just sent Ctrl+Alt+Del or locked the PC.
func (in *Injector) OwnSAS() { in.mu.Lock(); in.ownSAS = time.Now(); in.mu.Unlock() }

// respawnOK rate-limits fresh-thread restarts to one per 10 s.
func (in *Injector) respawnOK() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if time.Since(in.lastRespawn) < 10*time.Second {
		return false
	}
	in.lastRespawn = time.Now()
	return true
}

func (in *Injector) inputDesk() string {
	h, _, _ := procOpenInputDesktop.Call(0, 0, 0x0001 /*DESKTOP_READOBJECTS*/)
	if h == 0 {
		return "?"
	}
	defer procCloseDesktop.Call(h)
	return deskName(h)
}

// status reports which desktop input is attached to and the last attach error,
// for the heartbeat and the inputtest tile command.
func (in *Injector) status() string {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.attachErr != "" {
		return "on " + in.curDesk + ", last error: " + in.attachErr
	}
	return "on " + in.curDesk
}

func deskName(h uintptr) string {
	buf := make([]uint16, 64)
	var n uint32
	procGetUserObjectInfo.Call(h, 2 /*UOI_NAME*/, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&n)))
	return windows.UTF16ToString(buf)
}

func (in *Injector) attach() bool {
	h, _, e := procOpenInputDesktop.Call(0, 0, 0x10000000 /*GENERIC_ALL*/)
	if h == 0 {
		in.setAttach("", "OpenInputDesktop: "+e.Error())
		return false
	}
	name := deskName(h)
	if in.desk != 0 && name == deskName(in.desk) {
		procCloseDesktop.Call(h)
		in.setAttach(name, "")
		return true
	}
	if r, _, e := procSetThreadDesktop.Call(h); r == 0 {
		procCloseDesktop.Call(h)
		in.setAttach("", "SetThreadDesktop("+name+"): "+e.Error())
		return false
	}
	if in.desk != 0 {
		procCloseDesktop.Call(in.desk)
	}
	in.desk = h
	in.setAttach(name, "")
	return true
}

func (in *Injector) setAttach(desk, errStr string) {
	in.mu.Lock()
	if desk != "" {
		in.curDesk = desk
	}
	in.attachErr = errStr
	in.mu.Unlock()
}

func (in *Injector) send(inputs ...rawInput) {
	if len(inputs) == 0 {
		return
	}
	n, _, _ := procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	if int(n) != len(inputs) {
		// desktop probably switched (UAC); re-attach and retry once
		in.attach()
		n2, _, e2 := procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
		if int(n2) != len(inputs) {
			in.logBlocked(e2)
		}
	}
}

// sendSure is for keys, clicks and text. Around a UAC prompt or the sign-in screen Windows changes desktops, and for a moment
// there is none to type on. A lost letter spoils a password, a lost "key up" leaves Shift held down, so these are tried
// again until the new one is there. What did arrive isn't sent twice.
func (in *Injector) sendSure(inputs ...rawInput) {
	in.attach()
	var e error
	tries := 40
	if time.Since(in.refused) < 2*time.Second {
		tries = 2 // Windows doesn't want any right now: don't let them pile up
	}
	for i := 0; i < tries && len(inputs) > 0; i++ {
		var n uintptr
		n, _, e = procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
		inputs = inputs[min(int(n), len(inputs)):]
		if len(inputs) == 0 {
			return
		}
		if n == 0 {
			time.Sleep(10 * time.Millisecond)
			in.attach()
		}
	}
	in.refused = time.Now()
	in.logBlocked(e)
}

// logBlocked records, at most every few seconds, that SendInput was rejected.
// This is how a "can't move the mouse" report gets a cause in the log: it means
// the target is a secure desktop (UAC prompt, lock screen) or an elevated
// foreground window that a medium-integrity injector can't reach.
func (in *Injector) logBlocked(e error) {
	now := time.Now()
	in.mu.Lock()
	quiet := now.Sub(in.lastBlockLog) < 5*time.Second
	if !quiet {
		in.lastBlockLog = now
	}
	in.mu.Unlock()
	if quiet {
		return
	}
	log.Printf("input injection BLOCKED (SendInput rejected: %v) - secure desktop (UAC/lock) or an elevated foreground window is in front", e)
}

func metric(i int) int32 { r, _, _ := procGetSystemMetrics.Call(uintptr(i)); return int32(r) }

// absolute normalized (0..65535 over the streamed monitor) -> SendInput virtual desk coords.
// Maps to the pixel that contains the point, then aims at that pixel's center so Windows'
// own rounding lands on exactly that pixel.
func (in *Injector) absCoords(nx, ny uint16) (int32, int32) {
	m := in.monitor()
	vx, vy, vw, vh := metric(76), metric(77), metric(78), metric(79)
	if vw <= 1 || vh <= 1 || m.W <= 0 || m.H <= 0 {
		return int32(nx), int32(ny)
	}
	fx := math.Floor(float64(nx) * float64(m.W) / 65536.0)
	fy := math.Floor(float64(ny) * float64(m.H) / 65536.0)
	ax := (float64(m.X) + fx + 0.5 - float64(vx)) * 65536.0 / float64(vw)
	ay := (float64(m.Y) + fy + 0.5 - float64(vy)) * 65536.0 / float64(vh)
	return clamp16(ax), clamp16(ay)
}

// clear makes room at the viewer's spot, or at the pointer's: our own banner may be in the way there.
func (in *Injector) clear(hasPos bool, nx, ny uint16) {
	m := in.monitor()
	if hasPos {
		theBanner.LetThrough(int32(m.X+int(nx)*m.W>>16), int32(m.Y+int(ny)*m.H>>16))
		return
	}
	var p winPoint
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); ok != 0 {
		theBanner.LetThrough(p.X, p.Y)
	}
}

func clamp16(v float64) int32 {
	if v < 0 {
		return 0
	}
	if v > 65535 {
		return 65535
	}
	return int32(v)
}

var buttonFlags = [5][2]uint32{{mLeftUp, mLeftDown}, {mMiddleUp, mMiddleDown}, {mRightUp, mRightDown}, {mXUp, mXDown}, {mXUp, mXDown}}

// Handle decodes one binary input message from the browser.
//
//	1 abs move   u16 x, u16 y
//	2 rel move   i16 dx, i16 dy
//	3 button     u8 btn, u8 down, u8 hasPos, u16 x, u16 y
//	4 wheel      i16 dy, i16 dx (120 = one notch)
//	5 key        u8 down, u16 scancode (0xE0xx = extended)
//	6 text       utf8
//	7 release all
//	8 locks      u8 which (1 caps, 2 num), u8 how they should be
func (in *Injector) Handle(b []byte) {
	if len(b) == 0 {
		return
	}
	msg := append([]byte(nil), b...)
	f := func() { in.handle(msg); native.Kick() }
	select {
	case in.ch <- f:
		return
	default:
	}
	if b[0] == 1 || b[0] == 2 {
		return // the queue is full of moves: one less does no harm
	}
	// Losing "key up" would leave a key held down on the PC, so these wait their turn.
	select {
	case in.ch <- f:
	case <-time.After(3 * time.Second):
		log.Printf("input: queue stuck, message %d dropped", b[0])
	}
}

func (in *Injector) handle(b []byte) {
	le := binary.LittleEndian
	switch b[0] {
	case 1:
		if len(b) >= 5 {
			in.clear(true, le.Uint16(b[1:]), le.Uint16(b[3:]))
			x, y := in.absCoords(le.Uint16(b[1:]), le.Uint16(b[3:]))
			in.send(mouseIn(x, y, 0, mMove|mAbsolute|mVirtual))
		}
	case 2:
		if len(b) >= 5 {
			in.send(mouseIn(int32(int16(le.Uint16(b[1:]))), int32(int16(le.Uint16(b[3:]))), 0, mMove))
		}
	case 3:
		if len(b) >= 4 && b[1] < 5 {
			btn, down := b[1], b[2] == 1
			var ev []rawInput
			if b[3] != 1 || len(b) < 8 {
				in.clear(false, 0, 0)
			} else {
				in.clear(true, le.Uint16(b[4:]), le.Uint16(b[6:]))
				x, y := in.absCoords(le.Uint16(b[4:]), le.Uint16(b[6:]))
				ev = append(ev, mouseIn(x, y, 0, mMove|mAbsolute|mVirtual))
			}
			idx := 0
			if down {
				idx = 1
			}
			var xdata uint32
			if btn == 3 {
				xdata = 1
			} else if btn == 4 {
				xdata = 2
			}
			ev = append(ev, mouseIn(0, 0, xdata, buttonFlags[btn][idx]))
			in.sendSure(ev...)
			in.buttons[btn] = down
		}
	case 4:
		if len(b) >= 5 {
			in.clear(false, 0, 0)
			dy, dx := int16(le.Uint16(b[1:])), int16(le.Uint16(b[3:]))
			if dy != 0 {
				in.send(mouseIn(0, 0, uint32(int32(dy)), mWheel))
			}
			if dx != 0 {
				in.send(mouseIn(0, 0, uint32(int32(dx)), mHWheel))
			}
		}
	case 5:
		if len(b) >= 4 {
			down := b[1] == 1
			sc := le.Uint16(b[2:])
			if down {
				in.keepLocks(sc)
			}
			in.key(sc, down)
		}
	case 6:
		s := string(b[1:])
		if len(s) > 8192 { // bound a single text-inject message (a real paste is tiny)
			s = s[:8192]
		}
		in.text(s)
	case 7:
		in.releaseAll()
	case 8:
		if len(b) >= 3 {
			in.attach()
			for i, k := range lockKeys {
				if b[1]>>i&1 != 0 {
					in.locks[i] = lockWish{b[2]>>i&1 != 0, time.Now().Add(3 * time.Second)}
					if !in.lock(k.vk, k.sc, in.locks[i].on) {
						in.locks[i].until = time.Time{}
					}
				}
			}
		}
	}
}

var lockKeys = [2]struct {
	vk uintptr
	sc uint16
}{{0x14, 58}, {0x90, 0xE045}}

// lockWish is how a lock key should be, looked at again with the first keys that follow.
type lockWish struct {
	on    bool
	until time.Time
}

// keepLocks makes sure the lock keys are still right before a key goes down: a password gets one try.
func (in *Injector) keepLocks(sc uint16) {
	for i, k := range lockKeys {
		if w := &in.locks[i]; w.until.After(time.Now()) {
			if sc == k.sc {
				w.until = time.Time{} // the viewer changes it on purpose
			} else if !in.lock(k.vk, k.sc, w.on) {
				w.until = time.Time{} // it won't, so don't hold up the typing
			}
		}
	}
}

// lock puts Caps Lock or Num Lock the way the viewer's keyboard has it. Otherwise a password typed
// with a different Caps Lock on each side comes out wrong and nobody can see why.
func (in *Injector) lock(vk uintptr, sc uint16, want bool) bool {
	if native.KeyOn(in.desk, vk) == want {
		return true
	}
	in.key(sc, true)
	in.key(sc, false)
	// What is sent takes a moment to arrive.
	is := func() bool {
		for i := 0; i < 15; i++ {
			if native.KeyOn(in.desk, vk) == want {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	ok := is()
	if !ok && !want && !in.pressed[42] { // Windows can be set so that Shift, not Caps Lock, turns it off
		in.key(42, true)
		in.key(42, false)
		ok = is()
	}
	log.Printf("input: lock key %#x set to %v to match the viewer: %v", vk, want, ok)
	return ok
}

func (in *Injector) key(sc uint16, down bool) {
	if sc == 0xE11D { // Pause/Break: VK_PAUSE
		f := uint32(0)
		if !down {
			f = kUp
		}
		in.sendSure(keyIn(0x13, 0, f))
		if down {
			in.pressed[sc] = true
		} else {
			delete(in.pressed, sc)
		}
		return
	}
	flags := uint32(kScancode)
	if sc&0xFF00 == 0xE000 {
		flags |= kExtended
	}
	if !down {
		flags |= kUp
	}
	in.sendSure(keyIn(0, sc&0xFF, flags))
	if down {
		in.pressed[sc] = true
	} else {
		delete(in.pressed, sc)
	}
}

func (in *Injector) text(s string) {
	var ev []rawInput
	for _, u := range utf16.Encode([]rune(s)) {
		ev = append(ev, keyIn(0, u, kUnicode), keyIn(0, u, kUnicode|kUp))
	}
	in.sendSure(ev...)
}

func (in *Injector) releaseAll() {
	for sc := range in.pressed {
		in.key(sc, false)
	}
	for btn, down := range in.buttons {
		if down && btn < 5 {
			var xdata uint32
			if btn == 3 {
				xdata = 1
			} else if btn == 4 {
				xdata = 2
			}
			in.sendSure(mouseIn(0, 0, xdata, buttonFlags[btn][0]))
		}
		delete(in.buttons, btn)
	}
}

// run executes f on the injector thread and waits for it (bounded).
func (in *Injector) run(f func(), wait time.Duration) {
	done := make(chan struct{})
	select {
	case in.ch <- func() { f(); close(done) }:
	case <-time.After(wait):
		return
	}
	select {
	case <-done:
	case <-time.After(wait):
	}
}

// ReleaseAll is safe to call from any goroutine (e.g. on disconnect).
func (in *Injector) ReleaseAll() {
	select {
	case in.ch <- in.releaseAll:
	case <-time.After(time.Second):
	}
}

// LockDirect calls LockWorkStation on the injector thread (works when the agent runs as the
// signed-in user, i.e. "run" mode). Returns false if Windows refused.
func (in *Injector) LockDirect() bool {
	ok := false
	in.run(func() {
		r, _, _ := procLockWorkStation.Call()
		ok = r != 0
	}, 2*time.Second)
	return ok
}

// editing waits for the click to do its work and says whether there is a place to type now. The first yes counts.
func (in *Injector) editing() bool {
	for _, d := range []int{50, 90, 160, 250} {
		time.Sleep(time.Duration(d) * time.Millisecond)
		ch := make(chan uintptr, 1)
		in.run(func() { in.attach(); ch <- in.desk }, time.Second)
		select {
		case desk := <-ch:
			if native.Editing(desk) {
				return true
			}
		default:
			return false
		}
	}
	return false
}

// BlockLocal blocks/unblocks the local keyboard and mouse. It runs on the injector thread so
// Blocked() is accurate when it returns. sid records who asked. Unblocking is the safety
// release (on disconnect/stall/shutdown), so its enqueue is never dropped; only a wedged
// injector thread could skip it, and Windows lifts the block itself when that thread dies.
func (in *Injector) BlockLocal(on bool, sid string) bool {
	v := uintptr(0)
	if on {
		v = 1
	}
	done := make(chan struct{})
	fn := func() {
		r, _, e := procBlockInput.Call(v)
		if r == 0 {
			log.Printf("BlockInput(%v): %v", on, e)
		}
		in.mu.Lock()
		if on {
			in.blocked = r != 0
			if in.blocked {
				in.blockedBy = sid
			}
		} else {
			in.blocked, in.blockedBy = false, ""
		}
		in.mu.Unlock()
		close(done)
	}
	enq := 2 * time.Second
	if !on {
		enq = 10 * time.Second // unblock must not be dropped on a brief input flood
	}
	select {
	case in.ch <- fn:
	case <-time.After(enq):
		log.Printf("BlockLocal(%v): injector busy, not applied", on)
		b, _ := in.Blocked()
		return b
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	b, _ := in.Blocked()
	return b
}

// Blocked reports whether local input is blocked and which peer asked for it.
func (in *Injector) Blocked() (bool, string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.blocked, in.blockedBy
}

func setDPIAware() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	procSetProcessDpiCtx.Call(uintptr(^uintptr(3)))
}
