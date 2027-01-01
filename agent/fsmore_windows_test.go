package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFsMore(t *testing.T) {
	d := t.TempDir()
	in := func(s ...string) string { return filepath.Join(append([]string{d}, s...)...) }
	put := func(p string, b []byte) {
		t.Helper()
		os.MkdirAll(filepath.Dir(in(p)), 0o755)
		if err := os.WriteFile(in(p), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	has := func(p, want string) {
		t.Helper()
		if b, err := os.ReadFile(in(p)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v, want %q", p, b, err, want)
		}
	}
	gone := func(p string) {
		t.Helper()
		if _, err := os.Lstat(in(p)); err == nil {
			t.Errorf("%s is there", p)
		}
	}
	var last map[string]any
	n := 0
	s := &fsServer{ctx: context.Background(), tell: func(m map[string]any) { last = m; n++ }}
	do := func(f func(context.Context, fsReq) error, r fsReq) error {
		last = nil
		r.ID = 1
		err := f(context.Background(), r)
		t.Logf("%s %s: %v %v", r.Op, r.How, last, err)
		return err
	}
	ok := func(err error) {
		t.Helper()
		if err != nil || last["ok"] != true || last["skipped"] != 0 {
			t.Errorf("%v %v", last, err)
		}
	}
	zone := "[ZoneTransfer]\r\nZoneId=3\r\n"
	big := make([]byte, 20<<20)
	rand.Read(big)
	put(`src\A.txt`, []byte("one"))
	put(`src\sub\big.bin`, big)
	put(`src\A.txt:Zone.Identifier`, []byte(zone))
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	os.Chtimes(in(`src\A.txt`), old, old)
	long := `src\` + strings.Repeat("long folder name ", 7) + `x\` + strings.Repeat("another long one ", 7) + `x\deep.txt`
	put(long, []byte("deep"))
	os.Mkdir(in("to"), 0o755)

	ok(do(s.carry, fsReq{Op: "copy", Paths: []string{in("src")}, Dir: in("to"), How: "both"}))
	has(`to\src\A.txt`, "one")
	has(`to\src\A.txt:Zone.Identifier`, zone)
	has(`to\`+long, "deep")
	if b, _ := os.ReadFile(in(`to\src\sub\big.bin`)); !bytes.Equal(b, big) {
		t.Error("the large one isn't the same")
	}
	if i, _ := os.Stat(in(`to\src\A.txt`)); !i.ModTime().Equal(old) {
		t.Error("date", i.ModTime())
	}
	if n < 2 {
		t.Error("no progress")
	}
	// names that are taken, whatever their letters' size
	put(`to\a.TXT`, []byte("old"))
	if do(s.carry, fsReq{Op: "copy", Paths: []string{in(`src\A.txt`)}, Dir: in("to")}); last["clash"] == nil {
		t.Error("nobody asked")
	}
	ok(do(s.carry, fsReq{Op: "copy", Paths: []string{in(`src\A.txt`)}, Dir: in("to"), How: "both"}))
	has(`to\A (1).txt`, "one")
	has(`to\a.TXT`, "old")
	ok(do(s.carry, fsReq{Op: "copy", Paths: []string{in(`src\A.txt`)}, Dir: in("to"), How: "replace"}))
	has(`to\A.txt`, "one")
	if err := do(s.carry, fsReq{Op: "copy", Paths: []string{in("SRC")}, Dir: in(`src\sub`), How: "both"}); err == nil {
		t.Error("into itself")
	}
	ok(do(s.carry, fsReq{Op: "move", Paths: []string{in(`to\src`)}, Dir: in("src"), How: "both"}))
	has(`src\src\A.txt`, "one")
	gone(`to\src`)
	// stopped in the middle
	ctx, stop := context.WithCancel(context.Background())
	s.tell = func(m map[string]any) {
		if m["name"] == "big.bin" {
			stop()
		}
	}
	if err := s.carry(ctx, fsReq{ID: 1, Op: "copy", Paths: []string{in(`src\sub\big.bin`)}, Dir: in("to"), How: "both"}); err == nil {
		t.Error("not stopped")
	}
	gone(`to\big.bin`)
	s.tell = func(m map[string]any) { last = m }
	// in use
	f, _ := os.Open(in(`src\A.txt`))
	do(s.carry, fsReq{Op: "copy", Paths: []string{in(`src\A.txt`)}, Dir: in("to"), How: "both"})
	f.Close()
	// zip
	ok(do(s.pack, fsReq{Op: "pack", Paths: []string{in("src")}, Dir: d, Name: "all"}))
	put(`all.zip:Zone.Identifier`, []byte(zone))
	ok(do(s.unzip, fsReq{Op: "unzip", Path: in("all.zip")}))
	has(`all\src\A.txt`, "one")
	has(`all\src\A.txt:Zone.Identifier`, zone)
	has(`all\`+long, "deep")
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range []string{`..\out.txt`, `C:\out.txt`, `fine.txt:stream`, `CON`, `a/b.txt`} {
		w, _ := z.Create(n)
		w.Write([]byte("x"))
	}
	z.Close()
	put("evil.zip", b.Bytes())
	do(s.unzip, fsReq{Op: "unzip", Path: in("evil.zip")})
	has(`evil\a\b.txt`, "x")
	gone("out.txt")
	if _, err := os.Stat(`C:\out.txt`); err == nil {
		t.Error("out of its folder")
	}
	es, _ := os.ReadDir(in("evil"))
	t.Log(es)
	// how big, and when
	if err := do(s.info, fsReq{Op: "info", Paths: []string{in(`src\A.txt`)}}); err != nil || last["size"] != int64(3) || last["born"] == nil {
		t.Error(last, err)
	}
	// a text that was changed
	put("part", []byte("new text"))
	i, _ := os.Stat(in(`src\A.txt`))
	if err := fsReplace(in("part"), in(`src\A.txt`), i); err != nil {
		t.Error(err)
	}
	has(`src\A.txt`, "new text")
	gone("part")
}
