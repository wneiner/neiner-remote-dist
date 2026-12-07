//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
	"golang.org/x/sys/windows"
)

var procImpersonateLoggedOnUser = windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateLoggedOnUser")

// asUser runs f while impersonating the interactive console user, so Windows
// enforces that user's file ACLs instead of the agent's SYSTEM rights. This
// keeps file read/write to what the signed-in person could do themselves: no
// reading SYSTEM-only hives (SAM/SYSTEM), no writing into protected system dirs.
// If no console token is available (already running as the user, or nobody is
// signed in), f runs unchanged.
func asUser(f func()) {
	sid := windows.WTSGetActiveConsoleSessionId()
	if sid == 0xFFFFFFFF {
		f()
		return
	}
	var tok windows.Token
	if err := windows.WTSQueryUserToken(sid, &tok); err != nil {
		f()
		return
	}
	defer tok.Close()
	runtime.LockOSThread() // impersonation is per-thread; don't let the runtime move us
	defer runtime.UnlockOSThread()
	if r, _, _ := procImpersonateLoggedOnUser.Call(uintptr(tok)); r == 0 {
		f()
		return
	}
	defer windows.RevertToSelf()
	f()
}

// userHome returns the profile folder of the user logged into the console session.
func userHome() string {
	sid := windows.WTSGetActiveConsoleSessionId()
	var tok windows.Token
	if err := windows.WTSQueryUserToken(sid, &tok); err == nil {
		defer tok.Close()
		if d, err := tok.GetUserProfileDirectory(); err == nil && d != "" {
			return d
		}
	}
	if h, err := os.UserHomeDir(); err == nil && !strings.Contains(strings.ToLower(h), "systemprofile") {
		return h
	}
	return filepath.Join(os.Getenv("PUBLIC"))
}

func cleanName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, n)
	if n == "" || n == "." || n == ".." {
		n = "upload.bin"
	}
	return n
}

func uniquePath(dir, name string) string {
	p := filepath.Join(dir, name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
}

// humanErr turns file system errors into something a non-technical person can read.
func humanErr(err error) string {
	if err == nil {
		return ""
	}
	var errno windows.Errno
	if errors.As(err, &errno) {
		switch errno {
		case windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION:
			return "That file is open in another program. Close it and try again"
		case windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL:
			return "The disk on this PC is full"
		case windows.ERROR_NOT_READY:
			return "That drive isn't ready (no disc or card inserted?)"
		}
	}
	switch {
	case os.IsPermission(err):
		return "Windows won't let us open this (access denied)"
	case os.IsNotExist(err):
		return "That file or folder no longer exists"
	}
	return "Something went wrong with that file"
}

// FileChannel implements the "file" data channel:
//
//	browser -> host: {"put":name,"size":n,"dir":optional} , binary chunks..., {"end":true}
//	host -> browser: {"put_ok":path,"name":name} or {"error":...}
//	browser -> host: {"get":path}   host -> browser: {"meta":name,"size":n}, chunks..., {"end":true}
//	browser -> host: {"ls":path}    host -> browser: {"ls":path,"parent":p,"entries":[...]}
//	browser -> host: {"cancel":true} aborts the current upload (partial file deleted) and download
type FileChannel struct {
	dc *webrtc.DataChannel

	// upload state: only touched from the channel's message callback (and OnClose)
	upMu sync.Mutex
	f    *os.File
	path string
	got  int64
	want int64

	// download state
	dlBusy   atomic.Bool
	dlMu     sync.Mutex
	dlCancel chan struct{}
	done     chan struct{} // closed when the channel closes
	doneOnce sync.Once
	low      chan struct{}
}

func NewFileChannel(dc *webrtc.DataChannel) *FileChannel {
	fc := &FileChannel{dc: dc, done: make(chan struct{}), low: make(chan struct{}, 1)}
	dc.SetBufferedAmountLowThreshold(1 << 20)
	dc.OnBufferedAmountLow(func() {
		select {
		case fc.low <- struct{}{}:
		default:
		}
	})
	dc.OnMessage(fc.onMessage)
	dc.OnClose(func() {
		fc.doneOnce.Do(func() { close(fc.done) })
		fc.abortUpload()
		fc.cancelDownload()
	})
	return fc
}

// abortUpload closes and deletes a partially received file.
func (fc *FileChannel) abortUpload() {
	fc.upMu.Lock()
	defer fc.upMu.Unlock()
	if fc.f != nil {
		fc.f.Close()
		os.Remove(fc.path)
		fc.f = nil
	}
}

func (fc *FileChannel) cancelDownload() {
	fc.dlMu.Lock()
	if fc.dlCancel != nil {
		close(fc.dlCancel)
		fc.dlCancel = nil
	}
	fc.dlMu.Unlock()
}

func (fc *FileChannel) onMessage(m webrtc.DataChannelMessage) {
	if !m.IsString {
		fc.upMu.Lock()
		var failed error
		if fc.f != nil {
			n, err := fc.f.Write(m.Data)
			fc.got += int64(n)
			if err != nil {
				failed = err
			}
		}
		fc.upMu.Unlock()
		if failed != nil {
			fc.abortUpload()
			fc.sendJSON(map[string]any{"error": "Couldn't save the file: " + humanErr(failed)})
		}
		return
	}
	var req struct {
		Put    string  `json:"put"`
		Size   int64   `json:"size"`
		Dir    string  `json:"dir"`
		End    bool    `json:"end"`
		Cancel bool    `json:"cancel"`
		Get    string  `json:"get"`
		Ls     *string `json:"ls"`
	}
	if json.Unmarshal(m.Data, &req) != nil {
		return
	}
	switch {
	case req.Cancel:
		fc.abortUpload()
		fc.cancelDownload()
	case req.Put != "":
		fc.abortUpload()
		dir := req.Dir
		if dir == "" {
			dir = filepath.Join(userHome(), "Downloads")
		}
		var f *os.File
		var p string
		var err error
		asUser(func() { // create at the signed-in user's privilege, not SYSTEM's
			if err = os.MkdirAll(dir, 0o755); err != nil {
				return
			}
			p = uniquePath(dir, cleanName(req.Put))
			f, err = os.Create(p)
		})
		if err != nil {
			fc.sendJSON(map[string]any{"error": "Couldn't save the file: " + humanErr(err)})
			return
		}
		fc.upMu.Lock()
		fc.f, fc.path, fc.got, fc.want = f, p, 0, req.Size
		fc.upMu.Unlock()
	case req.End:
		fc.upMu.Lock()
		f, p, got, want := fc.f, fc.path, fc.got, fc.want
		fc.f = nil
		fc.upMu.Unlock()
		if f == nil {
			return
		}
		cerr := f.Close()
		if got != want || cerr != nil {
			os.Remove(p)
			fc.sendJSON(map[string]any{"error": "Upload incomplete, file was not saved"})
			return
		}
		fc.sendJSON(map[string]any{"put_ok": p, "name": filepath.Base(p)})
	case req.Ls != nil:
		fc.list(*req.Ls)
	case req.Get != "":
		if !fc.dlBusy.CompareAndSwap(false, true) {
			fc.sendJSON(map[string]any{"error": "Another download is in progress"})
			return
		}
		cancel := make(chan struct{})
		fc.dlMu.Lock()
		fc.dlCancel = cancel
		fc.dlMu.Unlock()
		go func() {
			defer fc.dlBusy.Store(false)
			fc.send(req.Get, cancel)
			fc.dlMu.Lock()
			if fc.dlCancel == cancel {
				fc.dlCancel = nil
			}
			fc.dlMu.Unlock()
		}()
	}
}

type entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
}

