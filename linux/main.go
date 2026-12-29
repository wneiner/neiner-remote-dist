//go:build linux

// neiner//remote for Linux: a terminal, files, health and the screen of this machine, reachable from the dashboard.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	version       = "0.6.1"
	defaultServer = "https://remote.neiner.cyou"
	// Public half of the update signing key: this machine installs only what the private half signed.
	defaultUpdateKey = "w7ujVPDvRr888rFh1VXG0oj1d9tTVn9a4sKx2IiQt7s="
	// The key before 0.6.1. It lies in the settings of PCs set up earlier and means the one above now. The settings
	// stay as they are, so the version before this one could still be gone back to.
	oldUpdateKey = "YlZaMzbL2k7C7Gu9o4ZFKESxXKeaHJejZQG10E8SKQU="

	exePath  = "/opt/neiner-remote/neiner-remote"
	unitPath = "/etc/systemd/system/neiner-remote.service"
)

var (
	dataDir    = "/var/lib/neiner-remote"
	configPath = dataDir + "/config.json"
)

type Config struct {
	Server       string `json:"server"`
	Key          string `json:"key"`
	Name         string `json:"name"`
	ID           string `json:"id"`
	Helper       string `json:"helper,omitempty"`
	User         string `json:"user,omitempty"` // whose files and terminal these are when nobody is signed in to a desktop
	UpdatePubKey string `json:"update_pubkey,omitempty"`
	UseOverlay   bool   `json:"use_overlay,omitempty"`
	keyMu        sync.RWMutex
}

func (c *Config) key() string     { c.keyMu.RLock(); defer c.keyMu.RUnlock(); return c.Key }
func (c *Config) setKey(k string) { c.keyMu.Lock(); c.Key = k; c.keyMu.Unlock() }

func loadConfig() (*Config, error) {
	b, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.Server == "" {
		c.Server = defaultServer
	}
	c.Server = strings.TrimRight(c.Server, "/")
	if c.UpdatePubKey == "" {
		c.UpdatePubKey = defaultUpdateKey
	}
	return &c, nil
}

func saveConfig(c *Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return writeFile(configPath, b, 0o600)
}

// writeFile replaces a file in one step: a power cut leaves the old one or the new one, never half of it.
func writeFile(p string, b []byte, mode os.FileMode) error {
	f, err := os.OpenFile(p+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		os.Remove(p + ".new")
		return err
	}
	return os.Rename(p+".new", p)
}

// machineID stays the same for this installation of Linux.
func machineID() string {
	b, _ := os.ReadFile("/etc/machine-id")
	if s := strings.TrimSpace(string(b)); len(s) == 32 {
		return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
	}
	h, _ := os.Hostname()
	return strings.ToLower(h)
}

// ---------------------------------------------------------------- log
type logFile struct {
	mu sync.Mutex
	f  *os.File
	n  int64
}

func logPath() string { return filepath.Join(dataDir, "agent.log") }

func (l *logFile) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil || l.n > 2<<20 {
		if l.f != nil {
			l.f.Close()
			os.Rename(logPath(), logPath()+".old")
		}
		f, err := os.OpenFile(logPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return len(b), nil
		}
		st, _ := f.Stat()
		l.f, l.n = f, st.Size()
		debug.SetCrashOutput(f, debug.CrashOptions{})
	}
	n, _ := l.f.Write(b)
	l.n += int64(n)
	return len(b), nil
}

func tailLog() string {
	b, err := os.ReadFile(logPath())
	if err != nil {
		return "(no log yet: " + err.Error() + ")"
	}
	if len(b) > 24000 {
		b = b[len(b)-24000:]
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
		return "… (truncated to last 24 KB)\n" + string(b)
	}
	return string(b)
}

// ---------------------------------------------------------------- install
// The guard looks before each start whether an update has proven itself. One that didn't reach the server in three tries is undone.
const unit = `[Unit]
Description=neiner//remote
Wants=network-online.target
After=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
ExecStartPre=-/bin/sh /opt/neiner-remote/guard.sh
ExecStart=/opt/neiner-remote/neiner-remote agent
Restart=always
RestartSec=3
KillMode=mixed
TimeoutStopSec=8
WatchdogSec=180
NotifyAccess=main
OOMScoreAdjust=-500

[Install]
WantedBy=multi-user.target
`

const guard = `D=/var/lib/neiner-remote; B=/opt/neiner-remote/neiner-remote
[ -f "$D/nr-update-pending" ] || exit 0
N=$(cat "$D/nr-update-tries" 2>/dev/null || echo 0); N=$((N+1)); echo "$N" > "$D/nr-update-tries"
[ "$N" -gt 3 ] || exit 0
if [ -x "$B.old" ]; then mv -f "$B.old" "$B" && echo "$(cat "$D/nr-update-pending") undone" > "$D/nr-rolledback"; fi
rm -f "$D/nr-update-pending" "$D/nr-update-tries"
`

func sh(name string, args ...string) (string, error) {
	b, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(b)), err
}

