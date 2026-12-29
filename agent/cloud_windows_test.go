//go:build windows

package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Files that OneDrive keeps in step are marked by Windows in a way that makes them look like something odd. Here a
// folder is given to Windows as such a cloud folder, and must still list, open and pack like any other.
func TestCloudFiles(t *testing.T) {
	dir := t.TempDir()
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		dir = p
	}
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	here, far, in := filepath.Join(dir, "here.txt"), filepath.Join(dir, "far.txt"), filepath.Join(dir, "sub", "in.txt")
	for _, p := range []string{here, far, in} {
		os.WriteFile(p, []byte("hello from the cloud"), 0o644)
	}
	d := windows.NewLazySystemDLL("cldapi.dll")
	u := func(s string) uintptr { return uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(s))) }
	id := []byte("nr-test")
	reg := struct {
		size      uint32
		name, ver uintptr
		root      uintptr
		rootN     uint32
		file      uintptr
		fileN     uint32
		prov      windows.GUID
	}{name: u("neiner-test"), ver: u("1"), root: uintptr(unsafe.Pointer(&id[0])), rootN: uint32(len(id)), prov: windows.GUID{Data1: 0x6e72, Data2: 1, Data3: 2}}
	reg.size = uint32(unsafe.Sizeof(reg))
	pol := struct {
		size                 uint32
		hyd, hydM, pop, popM uint16
		sync, hard, man      uint32
	}{hyd: 2, pop: 3}
	pol.size = uint32(unsafe.Sizeof(pol))
	if r, _, _ := d.NewProc("CfRegisterSyncRoot").Call(u(dir), uintptr(unsafe.Pointer(&reg)), uintptr(unsafe.Pointer(&pol)), 0); r != 0 {
		t.Fatalf("CfRegisterSyncRoot: %#x", r)
	}
	defer d.NewProc("CfUnregisterSyncRoot").Call(u(dir))
	for p, flags := range map[string]uintptr{filepath.Join(dir, "sub"): 1, here: 1, in: 1, far: 3} {
		h, err := windows.CreateFile(windows.StringToUTF16Ptr(p), windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			t.Fatal(p, err)
		}
		if r, _, _ := d.NewProc("CfConvertToPlaceholder").Call(uintptr(h), uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), flags, 0, 0); r != 0 {
			t.Errorf("CfConvertToPlaceholder %s: %#x", p, r)
		}
		windows.CloseHandle(h)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	os.Mkdir(target, 0o755)
	os.WriteFile(filepath.Join(target, "j.txt"), []byte("j"), 0o644)
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, "moved"), target).CombinedOutput(); err != nil {
		t.Errorf("mklink: %s", out)
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]fsEntry{}
	for _, x := range des {
		i, _ := x.Info()
		e, _ := fsEntryOf(dir, x)
		t.Logf("%s: mode %v, dir %v, cloud %v, size %d", x.Name(), i.Mode(), e.Dir, e.Far, e.Size)
		got[e.Name] = e
		if !x.IsDir() && x.Name() != "moved" && !fsPlain(x.Type()) {
			t.Errorf("%s would be left out of a zip", x.Name())
		}
	}
	if !got["sub"].Dir || !got["moved"].Dir || got["here.txt"].Dir {
		t.Errorf("folders: %+v", got)
	}
	if got["here.txt"].Far || !got["far.txt"].Far {
		t.Errorf("which ones are only in the cloud: %+v", got)
	}
	for _, p := range []string{here, in} {
		f, _, err := fsOpen(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if b, _ := io.ReadAll(f); string(b) != "hello from the cloud" {
			t.Errorf("%s: %q", p, b)
		}
		f.Close()
	}
}
