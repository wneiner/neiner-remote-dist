//go:build windows

// neiner//remote host agent.
//
//	neiner-remote.exe install -server https://remote.example.workers.dev -key HOSTKEY [-name "Mom PC"] [-helper "Wade"]
//	neiner-remote.exe uninstall
//	neiner-remote.exe run        (foreground, for testing as admin; no UAC/login screen)
//	neiner-remote.exe service    (started by the Service Control Manager)
//	neiner-remote.exe agent      (started by the service inside the console session)
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/windows/registry"
)

const (
	serviceName = "NeinerRemote"
	displayName = "neiner//remote Host"
	pipeName    = `\\.\pipe\neinerremote`
	version     = "0.6.6"

	defaultServer = "https://remote.neiner.cyou"
	// Public half of the update signing key: this PC installs only what the private half signed.
	defaultUpdateKey = "w7ujVPDvRr888rFh1VXG0oj1d9tTVn9a4sKx2IiQt7s="
	// The key before 0.6.1. It lies in the settings of PCs set up earlier and means the one above now. The settings
	// stay as they are, so the version before this one could still be gone back to.
	oldUpdateKey = "YlZaMzbL2k7C7Gu9o4ZFKESxXKeaHJejZQG10E8SKQU="
)

// setupCode finds the one-time code in the installer's file name. Browsers may add " (1)".
var setupCodeRe = regexp.MustCompile(`(?i)(?:^|[^A-Z2-7])([A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4})(?:[^A-Z2-7]|$)`)

func setupCode() string {
	exe, _ := os.Executable()
	if m := setupCodeRe.FindStringSubmatch(filepath.Base(exe)); m != nil {
		return strings.ToUpper(m[1])
	}
	return ""
}

var (
	dataDir    = filepath.Join(os.Getenv("ProgramData"), "NeinerRemote")
	configPath = filepath.Join(dataDir, "config.json")
	installDir = filepath.Join(os.Getenv("ProgramFiles"), "NeinerRemote")
)

type Config struct {
	Server       string `json:"server"`                  // https://xxx.workers.dev
	Key          string `json:"key"`                     // HOST_KEY shared with the Worker
	Name         string `json:"name"`                    // display name
	ID           string `json:"id"`                      // stable host id (MachineGuid)
	Helper       string `json:"helper,omitempty"`        // who helps; shown in the on-screen banner
	UpdatePubKey string `json:"update_pubkey,omitempty"` // base64 Ed25519 key; enables signed self-update
	keyMu        sync.RWMutex
	UseOverlay   bool `json:"use_overlay,omitempty"` // advertise Tailscale/overlay ICE candidates (default off)
}

// key is safe to call while tradeKey replaces it.
func (c *Config) key() string     { c.keyMu.RLock(); defer c.keyMu.RUnlock(); return c.Key }
func (c *Config) setKey(k string) { c.keyMu.Lock(); c.Key = k; c.keyMu.Unlock() }

func readConfigFile(p string) (*Config, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) // Notepad may save a BOM
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	c.normalize()
	return &c, nil
}

var configMu sync.Mutex // held while reading, changing and saving the settings file

func loadConfig() (*Config, error) { return readConfigFile(configPath) }

// sideConfigPath is the neiner-remote.json shipped next to the exe in the zip.
func sideConfigPath() string {
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "neiner-remote.json")
}

func machineID() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err == nil {
		defer k.Close()
		if v, _, err := k.GetStringValue("MachineGuid"); err == nil {
			return strings.ToLower(v)
		}
	}
	h, _ := os.Hostname()
	return strings.ToLower(h)
}

func setupLog(name string) { setupLogTo(name, true) }

// setupLogTo logs to ProgramData\NeinerRemote\<name>.log, and to the console if asked.
func setupLogTo(name string, console bool) {
	os.MkdirAll(dataDir, 0o700)
	f := &logFile{path: filepath.Join(dataDir, name+".log")}
	if err := f.open(); err == nil {
		if console {
			log.SetOutput(io.MultiWriter(f, os.Stderr))
		} else {
			log.SetOutput(f)
		}
	} else if !console {
		log.SetOutput(io.Discard)
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	if name == "agent" || name == "service" {
		keepCrash(name)
	}
}

// keepCrash writes down what Go says when this program crashes, which nobody would see otherwise, and puts
// the crash of the run before into the log.
func keepCrash(name string) {
	path := filepath.Join(dataDir, name+"-crash.txt")
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		if len(b) > 4000 {
			b = b[:4000]
		}
		log.Printf("the run before this one crashed: %s", strings.Join(strings.Fields(strings.ReplaceAll(string(b), "\n", " | ")), " "))
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		_ = debug.SetCrashOutput(f, debug.CrashOptions{}) // it keeps a handle of its own
		f.Close()
	}
}

