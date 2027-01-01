//go:build windows

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

var errElevated = errors.New("continuing in the elevated window")

func isService() bool {
	ok, _ := svc.IsWindowsService()
	return ok
}

func pause() {
	if isService() {
		return
	}
	fmt.Print("Press Enter to close...")
	bufio.NewReader(os.Stdin).ReadString('\n')
}

// pauseOnError pauses unless the .cmd wrapper will pause for us (it sets NR_CMD=1).
func pauseOnError() {
	if os.Getenv("NR_CMD") == "1" {
		return
	}
	pause()
}

func isAdmin() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// relaunchElevated re-runs this exe with the same args through a UAC prompt.
func relaunchElevated() error {
	// The elevated window has no .cmd wrapper to pause for it, so make sure it pauses itself on errors.
	os.Unsetenv("NR_CMD")
	exe, _ := os.Executable()
	args := make([]string, 0, len(os.Args)-1)
	for _, a := range os.Args[1:] {
		args = append(args, syscall.EscapeArg(a))
	}
	cwd, _ := os.Getwd()
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("runas"), windows.StringToUTF16Ptr(exe),
		windows.StringToUTF16Ptr(strings.Join(args, " ")), windows.StringToUTF16Ptr(cwd), windows.SW_NORMAL)
}

// serviceRunning reports whether the installed service is running. Needs no admin rights.
func serviceRunning() bool {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(scm)
	h, err := windows.OpenService(scm, windows.StringToUTF16Ptr(serviceName), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(h)
	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(h, &st); err != nil {
		return false
	}
	return st.CurrentState == windows.SERVICE_RUNNING || st.CurrentState == windows.SERVICE_START_PENDING
}

// ------------------------------------------------------------------ install

const uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\NeinerRemote`

const sasPolicy = `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`

func sasBefore() string { return filepath.Join(dataDir, "nr-sas-before") }

// checkServer makes one authenticated request to the Worker. Returns a friendly error.
func checkServer(cfg *Config) error {
	cl := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest("GET", cfg.Server+"/api/ice", nil)
	if err != nil {
		return fmt.Errorf("The server address in the settings file looks wrong. Please call %s.", cfg.Helper)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	resp, err := cl.Do(req)
	for i := 0; i < 3 && (err != nil || resp.StatusCode >= 500); i++ { // one hiccup must not end it: the code from the page is used up by now
		if err == nil {
			resp.Body.Close()
		}
		time.Sleep(2 * time.Second)
		resp, err = cl.Do(req)
	}
	if err != nil {
		log.Printf("install: server check: %v", err)
		return fmt.Errorf("Setup couldn't reach the server. Please call %s.", cfg.Helper)
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	switch {
	case resp.StatusCode == 200:
		return nil
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return fmt.Errorf("The server didn't accept this PC's key. Please call %s.", cfg.Helper)
	default:
		log.Printf("install: server check: HTTP %d", resp.StatusCode)
		return fmt.Errorf("Setup couldn't reach the server. Please call %s.", cfg.Helper)
	}
}

// forgetInstaller has Windows delete this installer, which was put here for one use, at the next
// restart. A running exe can't delete itself.
func forgetInstaller() {
	exe, err := os.Executable()
	if err != nil || strings.EqualFold(filepath.Dir(exe), installDir) {
		return
	}
	if err := windows.MoveFileEx(windows.StringToUTF16Ptr(exe), nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT); err != nil {
		log.Printf("install: tidy up: %v", err)
	}
}

// install returns the helper name for the success message.
func install(server, key, name, helper, code string) (string, error) {
	// Allow a neiner-remote.json next to the exe so parents can just double-click.
	exe, _ := os.Executable()
	side := sideConfigPath()
	cfg := &Config{Server: server, Key: key, Name: name, Helper: helper}
	usedSide := false
	side0, _ := readConfigFile(side)
	if key == "" && embeddedConfig() == nil && (code != "" || side0 == nil) {
		// The usual way: a one-time setup code, traded for this PC's own key below.
		if cfg.Server == "" {
			cfg.Server = defaultServer
		}
		if code == "" && isAdmin() { // asked once, after Windows' question
			code = askCode()
		}
	} else if server == "" || key == "" {
		// A self-configuring download carries its own settings, which beat a settings file
		// that happens to be in the same folder (an older zip in Downloads, say).
		c, err := embeddedConfig(), error(nil)
		if c == nil {
			c, err = readConfigFile(side)
			usedSide = true
		}
		if err != nil {
			if os.IsNotExist(err) {
				return "", errors.New("Setup couldn't find its settings file. Right-click the zip, choose Extract All, then double-click Install again.")
			} else {
				return "", errors.New("Setup's settings file (neiner-remote.json) is damaged. Please call the person who sent it to you.")
			}
		}
		if cfg.Server == "" {
			cfg.Server = c.Server
		}
		if cfg.Key == "" {
			cfg.Key = c.Key
		}
		if cfg.Name == "" {
			cfg.Name = c.Name
		}
		if cfg.Helper == "" {
			cfg.Helper = c.Helper
		}
		if cfg.UpdatePubKey == "" {
			cfg.UpdatePubKey = c.UpdatePubKey
		}
	}
	if cfg.UpdatePubKey == "" {
		cfg.UpdatePubKey = defaultUpdateKey
	}
	cfg.ID = ""
	cfg.normalize()
	if cfg.Key == "" && code == "" && isAdmin() {
		return "", errors.New("Setup needs a setup code. Please download the installer again from the link you were sent.")
	}
	if cfg.Key != "" && cfg.placeholderProblem() {
		return "", fmt.Errorf("The settings file was never filled in (it still has placeholder values). Please call %s.", cfg.Helper)
	}
	if !isAdmin() {
		fmt.Println("Asking Windows for permission...")
		if err := relaunchElevated(); err != nil {
			if errors.Is(err, windows.ERROR_CANCELLED) {
				return "", errors.New("Setup needs you to click Yes on the Windows prompt. Please double-click Install again.")
			}
			return "", fmt.Errorf("Setup couldn't ask Windows for permission. Please call %s.", cfg.Helper)
		}
		return "", errElevated
	}
	if err := secureDataDir(); err != nil {
		return "", fmt.Errorf("Setup couldn't prepare its folder (%v). Restart the PC and try again, or call %s.", err, cfg.Helper)
	}
	setupLogTo("install", false) // details go to the log file, people only see friendly text
	fmt.Println("Checking the connection...")
	if cfg.Key == "" {
		if err := enroll(cfg, code, name != ""); err != nil {
			return "", err
		}
		// This PC's earlier key has just stopped working. If anything goes wrong from here on, the version that is
		// installed must still get in.
		if err := saveConfig(cfg); err != nil {
			log.Printf("install: write config: %v", err)
			return "", fmt.Errorf("Setup couldn't save its settings. Restart the PC and try again, or call %s.", cfg.Helper)
		}
	}
	if err := checkServer(cfg); err != nil {
		return "", err
	}
	fmt.Println("Installing...")

	// 1. copy binary
	os.MkdirAll(installDir, 0o755)
	target := filepath.Join(installDir, "neiner-remote.exe")
	if !strings.EqualFold(exe, target) {
		stopAndWait()
		keepForRollback(target)
		if err := copyFile(exe, target); err != nil {
			log.Printf("install: copy exe: %v", err)
			return "", fmt.Errorf("Setup couldn't copy its files into Program Files. Restart the PC and try again, or call %s.", cfg.Helper)
		}
	}

	// 2. config, readable only by SYSTEM and Administrators
	if err := saveConfig(cfg); err != nil {
		log.Printf("install: write config: %v", err)
		return "", fmt.Errorf("Setup couldn't save its settings. Please call %s.", cfg.Helper)
	}

	// It looks after this version from the first minute, also when the service can't even start.
	if err := installWatchdog(); err != nil {
		log.Printf("install: watchdog: %v", err)
	}

	// 3. allow software Ctrl+Alt+Del from services
	if k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		if r, err := registry.OpenKey(registry.LOCAL_MACHINE, sasPolicy, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
			if v, _, err := r.GetIntegerValue("SoftwareSASGeneration"); err == nil && v != 1 { // somebody chose this: put back when we go
				os.WriteFile(sasBefore(), []byte(strconv.FormatUint(v, 10)), 0o600)
			}
			r.Close()
		}
		k.SetDWordValue("SoftwareSASGeneration", 1)
		k.Close()
	}

	// 4. firewall: allow direct (LAN / Tailscale) UDP paths
	exec.Command(sys32("netsh.exe"), "advfirewall", "firewall", "delete", "rule", "name=NEINER REMOTE").Run()
	exec.Command(sys32("netsh.exe"), "advfirewall", "firewall", "add", "rule", "name=NEINER REMOTE", "dir=in", "action=allow", "protocol=udp",
		"program="+target, "enable=yes", "profile=any").Run()

	// 5. Apps & Features entry so it can be removed like any other program
	if k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, uninstallKey, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		k.SetStringValue("DisplayName", displayName)
		k.SetStringValue("DisplayVersion", version)
		k.SetStringValue("Publisher", "neiner")
		k.SetStringValue("DisplayIcon", target)
		k.SetStringValue("InstallLocation", installDir)
		k.SetStringValue("UninstallString", `"`+target+`" uninstall`)
		k.SetDWordValue("NoModify", 1)
		k.SetDWordValue("NoRepair", 1)
		if st, err := os.Stat(target); err == nil {
			k.SetDWordValue("EstimatedSize", uint32(st.Size()/1024))
		}
		k.Close()
	} else {
		log.Printf("install: uninstall entry: %v", err)
	}

	// 6. service
	if err := installService(target); err != nil {
		log.Printf("install: service: %v", err)
		return "", fmt.Errorf("Setup couldn't start the background service. Restart the PC and try again, or call %s.", cfg.Helper)
	}

	// The side file holds the host key: remove it now that it lives in ProgramData.
	if usedSide && !strings.EqualFold(filepath.Dir(exe), installDir) {
		if err := os.Remove(side); err != nil && !os.IsNotExist(err) {
			log.Printf("install: remove %s: %v", side, err)
		}
	}
	log.Printf("install: done (%s, helper %q)", cfg.Name, cfg.Helper)
	return cfg.Helper, nil
}

// keepForRollback keeps the version that is installed now. If the new one never checks in, the watchdog puts it
// back, as it does after an automatic update: a PC that could be reached must stay one.
func keepForRollback(target string) {
	if _, err := os.Stat(target); err != nil {
		return
	}
	if _, err := os.Stat(updatePendingPath()); err == nil {
		if _, err := os.Stat(target + ".old"); err == nil { // what is installed hasn't proven itself: the one before it stays the one to go back to
			_ = os.WriteFile(updatePendingPath(), []byte("the last one that worked -> "+version), 0o644)
			_ = os.Remove(filepath.Join(dataDir, "nr-update-ticks"))
			return
		}
	}
	from := "an older version"
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, uninstallKey, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		if v, _, err := k.GetStringValue("DisplayVersion"); err == nil && v != "" {
			from = v
		}
		k.Close()
	}
	if from == version {
		return
	}
	if err := copyFile(target, target+".old"); err != nil {
		log.Printf("install: keep %s: %v", from, err)
		return
	}
	_ = os.Remove(filepath.Join(dataDir, "nr-update-ticks"))
	_ = os.Remove(updateRolledBackPath())
	_ = os.WriteFile(updatePendingPath(), []byte(from+" -> "+version), 0o644)
	log.Printf("install: %s is kept in case %s doesn't work here", from, version)
}

// askCode asks for the setup code when the file was renamed and lost it.
func askCode() string {
	fmt.Println("What is the setup code? It looks like ABCD-EFGH-JKLM.")
	fmt.Print("Setup code: ")
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s)
}

// enroll trades the one-time setup code for this PC's own key.
func enroll(cfg *Config, code string, named bool) error {
	b, _ := json.Marshal(map[string]string{"code": code, "id": cfg.ID})
	var resp *http.Response
	var err error
	for i := 0; i < 3; i++ {
		if resp, err = (&http.Client{Timeout: 20 * time.Second}).Post(cfg.Server+"/api/enroll", "application/json", strings.NewReader(string(b))); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Printf("install: enroll: %v", err)
		return errors.New("Setup couldn't reach the server. Check that this PC is on the internet, then run this file again.")
	}
	defer resp.Body.Close()
	var r struct{ Key, Name, Helper, Error string }
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&r)
	if resp.StatusCode != 200 || r.Key == "" {
		log.Printf("install: enroll: HTTP %d %s", resp.StatusCode, r.Error)
		if r.Error == "" {
			r.Error = "The server is having a problem. Please try again in a few minutes."
		}
		return errors.New(r.Error)
	}
	cfg.Key = r.Key
	if r.Name != "" && !named {
		cfg.Name = r.Name
	}
	if r.Helper != "" {
		cfg.Helper = r.Helper
	}
	return nil
}

func installService(target string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err == nil {
		s.Close()
	} else {
		s, err = m.CreateService(serviceName, target, mgr.Config{
			DisplayName:      displayName,
			Description:      "Remote desktop host for neiner//remote",
			StartType:        mgr.StartAutomatic,
			DelayedAutoStart: false,
		}, "service")
		if err != nil {
			return fmt.Errorf("create service: %w", err)
		}
		s.SetRecoveryActions([]mgr.RecoveryAction{
			{Type: mgr.ServiceRestart, Delay: 2 * time.Second},
			{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
			{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		}, 3600)
		s.Close()
	}
	s, err = m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		// already running (reinstall over a running copy that could not be stopped) is fine
		if st, qerr := s.Query(); qerr == nil && st.State == svc.Running {
			return nil
		}
		return err
	}
	return nil
}

func stopAndWait() {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return
	}
	defer s.Close()
	s.Control(svc.Stop)
	for i := 0; i < 50; i++ {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
}

func uninstall() error {
	if !isAdmin() {
		if err := relaunchElevated(); err != nil {
			if errors.Is(err, windows.ERROR_CANCELLED) {
				return errors.New("Removing neiner//remote needs you to click Yes on the Windows prompt. Please try again.")
			}
			return errors.New("Couldn't ask Windows for permission to remove neiner//remote.")
		}
		return errElevated
	}
	removeWatchdog() // first, so it can't restart the service we're removing
	stopAndWait()
	m, err := mgr.Connect()
	if err != nil {
		return errors.New("Couldn't reach the Windows service manager. Restart the PC and try again.")
	}
	defer m.Disconnect()
	if s, err := m.OpenService(serviceName); err == nil {
		s.Delete()
		s.Close()
	}
	exec.Command(sys32("netsh.exe"), "advfirewall", "firewall", "delete", "rule", "name=NEINER REMOTE").Run()
	registry.DeleteKey(registry.LOCAL_MACHINE, uninstallKey)
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		b, _ := os.ReadFile(sasBefore())
		if v, err := strconv.ParseUint(string(b), 10, 32); err == nil {
			k.SetDWordValue("SoftwareSASGeneration", uint32(v))
		} else {
			k.DeleteValue("SoftwareSASGeneration")
		}
		k.Close()
	}
	for _, p := range helpIcons() {
		os.Remove(p)
	}
	os.RemoveAll(dataDir)
	// The running exe may be the installed one; schedule its folder for deletion.
	exec.Command(sys32("cmd.exe"), "/c", "timeout /t 2 >nul & rmdir /s /q \""+installDir+"\"").Start()
	return nil
}

func serviceStatus() string {
	m, err := mgr.Connect()
	if err != nil {
		return "cannot reach service manager: " + err.Error()
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return "not installed"
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return err.Error()
	}
	return map[svc.State]string{svc.Stopped: "stopped", svc.StartPending: "starting", svc.StopPending: "stopping", svc.Running: "running"}[st.State]
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	// A self-configuring download carries the host key at its end. Settings live in the
	// locked-down data folder, so the copy anyone can read in Program Files leaves them out.
	st, err := in.Stat()
	if err != nil {
		out.Close()
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, st.Size()-trailerLen(in, st.Size()))); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	os.Remove(dst)
	return os.Rename(tmp, dst)
}

// ------------------------------------------------------------------ service

type service struct{}

func runService() {
	permErr := secureDataDir()
	for i := 0; i < 5 && permErr != nil; i++ { // a virus scanner in the way, usually
		time.Sleep(2 * time.Second)
		permErr = secureDataDir()
	}
	if permErr != nil && !(lockedDown(dataDir) && trustedOwner(configPath)) {
		// Somebody without rights could write our settings, so nothing in there may be followed. Windows and the
		// watchdog start the service again, and it looks again.
		if l, err := eventlog.Open(serviceName); err == nil {
			l.Error(1, "neiner//remote didn't start: its data folder can't be protected: "+permErr.Error())
			l.Close()
		}
		os.Exit(1)
	}
	setupLog("service")
	log.Printf("service %s starting", version)
	if permErr != nil {
		log.Printf("data folder permissions: %v", permErr)
	}
	if err := svc.Run(serviceName, &service{}); err != nil {
		log.Printf("svc.Run: %v", err)
	}
}

func (s *service) Execute(args []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	go sasPipeServer(stop)
	time.AfterFunc(time.Minute, restMemory)
	done := make(chan struct{})
	go func() { sessionLoop(stop); close(done) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptSessionChange | svc.AcceptPowerEvent}
	go ensureSelfHeal()
	restart := restartRequests()
	for {
		var c svc.ChangeRequest
		select {
		case <-restart:
			// An update swapped the exe in place. Exit as a failure (no STOPPED
			// report) so Windows' recovery policy starts the new build.
			log.Printf("service: restarting into the updated build")
			close(stop)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
			os.Exit(3)
		case c = <-req:
		}
		switch c.Cmd {
		case svc.Interrogate:
			status <- c.CurrentStatus
		case svc.SessionChange:
			// sessionLoop polls; nothing extra needed.
		case svc.PowerEvent:
			if c.EventType == 4 { // PBT_APMSUSPEND: about two seconds are left
				sayBye("sleep", 1500*time.Millisecond)
			}
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			close(stop)
			why := "stopped"
			if c.Cmd == svc.Shutdown {
				why = "off"
			}
			said := make(chan struct{})
			go func() { // after the agent's last word, or that would wipe it out
				select {
				case <-done:
				case <-time.After(2 * time.Second):
				}
				sayBye(why, 2*time.Second)
				close(said)
			}()
			defer func() {
				select {
				case <-said:
				case <-time.After(3 * time.Second):
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
			return false, 0
		}
	}
}

// sessionLoop keeps exactly one agent alive in the active console session,
// running as SYSTEM so it can see UAC prompts, the lock screen and the login screen.
func sessionLoop(stop chan struct{}) {
	var proc windows.Handle
	var procSession uint32 = 0xFFFFFFFF
	// Manual-reset event the agent waits on to shut down cleanly (bye to viewers, unblock input).
	stopEv := ownEvent(agentStopEvent, 1)
	if stopEv != 0 {
		defer windows.CloseHandle(stopEv)
	}
	aliveH := ownEvent(agentAliveEvent, 0) // resets itself
	if aliveH != 0 {
		defer windows.CloseHandle(aliveH)
	}
	seen, silent, mute := false, 0, 0 // silent: rounds of a second without a sign of life. mute: agents in a row that never gave one
	kill := func() {
		if proc != 0 {
			if stopEv != 0 {
				windows.SetEvent(stopEv)
				windows.WaitForSingleObject(proc, 2000)
			}
			windows.TerminateProcess(proc, 0)
			windows.CloseHandle(proc)
			proc = 0
		}
		if stopEv != 0 {
			windows.ResetEvent(stopEv)
		}
	}
	defer kill()
	backoff := time.Second
	var started time.Time
	for {
		select {
		case <-stop:
			return
		case <-time.After(time.Second):
		}
		sid := windows.WTSGetActiveConsoleSessionId()
		if sid == 0xFFFFFFFF {
			continue
		}
		alive := false
		if proc != 0 {
			ev, _ := windows.WaitForSingleObject(proc, 0)
			alive = ev == uint32(windows.WAIT_TIMEOUT)
		}
		if aliveH != 0 {
			if ev, _ := windows.WaitForSingleObject(aliveH, 0); ev == windows.WAIT_OBJECT_0 {
				seen, silent, mute = true, 0, 0
			} else if silent++; alive && seen && silent > int(stuckService/time.Second) {
				log.Printf("agent hangs: no sign of life for %v, replacing it", stuckService)
				alive = false
			} else if alive && !seen && mute < 3 && silent > int(stuckStart/time.Second) { // not forever: maybe it just can't tell us
				mute++
				log.Printf("agent never got going in %v, replacing it", stuckStart)
				alive = false
			}
		}
		if alive && sid == procSession {
			if time.Since(started) > 10*time.Second {
				backoff = time.Second
			}
			continue
		}
		if proc != 0 {
			log.Printf("agent restart (alive=%v session %d -> %d)", alive, procSession, sid)
		}
		crashed := proc != 0 && !alive && time.Since(started) < 10*time.Second
		kill()
		if crashed { // don't hammer a build that dies at startup; the watchdog deals with it
			select {
			case <-stop:
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
		}
		h, err := launchInSession(sid)
		if err != nil {
			log.Printf("launch agent in session %d: %v", sid, err)
			time.Sleep(backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		proc, procSession, started = h, sid, time.Now()
		seen, silent = false, 0
	}
}

func launchInSession(sid uint32) (windows.Handle, error) {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ALL_ACCESS, &tok); err != nil {
		return 0, err
	}
	defer tok.Close()
	var dup windows.Token
	if err := windows.DuplicateTokenEx(tok, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dup); err != nil {
		return 0, err
	}
	defer dup.Close()
	if err := windows.SetTokenInformation(dup, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sid)), 4); err != nil {
		return 0, fmt.Errorf("set session: %w", err)
	}
	exe, _ := os.Executable()
	cmd := windows.StringToUTF16Ptr(`"` + exe + `" agent`)
	si := windows.StartupInfo{
		Desktop:    windows.StringToUTF16Ptr(`winsta0\default`),
		Flags:      windows.STARTF_USESHOWWINDOW,
		ShowWindow: windows.SW_HIDE,
	}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	err := windows.CreateProcessAsUser(dup, nil, cmd, nil, nil, false,
		windows.CREATE_NO_WINDOW|windows.CREATE_UNICODE_ENVIRONMENT|windows.ABOVE_NORMAL_PRIORITY_CLASS,
		nil, windows.StringToUTF16Ptr(filepath.Dir(exe)), &si, &pi)
	if err != nil {
		return 0, err
	}
	windows.CloseHandle(pi.Thread)
	log.Printf("agent pid %d started in session %d", pi.ProcessId, sid)
	return pi.Process, nil
}

// ------------------------------------------------------------------ Ctrl+Alt+Del

var procSendSAS = windows.NewLazySystemDLL("sas.dll").NewProc("SendSAS")

// SendSAS only works from a service, so the agent asks the service over a SYSTEM-only pipe.
func sasPipeServer(stop chan struct{}) {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)")
	if err != nil {
		log.Printf("sas pipe sd: %v", err)
		return
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	for {
		select {
		case <-stop:
			return
		default:
		}
		// FILE_FLAG_FIRST_PIPE_INSTANCE (0x80000): fail rather than share the name if some
		// other process already created this pipe, so Ctrl+Alt+Del can't be squatted.
		h, err := windows.CreateNamedPipe(windows.StringToUTF16Ptr(pipeName), windows.PIPE_ACCESS_INBOUND|0x00080000,
			windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT, 1, 64, 64, 0, sa)
		if err != nil {
			log.Printf("sas pipe (name may be squatted): %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		err = windows.ConnectNamedPipe(h, nil)
		if err == nil || err == windows.ERROR_PIPE_CONNECTED {
			buf := make([]byte, 8)
			var n uint32
			windows.ReadFile(h, buf, &n, nil)
			if n > 0 && buf[0] == 'S' {
				if err := procSendSAS.Find(); err != nil { // calling it anyway would end the service
					log.Printf("SendSAS: %v", err)
				} else {
					r, _, e := procSendSAS.Call(0)
					log.Printf("SendSAS -> %v %v", r, e)
				}
			}
		}
		windows.DisconnectNamedPipe(h)
		windows.CloseHandle(h)
	}
}

func requestSAS() error {
	f, err := os.OpenFile(pipeName, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write([]byte("S"))
	return err
}
