package main

// What the file browser does on that PC itself: copying, moving, packing, unpacking, measuring. The same for Windows and
// Linux, like fs.go. Nothing in here overwrites or deletes for good what was there before: a file that gives way goes to the
// Recycle Bin, and a moved one is only taken away once its copy is complete.
//
//	info paths                    -> {"files","dirs","size"} growing, and at the end the rest about a single one
//	du paths                      -> {"p","s"} for each folder
//	copy|move paths dir how       -> {"done","total","name"} growing, {"ok":true,...}; without how: {"clash":[...]} if names are taken
//	pack paths dir name           -> the same, one zip file there
//	unzip path                    -> the same, a folder beside it
//	open path                     -> opens it on that PC's screen

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

// fsJob is one of these on its way, and tells how far it is a few times a second.
type fsJob struct {
	s       *fsServer
	ctx     context.Context
	id      uint32
	how     string // both, skip or replace
	move    bool
	done    int64
	total   int64
	files   int
	skipped int
	first   error // why the first one was skipped
	name    string
	said    time.Time
}

func (j *fsJob) tick(n int64) {
	if j.done += n; time.Since(j.said) > 250*time.Millisecond {
		j.said = time.Now()
		j.s.say(j.id, map[string]any{"done": j.done, "total": j.total, "name": j.name, "n": j.files})
	}
}

// pass: one file didn't work. The others go on, and it is said at the end.
func (j *fsJob) pass(err error) {
	if j.skipped++; j.first == nil {
		j.first = err
	}
}

func (j *fsJob) end(path string) {
	m := map[string]any{"ok": true, "files": j.files, "done": j.done, "skipped": j.skipped}
	if path != "" {
		m["path"], m["name"] = path, filepath.Base(path)
	}
	if j.first != nil {
		m["why"] = fsWords(j.first)
	}
	j.s.say(j.id, m)
}

func fsWords(err error) string {
	var said fsSaid
	if errors.As(err, &said) {
		return string(said)
	}
	return humanErr(err)
}

func fsSame(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// fsInside: b is a, or somewhere in it.
func fsInside(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	sep := string(filepath.Separator)
	if fsSame(a, b) {
		return true
	}
	a = strings.TrimSuffix(a, sep) + sep
	return len(b) > len(a) && fsSame(a, b[:len(a)])
}

// fsReal follows links in the way to p, as far as it exists.
func fsReal(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func fsLstat(p string) (i os.FileInfo, err error) {
	err = fsAs(func() error { i, err = os.Lstat(p); return err })
	return
}

// fsPicked: what came from the page are whole paths of things that are there.
func fsPicked(paths []string) ([]string, error) {
	if len(paths) == 0 || len(paths) > 20000 {
		return nil, fsSaid("Nothing was picked")
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p = filepath.Clean(p); !filepath.IsAbs(p) {
			return nil, os.ErrNotExist
		}
		out = append(out, p)
	}
	return out, nil
}

// fsWalk adds up what is in p. Links count as what they are, not what they lead to.
func fsWalk(ctx context.Context, p string, each func(dir bool, size int64)) error {
	return fsAs(func() error {
		return filepath.WalkDir(p, func(q string, d os.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if q == p {
					return err
				}
				return nil
			}
			if d.IsDir() {
				each(true, 0)
			} else if i, err := d.Info(); err == nil {
				if !i.Mode().IsRegular() && !fsPlain(i.Mode()) {
					each(false, 0)
				} else {
					each(false, i.Size())
				}
			}
			return nil
		})
	})
}

func (s *fsServer) info(ctx context.Context, r fsReq) error {
	paths, err := fsPicked(r.Paths)
	if err != nil {
		return err
	}
	m := map[string]any{}
	if len(paths) == 1 {
		i, err := fsLstat(paths[0])
		if err != nil {
			return err
		}
		m["path"], m["dir"], m["mod"], m["ro"], m["hid"], m["link"] = paths[0], i.IsDir(), i.ModTime().Unix(), i.Mode().Perm()&0o200 == 0, fsHidden(i), fsLeads(i)
		if b := fsBorn(i); b > 0 {
			m["born"] = b
		}
		if o := fsOwner(i); o != "" {
			m["owner"] = o
		}
	}
	files, dirs, size, last := 0, 0, int64(0), time.Now()
	for _, p := range paths {
		if err := fsWalk(ctx, p, func(dir bool, n int64) {
			if dir {
				dirs++
			} else {
				files++
			}
			if size += n; time.Since(last) > 300*time.Millisecond {
				last = time.Now()
				s.say(r.ID, map[string]any{"files": files, "dirs": dirs, "size": size, "more": true})
			}
		}); err != nil && len(paths) == 1 {
			return err
		}
	}
	for _, p := range paths { // the folders that were picked don't count as being in there
		if i, err := fsLstat(p); err == nil && i.IsDir() && dirs > 0 {
			dirs--
		}
	}
	m["files"], m["dirs"], m["size"] = files, dirs, size
	s.say(r.ID, m)
	return nil
}

func (s *fsServer) du(ctx context.Context, r fsReq) error {
	paths, err := fsPicked(r.Paths)
	if err != nil {
		return err
	}
	until := time.Now().Add(60 * time.Second)
	for _, p := range paths {
		size := int64(0)
		c, end := context.WithDeadline(ctx, until)
		err := fsWalk(c, p, func(_ bool, n int64) { size += n })
		end()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			size = -1
		}
		s.say(r.ID, map[string]any{"p": p, "s": size, "more": true})
		if time.Now().After(until) {
			break
		}
	}
	s.say(r.ID, map[string]any{"ok": true})
	return nil
}