func (fc *FileChannel) list(p string) {
	if p == "" {
		p = userHome()
	}
	p = filepath.Clean(p)
	out := map[string]any{"ls": p, "parent": filepath.Dir(p)}
	if p == "\\" || strings.EqualFold(p, "drives") {
		var ents []entry
		asUser(func() {
			for c := 'A'; c <= 'Z'; c++ {
				d := string(c) + `:\`
				if _, err := os.Stat(d); err == nil {
					ents = append(ents, entry{Name: d, Dir: true})
				}
			}
		})
		out["ls"], out["parent"], out["entries"] = "drives", "drives", ents
		fc.sendJSON(out)
		return
	}
	var des []os.DirEntry
	var err error
	asUser(func() { des, err = os.ReadDir(p) }) // list at the signed-in user's privilege
	if err != nil {
		out["error"] = humanErr(err)
	}
	ents := make([]entry, 0, len(des))
	for _, d := range des {
		info, err := d.Info()
		if err != nil {
			continue
		}
		ents = append(ents, entry{Name: d.Name(), Dir: d.IsDir(), Size: info.Size(), Mod: info.ModTime().Unix()})
	}
	sort.Slice(ents, func(i, j int) bool {
		if ents[i].Dir != ents[j].Dir {
			return ents[i].Dir
		}
		return strings.ToLower(ents[i].Name) < strings.ToLower(ents[j].Name)
	})
	if len(p) <= 3 { // drive root: parent is the drive list
		out["parent"] = "drives"
	}
	out["entries"] = ents
	fc.sendJSON(out)
}

func (fc *FileChannel) sendJSON(v any) {
	b, _ := json.Marshal(v)
	fc.dc.SendText(string(b))
}

// send streams one file. It never blocks forever: it gives up when the channel closes,
// the browser cancels, or the channel makes no progress for 15 s.
func (fc *FileChannel) send(p string, cancel chan struct{}) {
	var f *os.File
	var err error
	asUser(func() { f, err = os.Open(p) }) // read at the signed-in user's privilege, not SYSTEM's
	if err != nil {
		fc.sendJSON(map[string]any{"error": humanErr(err)})
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		fc.sendJSON(map[string]any{"error": humanErr(err)})
		return
	}
	if st.IsDir() {
		fc.sendJSON(map[string]any{"error": "That's a folder. Open it and pick a file instead"})
		return
	}
	// drain a stale low-water signal from an earlier download
	select {
	case <-fc.low:
	default:
	}
	fc.sendJSON(map[string]any{"meta": filepath.Base(p), "size": st.Size()})
	buf := make([]byte, 60*1024)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			for fc.dc.BufferedAmount() > 4<<20 {
				select {
				case <-fc.low:
				case <-fc.done:
					return
				case <-cancel:
					return
				case <-time.After(15 * time.Second):
					fc.sendJSON(map[string]any{"error": "The download stalled. Please try again"})
					return
				}
			}
			select {
			case <-fc.done:
				return
			case <-cancel:
				return
			default:
			}
			if e := fc.dc.Send(buf[:n]); e != nil {
				return
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			fc.sendJSON(map[string]any{"error": humanErr(err)})
			return
		}
	}
	fc.sendJSON(map[string]any{"end": true})
}
