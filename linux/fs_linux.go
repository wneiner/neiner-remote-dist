//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func fsAs(f func() error) error { return asUser(f) }

func fsHidden(i os.FileInfo) bool { return strings.HasPrefix(i.Name(), ".") }

func fsFar(os.FileInfo) bool { return false }

func fsLeads(i os.FileInfo) bool { return i.Mode()&os.ModeSymlink != 0 }

func fsFree(dir string) (free uint64, ok bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0, false
	}
	return st.Bavail * uint64(st.Bsize), true
}

func fsArrived(string) {}

func fsDownloads() string { return filepath.Join(person().Home, "Downloads") }

func fsPlaces() []fsPlace {
	home := person().Home
	out := []fsPlace{{Name: "Home", Path: home, Kind: "home"}}
	// The desktop writes down where its folders are, in the language of that person.
	dirs := map[string]string{}
	fsAs(func() error {
		b, err := os.ReadFile(filepath.Join(home, ".config/user-dirs.dirs"))
		for k, v := range envLines(string(b)) {
			dirs[k] = strings.ReplaceAll(v, "$HOME", home)
		}
		return err
	})
	for _, k := range [][3]string{{"Desktop", "desktop", "DESKTOP"}, {"Documents", "documents", "DOCUMENTS"}, {"Downloads", "downloads", "DOWNLOAD"}, {"Pictures", "pictures", "PICTURES"}, {"Music", "music", "MUSIC"}, {"Videos", "videos", "VIDEOS"}} {
		p := dirs["XDG_"+k[2]+"_DIR"]
		if p == "" {
			p = filepath.Join(home, k[0])
		}
		if p != home && fsAs(func() error { _, err := os.Stat(p); return err }) == nil {
			out = append(out, fsPlace{Name: k[0], Path: p, Kind: k[1]})
		}
	}
	drives := []string{"/"}
	b, _ := os.ReadFile("/proc/self/mounts")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 2 {
			p := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\134`, `\`).Replace(f[1])
			if strings.HasPrefix(p, "/media/") || strings.HasPrefix(p, "/mnt/") || strings.HasPrefix(p, "/run/media/") {
				drives = append(drives, p)
			}
		}
	}
	for _, d := range drives {
		pl := fsPlace{Name: filepath.Base(d), Path: d, Kind: "drive"}
		if d == "/" {
			pl.Name = "This computer"
		}
		var st syscall.Statfs_t
		if d == "/" && syscall.Statfs(d, &st) == nil { // a network drive that is gone would hang
			pl.Free, pl.Total = st.Bavail*uint64(st.Bsize), st.Blocks*uint64(st.Bsize)
		}
		out = append(out, pl)
	}
	return out
}

// fsTrash moves things to the trash of that person's desktop, the way freedesktop.org describes it.
func fsTrash(paths []string) error {
	paths, err := fsClean(paths)
	if err != nil {
		return err
	}
	home := person().Home
	return fsAs(func() error {
		bin := filepath.Join(home, ".local/share/Trash")
		for _, d := range []string{"files", "info"} {
			if err := os.MkdirAll(filepath.Join(bin, d), 0o700); err != nil {
				return err
			}
		}
		for _, p := range paths {
			if _, err := os.Lstat(p); err != nil {
				return err
			}
			if p == home || strings.HasPrefix(home, p+"/") || p == bin || strings.HasPrefix(p, bin+"/") {
				return fsSaid("That can't be deleted here")
			}
			name, ext := filepath.Base(p), filepath.Ext(p)
			for i := 1; ; i++ {
				info := filepath.Join(bin, "info", name+".trashinfo")
				f, err := os.OpenFile(info, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
				if os.IsExist(err) && i < 9999 {
					name = fmt.Sprintf("%s.%d%s", strings.TrimSuffix(filepath.Base(p), ext), i+1, ext)
					continue
				}
				if err != nil {
					return err
				}
				fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", (&url.URL{Path: p}).EscapedPath(), time.Now().Format("2006-01-02T15:04:05"))
				f.Close()
				if err = os.Rename(p, filepath.Join(bin, "files", name)); err != nil {
					os.Remove(info)
					if errors.Is(err, syscall.EXDEV) {
						return fsSaid("That is on another drive without a trash, so nothing is deleted there from here")
					}
					return err
				}
				break
			}
		}
		return nil
	})
}

func stayAwake() {}

// ---------------------------------------------------------------- for fsmore.go

func fsCopyFile(ctx context.Context, from, to string, i os.FileInfo, tick func(int64)) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, i.Mode().Perm())
	if err != nil {
		return err
	}
	err = fsPour(ctx, out, in, tick)
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(to)
		return err
	}
	os.Chmod(to, i.Mode().Perm())
	return os.Chtimes(to, time.Time{}, i.ModTime())
}

func fsCopyLink(from, to string) error {
	l, err := os.Readlink(from)
	if err != nil {
		return fsSaid("That isn't an ordinary file")
	}
	return os.Symlink(l, to)
}

func fsOther(err error) bool { return errors.Is(err, syscall.EXDEV) }
func fsFull(err error) bool  { return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) }

func fsOneDrive(paths []string, dir string) bool {
	dev := func(p string) uint64 {
		if i, err := fsLstat(p); err == nil {
			if s, ok := i.Sys().(*syscall.Stat_t); ok {
				return uint64(s.Dev)
			}
		}
		return 0
	}
	for _, p := range paths {
		if dev(p) != dev(dir) {
			return false
		}
	}
	return true
}

func fsBorn(os.FileInfo) int64 { return 0 }

func fsOwner(i os.FileInfo) string {
	s, ok := i.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	who := strconv.Itoa(int(s.Uid))
	if u, err := user.LookupId(who); err == nil {
		who = u.Username
	}
	return who + ", " + i.Mode().Perm().String()
}

func fsMark(string) []byte     { return nil }
func fsSetMark(string, []byte) {}

func fsReplace(part, to string, i os.FileInfo) error {
	if r, err := filepath.EvalSymlinks(to); err == nil { // the file itself, not the link to it
		to = r
	}
	os.Chmod(part, i.Mode().Perm())
	return os.Rename(part, to)
}

func fsShow(string) error { return fsSaid("That only works on Windows PCs") }