func install(server, code, name string) error {
	if os.Geteuid() != 0 {
		return errors.New("Setup needs root. Put sudo in front of the command.")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("This Linux doesn't run systemd, and neiner//remote needs it to start with the machine.")
	}
	if err := errors.Join(os.MkdirAll(dataDir, 0o700), os.Chmod(dataDir, 0o700), os.MkdirAll(filepath.Dir(exePath), 0o755)); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		cfg = &Config{UpdatePubKey: defaultUpdateKey}
		cfg.Name, _ = os.Hostname()
	}
	if server != "" {
		cfg.Server = strings.TrimRight(server, "/")
	}
	if cfg.Server == "" {
		cfg.Server = defaultServer
	}
	cfg.ID = machineID()
	if name != "" {
		cfg.Name = name
	}
	if u := os.Getenv("SUDO_USER"); u != "" && u != "root" {
		cfg.User = u
	}
	if code != "" {
		if err := enroll(cfg, code, name != ""); err != nil {
			return err
		}
	} else if cfg.Key == "" {
		return errors.New("Setup needs a code. Get the command from Add a PC on the dashboard.")
	}
	if err := saveConfig(cfg); err != nil {
		return err
	}
	me, _ := os.Executable()
	if me != exePath {
		b, err := os.ReadFile(me)
		if err != nil {
			return err
		}
		if err := writeFile(exePath, b, 0o755); err != nil {
			return err
		}
	}
	for _, f := range []string{"nr-update-pending", "nr-update-tries", "nr-rolledback"} {
		os.Remove(filepath.Join(dataDir, f))
	}
	if err := errors.Join(writeFile(filepath.Join(filepath.Dir(exePath), "guard.sh"), []byte(guard), 0o644), writeFile(unitPath, []byte(unit), 0o644),
		writeFile("/etc/modules-load.d/neiner-remote.conf", []byte("uinput\n"), 0o644)); err != nil {
		return err
	}
	sh("modprobe", "uinput")
	os.Remove("/usr/local/bin/neiner-remote")
	os.Symlink(exePath, "/usr/local/bin/neiner-remote")
	for _, a := range [][]string{{"daemon-reload"}, {"enable", "neiner-remote.service"}, {"restart", "neiner-remote.service"}} {
		if out, err := sh("systemctl", a...); err != nil {
			return fmt.Errorf("systemctl %s: %v %s", a[0], err, out)
		}
	}
	for i := 0; i < 40; i++ { // until it has reached the server, so that "done" is true
		time.Sleep(500 * time.Millisecond)
		if _, err := os.Stat(filepath.Join(dataDir, "online")); err == nil {
			who := cfg.Helper
			if who == "" {
				who = "Whoever set this up"
			}
			fmt.Printf("\nDone. %s is on the dashboard now, and %s can reach it there.\nTo take it off again: sudo neiner-remote uninstall\n\n", cfg.Name, who)
			return nil
		}
	}
	return errors.New("It is installed but hasn't reached the server yet. It keeps trying. To see why: sudo neiner-remote log")
}

func enroll(cfg *Config, code string, named bool) error {
	b, _ := json.Marshal(map[string]string{"code": code, "id": cfg.ID})
	var resp *http.Response
	var err error
	for i := 0; i < 3; i++ {
		if resp, err = (&http.Client{Timeout: 20 * time.Second}).Post(cfg.Server+"/api/enroll", "application/json", bytes.NewReader(b)); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		return fmt.Errorf("Setup couldn't reach the server (%v).", err)
	}
	defer resp.Body.Close()
	var r struct{ Key, Name, Helper, Error string }
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&r)
	if resp.StatusCode != 200 || r.Key == "" {
		if r.Error == "" {
			r.Error = fmt.Sprintf("The server is having a problem (%d). Try again in a few minutes.", resp.StatusCode)
		}
		return errors.New(strings.Replace(r.Error, "Download a new installer.", "Get a new command from the dashboard.", 1))
	}
	cfg.Key = r.Key
	if r.Name != "" && r.Name != "My PC" && !named {
		cfg.Name = r.Name
	}
	if r.Helper != "" {
		cfg.Helper = r.Helper
	}
	return nil
}

func uninstall() error {
	if os.Geteuid() != 0 {
		return errors.New("This needs root. Put sudo in front of the command.")
	}
	sh("systemctl", "disable", "--now", "neiner-remote.service")
	for _, p := range []string{unitPath, "/etc/modules-load.d/neiner-remote.conf", "/usr/local/bin/neiner-remote", "/opt/neiner-remote", "/var/lib/neiner-remote"} {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	sh("systemctl", "daemon-reload")
	return nil
}

func main() {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "install":
		fs := flag.NewFlagSet("install", flag.ExitOnError)
		server, code, name := fs.String("server", "", "address of the dashboard"), fs.String("code", "", "one-time setup code"), fs.String("name", "", "name on the dashboard")
		fs.Parse(os.Args[2:])
		err = install(*server, *code, *name)
	case "uninstall":
		if err = uninstall(); err == nil {
			fmt.Println("neiner//remote has been removed from this machine. Remove it from the dashboard too.")
		}
	case "agent":
		if d := os.Getenv("NR_DATA"); d != "" { // for tests
			dataDir, configPath = d, d+"/config.json"
		}
		log.SetFlags(log.LstdFlags | log.Lmicroseconds)
		os.MkdirAll(dataDir, 0o700)
		syscall.Umask(0o077)
		log.SetOutput(&logFile{})
		runAgent()
	case "log":
		var b []byte
		if b, err = os.ReadFile(logPath()); err == nil {
			os.Stdout.Write(b)
		}
	case "screentest":
		if c, err := loadConfig(); err == nil {
			setupUser = c.User
		}
		fmt.Println(screenTest(30))
	case "trial": // started by the version before this one, to see whether this one runs here
		fmt.Println("runs " + version)
	case "version":
		fmt.Println(version)
	default:
		fmt.Println("neiner//remote " + version + "\n  sudo neiner-remote install -code CODE   set it up with the code from the dashboard\n  sudo neiner-remote uninstall            take it off this machine\n  sudo neiner-remote log                  what it has been doing\n  sudo neiner-remote screentest           can it see the screen")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "\n"+err.Error()+"\n")
		os.Exit(1)
	}
}
