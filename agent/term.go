//go:build windows

package main

// A real terminal: a shell on this PC behind a Windows pseudo console, its screen drawn by the viewer's page.
//
//	viewer -> host: {"open":{"as":"admin|user|system","shell":"ps|cmd","cols":120,"rows":30}} or {"attach":id,"cols":..,"rows":..},
//	                {"size":[cols,rows]}, {"kill":true}, and raw bytes: what is typed
//	host -> viewer: {"id":id,"as":..,"who":..,"can":[..]}, {"exit":code}, {"err":".."}, and raw bytes: what it prints
//
// A connection that breaks doesn't end the shell. It goes on for ten minutes, and whoever comes back finds it where it was.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/pion/webrtc/v4"
	"golang.org/x/sys/windows"
)

const (
	termKeep   = 10 * time.Minute
	termScroll = 256 << 10 // how much of what it printed a returning viewer gets to see again
	termMost   = 8
)

type term struct {
	id, as, who string
	mu          sync.Mutex
	dc          *webrtc.DataChannel // nil while nobody is looking
	past        []byte
	con         windows.Handle
	proc        windows.Handle
	in          *os.File
	keys        chan []byte
	over        chan struct{} // closed when the shell has ended
	gone        bool
	code        uint32
	bye         *time.Timer
	low         chan struct{}
}

var (
	termsMu sync.Mutex
	terms   = map[string]*term{}
	opening int // on their way into terms
)

