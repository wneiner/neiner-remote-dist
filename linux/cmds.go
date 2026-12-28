//go:build linux

package main

// What the dashboard can ask for without a session: health, programs, a command, a restart.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"neinerlinux/native"
)

type tileCmd struct {
	ID  int64  `json:"id"`
	Cmd string `json:"cmd"`
	Arg string `json:"arg"`
}

var (
	forceUpdateCheck atomic.Bool
	doneMu           sync.Mutex
	doneCmds         []int64
)

func firstTime(id int64) bool {
	doneMu.Lock()
	defer doneMu.Unlock()
	if slices.Contains(doneCmds, id) {
		return false
	}
	doneCmds = append(doneCmds[max(0, len(doneCmds)-400):], id)
	return true
}

func runTileCmds(cmds []tileCmd, sig *Signal, cfg *Config, st *Streamer) {
	for _, c := range cmds {
		if !firstTime(c.ID) {
			continue
		}
		go func() {
			out, err := execTileCmd(c, st, cfg)
			if err != nil {
				if out != "" {
					out += "\n"
				}
				out += "error: " + err.Error()
			}
			log.Printf("tile cmd %d %s: ok=%v", c.ID, c.Cmd, err == nil)
			for try := 1; ; try++ {
				perr := sig.post("/api/host/cmdresult", map[string]any{"id": cfg.ID, "cmdId": c.ID, "ok": err == nil, "out": out}, nil)
				if perr == nil || try == 5 {
					break
				}
				time.Sleep(time.Duration(try*try) * time.Second)
			}
			if err == nil && c.Cmd == "restart-agent" {
				time.Sleep(time.Second)
				os.Exit(0) // systemd starts it again
			}
		}()
	}
}

func execTileCmd(c tileCmd, st *Streamer, cfg *Config) (string, error) {
	arg := strings.TrimSpace(c.Arg)
	switch c.Cmd {
	case "wake":
		return wakePC(arg)
	case "peek":
		return peekScreen(st)
	case "chat", "message":
		if arg == "" {
			return "", errors.New("empty message")
		}
		return tell(orElse(cfg.Helper, "neiner//remote"), arg, true)
	case "programs":
		return programsJSON()
	case "end":
		return endProgram(arg)
	case "history":
		return historyJSON(time.Now()), nil
	case "checkup":
		return checkupJSON(cfg)
	case "fix":
		return runFix(arg)
	case "captest":
		if st.viewers.Load() > 0 {
			return "", errors.New("someone is looking at the screen right now, so it works")
		}
		return screenTest(20), nil
	case "stats":
		b, _ := json.MarshalIndent(systemStats(true), "", "  ")
		return string(b), nil
	case "lock":
		if _, err := run(10*time.Second, "loginctl", "lock-sessions"); err != nil {
			return "", err
		}
		return "locked", nil
	case "reboot":
		time.AfterFunc(3*time.Second, func() { sh("systemctl", "reboot") })
		return "restarting", nil
	case "shutdown":
		time.AfterFunc(3*time.Second, func() { sh("systemctl", "poweroff") })
		return "shutting down", nil
	case "logoff":
		a := person()
		if !a.Desktop {
			return "", errors.New("nobody is signed in to the desktop")
		}
		return run(15*time.Second, "loginctl", "terminate-user", a.Name)
	case "restart-agent":
		return "restarting the app", nil
	case "check-update":
		forceUpdateCheck.Store(true)
		return "checking for an update now; it installs when nobody is connected", nil
	case "getlog":
		if arg == "service" {
			out, err := run(15*time.Second, "journalctl", "-u", "neiner-remote", "-n", "150", "--no-pager")
			return "===== service log =====\n" + out, err
		}
		return "===== agent.log =====\n" + tailLog(), nil
	case "run":
		if arg == "" {
			return "", errors.New("empty command")
		}
		return run(90*time.Second, "bash", "-lc", arg)
	case "processes":
		return run(15*time.Second, "ps", "-eo", "pid,user,pcpu,pmem,rss,etime,comm", "--sort=-pcpu")
	case "kill":
		pid, err := strconv.Atoi(arg)
		if err != nil || pid < 2 {
			return "", fmt.Errorf("%q isn't a process ID", arg)
		}
		return "ended", syscall.Kill(pid, syscall.SIGTERM)
	case "services":
		return run(20*time.Second, "systemctl", "list-units", "--type=service", "--state=running,failed", "--no-pager", "--plain", "--no-legend")
	}
	return "", fmt.Errorf("Linux machines can't do that yet (%s)", c.Cmd)
}