// logFile keeps a log at 5 MB, plus one older file, however long the PC stays on.
type logFile struct {
	path string
	f    *os.File
	n    int64
}

func (l *logFile) open() error {
	if st, err := os.Stat(l.path); err == nil && st.Size() > 5<<20 {
		os.Rename(l.path, l.path+".old")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	l.f, l.n = f, 0
	if st, err := f.Stat(); err == nil {
		l.n = st.Size()
	}
	return nil
}

// Write is only called by the log package, which lets one line through at a time.
func (l *logFile) Write(b []byte) (int, error) {
	if l.n > 5<<20 {
		l.f.Close()
		if err := l.open(); err != nil {
			l.n = 0 // try again after another 5 MB
			return len(b), nil
		}
	}
	n, err := l.f.Write(b)
	l.n += int64(n)
	return n, err
}

func usage() {
	fmt.Println(`neiner//remote host ` + version + `
  install -server URL -key HOSTKEY [-name NAME] [-helper NAME]
                                                  install + start the service (admin)
  uninstall                                       stop + remove the service (admin)
  run                                             run in the foreground for testing
  status                                          show service state`)
}

func main() {
	if len(os.Args) < 2 {
		if isService() {
			runService()
			return
		}
		// Double-clicked by a parent: install. The setup code is in the file name, so there
		// is nothing to type or extract.
		os.Args = append(os.Args[:1], "install")
	}
	switch os.Args[1] {
	case "install":
		fs := flag.NewFlagSet("install", flag.ExitOnError)
		server := fs.String("server", "", "Worker URL")
		key := fs.String("key", "", "host key")
		name := fs.String("name", "", "display name")
		helper := fs.String("helper", "", "name of the person who helps (shown on screen)")
		code := fs.String("code", setupCode(), "one-time setup code")
		quiet := fs.Bool("quiet", false, "don't wait at the end, and tidy up the installer (used when a helper updates an old version)")
		fs.Parse(os.Args[2:])
		helperName, err := install(*server, *key, *name, *helper, *code)
		if err == errElevated {
			return
		} else if err != nil {
			fmt.Println()
			fmt.Println(err)
			fmt.Println()
			pauseOnError()
			os.Exit(1)
		}
		fmt.Println()
		fmt.Printf("All set! %s can now help you with this computer.\n", helperName)
		fmt.Println("Look for the small pill icon by the clock. You can close this window.")
		fmt.Println()
		if *quiet {
			forgetInstaller()
			return
		}
		pause()
	case "uninstall":
		if err := uninstall(); err == errElevated {
			return
		} else if err != nil {
			fmt.Println()
			fmt.Println(err)
			fmt.Println()
			pauseOnError()
			os.Exit(1)
		}
		fmt.Println()
		fmt.Println("neiner//remote has been removed from this computer. You can close this window.")
		fmt.Println()
		pause()
	case "service":
		runService()
	case "agent":
		setupLog("agent")
		runAgent(false)
	case "run":
		if serviceRunning() {
			fmt.Println("The neiner//remote service is already running on this PC, so \"run\" would start a second copy.")
			fmt.Println("Stop it first (as administrator: sc stop NeinerRemote), or just use the installed service.")
			os.Exit(1)
		}
		setupLog("run")
		runAgent(true)
	case "help": // the desktop icon
		helpCommand()
	case "clipwatch": // started by the agent, as the person signed in
		if len(os.Args) > 2 {
			n, _ := strconv.ParseUint(os.Args[2], 10, 32)
			clipWatch(uint32(n))
		}
	case "trash": // the same, to put something into that person's Recycle Bin
		if trashMain() != nil {
			os.Exit(1)
		}
	case "trial": // started by the version before this one, to see whether this one runs here
		doTrial()
	case "status":
		fmt.Println(serviceStatus())
	case "keygen":
		doKeygen()
	case "release":
		if len(os.Args) < 4 {
			fmt.Println("usage: neiner-remote.exe release <path-to-exe> <private-key-base64>")
			os.Exit(1)
		}
		doRelease(os.Args[2], os.Args[3])
	default:
		usage()
	}
}