// ---------------------------------------------------------------- copy and move

func (s *fsServer) carry(ctx context.Context, r fsReq) error {
	paths, err := fsPicked(r.Paths)
	if err != nil {
		return err
	}
	dir := filepath.Clean(r.Dir)
	if di, err := fsLstat(dir); err != nil {
		return err
	} else if !di.IsDir() && !fsLeads(di) {
		return fsSaid("That isn't a folder")
	}
	j := &fsJob{s: s, ctx: ctx, id: r.ID, how: r.How, move: r.Op == "move"}
	var clash []string
	var real string
	fsAs(func() error { real = fsReal(dir); return nil })
	for _, p := range paths {
		if fsParent(p) == "" {
			return fsSaid("A whole drive can't be copied or moved")
		}
		var from string
		if err := fsAs(func() error {
			if i, err := os.Lstat(p); err != nil {
				return err
			} else if from = p; !fsLeads(i) {
				from = fsReal(p)
			}
			return nil
		}); err != nil {
			return err
		}
		if fsInside(from, real) {
			return fsSaid("A folder can't go into itself")
		}
		if fsSame(filepath.Dir(p), dir) {
			if j.move {
				return fsSaid("It is in that folder already")
			}
			continue // a copy beside it gets a number
		}
		if _, err := fsLstat(filepath.Join(dir, filepath.Base(p))); err == nil {
			clash = append(clash, filepath.Base(p))
		}
	}
	if len(clash) > 0 && j.how == "" {
		n := len(clash)
		s.say(r.ID, map[string]any{"clash": clash[:min(n, 20)], "n": n})
		return nil
	}
	fsCarrying.Lock() // one after the other: two at once on the same drive take longer than both in turn
	defer fsCarrying.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !j.move || !fsOneDrive(paths, dir) {
		for _, p := range paths {
			if err := fsWalk(ctx, p, func(_ bool, n int64) { j.total += n }); err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if free, ok := fsFree(dir); ok && uint64(j.total) > free {
			return fsSaid("There isn't enough room on that drive")
		}
	}
	for _, p := range paths {
		to := filepath.Join(dir, filepath.Base(p))
		if j.how == "both" || fsSame(filepath.Dir(p), dir) {
			if to, err = fsFreeName(dir, filepath.Base(p)); err != nil {
				return err
			}
		}
		if err := j.one(p, to, 0); err != nil {
			return err
		}
	}
	j.end("")
	return nil
}

var fsCarrying = make(fsQueue, 1)

type fsQueue chan struct{}

func (t fsQueue) Lock()   { t <- struct{}{} }
func (t fsQueue) Unlock() { <-t }

// fsFreeName: name, or "name (1)" and so on if that is taken.
func fsFreeName(dir, name string) (string, error) {
	ext := filepath.Ext(name)
	if i, err := fsLstat(filepath.Join(dir, name)); err != nil {
		if os.IsNotExist(err) {
			return filepath.Join(dir, name), nil
		}
		return "", err
	} else if i.IsDir() {
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		p := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := fsLstat(p); os.IsNotExist(err) {
			return p, nil
		}
	}
	return "", fsSaid("There is already something with that name")
}

// one brings a file or a folder to where it goes. An error ends the whole job; what only concerns this one is passed over.
func (j *fsJob) one(from, to string, deep int) error {
	if j.ctx.Err() != nil {
		return j.ctx.Err()
	}
	if deep > 200 {
		j.pass(fsSaid("Too many folders in folders"))
		return nil
	}
	j.name = filepath.Base(from)
	j.tick(0)
	i, err := fsLstat(from)
	if err != nil {
		j.pass(err)
		return nil
	}
	isDir := i.IsDir() && !fsLeads(i)
	if t, err := fsLstat(to); err == nil { // the name is taken
		if isDir && t.IsDir() && !fsLeads(t) {
			return j.inside(from, to, deep, i)
		}
		if j.how != "replace" {
			j.skipped++
			if isDir {
				fsWalk(j.ctx, from, func(_ bool, n int64) { j.done += n })
			} else {
				j.done += i.Size()
			}
			return nil
		}
		if err := fsTrash([]string{to}); err != nil {
			j.pass(err)
			return nil
		}
	}
	if j.move {
		err := fsAs(func() error { return os.Rename(from, to) })
		if err == nil {
			j.files++
			return nil
		}
		if !fsOther(err) {
			j.pass(err)
			return nil
		}
	}
	if isDir {
		if err := fsAs(func() error { return os.Mkdir(to, 0o755) }); err != nil {
			j.pass(err)
			return nil
		}
		return j.inside(from, to, deep, i)
	}
	if !fsPlain(i.Mode()) || fsLeads(i) {
		if err := fsAs(func() error { return fsCopyLink(from, to) }); err != nil {
			j.pass(err)
			return nil
		}
	} else if err := fsAs(func() error { return fsCopyFile(j.ctx, from, to, i, j.tick) }); err != nil {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		if fsFull(err) {
			return err
		}
		j.pass(err)
		return nil
	}
	j.files++
	if j.move {
		if err := fsAs(func() error { return os.Remove(from) }); err != nil {
			j.pass(err)
		}
	}
	return nil
}

func (j *fsJob) inside(from, to string, deep int, i os.FileInfo) error {
	var names []string
	if err := fsAs(func() error {
		ds, err := os.ReadDir(from)
		for _, d := range ds {
			names = append(names, d.Name())
		}
		return err
	}); err != nil {
		j.pass(err)
		return nil
	}
	for _, n := range names {
		if err := j.one(filepath.Join(from, n), filepath.Join(to, n), deep+1); err != nil {
			return err
		}
	}
	fsAs(func() error {
		os.Chtimes(to, time.Time{}, i.ModTime())
		if j.move {
			os.Remove(from) // only when nothing is left in it
		}
		return nil
	})
	return nil
}

// fsPour copies what can be read, and says how much is through.
func fsPour(ctx context.Context, w io.Writer, r io.Reader, tick func(int64)) error {
	b := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := r.Read(b)
		if n > 0 {
			if _, e := w.Write(b[:n]); e != nil {
				return e
			}
			tick(int64(n))
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// ---------------------------------------------------------------- zip files over there

func (s *fsServer) pack(ctx context.Context, r fsReq) error {
	paths, err := fsPicked(r.Paths)
	if err != nil {
		return err
	}
	dir := filepath.Clean(r.Dir)
	name := cleanName(r.Name)
	if !strings.EqualFold(filepath.Ext(name), ".zip") {
		name += ".zip"
	}
	j := &fsJob{s: s, ctx: ctx, id: r.ID}
	for _, p := range paths {
		if err := fsWalk(ctx, p, func(_ bool, n int64) { j.total += n }); err != nil {
			return err
		}
	}
	part := filepath.Join(dir, fmt.Sprintf("%.60s.%x%s", strings.ToValidUTF8(name[:min(len(name), 60)], ""), time.Now().UnixNano(), fsPart))
	var f *os.File
	if err := fsAs(func() error { f, err = os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); return err }); err != nil {
		return err
	}
	j.skipped, err = zipInto(ctx, f, paths, func(name string, n int64) {
		if name != "" {
			j.name = name
			j.files++
		}
		j.tick(n)
	})
	if e := f.Close(); err == nil {
		err = e
	}
	var to string
	if err == nil {
		err = fsAs(func() error {
			n, p, err := createNew(dir, name)
			if err != nil {
				return err
			}
			n.Close()
			if err = os.Rename(part, p); err != nil {
				os.Remove(p)
			}
			to = p
			return err
		})
	}
	if err != nil {
		fsAs(func() error { return os.Remove(part) })
		return err
	}
	j.end(to)
	return nil
}

const fsZipMost = 200000 // files in one zip that is unpacked

// fsZipName makes a name from a zip file into one that stays in the folder it is unpacked to.
func fsZipName(z *zip.File) (string, bool) {
	n := z.Name
	if z.NonUTF8 && !utf8.ValidString(n) {
		n = fsOEM(n)
	}
	var parts []string
	for _, c := range strings.FieldsFunc(n, func(c rune) bool { return c == '/' || c == '\\' }) {
		if c == "." || c == "" {
			continue
		}
		if c == ".." {
			return "", false
		}
		parts = append(parts, cleanName(c))
	}
	return filepath.Join(parts...), len(parts) > 0
}

func (s *fsServer) unzip(ctx context.Context, r fsReq) error {
	f, st, err := fsOpen(r.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := zip.NewReader(f, st.Size())
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return fsSaid("That zip file is damaged, or it isn't one")
	}
	j := &fsJob{s: s, ctx: ctx, id: r.ID}
	var all uint64
	for _, e := range z.File {
		if e.Flags&1 != 0 {
			return fsSaid("That zip file has a password. It can't be unpacked from here")
		}
		if all += e.UncompressedSize64; all > 1<<50 {
			return fsSaid("There isn't enough room on that drive")
		}
	}
	if len(z.File) > fsZipMost {
		return fsSaid("There are too many files in it to unpack from here")
	}
	dir := filepath.Dir(filepath.Clean(r.Path))
	if free, ok := fsFree(dir); ok && all > free {
		return fsSaid("There isn't enough room on that drive")
	}
	j.total = int64(all)
	name := strings.TrimSuffix(filepath.Base(r.Path), filepath.Ext(r.Path))
	var top string
	if err := fsAs(func() error {
		for i := 0; ; i++ {
			n := name
			if i > 0 {
				n = fmt.Sprintf("%s (%d)", name, i)
			}
			top = filepath.Join(dir, n)
			if err := os.Mkdir(top, 0o755); err == nil || !os.IsExist(err) || i > 999 {
				return err
			}
		}
	}); err != nil {
		return err
	}
	mark := fsMark(r.Path)
	for _, e := range z.File {
		if ctx.Err() != nil {
			break
		}
		rel, ok := fsZipName(e)
		if !ok || e.Mode()&os.ModeSymlink != 0 {
			j.pass(fsSaid("It contains something that doesn't belong in a zip file"))
			continue
		}
		to := filepath.Join(top, rel)
		j.name = filepath.Base(rel)
		if strings.HasSuffix(e.Name, "/") || strings.HasSuffix(e.Name, `\`) {
			fsAs(func() error { return os.MkdirAll(to, 0o755) })
			continue
		}
		err := fsAs(func() error {
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				return err
			}
			in, err := e.Open()
			if err != nil {
				return fsSaid("A file in it is packed in a way that can't be read here")
			}
			defer in.Close()
			out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			// not more than it said, or a small file could fill the drive
			err = fsPour(ctx, out, io.LimitReader(in, int64(e.UncompressedSize64)+1), j.tick)
			if i, e2 := out.Stat(); err == nil && e2 == nil && uint64(i.Size()) != e.UncompressedSize64 {
				err = fsSaid("A file in it is damaged")
			}
			if e2 := out.Close(); err == nil {
				err = e2
			}
			if err != nil {
				os.Remove(to)
				return err
			}
			if !e.Modified.IsZero() {
				os.Chtimes(to, time.Time{}, e.Modified)
			}
			fsSetMark(to, mark)
			return nil
		})
		if fsFull(err) {
			return err
		}
		if err != nil {
			if ctx.Err() == nil {
				if errors.Is(err, zip.ErrChecksum) {
					err = fsSaid("A file in it is damaged")
				}
				j.pass(err)
			}
			continue
		}
		j.files++
	}
	if ctx.Err() != nil { // stopped: what was unpacked so far goes again, it is all ours
		fsAs(func() error { return os.RemoveAll(top) })
		return ctx.Err()
	}
	j.end(top)
	return nil
}

// fsOEM reads names from zip files that Windows made before it knew Unicode there (code page 437, the letters people use).
func fsOEM(s string) string {
	const hi = "ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■ "
	r := []rune(hi)
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c < 128 {
			b.WriteByte(c)
		} else {
			b.WriteRune(r[c-128])
		}
	}
	return b.String()
}
