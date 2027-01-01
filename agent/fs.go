package main

// The file browser's own channel, "fs". This file is the same for Windows and Linux (agent/ and linux/, checked by
// the tests); what differs is in fs_windows.go and fs_linux.go. Everything here runs with the rights of the person
// signed in, never with more.
//
// The browser asks in JSON: {"id":n,"op":"...",...}. Answers carry the same id. File contents are binary messages that
// begin with the id (4 bytes, little endian), in both directions. Several requests can run at once.
//
//	places                     -> {"places":[...]}
//	ls path                    -> {"path","parent","list":[...],"more":true}... the last one without "more"
//	find path q                -> the same, with whole paths in "p"
//	read path off len          -> {"name","size","mod"}, bytes, {"end":true}
//	view path px               -> the same with a small JPEG of a picture
//	zip paths                  -> {"name","size":-1}, bytes, {"end":true,"skipped":n}
//	put dir name size mod      -> {"have":n}: how much is there from before; then bytes from there on, and fin
//	fin                        -> {"ok":true,"path","name"}
//	mkdir path name, ren path name, del paths -> {"ok":true}
//	info, du, copy, move, pack, unzip, open: see fsmore.go
//	stop                       ends the request with that id. An upload that is stopped is deleted, one that is cut off stays to be continued

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	fsChunk  = 60 << 10
	fsAhead  = 4 << 20 // on the way at once, at most
	fsLittle = 48 << 10
	fsPart   = ".nr-part"
	fsMaxAll = 20000 // names in one listing
)

type fsPlace struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Kind  string `json:"kind"` // home desktop documents downloads pictures music videos drive
	Free  uint64 `json:"free,omitempty"`
	Total uint64 `json:"total,omitempty"`
}

type fsEntry struct {
	Name string `json:"n"`
	Path string `json:"p,omitempty"`
	Dir  bool   `json:"d,omitempty"`
	Size int64  `json:"s,omitempty"`
	Mod  int64  `json:"m,omitempty"`
	Hid  bool   `json:"h,omitempty"`
	Far  bool   `json:"c,omitempty"` // only in the cloud: opening it would fetch it first
}

type fsReq struct {
	ID    uint32   `json:"id"`
	Op    string   `json:"op"`
	Path  string   `json:"path"`
	Paths []string `json:"paths"`
	Name  string   `json:"name"`
	Dir   string   `json:"dir"`
	Q     string   `json:"q"`
	Off   int64    `json:"off"`
	Len   int64    `json:"len"`
	Size  int64    `json:"size"`
	Mod   int64    `json:"mod"` // milliseconds
	Px    int      `json:"px"`
	How   string   `json:"how"`
	Over  bool     `json:"over"` // put: in place of the file with that name, if it is still the one from Was
	Was   int64    `json:"was"`
}

type fsUp struct {
	f         *os.File
	part      string
	dir, name string
	got, size int64
	mod       int64
	over      bool
	was       int64
	dead      bool
	shut      bool // under fsPartsMu
}

type fsServer struct {
	dc    *webrtc.DataChannel
	ctx   context.Context
	low   chan struct{}
	pics  chan struct{} // pictures are made two at a time
	pace  fsPace
	tell  func(map[string]any) // tests listen here
	swept map[string]bool      // folders where old leftovers were looked for; only touched like ups

	mu   sync.Mutex
	jobs map[uint32]context.CancelFunc

	ups map[uint32]*fsUp // only touched by the channel's messages, which come one after the other
}

var fsBusy atomic.Int32 // channels open: no update in the middle of a transfer

// Whoever sends a file again after the connection broke may be here before the old connection is known to be dead.
var (
	fsPartsMu sync.Mutex
	fsParts   = map[string]*fsUp{}
)

// remove takes away what has arrived, unless a newer connection goes on with it.
func (u *fsUp) remove() {
	fsPartsMu.Lock()
	mine := !u.shut
	fsPartsMu.Unlock()
	if u.close(); mine {
		fsAs(func() error { return os.Remove(u.part) })
	}
}

// close lets go of what has arrived so far.
func (u *fsUp) close() error {
	fsPartsMu.Lock()
	defer fsPartsMu.Unlock()
	if fsParts[u.part] == u {
		delete(fsParts, u.part)
	}
	if u.shut {
		return nil
	}
	u.shut = true
	return u.f.Close()
}