type termOpen struct {
	As    string `json:"as"`
	Shell string `json:"shell"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}

func termSize(cols, rows int) windows.Coord {
	return windows.Coord{X: int16(min(max(cols, 20), 500)), Y: int16(min(max(rows, 5), 200))}
}

// ServeTerm runs one terminal on a channel the viewer opened.
func ServeTerm(dc *webrtc.DataChannel) {
	var t *term
	say := func(v any) { b, _ := json.Marshal(v); dc.SendText(string(b)) }
	dc.SetBufferedAmountLowThreshold(256 << 10)
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if !m.IsString {
			if t != nil {
				select {
				case t.keys <- m.Data:
				default: // the program isn't reading and thousands of keys are waiting
				}
			}
			return
		}
		var req struct {
			Open   *termOpen `json:"open"`
			Attach string    `json:"attach"`
			Cols   int       `json:"cols"`
			Rows   int       `json:"rows"`
			Size   *[2]int   `json:"size"`
			Kill   bool      `json:"kill"`
		}
		if json.Unmarshal(m.Data, &req) != nil {
			return
		}
		switch {
		case req.Open != nil && t == nil:
			n, err := startTerm(*req.Open)
			if err != nil {
				log.Printf("terminal: %v", err)
				m := map[string]any{"err": err.Error()}
				if errors.Is(err, errNoUser) {
					m["err"], m["can"] = "Nobody is signed in on that PC. To open a terminal as Windows itself, choose SYSTEM above", []string{"system"}
				}
				say(m)
				return
			}
			t = n
			log.Printf("terminal %s opened as %s (%s)", t.id[:8], t.as, t.who)
			theTray.Balloon("neiner//remote", theTray.helperName()+" opened a terminal on this PC.")
			t.attach(dc, say)
		case req.Attach != "" && t == nil:
			termsMu.Lock()
			n := terms[req.Attach]
			termsMu.Unlock()
			if n == nil {
				say(map[string]any{"err": "That terminal has ended", "over": true})
				return
			}
			t = n
			t.attach(dc, say)
			t.nudge(termSize(req.Cols, req.Rows))
		case req.Size != nil && t != nil:
			t.resize(termSize(req.Size[0], req.Size[1]))
		case req.Kill && t != nil:
			t.end()
		}
	})
	dc.OnClose(func() {
		if t != nil {
			t.detach(dc)
		}
	})
}

// termTokens are the ways a shell can run here right now: as the person signed in with full rights if they are an
// administrator, as they are, or as Windows itself. admin and user are 0 when that isn't possible.
func termTokens() (admin, user windows.Token, who string) {
	tok, err := consoleUserToken()
	if err != nil {
		return 0, 0, ""
	}
	who = tokenUserName(tok)
	if tok.IsElevated() { // Windows' permission question is switched off, or this is the built-in administrator
		return tok, 0, who
	}
	if full, err := tok.GetLinkedToken(); err == nil {
		if full.IsElevated() {
			admin = full
		} else {
			full.Close()
		}
	}
	return admin, tok, who
}

func startTerm(o termOpen) (*term, error) {
	if windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find() != nil {
		return nil, errors.New("this version of Windows is too old for a terminal. Run a command under Manage does work")
	}
	termsMu.Lock()
	full := len(terms)+opening >= termMost
	if !full {
		opening++
		defer func() { termsMu.Lock(); opening--; termsMu.Unlock() }()
	}
	termsMu.Unlock()
	if full {
		return nil, errors.New("too many terminals are open on that PC. Close one first")
	}
	admin, user, who := termTokens()
	defer admin.Close()
	defer user.Close()
	var tok windows.Token
	switch {
	case o.As != "user" && o.As != "system" && admin != 0:
		o.As, tok = "admin", admin
	case o.As != "system" && user != 0: // also when full rights were asked for and that person has none
		o.As, tok = "user", user
	case o.As == "system":
		who = "SYSTEM"
	default: // never SYSTEM without being asked for it by name
		return nil, errNoUser
	}

	var inR, inW, outR, outW, con windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, err
	}
	err := windows.CreatePseudoConsole(termSize(o.Cols, o.Rows), inR, outW, 0, &con)
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)
	fail := func(what string, err error) (*term, error) {
		if con != 0 {
			go windows.ClosePseudoConsole(con)
		}
		windows.CloseHandle(inW)
		windows.CloseHandle(outR)
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if err != nil {
		return fail("couldn't make a console", err)
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fail("couldn't start the shell", err)
	}
	defer attrs.Delete()
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&con)), unsafe.Sizeof(con)); err != nil {
		return fail("couldn't start the shell", err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES // none: the shell must take the console's, not ours
	si.Desktop = windows.StringToUTF16Ptr(`winsta0\default`)
	line := `"` + sys32("powershell.exe") + `" -NoLogo -ExecutionPolicy Bypass`
	if o.Shell == "cmd" {
		line = `"` + sys32("cmd.exe") + `"`
	}
	dir := filepath.Dir(sys32("cmd.exe"))
	var env *uint16
	envTok := tok
	if tok == 0 {
		envTok = windows.GetCurrentProcessToken()
	}
	if windows.CreateEnvironmentBlock(&env, envTok, false) == nil {
		defer windows.DestroyEnvironmentBlock(env)
	}
	if tok != 0 {
		if d, err := tok.GetUserProfileDirectory(); err == nil && d != "" {
			dir = d
		}
	}
	var pi windows.ProcessInformation
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT
	cmd, wd := windows.StringToUTF16Ptr(line), windows.StringToUTF16Ptr(dir)
	if tok != 0 {
		err = windows.CreateProcessAsUser(tok, nil, cmd, nil, nil, false, flags, env, wd, &si.StartupInfo, &pi)
	} else {
		err = windows.CreateProcess(nil, cmd, nil, nil, false, flags, env, wd, &si.StartupInfo, &pi)
	}
	if err != nil {
		return fail("couldn't start the shell", err)
	}
	windows.CloseHandle(pi.Thread)
	id := make([]byte, 16)
	rand.Read(id)
	t := &term{id: hex.EncodeToString(id), as: o.As, who: who, con: con, proc: pi.Process, in: os.NewFile(uintptr(inW), "in"), keys: make(chan []byte, 512), over: make(chan struct{}), low: make(chan struct{}, 1)}
	termsMu.Lock()
	terms[t.id] = t
	termsMu.Unlock()
	go t.typing()
	read := make(chan struct{})
	go t.printing(os.NewFile(uintptr(outR), "out"), read)
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		windows.GetExitCodeProcess(pi.Process, &t.code)
		time.Sleep(150 * time.Millisecond) // its last words
		windows.ClosePseudoConsole(con)    // and with it whatever it left running in this console
		<-read
		t.mu.Lock()
		t.gone = true
		if t.bye != nil {
			t.bye.Stop()
		}
		dc := t.dc
		t.mu.Unlock()
		windows.CloseHandle(pi.Process)
		close(t.over)
		termsMu.Lock()
		delete(terms, t.id)
		termsMu.Unlock()
		log.Printf("terminal %s ended (%d)", t.id[:8], int32(t.code))
		if dc != nil {
			b, _ := json.Marshal(map[string]any{"exit": int32(t.code)})
			dc.SendText(string(b))
		}
	}()
	return t, nil
}

func (t *term) typing() {
	defer t.in.Close()
	for {
		select {
		case <-t.over:
			return
		case b := <-t.keys:
			t.in.Write(b) // fails once the console is gone, and then over follows
		}
	}
}

// printing carries what the console prints to whoever is looking, and keeps the last of it. A slow line slows the
// program down, as a slow screen would.
func (t *term) printing(out *os.File, done chan struct{}) {
	defer close(done)
	defer out.Close()
	buf := make([]byte, 16<<10)
	for {
		n, err := out.Read(buf)
		if n > 0 {
			t.mu.Lock()
			if t.past = append(t.past, buf[:n]...); len(t.past) > termScroll*2 {
				t.past = append([]byte(nil), t.past[len(t.past)-termScroll:]...)
			}
			dc := t.dc
			if dc != nil {
				dc.Send(buf[:n])
			}
			t.mu.Unlock()
			for dc != nil && dc.BufferedAmount() > 1<<20 && dc.ReadyState() == webrtc.DataChannelStateOpen {
				select {
				case <-t.low:
				case <-time.After(200 * time.Millisecond):
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (t *term) attach(dc *webrtc.DataChannel, say func(any)) {
	admin, user, _ := termTokens()
	can := []string{}
	if admin != 0 {
		can = append(can, "admin")
		admin.Close()
	}
	if user != 0 {
		can = append(can, "user")
		user.Close()
	}
	dc.OnBufferedAmountLow(func() {
		select {
		case t.low <- struct{}{}:
		default:
		}
	})
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.bye != nil {
		t.bye.Stop()
	}
	say(map[string]any{"id": t.id, "as": t.as, "who": t.who, "can": append(can, "system")})
	if t.dc != nil && t.dc != dc {
		go t.dc.Close() // taken over
	}
	past := t.past
	if len(past) > termScroll {
		past = past[len(past)-termScroll:]
	}
	for len(past) > 0 {
		n := min(len(past), 16<<10)
		dc.Send(past[:n])
		past = past[n:]
	}
	t.dc = dc
}

func (t *term) detach(dc *webrtc.DataChannel) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dc != dc || t.gone {
		return
	}
	t.dc = nil
	t.bye = time.AfterFunc(termKeep, t.end)
}

func (t *term) resize(c windows.Coord) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.gone {
		windows.ResizePseudoConsole(t.con, c)
	}
}

// nudge has the program draw itself again at the size it is looked at now.
func (t *term) nudge(c windows.Coord) {
	t.resize(windows.Coord{X: c.X, Y: c.Y + 1})
	time.AfterFunc(120*time.Millisecond, func() { t.resize(c) })
}

func (t *term) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.gone {
		windows.TerminateProcess(t.proc, 0)
	}
}

func endTerms() {
	termsMu.Lock()
	defer termsMu.Unlock()
	for _, t := range terms {
		go t.end()
	}
}
