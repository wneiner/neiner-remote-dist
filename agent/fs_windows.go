//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func fsAs(f func() error) error {
	var err error
	if e := asUser(func() { err = f() }); e != nil {
		return e
	}
	return err
}

func fsHidden(i os.FileInfo) bool {
	d, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0
}

// fsFar: it is only in the cloud. Reading it makes OneDrive fetch it.
func fsFar(i os.FileInfo) bool {
	d, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return ok && !i.IsDir() && d.FileAttributes&(windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS|windows.FILE_ATTRIBUTE_RECALL_ON_OPEN) != 0
}

// fsLeads: a link, or a folder that really is somewhere else (a junction, often made to move things to a bigger drive).
func fsLeads(i os.FileInfo) bool {
	d, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return i.Mode()&os.ModeSymlink != 0 || ok && i.Mode()&os.ModeIrregular != 0 && !i.IsDir() && d.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
}

func fsFree(dir string) (free uint64, ok bool) {
	p, err := windows.UTF16PtrFromString(dir)
	ok = err == nil && windows.GetDiskFreeSpaceEx(p, &free, nil, nil) == nil
	return
}

func fsArrived(string) {}

// The folders as that person has them: OneDrive likes to move some.
var fsKnown = []struct {
	name, kind, sub string
	id              *windows.KNOWNFOLDERID
}{
	{"Desktop", "desktop", "Desktop", windows.FOLDERID_Desktop},
	{"Documents", "documents", "Documents", windows.FOLDERID_Documents},
	{"Downloads", "downloads", "Downloads", windows.FOLDERID_Downloads},
	{"Pictures", "pictures", "Pictures", windows.FOLDERID_Pictures},
	{"Music", "music", "Music", windows.FOLDERID_Music},
	{"Videos", "videos", "Videos", windows.FOLDERID_Videos},
}

func fsKnownPath(kind string) string {
	tok, err := consoleUserToken()
	if err == nil {
		defer tok.Close()
	}
	for _, k := range fsKnown {
		if k.kind != kind {
			continue
		}
		if err == nil {
			if p, e := tok.KnownFolderPath(k.id, windows.KF_FLAG_DONT_VERIFY); e == nil && p != "" {
				return p
			}
		}
		return filepath.Join(userHome(), k.sub)
	}
	return ""
}

func fsDownloads() string { return fsKnownPath("downloads") }

func fsPlaces() []fsPlace {
	var out []fsPlace
	for _, k := range fsKnown {
		p := fsKnownPath(k.kind)
		if fsAs(func() error { _, err := os.Stat(p); return err }) == nil {
			out = append(out, fsPlace{Name: k.name, Path: p, Kind: k.kind})
		}
	}
	for _, d := range drives() {
		pl := fsPlace{Name: d.Name[:2], Path: d.Name, Kind: "drive"}
		root := windows.StringToUTF16Ptr(d.Name)
		if windows.GetDriveType(root) == windows.DRIVE_FIXED { // the others can take their time to answer
			fsAs(func() error { return windows.GetDiskFreeSpaceEx(root, nil, &pl.Total, &pl.Free) })
			var name [64]uint16
			if windows.GetVolumeInformation(root, &name[0], 64, nil, nil, nil, nil, 0) == nil && name[0] != 0 {
				pl.Name = windows.UTF16ToString(name[:]) + " (" + pl.Name + ")"
			}
		}
		out = append(out, pl)
	}
	return out
}

