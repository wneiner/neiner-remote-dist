//go:build linux

package main

// Whose machine this is: the person signed in to the desktop, or else the one who set neiner//remote up.
// Files and the ordinary terminal are theirs, with their rights, not root's.

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type account struct {
	Name, Home, Shell string
	UID, GID          int
	Groups            []int
	Desktop           bool // signed in to a desktop right now
	Session           string
}

func accounts() []account {
	var out []account
	b, _ := os.ReadFile("/etc/passwd")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 7 {
			continue
		}
		u, e1 := strconv.Atoi(f[2])
		g, e2 := strconv.Atoi(f[3])
		if e1 == nil && e2 == nil {
			out = append(out, account{Name: f[0], UID: u, GID: g, Home: f[5], Shell: f[6]})
		}
	}
	return out
}

func groupsOf(name string, gid int) []int {
	gs := []int{gid}
	f, err := os.Open("/etc/group")
	if err != nil {
		return gs
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		p := strings.Split(sc.Text(), ":")
		if len(p) == 4 && slices.Contains(strings.Split(p[3], ","), name) {
			if g, err := strconv.Atoi(p[2]); err == nil && g != gid {
				gs = append(gs, g)
			}
		}
	}
	return gs
}

var (
	setupUser string // from the config
	whoMu     sync.Mutex
	whoAt     time.Time
	who       account
)

func person() account {
	whoMu.Lock()
	defer whoMu.Unlock()
	if time.Since(whoAt) < 5*time.Second && who.Home != "" {
		return who
	}
	who, whoAt = findPerson(), time.Now()
	return who
}

func findPerson() account {
	all := accounts()
	by := func(f func(account) bool) (account, bool) {
		for _, a := range all {
			if f(a) {
				a.Groups = groupsOf(a.Name, a.GID)
				return a, true
			}
		}
		return account{}, false
	}
	// systemd writes down who sits at the screen.
	if b, err := os.ReadFile("/run/systemd/seats/seat0"); err == nil {
		v := envLines(string(b))
		if uid, err := strconv.Atoi(v["ACTIVE_UID"]); err == nil && uid >= 1000 && uid < 60000 {
			if a, ok := by(func(a account) bool { return a.UID == uid }); ok {
				s, _ := os.ReadFile("/run/systemd/sessions/" + v["ACTIVE"])
				t := envLines(string(s))["TYPE"]
				a.Desktop, a.Session = t == "wayland" || t == "x11", t
				return a
			}
		}
	}
	if a, ok := by(func(a account) bool { return setupUser != "" && a.Name == setupUser }); ok {
		return a
	}
	if a, ok := by(func(a account) bool {
		return a.UID >= 1000 && a.UID < 60000 && !strings.HasSuffix(a.Shell, "nologin") && !strings.HasSuffix(a.Shell, "false")
	}); ok {
		return a
	}
	return account{Name: "root", Home: "/root", Shell: "/bin/bash", Groups: []int{0}}
}

func envLines(s string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			m[k] = strings.Trim(v, `"`)
		}
	}
	return m
}