// fsPace finds out how fast the line is and keeps as much on the way as fits on it and a tenth of a second more. So a
// fast line stays full, and a slow one isn't flooded: nothing gets lost, and a folder opens at once while something big
// is being sent. (The connection itself never goes below 192 KB on the way, which suits the picture, not files.)
type fsPace struct {
	rtt   func() time.Duration
	near  time.Duration // the shortest time there and back
	asked time.Time
	mu    sync.Mutex
	sent  uint64
	at    time.Time
	was   uint64
	ahead uint64
}

func fsRTT(dc *webrtc.DataChannel) func() time.Duration {
	return func() time.Duration {
		if t := dc.Transport(); t != nil && t.Transport() != nil {
			if st, ok := t.Transport().ICETransport().GetSelectedCandidatePairStats(); ok {
				return time.Duration(st.CurrentRoundTripTime * float64(time.Second))
			}
		}
		return 0
	}
}

// fsSentAt: when a file last went out, for the live picture on the same line.
var fsSentAt atomic.Int64

func (p *fsPace) next(n, buffered uint64) {
	fsSentAt.Store(time.Now().UnixNano())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent += n
	gone, now := p.sent-min(buffered, p.sent), time.Now()
	if d := now.Sub(p.at); d > time.Second { // the first, or after a rest
		p.at, p.was = now, gone
	} else if d >= 60*time.Millisecond {
		if now.Sub(p.asked) > 500*time.Millisecond {
			p.asked = now
			if t := p.rtt(); t > 0 && (p.near == 0 || t < p.near) {
				p.near = t
			}
		}
		near := p.near
		if near == 0 {
			near = 100 * time.Millisecond
		}
		want := uint64(float64(gone-min(p.was, gone)) / d.Seconds() * (near.Seconds() + .1))
		p.ahead = max(fsLittle, min(fsAhead, max(want, p.ahead*9/10)))
		p.at, p.was = now, gone
	}
}

func (p *fsPace) limit() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(fsLittle, p.ahead)
}

func ServeFS(dc *webrtc.DataChannel) {
	ctx, end := context.WithCancel(context.Background())
	s := &fsServer{dc: dc, ctx: ctx, low: make(chan struct{}, 1), pics: make(chan struct{}, 2), jobs: map[uint32]context.CancelFunc{}, ups: map[uint32]*fsUp{}, swept: map[string]bool{}}
	s.pace.rtt = fsRTT(dc)
	fsBusy.Add(1)
	dc.SetBufferedAmountLowThreshold(fsLittle / 2)
	dc.OnBufferedAmountLow(func() {
		select {
		case s.low <- struct{}{}:
		default:
		}
	})
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if ctx.Err() != nil {
			return
		}
		if m.IsString {
			s.ask(m.Data)
		} else if len(m.Data) >= 4 {
			s.bytesIn(binary.LittleEndian.Uint32(m.Data), m.Data[4:])
		}
	})
	var once sync.Once
	dc.OnClose(func() {
		once.Do(func() {
			end()
			fsBusy.Add(-1)
			s.mu.Lock()
			for _, u := range s.ups { // what is there stays, to be continued
				u.close()
			}
			s.ups = map[uint32]*fsUp{}
			s.mu.Unlock()
		})
	})
}

func (s *fsServer) say(id uint32, v map[string]any) {
	v["id"] = id
	if s.tell != nil {
		s.tell(v)
		return
	}
	b, _ := json.Marshal(v)
	if err := s.dc.SendText(string(b)); err != nil && s.ctx.Err() == nil {
		log.Printf("files: %v (%d bytes)", err, len(b))
	}
}

func (s *fsServer) fail(id uint32, err error) {
	if err == nil || s.ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return
	}
	var said fsSaid
	if errors.As(err, &said) {
		s.say(id, map[string]any{"err": string(said)})
		return
	}
	s.say(id, map[string]any{"err": humanErr(err)})
}

type fsSaid string // an error that is already in words for people

func (e fsSaid) Error() string { return string(e) }

