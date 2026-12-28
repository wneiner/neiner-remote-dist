//go:build linux

package main

// A real terminal: a shell on this machine, its screen drawn by the viewer's page. The messages are those of agent/term.go.
// A connection that breaks doesn't end the shell. It goes on for ten minutes, and whoever comes back finds it where it was.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/pion/webrtc/v4"
)

const (
	termKeep   = 10 * time.Minute
	termScroll = 256 << 10
	termMost   = 8
)

type term struct {
	id, as, who string
	mu          sync.Mutex
	dc          *webrtc.DataChannel // nil while nobody is looking
	past        []byte
	cmd         *exec.Cmd
	tty         *os.File
	keys        chan []byte
	over        chan struct{}
	gone        bool
	bye         *time.Timer
	low         chan struct{}
}

var (
	termsMu sync.Mutex
	terms   = map[string]*term{}
	opening int
)

type termOpen struct {
	As    string `json:"as"`
	Shell string `json:"shell"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
}

func termSize(cols, rows int) *pty.Winsize {
	return &pty.Winsize{Cols: uint16(min(max(cols, 20), 500)), Rows: uint16(min(max(rows, 5), 200))}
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
				say(map[string]any{"err": err.Error()})
				return
			}
			t = n
			log.Printf("terminal %s opened as %s (%s)", t.id[:8], t.as, t.who)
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

func termCan() []string {
	if person().UID == 0 {
		return []string{"admin"}
	}
	return []string{"admin", "user"}
}

func startTerm(o termOpen) (*term, error) {
	termsMu.Lock()
	full := len(terms)+opening >= termMost
	if !full {
		opening++
		defer func() { termsMu.Lock(); opening--; termsMu.Unlock() }()
	}
	termsMu.Unlock()
	if full {
		return nil, errors.New("too many terminals are open on that machine. Close one first")
	}
	a := person()
	if o.As != "user" || a.UID == 0 {
		o.As = "admin"
		a = account{Name: "root", Home: "/root", Groups: []int{0}}
		for _, x := range accounts() {
			if x.UID == 0 {
				a.Home, a.Shell = x.Home, x.Shell
				break
			}
		}
	}
	if _, err := os.Stat(a.Shell); err != nil || a.Shell == "" {
		a.Shell = "/bin/sh"
	}
	c := userCmd(a, a.Shell, "-l")
	c.Env = append(c.Env, "SHELL="+a.Shell, "TERM=xterm-256color", "COLORTERM=truecolor")
	if b, err := os.ReadFile("/etc/default/locale"); err == nil {
		if l := envLines(string(b))["LANG"]; l != "" {
			c.Env = append(c.Env, "LANG="+l)
		}
	}
	if _, err := os.Stat(c.Dir); err != nil {
		c.Dir = "/"
	}
	tty, err := pty.StartWithSize(c, termSize(o.Cols, o.Rows))
	if err != nil {
		return nil, fmt.Errorf("couldn't start the shell: %w", err)
	}
	id := make([]byte, 16)
	rand.Read(id)
	t := &term{id: hex.EncodeToString(id), as: o.As, who: a.Name, cmd: c, tty: tty, keys: make(chan []byte, 512), over: make(chan struct{}), low: make(chan struct{}, 1)}
	os.WriteFile(fmt.Sprintf("/proc/%d/oom_score_adj", c.Process.Pid), []byte("0"), 0) // only the app itself is spared when memory runs out
	termsMu.Lock()
	terms[t.id] = t
	termsMu.Unlock()
	go t.typing()
	read := make(chan struct{})
	go t.printing(tty, read)
	go func() {
		c.Wait()
		select { // its last words; a program it left in the background may keep the line open for ever
		case <-read:
		case <-time.After(300 * time.Millisecond):
		}
		t.mu.Lock()
		t.gone = true
		if t.bye != nil {
			t.bye.Stop()
		}
		dc := t.dc
		t.mu.Unlock()
		close(t.over)
		tty.Close()
		termsMu.Lock()
		delete(terms, t.id)
		termsMu.Unlock()
		code := c.ProcessState.ExitCode()
		log.Printf("terminal %s ended (%d)", t.id[:8], code)
		if dc != nil {
			b, _ := json.Marshal(map[string]any{"exit": code})
			dc.SendText(string(b))
		}
	}()
	return t, nil
}

func (t *term) typing() {
	for {
		select {
		case <-t.over:
			return
		case b := <-t.keys:
			t.tty.Write(b)
		}
	}
}

// printing carries what the console prints to whoever is looking, and keeps the last of it. A slow line slows the
// program down, as a slow screen would.
func (t *term) printing(out *os.File, done chan struct{}) {
	defer close(done)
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
	say(map[string]any{"id": t.id, "as": t.as, "who": t.who, "can": termCan()})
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

func (t *term) resize(c *pty.Winsize) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.gone {
		pty.Setsize(t.tty, c)
	}
}

// nudge has the program draw itself again at the size it is looked at now.
func (t *term) nudge(c *pty.Winsize) {
	d := *c
	d.Rows++
	t.resize(&d)
	time.AfterFunc(120*time.Millisecond, func() { t.resize(c) })
}

func (t *term) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.gone {
		return
	}
	pid := t.cmd.Process.Pid
	syscall.Kill(-pid, syscall.SIGHUP)
	time.AfterFunc(2*time.Second, func() {
		select {
		case <-t.over:
		default:
			syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
}

func endTerms() {
	termsMu.Lock()
	defer termsMu.Unlock()
	for _, t := range terms {
		go t.end()
	}
}