func orElse(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

func run(d time.Duration, name string, args ...string) (string, error) {
	ctx, stop := context.WithTimeout(context.Background(), d)
	defer stop()
	c := exec.CommandContext(ctx, name, args...)
	c.Env = append(os.Environ(), "HOME=/root", "LANG=C.UTF-8", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin", "SYSTEMD_PAGER=", "TERM=dumb")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) } // with everything it started
	c.WaitDelay = 2 * time.Second
	b, err := c.CombinedOutput()
	if len(b) > 200000 {
		b = append(b[:200000], "\n… (cut off)"...)
	}
	if ctx.Err() != nil {
		err = fmt.Errorf("stopped after %v", d)
	}
	return strings.ToValidUTF8(string(b), "?"), err
}

// ---------------------------------------------------------------- the numbers on the tile
var (
	cpuMu           sync.Mutex
	cpuIdle, cpuAll uint64
	statsMu         sync.Mutex
	statsAt         time.Time
	statsCache      map[string]any
)

func cpuPercent() float64 {
	read := func() (idle, all uint64) {
		b, _ := os.ReadFile("/proc/stat")
		f := strings.Fields(strings.SplitN(string(b), "\n", 2)[0])
		for i, x := range f[min(1, len(f)):] {
			n, _ := strconv.ParseUint(x, 10, 64)
			if i < 8 { // guest time is part of user time already
				all += n
			}
			if i == 3 || i == 4 {
				idle += n
			}
		}
		return
	}
	cpuMu.Lock()
	defer cpuMu.Unlock()
	if cpuAll == 0 {
		cpuIdle, cpuAll = read()
		time.Sleep(300 * time.Millisecond)
	}
	i, a := read()
	di, da := i-cpuIdle, a-cpuAll
	cpuIdle, cpuAll = i, a
	if da == 0 {
		return 0
	}
	return float64(int((1-float64(di)/float64(da))*1000+.5)) / 10
}

func gb1(kb float64) float64 { return float64(int(kb/1048576*10+.5)) / 10 }

func memUse() (used, total float64) {
	b, _ := os.ReadFile("/proc/meminfo")
	m := map[string]float64{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 {
			m[strings.TrimSuffix(f[0], ":")], _ = strconv.ParseFloat(f[1], 64)
		}
	}
	return gb1(m["MemTotal"] - m["MemAvailable"]), gb1(m["MemTotal"])
}

func diskOf(p string) (free, total float64) {
	var s syscall.Statfs_t
	if syscall.Statfs(p, &s) != nil {
		return 0, 0
	}
	return float64(s.Bavail) * float64(s.Bsize) / (1 << 30), float64(s.Blocks) * float64(s.Bsize) / (1 << 30)
}

func uptimeH() float64 {
	b, _ := os.ReadFile("/proc/uptime")
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	s, _ := strconv.ParseFloat(f[0], 64)
	return float64(int(s/360)) / 10
}

func systemStats(fresh bool) map[string]any {
	statsMu.Lock()
	defer statsMu.Unlock()
	if !fresh && statsCache != nil && time.Since(statsAt) < 60*time.Second {
		return statsCache
	}
	m := map[string]any{"cpu": cpuPercent(), "uptimeH": uptimeH()}
	m["memUsedGB"], m["memTotalGB"] = memUse()
	if f, t := diskOf("/"); t > 0 {
		m["diskFreeGB"], m["diskTotalGB"] = int(f), int(t)
	}
	m["host"], _ = os.Hostname()
	statsCache, statsAt = m, time.Now()
	return m
}

var distro = sync.OnceValue(func() string {
	b, _ := os.ReadFile("/etc/os-release")
	return orElse(envLines(string(b))["PRETTY_NAME"], "Linux")
})

func heartbeat(cfg *Config, st *Streamer) map[string]any {
	h := map[string]any{"version": version, "os": "linux", "distro": distro(), "monitors": len(native.MonitorsCached()), "viewers": st.viewers.Load(), "user": person().Name,
		"own": strings.HasPrefix(cfg.key(), "pc1."), "stats": systemStats(false)}
	for k, v := range st.capInfo() {
		h[k] = v
	}
	if s := st.inj.status(); s != "" {
		h["input"] = s
	}
	if mac := primaryMAC(); mac != "" {
		h["mac"] = mac
	}
	if ps := problems.Load(); ps != nil && len(*ps) > 0 {
		h["problems"] = *ps
	}
	if rb := rolledBackInfo(); rb != "" {
		h["rolledBack"] = strings.TrimSuffix(rb, " undone") + " "
	}
	return h
}

// primaryMAC is the address of the adapter the internet is reached through.
func primaryMAC() string {
	b, _ := os.ReadFile("/proc/net/route")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[1] == "00000000" {
			if i, err := net.InterfaceByName(f[0]); err == nil {
				return i.HardwareAddr.String()
			}
		}
	}
	return ""
}

func wakePC(mac string) (string, error) {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return "", fmt.Errorf("bad address %q", mac)
	}
	p := bytes.Repeat([]byte{0xff}, 6)
	for i := 0; i < 16; i++ {
		p = append(p, hw...)
	}
	n := 0
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		as, _ := i.Addrs()
		for _, a := range as {
			ip, ok := a.(*net.IPNet)
			if !ok || ip.IP.To4() == nil || ip.IP.IsLoopback() {
				continue
			}
			b := make(net.IP, 4)
			for k := range b {
				b[k] = ip.IP.To4()[k] | ^ip.Mask[len(ip.Mask)-4+k]
			}
			c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip.IP}) // Go allows broadcasts on such a socket
			if err != nil {
				continue
			}
			for _, port := range []int{9, 7, 9} {
				if _, err := c.WriteTo(p, &net.UDPAddr{IP: b, Port: port}); err == nil {
					n++
				}
			}
			c.Close()
		}
	}
	if n == 0 {
		return "", errors.New("no network to send it on")
	}
	return fmt.Sprintf("sent %d wake-up packets for %s", n, mac), nil
}

