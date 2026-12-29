//go:build linux

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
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
