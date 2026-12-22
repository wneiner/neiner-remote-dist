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
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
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

// checkServer makes one authenticated request to the Worker. Returns a friendly error.
func checkServer(cfg *Config) error {
	cl := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest("GET", cfg.Server+"/api/ice", nil)
	if err != nil {
		return fmt.Errorf("The server address in the settings file looks wrong. Please call %s.", cfg.Helper)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	resp, err := cl.Do(req)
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

// install returns the helper name for the success message.
func install(server, key, name, helper string) (string, error) {
	// Allow a neiner-remote.json next to the exe so parents can just double-click.
	exe, _ := os.Executable()
	side := sideConfigPath()
	cfg := &Config{Server: server, Key: key, Name: name, Helper: helper}
	usedSide := false
	if server == "" || key == "" {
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
	cfg.ID = ""
	cfg.normalize()
	if cfg.placeholderProblem() {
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
	setupLogTo("install", false) // details go to the log file, people only see friendly text
	fmt.Println("Checking the connection...")
	if err := checkServer(cfg); err != nil {
		return "", err
	}
	fmt.Println("Installing...")

	// 1. copy binary
	os.MkdirAll(installDir, 0o755)
	target := filepath.Join(installDir, "neiner-remote.exe")
	if !strings.EqualFold(exe, target) {
		stopAndWait()
		if err := copyFile(exe, target); err != nil {
			log.Printf("install: copy exe: %v", err)
			return "", fmt.Errorf("Setup couldn't copy its files into Program Files. Restart the PC and try again, or call %s.", cfg.Helper)
		}
	}

	// 2. config, readable only by SYSTEM and Administrators
	os.MkdirAll(dataDir, 0o755)
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(configPath, b, 0o600); err != nil {
		log.Printf("install: write config: %v", err)
		return "", fmt.Errorf("Setup couldn't save its settings. Please call %s.", cfg.Helper)
	}
	exec.Command("icacls", dataDir, "/inheritance:r", "/grant:r", "SYSTEM:(OI)(CI)F", "Administrators:(OI)(CI)F").Run()

	// 3. allow software Ctrl+Alt+Del from services
	if k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		k.SetDWordValue("SoftwareSASGeneration", 1)
		k.Close()
	}

	// 4. firewall: allow direct (LAN / Tailscale) UDP paths
	exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name=NEINER REMOTE").Run()
	exec.Command("netsh", "advfirewall", "firewall", "add", "rule", "name=NEINER REMOTE", "dir=in", "action=allow",
		"program="+target, "enable=yes", "profile=any").Run()

	// 5. Apps & Features entry so it can be removed like any other program
	if k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, uninstallKey, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		k.SetStringValue("DisplayName", displayName)
		k.SetStringValue("DisplayVersion", version)
		k.SetStringValue("Publisher", "NEINER")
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
	exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name=NEINER REMOTE").Run()
	registry.DeleteKey(registry.LOCAL_MACHINE, uninstallKey)
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		k.DeleteValue("SoftwareSASGeneration")
		k.Close()
	}
	os.RemoveAll(dataDir)
	// The running exe may be the installed one; schedule its folder for deletion.
	exec.Command("cmd", "/c", "timeout /t 2 >nul & rmdir /s /q \""+installDir+"\"").Start()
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
	setupLog("service")
	log.Printf("service %s starting", version)
	if err := svc.Run(serviceName, &service{}); err != nil {
		log.Printf("svc.Run: %v", err)
	}
}

func (s *service) Execute(args []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	go sasPipeServer(stop)
	done := make(chan struct{})
	go func() { sessionLoop(stop); close(done) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptSessionChange}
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
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			close(stop)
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
	stopEv, err := windows.CreateEvent(nil, 1, 0, windows.StringToUTF16Ptr(agentStopEvent))
	if err != nil {
		log.Printf("agent stop event: %v", err)
	} else {
		defer windows.CloseHandle(stopEv)
	}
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
				r, _, e := procSendSAS.Call(0)
				log.Printf("SendSAS -> %v %v", r, e)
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