func peekScreen(st *Streamer) (string, error) {
	if st.viewers.Load() > 0 { // the screen is in other hands
		return "", errors.New("someone is connected right now")
	}
	peekMu.Lock()
	defer peekMu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := native.Open(0); err != nil {
		return "", err
	}
	defer native.Close()
	in, _, err := native.Grab()
	if err != nil {
		return "", err
	}
	w := min(in.W, 640)
	h := in.H * w / in.W
	px := native.Peek(w, h)
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		copy(im.Pix[i*4:], px[i*3:i*3+3])
		im.Pix[i*4+3] = 255
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: 70}); err != nil {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

var peekMu sync.Mutex

// ---------------------------------------------------------------- programs
type program struct {
	Exe  string   `json:"exe"`
	Name string   `json:"name"`
	CPU  float64  `json:"cpu"`
	Mem  uint64   `json:"mem"`
	N    int      `json:"n"`
	IDs  []string `json:"ids"`
	Sys  bool     `json:"sys,omitempty"`
}
type proc struct {
	pid        int
	name       string
	cpu, start uint64
	mem        uint64
	uid        int
}

func snapshot() map[int]proc {
	out := map[int]proc{}
	ds, _ := os.ReadDir("/proc")
	for _, d := range ds {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + d.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(b)
		i, j := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if i < 0 || j < i {
			continue
		}
		f := strings.Fields(s[j+1:])
		if len(f) < 22 || f[0] == "Z" || f[1] == "2" || pid == 2 { // ended already, or the kernel's own threads
			continue
		}
		n := func(k int) uint64 { v, _ := strconv.ParseUint(f[k], 10, 64); return v }
		p := proc{pid: pid, name: s[i+1 : j], cpu: n(11) + n(12), start: n(19), mem: n(21) * uint64(os.Getpagesize())}
		if exe, err := os.Readlink("/proc/" + d.Name() + "/exe"); err == nil && len(p.name) == 15 { // the kernel cuts names there
			if e := strings.TrimSuffix(filepath.Base(exe), " (deleted)"); strings.HasPrefix(e, p.name) {
				p.name = e
			}
		}
		if st, err := os.Stat("/proc/" + d.Name()); err == nil {
			p.uid = int(st.Sys().(*syscall.Stat_t).Uid)
		}
		out[pid] = p
	}
	return out
}

func procID(p proc) string { return fmt.Sprintf("%d.%x", p.pid, p.start) }

var neverEnd = map[string]bool{"systemd": true, "init": true, "neiner-remote": true, "systemd-journald": true, "systemd-logind": true, "systemd-udevd": true, "dbus-daemon": true, "dbus-broker": true}

func programsJSON() (string, error) {
	a, t0 := snapshot(), time.Now()
	time.Sleep(900 * time.Millisecond)
	b := snapshot()
	whole := time.Since(t0).Seconds() * 100 * float64(runtime.NumCPU())
	by := map[string]*program{}
	cpu := 0.0
	for pid, p := range b {
		g := by[p.name]
		if g == nil {
			g = &program{Exe: p.name, Name: p.name, Sys: neverEnd[p.name]}
			by[p.name] = g
		}
		g.N++
		g.IDs = append(g.IDs, procID(p))
		g.Mem += p.mem
		if q, ok := a[pid]; ok && q.start == p.start && p.cpu > q.cpu {
			g.CPU += float64(p.cpu-q.cpu) / whole * 100
		}
	}
	ps := make([]program, 0, len(by))
	for _, g := range by {
		cpu += g.CPU
		g.Mem >>= 20
		g.CPU = min(float64(int(g.CPU*10+.5))/10, 100)
		ps = append(ps, *g)
	}
	sort.Slice(ps, func(i, j int) bool {
		if x, y := ps[i].CPU*20+float64(ps[i].Mem)/100, ps[j].CPU*20+float64(ps[j].Mem)/100; x != y {
			return x > y
		}
		return ps[i].Exe < ps[j].Exe
	})
	used, total := memUse()
	o, err := json.Marshal(map[string]any{"cpu": min(cpu, 100), "used": used, "total": total, "programs": ps[:min(len(ps), 120)]})
	return string(o), err
}

func endProgram(arg string) (string, error) {
	var q struct {
		Exe string   `json:"exe"`
		IDs []string `json:"ids"`
	}
	if json.Unmarshal([]byte(arg), &q) != nil || len(q.IDs) == 0 {
		return "", errors.New("that request was damaged")
	}
	if neverEnd[q.Exe] {
		return "", fmt.Errorf("Linux needs %s, so it can't be ended", q.Exe)
	}
	hit := func(sig syscall.Signal) (n int) {
		for _, p := range snapshot() {
			if p.name == q.Exe && slices.Contains(q.IDs, procID(p)) && syscall.Kill(p.pid, sig) == nil {
				n++
			}
		}
		return
	}
	if hit(syscall.SIGTERM) == 0 {
		return "It wasn't running any more.", nil
	}
	for i := 0; i < 15; i++ { // time to save and close
		time.Sleep(200 * time.Millisecond)
		if hit(0) == 0 {
			return "Ended " + q.Exe + ".", nil
		}
	}
	hit(syscall.SIGKILL)
	time.Sleep(200 * time.Millisecond)
	if n := hit(0); n > 0 {
		return "", fmt.Errorf("%s doesn't let go", q.Exe)
	}
	return "Ended " + q.Exe + ". It didn't close by itself, so it was forced to.", nil
}

// ---------------------------------------------------------------- checkup
type finding struct {
	Key   string `json:"k"`
	Level string `json:"s"`
	Title string `json:"t"`
	More  string `json:"d,omitempty"`
	Fix   string `json:"fix,omitempty"`
}

var problems atomic.Pointer[[]finding]

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func checkup(cfg *Config) []finding {
	var fs []finding
	add := func(k, lvl, t, d, fix string) { fs = append(fs, finding{k, lvl, t, d, fix}) }
	seen := map[string]bool{}
	mb, _ := os.ReadFile("/proc/mounts")
	for _, l := range strings.Split(string(mb), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !strings.HasPrefix(f[0], "/dev/") || strings.HasPrefix(f[0], "/dev/loop") || seen[f[0]] || strings.HasPrefix(f[2], "iso") || strings.HasPrefix(f[2], "squash") {
			continue
		}
		seen[f[0]] = true
		free, total := diskOf(f[1])
		if total < .5 || strings.HasPrefix(f[1], "/boot/efi") {
			continue
		}
		d, fix := fmt.Sprintf("%.0f GB of %.0f GB free", free, total), ""
		if total < 10 {
			d = fmt.Sprintf("%.1f GB of %.1f GB free", free, total)
		}
		if f[1] == "/" {
			fix = "cleanup"
		}
		switch {
		case free/total < .05:
			add("disk-"+f[1], "bad", "The disk "+f[1]+" is almost full", d, fix)
		case free/total < .12 && free < 20:
			add("disk-"+f[1], "warn", "The disk "+f[1]+" is getting full", d, fix)
		default:
			add("disk-"+f[1], "ok", "The disk "+f[1]+" has room", d, "")
		}
	}
	used, total := memUse()
	if total > 0 && used/total > .92 {
		add("memory", "warn", "Almost no memory left", fmt.Sprintf("%.0f%% in use", used/total*100), "")
	} else if total > 0 {
		add("memory", "ok", "Enough memory", fmt.Sprintf("%.0f%% in use", used/total*100), "")
	}
	if b, err := os.ReadFile("/var/run/reboot-required.pkgs"); err == nil || exists("/var/run/reboot-required") {
		n := len(strings.Fields(string(b)))
		add("restart", "warn", "Waiting for a restart", plural(max(n, 1), "update")+" take effect after it. Up for "+daysText(uptimeH()/24)+".", "reboot")
	} else {
		add("restart", "ok", "No restart needed", "Up for "+daysText(uptimeH()/24), "")
	}
	if exists("/usr/lib/update-notifier/apt-check") {
		if out, err := run(90*time.Second, "/usr/lib/update-notifier/apt-check"); err == nil {
			var all, sec int
			fmt.Sscanf(strings.TrimSpace(out), "%d;%d", &all, &sec)
			switch {
			case sec > 0:
				add("updates", "warn", plural(sec, "security update")+" waiting", fmt.Sprintf("%d updates in all. In the terminal: apt update && apt upgrade", all), "")
			case all > 0:
				add("updates", "ok", plural(all, "update")+" waiting, none for security", "", "")
			default:
				add("updates", "ok", "Everything is up to date", "", "")
			}
		}
	}
	if out, err := run(20*time.Second, "systemctl", "--failed", "--no-legend", "--plain", "--no-pager"); err == nil {
		var bad []string
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 0 {
				bad = append(bad, strings.TrimSuffix(f[0], ".service"))
			}
		}
		if len(bad) > 0 {
			more := strings.Join(bad[:min(len(bad), 6)], ", ")
			add("services", "warn", plural(len(bad), "service")+" failed", more, "")
		} else {
			add("services", "ok", "All services are running", "", "")
		}
	}
	if out, err := run(10*time.Second, "timedatectl", "show", "-p", "NTPSynchronized", "--value"); err == nil {
		if strings.TrimSpace(out) == "no" {
			add("clock", "warn", "The clock isn't being kept right", "It doesn't reach a time server.", "")
		} else {
			add("clock", "ok", "The clock is right", "", "")
		}
	}
	if u, err := url.Parse(cfg.Server); err == nil {
		port := orElse(u.Port(), map[string]string{"https": "443"}[u.Scheme])
		bad := 0
		var ms []float64
		for i := 0; i < 8; i++ {
			t := time.Now()
			if c, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), orElse(port, "80")), 3*time.Second); err != nil {
				bad++
			} else {
				ms = append(ms, float64(time.Since(t).Microseconds())/1000)
				c.Close()
			}
			time.Sleep(150 * time.Millisecond)
		}
		if bad > 1 {
			add("internet", "warn", "The internet connection drops out", fmt.Sprintf("%d of 8 tries failed.", bad), "")
		} else if len(ms) > 0 {
			slices.Sort(ms)
			add("internet", "ok", "The internet connection is fine", fmt.Sprintf("%.0f ms to the server", ms[len(ms)/2]), "")
		}
	}
	rank := map[string]int{"bad": 0, "warn": 1, "ok": 2}
	sort.SliceStable(fs, func(i, j int) bool { return rank[fs[i].Level] < rank[fs[j].Level] })
	return fs
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func daysText(d float64) string {
	if d < 1 {
		return "less than a day"
	}
	return plural(int(d+.5), "day")
}