func (s *fsServer) ask(b []byte) {
	var r fsReq
	if json.Unmarshal(b, &r) != nil || r.ID == 0 {
		return
	}
	switch r.Op { // uploads keep the order they come in
	case "put":
		s.fail(r.ID, s.put(r))
		return
	case "fin":
		s.fail(r.ID, s.fin(r.ID))
		return
	case "stop":
		s.mu.Lock()
		if c := s.jobs[r.ID]; c != nil {
			c()
		}
		u := s.ups[r.ID]
		delete(s.ups, r.ID)
		s.mu.Unlock()
		if u != nil {
			u.remove()
		}
		return
	}
	ctx, end := context.WithCancel(s.ctx)
	s.mu.Lock()
	if s.jobs[r.ID] != nil || len(s.jobs) > 64 {
		s.mu.Unlock()
		end()
		s.fail(r.ID, fsSaid("Too much at once. Try again in a moment"))
		return
	}
	s.jobs[r.ID] = end
	s.mu.Unlock()
	go func() {
		defer func() {
			if e := recover(); e != nil { // a damaged picture must never take the app down
				log.Printf("files: %s: %v", r.Op, e)
				s.fail(r.ID, fsSaid("That file couldn't be read"))
			}
			end()
			s.mu.Lock()
			delete(s.jobs, r.ID)
			s.mu.Unlock()
		}()
		var err error
		switch r.Op {
		case "places":
			s.say(r.ID, map[string]any{"places": fsPlaces()})
		case "ls":
			err = s.ls(ctx, r)
		case "find":
			err = s.find(ctx, r)
		case "read":
			err = s.read(ctx, r)
		case "view":
			err = s.view(ctx, r)
		case "zip":
			err = s.zip(ctx, r)
		case "info":
			err = s.info(ctx, r)
		case "du":
			err = s.du(ctx, r)
		case "copy", "move":
			err = s.carry(ctx, r)
		case "pack":
			err = s.pack(ctx, r)
		case "unzip":
			err = s.unzip(ctx, r)
		case "open":
			err = fsShow(r.Path)
			s.okay(r.ID, err)
		case "mkdir":
			err = fsAs(func() error {
				p := filepath.Join(r.Path, cleanName(r.Name))
				if e := os.Mkdir(p, 0o755); e != nil {
					if os.IsExist(e) {
						return fsSaid("There is already something with that name")
					}
					return e
				}
				return nil
			})
			s.okay(r.ID, err)
		case "ren":
			err = fsAs(func() error {
				to := filepath.Join(filepath.Dir(r.Path), cleanName(r.Name))
				if a, e := os.Lstat(to); e == nil {
					if b, e := os.Lstat(r.Path); e != nil || !os.SameFile(a, b) { // only upper and lower case differ: that is fine
						return fsSaid("There is already something with that name")
					}
				}
				return os.Rename(r.Path, to)
			})
			s.okay(r.ID, err)
		case "del":
			err = fsTrash(r.Paths)
			s.okay(r.ID, err)
		default:
			err = fsSaid("The version on that PC can't do this yet")
		}
		s.fail(r.ID, err)
	}()
}

func (s *fsServer) okay(id uint32, err error) {
	if err == nil {
		s.say(id, map[string]any{"ok": true})
	}
}

// ---------------------------------------------------------------- lists

// fsLister sends names in messages that are small enough for the channel.
type fsLister struct {
	s    *fsServer
	id   uint32
	head map[string]any
	list []fsEntry
	size int
	all  int
}

func (l *fsLister) add(e fsEntry) bool {
	l.list = append(l.list, e)
	l.size += len(e.Name)*2 + len(e.Path)*2 + 60
	l.all++
	if l.size > 24<<10 {
		l.flush(true)
	}
	return l.all < fsMaxAll
}

func (l *fsLister) flush(more bool) {
	m := map[string]any{"list": l.list}
	if l.list == nil {
		m["list"] = []fsEntry{}
	}
	for k, v := range l.head {
		m[k] = v
	}
	if more {
		m["more"] = true
	}
	l.s.say(l.id, m)
	l.list, l.size = nil, 0
}

func fsEntryOf(dir string, d fs.DirEntry) (fsEntry, bool) {
	i, err := d.Info()
	if err != nil {
		return fsEntry{}, false
	}
	e := fsEntry{Name: d.Name(), Dir: d.IsDir(), Hid: fsHidden(i), Far: fsFar(i)}
	if fsLeads(i) { // where it leads is what counts
		if t, err := os.Stat(filepath.Join(dir, d.Name())); err == nil {
			i, e.Dir = t, t.IsDir()
		}
	}
	if !e.Dir {
		e.Size = i.Size()
	}
	e.Mod = i.ModTime().Unix()
	return e, !strings.HasSuffix(e.Name, fsPart)
}

