//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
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