func noteProblems(fs []finding) {
	ps := []finding{}
	for _, f := range fs {
		if f.Level != "ok" {
			ps = append(ps, finding{Key: f.Key, Level: f.Level, Title: f.Title})
		}
	}
	problems.Store(&ps)
}

func checkupJSON(cfg *Config) (string, error) {
	fs := checkup(cfg)
	noteProblems(fs)
	b, err := json.Marshal(map[string]any{"at": time.Now().UnixMilli(), "items": fs})
	return string(b), err
}

func watchHealth(cfg *Config) {
	time.Sleep(3 * time.Minute)
	for {
		noteProblems(checkup(cfg))
		time.Sleep(24 * time.Hour)
	}
}

func runFix(k string) (string, error) {
	switch k {
	case "reboot":
		time.AfterFunc(3*time.Second, func() { sh("systemctl", "reboot") })
		return "Restarting now.", nil
	case "cleanup":
		was, _ := diskOf("/")
		run(60*time.Second, "journalctl", "--vacuum-size=200M")
		if exists("/usr/bin/apt-get") {
			run(60*time.Second, "apt-get", "clean")
		}
		now, _ := diskOf("/")
		return fmt.Sprintf("Freed %.1f GB from old logs and downloaded packages. %.0f GB are free now.", max(now-was, 0), now), nil
	}
	return "", fmt.Errorf("don't know how to fix %q", k)
}