func (s *fsServer) ls(ctx context.Context, r fsReq) error {
	p := filepath.Clean(r.Path)
	if r.Path == "" {
		return os.ErrNotExist
	}
	return fsAs(func() error {
		des, err := os.ReadDir(p)
		if err != nil && len(des) == 0 {
			return err
		}
		l := &fsLister{s: s, id: r.ID, head: map[string]any{"path": p, "parent": fsParent(p)}}
		for _, d := range des {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if e, ok := fsEntryOf(p, d); ok && !l.add(e) {
				l.head["cut"] = len(des)
				break
			}
		}
		l.flush(false)
		return nil
	})
}

func fsParent(p string) string {
	if d := filepath.Dir(p); d != p {
		return d
	}
	return ""
}

func (s *fsServer) find(ctx context.Context, r fsReq) error {
	words := strings.Fields(strings.ToLower(r.Q))
	if len(words) == 0 || r.Path == "" {
		return os.ErrNotExist
	}
	l := &fsLister{s: s, id: r.ID, head: map[string]any{"path": filepath.Clean(r.Path)}}
	until, last, cut := time.Now().Add(25*time.Second), time.Now(), false
	err := fsAs(func() error {
		return filepath.WalkDir(filepath.Clean(r.Path), func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if time.Now().After(until) {
				cut = true
				return filepath.SkipAll
			}
			if err != nil || p == filepath.Clean(r.Path) {
				return nil // what can't be opened is passed over
			}
			n := strings.ToLower(d.Name())
			for _, w := range words {
				if !strings.Contains(n, w) {
					n = ""
					break
				}
			}
			if n != "" {
				if e, ok := fsEntryOf(filepath.Dir(p), d); ok && !e.Hid {
					e.Path = p
					if !l.add(e) || l.all >= 1000 {
						cut = true
						return filepath.SkipAll
					}
				}
			}
			if len(l.list) > 0 && time.Since(last) > 400*time.Millisecond { // what is found shows up at once
				last = time.Now()
				l.flush(true)
			}
			if d.IsDir() {
				if i, err := d.Info(); err == nil && fsHidden(i) {
					return filepath.SkipDir
				}
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	if cut {
		l.head["cut"] = l.all
	}
	l.flush(false)
	return nil
}

// ---------------------------------------------------------------- from that PC

type fsOut struct {
	s   *fsServer
	ctx context.Context
	id  uint32
	buf []byte
}

// Write sends everything in p. It waits while enough is on the way, and gives up when nothing moves for 30 s.
func (o *fsOut) Write(p []byte) (int, error) {
	if o.buf == nil {
		o.buf = make([]byte, 4, 4+fsChunk)
		binary.LittleEndian.PutUint32(o.buf, o.id)
	}
	n := len(p)
	for len(p) > 0 {
		full := 4 + fsChunk
		if o.s.pace.limit() < 512<<10 {
			full = 4 + fsChunk/4
		}
		k := min(len(p), max(0, full-len(o.buf)))
		o.buf = append(o.buf, p[:k]...)
		p = p[k:]
		if len(o.buf) >= full {
			if err := o.Flush(); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

func (o *fsOut) Flush() error {
	if len(o.buf) <= 4 {
		return nil
	}
	dc := o.s.dc
	for still, was := time.Now(), dc.BufferedAmount(); ; {
		now := dc.BufferedAmount()
		if now == 0 || now+uint64(len(o.buf)) <= o.s.pace.limit() {
			break
		}
		if now < was {
			still, was = time.Now(), now
		}
		select {
		case <-o.ctx.Done():
			return o.ctx.Err()
		case <-o.s.low:
		case <-time.After(8 * time.Millisecond): // the signal wakes one of several that wait
		}
		if time.Since(still) > 30*time.Second {
			return fsSaid("The download stalled. Try again")
		}
	}
	if o.ctx.Err() != nil {
		return o.ctx.Err()
	}
	err := dc.Send(o.buf)
	o.s.pace.next(uint64(len(o.buf)), dc.BufferedAmount())
	o.buf = o.buf[:4]
	return err
}

// fsPlain: what OneDrive keeps in step has a mark that Go calls irregular. These are ordinary files.
func fsPlain(m os.FileMode) bool { return m&(os.ModeType&^os.ModeIrregular) == 0 }

func fsOpen(p string) (f *os.File, st os.FileInfo, err error) {
	err = fsAs(func() error {
		i, err := os.Stat(p) // looked at first: opening a pipe would wait for its other end
		if err != nil {
			return err
		}
		if i.IsDir() {
			return fsSaid("That is a folder")
		}
		if !fsPlain(i.Mode()) {
			return fsSaid("That isn't an ordinary file")
		}
		f, err = os.Open(p)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	if st, err = f.Stat(); err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

func (s *fsServer) read(ctx context.Context, r fsReq) error {
	f, st, err := fsOpen(r.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	if r.Off < 0 || r.Off > st.Size() {
		return fsSaid("That file has changed. Try again")
	}
	if _, err = f.Seek(r.Off, io.SeekStart); err != nil {
		return err
	}
	n := st.Size() - r.Off
	if r.Len > 0 {
		n = min(n, r.Len)
	}
	s.say(r.ID, map[string]any{"name": filepath.Base(r.Path), "size": st.Size(), "mod": st.ModTime().UnixMilli()})
	o := &fsOut{s: s, ctx: ctx, id: r.ID}
	if _, err = io.CopyBuffer(o, io.LimitReader(f, n), make([]byte, fsChunk)); err == nil {
		err = o.Flush()
	}
	if err == nil {
		s.say(r.ID, map[string]any{"end": true})
	}
	return err
}

// zip sends files and whole folders as one zip file, made while it is sent.
func (s *fsServer) zip(ctx context.Context, r fsReq) error {
	if len(r.Paths) == 0 {
		return os.ErrNotExist
	}
	name := filepath.Base(filepath.Clean(r.Paths[0]))
	if len(r.Paths) > 1 {
		name = filepath.Base(filepath.Dir(filepath.Clean(r.Paths[0])))
	}
	if name = cleanName(name); name == "upload.bin" || name == "_" {
		name = "Files"
	}
	s.say(r.ID, map[string]any{"name": name + ".zip", "size": -1})
	o := &fsOut{s: s, ctx: ctx, id: r.ID}
	skipped, err := zipInto(ctx, o, r.Paths, func(string, int64) {})
	if err == nil {
		err = o.Flush()
	}
	if err == nil {
		s.say(r.ID, map[string]any{"end": true, "skipped": skipped})
	}
	return err
}

// zipInto packs files and whole folders. tick hears of every new name and of every bit that went in.
func zipInto(ctx context.Context, out io.Writer, paths []string, tick func(string, int64)) (skipped int, err error) {
	z := zip.NewWriter(out)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	used := map[string]bool{}
	for _, root := range paths {
		root = filepath.Clean(root)
		top := filepath.Base(root)
		fsAs(func() error { // a link that was picked: what it leads to is meant
			if i, err := os.Lstat(root); err == nil && fsLeads(i) {
				if to, err := filepath.EvalSymlinks(root); err == nil {
					root = to
				}
			}
			return nil
		})
		if used[strings.ToLower(top)] {
			top = fmt.Sprintf("%d %s", len(used), top)
		}
		used[strings.ToLower(top)] = true
		var walk []string
		err := fsAs(func() error {
			return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil {
					skipped++
					return nil
				}
				if d.IsDir() || fsPlain(d.Type()) {
					walk = append(walk, p)
				}
				return nil
			})
		})
		if err != nil {
			return skipped, err
		}
		for _, p := range walk {
			rel, _ := filepath.Rel(root, p)
			in := filepath.ToSlash(filepath.Join(top, rel))
			f, st, err := fsOpen(p)
			if err != nil {
				var said fsSaid
				if errors.As(err, &said) { // a folder
					if _, err = z.Create(in + "/"); err != nil {
						return skipped, err
					}
				} else {
					skipped++
				}
				continue
			}
			h := &zip.FileHeader{Name: in, Method: zip.Deflate, Modified: st.ModTime()}
			if fsPacked[strings.ToLower(filepath.Ext(p))] {
				h.Method = zip.Store
			}
			w, err := z.CreateHeader(h)
			if err == nil {
				// what is written is counted, what can't be read any more only makes this one file short
				src := &fsSource{f: f}
				tick(filepath.Base(p), 0)
				err = fsPour(ctx, w, src, func(n int64) { tick("", n) })
				if src.err != nil {
					skipped++
				}
			}
			f.Close()
			if err != nil {
				return skipped, err
			}
		}
	}
	return skipped, z.Close()
}

type fsSource struct {
	f   *os.File
	err error
}

func (r *fsSource) Read(b []byte) (int, error) {
	n, err := r.f.Read(b)
	if err != nil && err != io.EOF {
		r.err, err = err, io.EOF
	}
	return n, err
}

// Already as small as they get.
var fsPacked = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".mp4": true, ".mov": true, ".mkv": true, ".avi": true, ".webm": true,
	".mp3": true, ".m4a": true, ".aac": true, ".ogg": true, ".zip": true, ".7z": true, ".rar": true, ".gz": true, ".xz": true, ".docx": true, ".xlsx": true, ".pptx": true, ".iso": true}

// ---------------------------------------------------------------- to that PC

func (s *fsServer) put(r fsReq) error {
	dir := r.Dir
	if dir == "" {
		dir = fsDownloads()
	}
	// A folder that is sent comes file by file, with the way to it in the name.
	parts := strings.FieldsFunc(r.Name, func(c rune) bool { return c == '/' || c == '\\' })
	if len(parts) == 0 {
		parts = []string{""}
	}
	for i := range parts {
		parts[i] = cleanName(parts[i])
	}
	name := parts[len(parts)-1]
	dir = filepath.Join(append([]string{dir}, parts[:len(parts)-1]...)...)
	h := fnv.New64a()
	fmt.Fprintf(h, "%s|%d|%d", name, r.Size, r.Mod)
	u := &fsUp{dir: dir, name: name, size: r.Size, mod: r.Mod, over: r.Over, was: r.Was, part: filepath.Join(dir, fmt.Sprintf("%.60s.%x%s", strings.ToValidUTF8(name[:min(len(name), 60)], ""), h.Sum64(), fsPart))}
	s.mu.Lock()
	for id, o := range s.ups { // the same file twice at once
		if o.part == u.part || id == r.ID {
			s.mu.Unlock()
			return fsSaid("That file is already on its way")
		}
	}
	s.mu.Unlock()
	fsPartsMu.Lock()
	old := fsParts[u.part]
	fsPartsMu.Unlock()
	if old != nil { // from the connection that broke
		old.close()
	}
	err := fsAs(func() error {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if !s.swept[dir] {
			s.swept[dir] = true
			old, _ := filepath.Glob(filepath.Join(fsGlobSafe(dir), "*"+fsPart))
			for _, p := range old { // nobody came back for these
				if i, err := os.Stat(p); err == nil && p != u.part && time.Since(i.ModTime()) > 72*time.Hour {
					os.Remove(p)
				}
			}
		}
		f, err := os.OpenFile(u.part, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return err
		}
		i, err := f.Stat()
		if err == nil && i.Size() > r.Size {
			err = f.Truncate(0)
		} else if err == nil {
			u.got = i.Size()
		}
		if err == nil {
			_, err = f.Seek(u.got, io.SeekStart)
		}
		if err == nil && r.Size > 1<<20 {
			if free, ok := fsFree(dir); ok && uint64(r.Size-u.got) > free {
				if err = fsSaid("There isn't enough room on that drive"); u.got == 0 {
					f.Close()
					os.Remove(u.part)
					return err
				}
			}
		}
		if err != nil {
			f.Close()
			return err
		}
		u.f = f
		return nil
	})
	if err != nil {
		return err
	}
	fsPartsMu.Lock()
	fsParts[u.part] = u
	fsPartsMu.Unlock()
	s.mu.Lock()
	s.ups[r.ID] = u
	s.mu.Unlock()
	s.say(r.ID, map[string]any{"have": u.got})
	return nil
}

func fsGlobSafe(p string) string {
	return strings.NewReplacer("[", "?", "*", "?").Replace(p)
}

func (s *fsServer) bytesIn(id uint32, b []byte) {
	s.mu.Lock()
	u := s.ups[id]
	s.mu.Unlock()
	if u == nil || u.dead {
		return
	}
	n, err := u.f.Write(b)
	if u.got += int64(n); err == nil && u.got > u.size {
		err = fsSaid("That file changed while it was sent. Try again")
	}
	if err != nil {
		if s.ctx.Err() != nil || errors.Is(err, os.ErrClosed) { // the connection ended just now, or a newer one goes on with it
			return
		}
		u.dead = true
		s.drop(id, u)
		s.fail(id, err)
	}
}

func (s *fsServer) drop(id uint32, u *fsUp) {
	s.mu.Lock()
	delete(s.ups, id)
	s.mu.Unlock()
	u.remove()
}

func (s *fsServer) fin(id uint32) error {
	s.mu.Lock()
	u := s.ups[id]
	s.mu.Unlock()
	if u == nil {
		return nil // it failed, and that was said
	}
	if u.got != u.size {
		s.drop(id, u)
		return fsSaid("The file didn't arrive whole. Send it again")
	}
	s.mu.Lock()
	delete(s.ups, id)
	s.mu.Unlock()
	if err := u.close(); err != nil {
		return err
	}
	var p string
	err := fsAs(func() error {
		if u.over { // a text that was changed in the browser
			to := filepath.Join(u.dir, u.name)
			i, err := os.Stat(to)
			if err == nil && i.ModTime().UnixMilli() != u.was {
				err = fsSaid("That file was changed on that PC in the meantime, so it wasn't saved")
			}
			if err == nil {
				err = fsReplace(u.part, to, i)
			}
			if err != nil {
				os.Remove(u.part)
			}
			p = to
			return err
		}
		f, to, err := createNew(u.dir, u.name) // takes the name, "name (1)" if it is there
		if err != nil {
			return err
		}
		f.Close()
		if err = os.Rename(u.part, to); err != nil {
			os.Remove(to)
			return err
		}
		if u.mod > 0 {
			os.Chtimes(to, time.Time{}, time.UnixMilli(u.mod))
		}
		p = to
		return nil
	})
	if err != nil {
		return err
	}
	fsArrived(p)
	m := map[string]any{"ok": true, "path": p, "name": filepath.Base(p)}
	if u.over {
		fsAs(func() error {
			if i, err := os.Stat(p); err == nil {
				m["mod"] = i.ModTime().UnixMilli()
			}
			return nil
		})
	}
	s.say(id, m)
	return nil
}

// ---------------------------------------------------------------- small pictures

var fsBigPic sync.Mutex

func (s *fsServer) view(ctx context.Context, r fsReq) error {
	select {
	case s.pics <- struct{}{}:
		defer func() { <-s.pics }()
	case <-ctx.Done():
		return ctx.Err()
	}
	f, st, err := fsOpen(r.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	px := min(max(r.Px, 32), 2560)
	if st.Size() > 80<<20 {
		return fsSaid("That picture is too big to show")
	}
	b, err := io.ReadAll(io.LimitReader(f, 80<<20))
	if err != nil {
		return err
	}
	turn, small := exifLook(b)
	var img image.Image
	if px <= 200 && small != nil { // a camera puts a small one inside
		if c, err := jpeg.DecodeConfig(bytes.NewReader(small)); err == nil && max(c.Width, c.Height) >= px*3/4 && c.Width < 2000 && c.Height < 2000 {
			img, _ = jpeg.Decode(bytes.NewReader(small))
		}
	}
	if img == nil {
		c, kind, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			return fsSaid("That picture can't be shown here")
		}
		limit := 80_000_000
		if kind != "jpeg" { // these take up to eight bytes for every point
			limit = 40_000_000
		}
		if c.Width*c.Height > 16_000_000 { // big ones one after the other, whoever asks
			fsBigPic.Lock()
			defer fsBigPic.Unlock()
		}
		if c.Width <= 0 || c.Height <= 0 || c.Width > 40000 || c.Height > 40000 || c.Width*c.Height > limit {
			return fsSaid("That picture is too big to show")
		}
		if img, _, err = image.Decode(bytes.NewReader(b)); err != nil {
			return fsSaid("That picture is damaged")
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	small2 := fsTurn(fsShrink(img, px), turn)
	var out bytes.Buffer
	q := 82
	if px <= 400 {
		q = 74
	}
	if err = jpeg.Encode(&out, small2, &jpeg.Options{Quality: q}); err != nil {
		return err
	}
	s.say(r.ID, map[string]any{"name": filepath.Base(r.Path), "size": out.Len(), "mod": st.ModTime().UnixMilli(), "w": img.Bounds().Dx(), "h": img.Bounds().Dy()})
	o := &fsOut{s: s, ctx: ctx, id: r.ID}
	if _, err = o.Write(out.Bytes()); err == nil {
		err = o.Flush()
	}
	if err == nil {
		s.say(r.ID, map[string]any{"end": true})
	}
	return err
}

// fsShrink makes a picture at most px wide and high, by averaging. See-through parts become white.
func fsShrink(m image.Image, px int) *image.RGBA {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	k := max(1, float64(max(w, h))/float64(px))
	ow, oh := max(1, int(float64(w)/k+.5)), max(1, int(float64(h)/k+.5))
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	at := fsPixel(m)
	step := max(1, int(k/4)) // four looks each way are enough for an average
	for y := range oh {
		y0, y1 := y*h/oh, max(y*h/oh+1, (y+1)*h/oh)
		for x := range ow {
			x0, x1 := x*w/ow, max(x*w/ow+1, (x+1)*w/ow)
			var r, g, bl, n uint32
			for sy := y0; sy < y1; sy += step {
				for sx := x0; sx < x1; sx += step {
					cr, cg, cb := at(b.Min.X+sx, b.Min.Y+sy)
					r, g, bl, n = r+cr, g+cg, bl+cb, n+1
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(bl/n), 255
		}
	}
	return out
}

func fsPixel(m image.Image) func(x, y int) (r, g, b uint32) {
	if y, ok := m.(*image.YCbCr); ok { // photos: the ordinary way is many times slower
		return func(px, py int) (uint32, uint32, uint32) {
			i, c := y.YOffset(px, py), y.COffset(px, py)
			r, g, b := color.YCbCrToRGB(y.Y[i], y.Cb[c], y.Cr[c])
			return uint32(r), uint32(g), uint32(b)
		}
	}
	return func(x, y int) (uint32, uint32, uint32) {
		r, g, b, a := m.At(x, y).RGBA()
		w := 0xffff - a
		return (r + w) >> 8, (g + w) >> 8, (b + w) >> 8
	}
}

// fsTurn turns a picture the way the camera was held (the EXIF orientation, 1 to 8).
func fsTurn(m *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(dx, dy):][:4], m.Pix[m.PixOffset(x, y):][:4])
		}
	}
	return out
}

// exifLook finds how the camera was held and the small picture it put into a JPEG.
func exifLook(b []byte) (turn int, small []byte) {
	turn = 1
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		n := int(b[i+2])<<8 | int(b[i+3])
		if b[i+1] == 0xda || n < 2 || i+2+n > len(b) {
			return
		}
		seg := b[i+4 : i+2+n]
		if b[i+1] != 0xe1 || !bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			i += 2 + n
			continue
		}
		t := seg[6:]
		var e binary.ByteOrder = binary.LittleEndian
		if len(t) < 8 {
			return
		} else if t[0] == 'M' {
			e = binary.BigEndian
		}
		dir := func(at uint32, f func(tag uint16, v []byte)) (next uint32) {
			if uint64(at)+2 > uint64(len(t)) {
				return 0
			}
			n := int(e.Uint16(t[at:]))
			end := uint64(at) + 2 + uint64(n)*12
			if end+4 > uint64(len(t)) {
				return 0
			}
			for k := range n {
				p := t[int(at)+2+k*12:]
				f(e.Uint16(p), p[8:12])
			}
			return e.Uint32(t[end:])
		}
		next := dir(e.Uint32(t[4:]), func(tag uint16, v []byte) {
			if tag == 0x112 {
				turn = int(e.Uint16(v))
			}
		})
		var at, size uint32
		if next > 0 {
			dir(next, func(tag uint16, v []byte) {
				switch tag {
				case 0x201:
					at = e.Uint32(v)
				case 0x202:
					size = e.Uint32(v)
				}
			})
		}
		if at > 0 && size > 0 && uint64(at)+uint64(size) <= uint64(len(t)) {
			small = t[at : at+size]
		}
		return
	}
	return
}

// fsClean takes paths a person picked to delete, and refuses what would take everything with it.
func fsClean(paths []string) ([]string, error) {
	if len(paths) == 0 || len(paths) > 2000 {
		return nil, fsSaid("Nothing was picked")
	}
	paths = slices.Clone(paths)
	for i, p := range paths {
		p = filepath.Clean(p)
		if !filepath.IsAbs(p) || fsParent(p) == "" {
			return nil, fsSaid("A whole drive can't be deleted here")
		}
		paths[i] = p
	}
	return paths, nil
}
