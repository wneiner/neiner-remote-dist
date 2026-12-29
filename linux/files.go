//go:build linux

package main

// Files over the connection. The messages are described in agent/files.go.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pion/webrtc/v4"
)

func cleanName(n string) string {
	n = n[strings.LastIndexAny(n, `/\`)+1:]
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return '_'
		}
		return r
	}, n)
	for len(n) > 240 { // bytes: that is what Linux counts
		ext := filepath.Ext(n)
		if len(ext) > 20 {
			ext = ""
		}
		r := []rune(strings.TrimSuffix(n, ext))
		n = string(r[:len(r)-1]) + ext
	}
	if n == "" || n == "." || n == ".." {
		n = "upload.bin"
	}
	return n
}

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

func humanErr(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT):
		return "The disk on this machine is full"
	case errors.Is(err, syscall.EROFS):
		return "That disk can only be read"
	case os.IsPermission(err):
		return person().Name + " isn't allowed to do that here"
	case os.IsNotExist(err):
		return "That file or folder no longer exists"
	case errors.Is(err, errAsUser):
		return err.Error()
	}
	return "Something went wrong with that file"
}

type FileChannel struct {
	dc *webrtc.DataChannel

	upMu sync.Mutex
	f    *os.File
	path string
	got  int64
	want int64
	upID int64

	dlMu     sync.Mutex
	dlCancel chan struct{}
	dlDone   chan struct{}

	done     chan struct{}
	doneOnce sync.Once
	low      chan struct{}

	lsNew atomic.Int64
	lsMu  sync.Mutex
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
		p := fc.path
		asUser(func() error { return os.Remove(p) }) // like creating it: never more than that person may do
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
		Clip   [2]int  `json:"clip"` // put: this is file n of m for the clipboard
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
			fc.fail(req.ID, "Pictures and files can't go on the clipboard of a Linux machine yet. Send it as a file")
			return
		}
		if dir == "" {
			dir = filepath.Join(person().Home, "Downloads")
		}
		var f *os.File
		var p string
		var err error
		err = asUser(func() error {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			var err error
			f, p, err = createNew(dir, cleanName(req.Put))
			if err == nil {
				f.Chmod(0o644)
			}
			return err
		})
		if err != nil {
			fc.fail(req.ID, "Couldn't save the file: "+humanErr(err))
			return
		}
		fc.upMu.Lock()
		fc.f, fc.path, fc.got, fc.want, fc.upID = f, p, 0, req.Size, req.ID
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
			asUser(func() error { return os.Remove(p) })
			fc.fail(id, "Upload incomplete, file was not saved")
			return
		}
		fc.sendJSON(map[string]any{"put_ok": p, "name": filepath.Base(p), "id": id})
	case req.Ls != nil:
		go fc.list(*req.Ls, fc.lsNew.Add(1))
	case req.Get != "":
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
			fc.send(req.Get, req.ID, cancel)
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

func (fc *FileChannel) list(p string, n int64) {
	if p == "" || p == "drives" {
		if p = person().Home; p == "" {
			p = "/"
		}
	}
	p = filepath.Clean("/" + p)
	out := map[string]any{"ls": p, "parent": filepath.Dir(p)}
	var ents []entry
	if err := asUser(func() error {
		des, err := os.ReadDir(p)
		for _, d := range des {
			info, err := os.Stat(filepath.Join(p, d.Name())) // a link counts as what it leads to
			if err != nil {
				if info, err = d.Info(); err != nil {
					continue
				}
			}
			ents = append(ents, entry{Name: d.Name(), Dir: info.IsDir(), Size: info.Size(), Mod: info.ModTime().Unix()})
		}
		return err
	}); err != nil {
		out["error"] = humanErr(err)
	}
	sort.Slice(ents, func(i, j int) bool {
		if ents[i].Dir != ents[j].Dir {
			return ents[i].Dir
		}
		if a, b := strings.HasPrefix(ents[i].Name, "."), strings.HasPrefix(ents[j].Name, "."); a != b {
			return b // hidden ones last
		}
		return strings.ToLower(ents[i].Name) < strings.ToLower(ents[j].Name)
	})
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
	err = asUser(func() error { var err error; f, err = os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0); return err }) // a pipe must not hold us up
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
	if !st.Mode().IsRegular() {
		fc.fail(id, "That isn't an ordinary file")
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