// onTextConsole: the screen shows text, not a desktop. The active console is in text mode then.
func onTextConsole() bool {
	f, err := os.OpenFile("/dev/tty0", os.O_RDONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	mode, err := unix.IoctlGetInt(int(f.Fd()), 0x4B3B /*KDGETMODE*/)
	return err == nil && mode&0xff == 0
}

var errAsUser = errors.New("couldn't act as the person this machine belongs to")

// asUser runs f with that person's rights to files. Only this thread changes, and only while f runs.
func asUser(f func() error) error {
	a := person()
	if os.Geteuid() != 0 || a.UID == 0 {
		return f()
	}
	var err error
	done := make(chan struct{})
	go func() { // a thread of its own: it is thrown away should anything not go back as it was
		defer close(done)
		runtime.LockOSThread()
		gs := make([]uint32, len(a.Groups))
		for i, g := range a.Groups {
			gs[i] = uint32(g)
		}
		if _, _, e := syscall.RawSyscall(syscall.SYS_SETGROUPS, uintptr(len(gs)), uintptr(unsafe.Pointer(&gs[0])), 0); e != 0 {
			err = errAsUser
			return
		}
		syscall.RawSyscall(syscall.SYS_SETFSGID, uintptr(a.GID), 0, 0)
		syscall.RawSyscall(syscall.SYS_SETFSUID, uintptr(a.UID), 0, 0)
		if r, _, _ := syscall.RawSyscall(syscall.SYS_SETFSUID, ^uintptr(0), 0, 0); int(r) != a.UID { // it only tells by asking again
			err = errAsUser
			return
		}
		err = f()
		// no UnlockOSThread: Go ends the thread with its goroutine
	}()
	<-done
	return err
}

// userCmd is a command run as that person, inside their desktop when they have one.
func userCmd(a account, name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.Dir = a.Home
	run := "/run/user/" + strconv.Itoa(a.UID)
	c.Env = []string{"HOME=" + a.Home, "USER=" + a.Name, "LOGNAME=" + a.Name, "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8", "XDG_RUNTIME_DIR=" + run, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + run + "/bus"}
	if a.Desktop {
		if w, _ := filepath.Glob(run + "/wayland-[0-9]"); len(w) > 0 {
			c.Env = append(c.Env, "WAYLAND_DISPLAY="+filepath.Base(w[0]))
		}
		c.Env = append(c.Env, desktopEnv(a.UID)...)
	}
	if a.UID != 0 {
		g := make([]uint32, len(a.Groups))
		for i, x := range a.Groups {
			g[i] = uint32(x)
		}
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(a.UID), Gid: uint32(a.GID), Groups: g}}
	}
	return c
}

// desktopEnv finds DISPLAY and its key in what the desktop's own programs were started with.
func desktopEnv(uid int) []string {
	ds, _ := filepath.Glob("/proc/[0-9]*")
	for _, d := range ds {
		st, err := os.Stat(d)
		if err != nil || int(st.Sys().(*syscall.Stat_t).Uid) != uid {
			continue
		}
		b, err := os.ReadFile(d + "/environ")
		if err != nil || !strings.Contains(string(b), "\x00DISPLAY=") {
			continue
		}
		var out []string
		for _, l := range strings.Split(string(b), "\x00") {
			if strings.HasPrefix(l, "DISPLAY=") || strings.HasPrefix(l, "XAUTHORITY=") {
				out = append(out, l)
			}
		}
		return out
	}
	return nil
}

// tell shows a message to whoever sits there: in their desktop, and with all also in every open text terminal.
func tell(title, text string, all bool) (string, error) {
	a := person()
	ok := false
	if a.Desktop {
		c := userCmd(a, "gdbus", "call", "--session", "--dest", "org.freedesktop.Notifications", "--object-path", "/org/freedesktop/Notifications", "--method", "org.freedesktop.Notifications.Notify",
			"neiner//remote", "0", "", title, text, "[]", "{}", "10000")
		ok = runFor(c, 5*time.Second) == nil
	}
	if all {
		c := exec.Command("wall", "-n", title+": "+text)
		if runFor(c, 5*time.Second) == nil {
			ok = true
		}
	}
	if !ok {
		return "", errors.New("nobody is signed in there to see it")
	}
	return "shown", nil
}

func runFor(c *exec.Cmd, d time.Duration) error {
	if err := c.Start(); err != nil {
		return err
	}
	t := time.AfterFunc(d, func() { c.Process.Kill() })
	defer t.Stop()
	return c.Wait()
}

// setClipboard puts text on the clipboard of the desktop there.
func setClipboard(text string) bool {
	a := person()
	if !a.Desktop {
		return false
	}
	var tools [][]string
	if a.Session == "wayland" {
		tools = append(tools, []string{"wl-copy"})
	}
	tools = append(tools, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "-ib"})
	for _, t := range tools {
		if _, err := exec.LookPath(t[0]); err != nil {
			continue
		}
		c := userCmd(a, t[0], t[1:]...)
		c.Stdin = strings.NewReader(text)
		if runFor(c, 3*time.Second) == nil {
			return true
		}
	}
	return false
}
