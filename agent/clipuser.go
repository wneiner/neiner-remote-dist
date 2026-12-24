//go:build windows

package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"
)

// Windows keeps part of what is on the clipboard from a program that has more rights than the one that put
// it there. Text and pictures get through, copied files and the mark that password managers leave do not. This
// app runs as SYSTEM, so while someone is watching, a second copy of it runs as the person signed in and does the
// looking. It writes what it sees to a pipe, and ends when the pipe does.

const maxClipHead = 32 << 20 // bytes of JSON: 4 million characters at their longest

type clipUser struct {
	seen  chan clipSeen
	cmd   *exec.Cmd
	in    io.WriteCloser
	alive *atomic.Bool
	rich  bool
	retry time.Time
	quiet bool // the reason it isn't there was logged before
}

// running starts it if need be. False means there is none: nobody is signed in, or we are the user ourselves.
func (u *clipUser) running(since uint32, rich bool) bool {
	if u.cmd != nil && !u.alive.Load() {
		u.stop()
		u.retry = time.Now().Add(20 * time.Second)
	}
	if u.cmd == nil {
		if time.Now().Before(u.retry) {
			return false
		}
		u.retry = time.Now().Add(3 * time.Second)
		if err := u.start(since); err != nil {
			if !errors.Is(err, errNoUser) && !u.quiet {
				u.quiet = true
				log.Printf("clipboard: looking at it ourselves: %v", err)
			}
			return false
		}
		u.rich = false
	}
	if rich != u.rich {
		u.rich = rich
		u.in.Write([]byte{map[bool]byte{false: '0', true: '1'}[rich]})
	}
	return true
}

func (u *clipUser) start(since uint32) error {
	tok, err := consoleUserToken()
	if err != nil {
		return err
	}
	defer tok.Close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "clipwatch", strconv.FormatUint(uint64(since), 10))
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(tok), HideWindow: true, CreationFlags: 0x08000000 /*CREATE_NO_WINDOW*/}
	cmd.Dir = filepath.Dir(sys32("cmd.exe"))
	if cmd.Env, err = tok.Environ(false); err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		return err
	}
	alive := new(atomic.Bool)
	alive.Store(true)
	u.cmd, u.in, u.alive = cmd, in, alive
	go func() {
		r := bufio.NewReaderSize(out, 1<<16)
		for {
			s, err := readSeen(r)
			if err != nil {
				if err != io.EOF {
					log.Printf("clipboard: %v", err)
				}
				break
			}
			if alive.Load() {
				select {
				case u.seen <- s:
				case <-time.After(10 * time.Second):
				}
			}
		}
		alive.Store(false)
		time.AfterFunc(2*time.Second, func() { cmd.Process.Kill() })
		cmd.Wait()
	}()
	return nil
}

func (u *clipUser) stop() {
	if u.cmd != nil {
		u.alive.Store(false)
		u.in.Close()
		u.cmd = nil
	}
	u.retry = time.Time{}
}

// One thing seen is a line of its own: the size of the JSON, the size of the picture, and then those two.
func writeSeen(w io.Writer, s clipSeen, pic []byte) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	head := binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, uint32(len(b))), uint32(len(pic)))
	_, err = w.Write(append(append(head, b...), pic...))
	return err
}

func readSeen(r io.Reader) (s clipSeen, err error) {
	var head [8]byte
	if _, err = io.ReadFull(r, head[:]); err != nil {
		return s, err
	}
	n, m := binary.LittleEndian.Uint32(head[:]), binary.LittleEndian.Uint32(head[4:])
	if n > maxClipHead || m > maxClipPic {
		return s, errors.New("the copy that watches the clipboard makes no sense")
	}
	b := make([]byte, n+m)
	if _, err = io.ReadFull(r, b); err != nil {
		return s, err
	}
	if err = json.Unmarshal(b[:n], &s); err == nil && m > 0 {
		s.pic, s.isPNG = b[n:], true
	}
	return s, err
}

// clipWatch is that second copy.
func clipWatch(since uint32) {
	log.SetOutput(io.Discard) // the log is not the user's to write to
	var rich atomic.Bool
	go func() {
		b := make([]byte, 1)
		for {
			if _, err := os.Stdin.Read(b); err != nil {
				os.Exit(0)
			}
			rich.Store(b[0] == '1')
		}
	}()
	runtime.LockOSThread()
	hwnd := clipWindow()
	time.Sleep(50 * time.Millisecond) // so that what was copied before this began goes over whole
	for ; ; time.Sleep(300 * time.Millisecond) {
		before := since
		s, ok := clipLook(hwnd, &since, rich.Load())
		if since == before {
			continue
		}
		if !ok {
			s = clipSeen{Seq: since} // nothing to tell, only that it was looked at
		}
		var pic []byte
		if s.pic != nil {
			pic, _, _ = s.png()
		}
		if writeSeen(os.Stdout, s, pic) != nil {
			return
		}
	}
}
