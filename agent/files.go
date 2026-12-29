//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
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
// When it already runs as a person, f runs as it is. As SYSTEM with nobody to act for, or when
// Windows won't let us, f does not run at all: it must never quietly get SYSTEM's rights instead.
func asUser(f func()) error {
	if !isSystem() {
		f()
		return nil
	}
	sid := windows.WTSGetActiveConsoleSessionId()
	if sid == 0xFFFFFFFF {
		return errNoUser
	}
	var tok windows.Token
	if err := windows.WTSQueryUserToken(sid, &tok); err != nil {
		return errNoUser
	}
	defer tok.Close()
	runtime.LockOSThread() // impersonation is per-thread; don't let the runtime move us
	defer runtime.UnlockOSThread()
	if r, _, e := procImpersonateLoggedOnUser.Call(uintptr(tok)); r == 0 {
		log.Printf("acting as the person signed in: %v", e)
		return errNoUser
	}
	defer windows.RevertToSelf()
	f()
	return nil
}

var isSystem = sync.OnceValue(func() bool {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && tu.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
})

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
	n = n[strings.LastIndexAny(n, `/\`)+1:] // not filepath.Base: it takes the "12:" of "12:30 notes.txt" for a drive
	n = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, n)
	n = strings.TrimRight(n, ". ") // Windows drops these, and "a." would then be some other file
	if r := []rune(n); len(r) > 180 {
		ext := []rune(filepath.Ext(n))
		if len(ext) > 20 {
			ext = nil
		}
		n = string(r[:180-len(ext)]) + string(ext)
	}
	if n == "" {
		n = "upload.bin"
	}
	if reservedName.MatchString(n) { // NUL.txt is not a file but a hole: what's sent there is gone
		n = "_" + n
	}
	return n
}

var reservedName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9]|conin\$|conout\$)(\.|$)`)

// createNew makes a file that wasn't there yet: name, or "name (1)", "name (2)"...
func createNew(dir, name string) (*os.File, string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; ; i++ {
		p := filepath.Join(dir, name)
		if i > 0 {
			p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
		if err == nil || !os.IsExist(err) || i >= 999 {
			return f, p, err
		}
	}
}

// humanErr turns file system errors into something a non-technical person can read.
func humanErr(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errNoUser) {
		return "Nobody is signed in on that PC, so its files can't be used yet"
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
//
// put and get may carry an "id", which comes back in every answer about that transfer. A listing
// too big for one message comes in several, all but the last with "more":true.
type FileChannel struct {
	dc *webrtc.DataChannel

	// upload state: only touched from the channel's message callback (and OnClose)
	upMu sync.Mutex
	f    *os.File
	path string
	got  int64
	want int64
	upID int64

	// download state
	dlMu     sync.Mutex
	dlCancel chan struct{} // nil when none is running or it was just cancelled
	dlDone   chan struct{} // closed when the latest one has really stopped
	done     chan struct{} // closed when the channel closes
	doneOnce sync.Once
	low      chan struct{}

	// Folders are read beside the channel: one on a network drive that is gone can take a minute.
	lsNew atomic.Int64 // number of the newest request, only its answer is sent
	lsMu  sync.Mutex

	// Files on their way to the clipboard: the nth of so many, and the folder they wait in.
	clip      *Clipboard
	pic       func(id int64) []byte // the picture last copied on this PC
	upClip    [2]int
	upPic     bool
	clipDir   string
	clipPaths []string
}

func NewFileChannel(dc *webrtc.DataChannel, clip *Clipboard, pic func(int64) []byte) *FileChannel {
	fc := &FileChannel{dc: dc, clip: clip, pic: pic, done: make(chan struct{}), low: make(chan struct{}, 1)}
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

// newClipDir makes a folder for files that are only passing through the clipboard, and clears out
// those of the days before. Pasting copies them to wherever they belong.
func newClipDir() (dir string) {
	asUser(func() {
		base := filepath.Join(userHome(), "AppData", "Local", "Temp", "neiner-remote-paste")
		old, _ := os.ReadDir(base)
		for _, d := range old {
			if i, err := d.Info(); err == nil && time.Since(i.ModTime()) > 24*time.Hour {
				os.RemoveAll(filepath.Join(base, d.Name()))
			}
		}
		if os.MkdirAll(base, 0o700) == nil {
			if d, err := os.MkdirTemp(base, ""); err == nil {
				dir = d
			}
		}
	})
	return dir
}

func (fc *FileChannel) toClipboard(paths []string, pic bool) string {
	const no = "Windows didn't let us use the clipboard on this PC. Try once more"
	if !pic || len(paths) != 1 {
		if !fc.clip.SetFiles(paths) {
			return no
		}
		return ""
	}
	var b []byte
	asUser(func() { b, _ = os.ReadFile(paths[0]); os.Remove(paths[0]) })
	if len(b) > maxClipPic {
		return "That picture is too big for the clipboard. Send it as a file"
	}
	if _, _, ok := pngInfo(b); !ok {
		return "That isn't a picture, or one with too many pixels for the clipboard"
	}
	if !fc.clip.SetPicture(b) {
		return no
	}
	return ""
}

// abortUpload closes and deletes a partially received file.
func (fc *FileChannel) abortUpload() {
	fc.upMu.Lock()
	defer fc.upMu.Unlock()
	if fc.f != nil {
		fc.f.Close()
		p := fc.path
		asUser(func() { os.Remove(p) }) // like creating it: never more than the signed-in user may do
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
		id := fc.upID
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
			fc.fail(id, "Couldn't save the file: "+humanErr(failed))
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
		ID     int64   `json:"id"`
		Clip   [2]int  `json:"clip"`   // put: this is file n of m for the clipboard
		Pic    bool    `json:"pic"`    // put: a picture rather than a file
		GetPic int64   `json:"getpic"` // the picture with this number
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
		if req.Clip[0] > 0 {
			if req.Clip[0] == 1 {
				fc.clipDir, fc.clipPaths = newClipDir(), nil
			}
			dir = fc.clipDir
		}
		if dir == "" {
			dir = filepath.Join(userHome(), "Downloads")
		}
		var f *os.File
		var p string
		var err error
		if e := asUser(func() { // create at the signed-in user's privilege, not SYSTEM's
			if err = os.MkdirAll(dir, 0o755); err != nil {
				return
			}
			f, p, err = createNew(dir, cleanName(req.Put))
		}); e != nil {
			err = e
		}
		if err != nil {
			fc.fail(req.ID, "Couldn't save the file: "+humanErr(err))
			return
		}
		fc.upMu.Lock()
		fc.f, fc.path, fc.got, fc.want, fc.upID, fc.upClip, fc.upPic = f, p, 0, req.Size, req.ID, req.Clip, req.Pic
		fc.upMu.Unlock()
	case req.End:
		fc.upMu.Lock()
		f, p, got, want, id := fc.f, fc.path, fc.got, fc.want, fc.upID
		fc.f = nil
		fc.upMu.Unlock()
		if f == nil {
			return
		}
		cerr := f.Close()
		if got != want || cerr != nil {
			asUser(func() { os.Remove(p) })
			fc.fail(id, "Upload incomplete, file was not saved")
			return
		}
		if fc.upClip[0] > 0 {
			fc.clipPaths = append(fc.clipPaths, p)
			if len(fc.clipPaths) >= fc.upClip[1] {
				paths, pic := fc.clipPaths, fc.upPic
				go func() { // a big picture takes a moment
					if msg := fc.toClipboard(paths, pic); msg != "" {
						fc.fail(id, msg)
						return
					}
					fc.sendJSON(map[string]any{"put_ok": p, "name": filepath.Base(p), "id": id, "clip": true})
				}()
				return
			}
		}
		fc.sendJSON(map[string]any{"put_ok": p, "name": filepath.Base(p), "id": id})
	case req.Ls != nil:
		go fc.list(*req.Ls, fc.lsNew.Add(1))
	case req.Get != "" || req.GetPic != 0:
		cancel, done := make(chan struct{}), make(chan struct{})
		fc.dlMu.Lock()
		if fc.dlCancel != nil {
			fc.dlMu.Unlock()
			fc.fail(req.ID, "Another download is in progress")
			return
		}
		prev := fc.dlDone
		fc.dlCancel, fc.dlDone = cancel, done
		fc.dlMu.Unlock()
		go func() {
			defer close(done)
			if prev != nil {
				<-prev // one that was just cancelled needs a moment to notice
			}
			if req.GetPic != 0 {
				if b := fc.pic(req.GetPic); b == nil {
					fc.fail(req.ID, "Something else has been copied there since")
				} else {
					fc.stream("picture.png", int64(len(b)), bytes.NewReader(b), req.ID, cancel)
				}
			} else {
				fc.send(req.Get, req.ID, cancel)
			}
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

// drives lists the drives of the signed-in user. A letter that isn't in use says so at once, so one
// that doesn't answer is there but out of reach, like a network drive away from home: it is listed too.
func drives() []entry {
	var there [26]atomic.Bool
	var wg sync.WaitGroup
	for i := range there {
		there[i].Store(true)
		wg.Add(1)
		go func() {
			defer wg.Done()
			asUser(func() { _, err := os.Stat(string(rune('A'+i)) + `:\`); there[i].Store(err == nil) })
		}()
	}
	all := make(chan struct{})
	go func() { wg.Wait(); close(all) }()
	select {
	case <-all:
	case <-time.After(2 * time.Second):
	}
	var ents []entry
	for i := range there {
		if there[i].Load() {
			ents = append(ents, entry{Name: string(rune('A'+i)) + `:\`, Dir: true})
		}
	}
	return ents
}

func (fc *FileChannel) list(p string, n int64) {
	if p == "" {
		p = userHome()
	}
	p = filepath.Clean(p)
	out := map[string]any{"ls": p, "parent": filepath.Dir(p)}
	if p == "\\" || strings.EqualFold(p, "drives") {
		out["ls"], out["parent"] = "drives", "drives"
		fc.sendList(out, drives(), n)
		return
	}
	var des []os.DirEntry
	var err error
	if e := asUser(func() { des, err = os.ReadDir(p) }); e != nil { // list at the signed-in user's privilege
		err = e
	}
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
	fc.sendList(out, ents, n)
}

// sendList sends a listing in messages of under 64 KB, the most the channel takes.
func (fc *FileChannel) sendList(out map[string]any, ents []entry, n int64) {
	fc.lsMu.Lock()
	defer fc.lsMu.Unlock()
	if n != fc.lsNew.Load() {
		return // they have gone on to another folder
	}
	if len(ents) > 20000 {
		ents = ents[:20000]
	}
	from, size := 0, 0
	for i := range ents {
		b, _ := json.Marshal(ents[i])
		if size += len(b) + 1; size > 48<<10 {
			fc.sendJSON(map[string]any{"ls": out["ls"], "parent": out["parent"], "entries": ents[from:i], "more": true})
			from, size = i, len(b)+1
		}
	}
	if ents = ents[from:]; ents == nil {
		ents = []entry{}
	}
	out["entries"] = ents
	fc.sendJSON(out)
}

func (fc *FileChannel) fail(id int64, msg string) {
	fc.sendJSON(map[string]any{"error": msg, "id": id})
}

func (fc *FileChannel) sendJSON(v any) {
	b, _ := json.Marshal(v)
	if err := fc.dc.SendText(string(b)); err != nil {
		log.Printf("files: %v (%d bytes)", err, len(b))
	}
}

// send streams one file. It never blocks forever: it gives up when the channel closes,
// the browser cancels, or the channel makes no progress for 15 s.
func (fc *FileChannel) send(p string, id int64, cancel chan struct{}) {
	var f *os.File
	var err error
	if e := asUser(func() { f, err = os.Open(p) }); e != nil { // read at the signed-in user's privilege, not SYSTEM's
		err = e
	}
	if err != nil {
		fc.fail(id, humanErr(err))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		fc.fail(id, humanErr(err))
		return
	}
	if st.IsDir() {
		fc.fail(id, "That's a folder. Open it and pick a file instead")
		return
	}
	fc.stream(filepath.Base(p), st.Size(), f, id, cancel)
}

func (fc *FileChannel) stream(name string, size int64, f io.Reader, id int64, cancel chan struct{}) {
	// drain a stale low-water signal from an earlier download
	select {
	case <-fc.low:
	default:
	}
	fc.sendJSON(map[string]any{"meta": name, "size": size, "id": id})
	buf := make([]byte, 60*1024)
	pace := &fsPace{rtt: fsRTT(fc.dc)} // the picture and the mouse share this line
	for {
		k := len(buf)
		if pace.limit() < 512<<10 {
			k /= 4
		}
		n, err := f.Read(buf[:k])
		if n > 0 {
			for still, was := time.Now(), fc.dc.BufferedAmount(); fc.dc.BufferedAmount() > 0 && fc.dc.BufferedAmount()+uint64(n) > pace.limit(); {
				if now := fc.dc.BufferedAmount(); now < was { // slow, but it moves
					still, was = time.Now(), now
				}
				select {
				case <-fc.low:
				case <-fc.done:
					return
				case <-cancel:
					return
				case <-time.After(8 * time.Millisecond):
					if time.Since(still) > 20*time.Second {
						fc.fail(id, "The download stalled. Please try again")
						return
					}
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
			pace.next(uint64(n), fc.dc.BufferedAmount())
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			fc.fail(id, humanErr(err))
			return
		}
	}
	fc.sendJSON(map[string]any{"end": true, "id": id})
}