// fsTrash moves things to the Recycle Bin. That belongs to a person, so a second copy of this app does it as them.
func fsTrash(paths []string) error {
	paths, err := fsClean(paths)
	if err != nil {
		return err
	}
	for _, p := range paths {
		if v := filepath.VolumeName(p); len(v) != 2 || windows.GetDriveType(windows.StringToUTF16Ptr(v+`\`)) != windows.DRIVE_FIXED {
			return fsSaid("That drive has no Recycle Bin, so nothing is deleted there from here")
		}
		if err := fsAs(func() error { _, err := os.Lstat(p); return err }); err != nil {
			return err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "trash")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 /*CREATE_NO_WINDOW*/}
	if isSystem() {
		tok, err := consoleUserToken()
		if err != nil {
			return errNoUser
		}
		defer tok.Close()
		cmd.SysProcAttr.Token = syscall.Token(tok)
		cmd.Dir = filepath.Dir(sys32("cmd.exe"))
		if cmd.Env, err = tok.Environ(false); err != nil {
			return err
		}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		return err
	}
	go func() { json.NewEncoder(in).Encode(paths); in.Close() }()
	t := time.AfterFunc(2*time.Minute, func() { cmd.Process.Kill() })
	err = cmd.Wait()
	t.Stop()
	if err != nil {
		log.Printf("files: recycle bin: %v", err)
		return fsSaid("Windows didn't let that be deleted. It may be open in a program")
	}
	return nil
}

// trashMain is that second copy.
func trashMain() error {
	var paths []string
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 32<<20)).Decode(&paths); err != nil {
		return err
	}
	if _, err := fsClean(paths); err != nil {
		return err
	}
	var from []uint16
	for _, p := range paths {
		from = append(append(from, utf16.Encode([]rune(p))...), 0)
	}
	from = append(from, 0)
	op := struct {
		hwnd     uintptr
		fn       uint32
		from, to *uint16
		flags    uint16
		aborted  int32
		names    uintptr
		progress *uint16
	}{fn: 3 /*FO_DELETE*/, from: &from[0], flags: 0x40 | 0x10 | 0x4 | 0x400 /*undo, no questions, silent, no error windows*/}
	r, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW").Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 || op.aborted != 0 {
		return errors.New("not deleted")
	}
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			return errors.New("still there")
		}
	}
	return nil
}

// stayAwake keeps the PC from falling asleep while somebody uses its files without watching the screen.
func stayAwake() {
	windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState").Call(1 /*ES_SYSTEM_REQUIRED*/)
}

// ---------------------------------------------------------------- for fsmore.go

var (
	procCopyFileEx  = windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFileExW")
	procReplaceFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")
)

// Windows copies best itself: with the marks of where a file came from, its attributes, and fast on drives that can.
type fsCopying struct {
	ctx  context.Context
	tick func(int64)
	was  int64
}

var (
	fsCopiesMu sync.Mutex
	fsCopies   = map[uintptr]*fsCopying{}
	fsCopiesN  uintptr
	fsCopyCB   = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(total, done, _, _ int64, _, _ uint32, _, _, data uintptr) uintptr {
			fsCopiesMu.Lock()
			c := fsCopies[data]
			fsCopiesMu.Unlock()
			if c == nil || c.ctx.Err() != nil {
				return 1 // PROGRESS_CANCEL: the unfinished copy is taken away again
			}
			c.tick(done - c.was)
			c.was = done
			return 0
		})
	})
)

func fsCopyFile(ctx context.Context, from, to string, _ os.FileInfo, tick func(int64)) error {
	a, err := windows.UTF16PtrFromString(fsLong(from))
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(fsLong(to))
	if err != nil {
		return err
	}
	fsCopiesMu.Lock()
	fsCopiesN++
	id := fsCopiesN
	fsCopies[id] = &fsCopying{ctx: ctx, tick: tick}
	fsCopiesMu.Unlock()
	defer func() { fsCopiesMu.Lock(); delete(fsCopies, id); fsCopiesMu.Unlock() }()
	if r, _, e := procCopyFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), fsCopyCB(), id, 0, 1 /*COPY_FILE_FAIL_IF_EXISTS*/); r == 0 {
		return e
	}
	return nil
}

// fsLong lets a path be longer than 260 letters.
func fsLong(p string) string {
	if len(p) < 240 || strings.HasPrefix(p, `\\`) {
		return p
	}
	return `\\?\` + p
}

func fsCopyLink(string, string) error { return fsSaid("A link isn't copied") }

func fsOther(err error) bool { return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) }

func fsFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}

func fsOneDrive(paths []string, dir string) bool {
	for _, p := range paths {
		if !strings.EqualFold(filepath.VolumeName(p), filepath.VolumeName(dir)) {
			return false
		}
	}
	return true
}

func fsBorn(i os.FileInfo) int64 {
	if d, ok := i.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.CreationTime.Nanoseconds() / 1e9
	}
	return 0
}

func fsOwner(os.FileInfo) string { return "" }

// fsMark is the note Windows puts on what came from the internet. What is unpacked from such a file gets it too, as in the
// Explorer: otherwise a program in it would start without the usual warning.
func fsMark(p string) (b []byte) {
	fsAs(func() error { b, _ = os.ReadFile(p + ":Zone.Identifier"); return nil })
	if len(b) > 4096 {
		b = []byte("[ZoneTransfer]\r\nZoneId=3\r\n")
	}
	return b
}

func fsSetMark(p string, b []byte) {
	if len(b) > 0 {
		os.WriteFile(p+":Zone.Identifier", b, 0o644)
	}
}

// fsReplace puts part in the place of to, which keeps its rights and its date of birth.
func fsReplace(part, to string, _ os.FileInfo) error {
	a, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(part)
	if err != nil {
		return err
	}
	if r, _, e := procReplaceFile.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 0, 0, 0, 0); r == 0 {
		return e
	}
	return nil
}

// fsShow opens something on that PC's screen, as the person there would with a double click.
func fsShow(p string) error {
	p = filepath.Clean(p)
	if _, err := fsLstat(p); err != nil {
		return err
	}
	if !filepath.IsAbs(p) || strings.ContainsAny(p, `"`) {
		return os.ErrNotExist
	}
	exe := filepath.Join(filepath.Dir(filepath.Dir(sys32("cmd.exe"))), "explorer.exe")
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + exe + `" "` + p + `"`}
	if isSystem() {
		tok, err := consoleUserToken()
		if err != nil {
			return errNoUser
		}
		defer tok.Close()
		cmd.SysProcAttr.Token = syscall.Token(tok)
		cmd.Dir = filepath.Dir(sys32("cmd.exe"))
		if cmd.Env, err = tok.Environ(false); err != nil {
			return err
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
