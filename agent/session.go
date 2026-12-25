//go:build windows

package main

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// agentStopEvent is set by the service to ask the agent to shut down cleanly (send "bye" to
// viewers, release blocked input) before it is terminated.
const agentStopEvent = `Global\NeinerRemoteAgentStop`

var errNoUser = errors.New("nobody is signed in")

// consoleUserToken returns the primary token of the user signed in at the console.
// errNoUser means the PC is at the sign-in screen.
// ownEvent makes a named event that only SYSTEM may use. Anybody can put an event of that name there first, and
// then it would be theirs: such a one is not used. 0 when there is none to be had.
func ownEvent(name string, manual uint32) windows.Handle {
	sd, err := windows.SecurityDescriptorFromString("O:SYG:SYD:P(A;;GA;;;SY)")
	if err != nil {
		return 0
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	h, err := windows.CreateEvent(sa, manual, 0, windows.StringToUTF16Ptr(name))
	if h == 0 {
		log.Printf("event %s: %v", name, err)
		return 0
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) { // of a service that is on its way out, or somebody else's
		sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err == nil {
			if o, _, e := sd.Owner(); e == nil && (o.IsWellKnown(windows.WinLocalSystemSid) || o.IsWellKnown(windows.WinBuiltinAdministratorsSid)) {
				return h
			}
		}
		log.Printf("event %s belongs to somebody else, going without", name)
		windows.CloseHandle(h)
		return 0
	}
	return h
}

func consoleUserToken() (windows.Token, error) {
	var tok windows.Token
	err := windows.WTSQueryUserToken(windows.WTSGetActiveConsoleSessionId(), &tok)
	if err == nil {
		return tok, nil
	}
	if errors.Is(err, windows.ERROR_NO_TOKEN) {
		return 0, errNoUser
	}
	return 0, err
}

func tokenUserName(t windows.Token) string {
	tu, err := t.GetTokenUser()
	if err != nil {
		return ""
	}
	if tu.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return ""
	}
	acct, _, _, err := tu.User.Sid.LookupAccount("")
	if err != nil {
		return ""
	}
	return acct
}

// consoleUser is the name of the person signed in at the PC ("" when nobody is).
func consoleUser() string {
	tok, err := consoleUserToken()
	if err == nil {
		defer tok.Close()
		return tokenUserName(tok)
	}
	if errors.Is(err, errNoUser) {
		return ""
	}
	// Not SYSTEM (run mode): we are the signed-in user.
	return tokenUserName(windows.GetCurrentProcessToken())
}

// lockPC locks the console session. LockWorkStation only works from a process that belongs to
// the signed-in user, so as SYSTEM we start rundll32 with the user's token. Returns a
// human-readable problem, or "" on success.
func lockPC(inj *Injector) string {
	inj.OwnSAS() // locking lifts a block on their mouse and keyboard too, and that wasn't them
	tok, err := consoleUserToken()
	if errors.Is(err, errNoUser) {
		return "Nobody is signed in, the PC is already at the sign-in screen"
	}
	if err != nil {
		// Probably run mode (not SYSTEM): we are the user, so lock directly.
		if inj.LockDirect() {
			return ""
		}
		return "Windows didn't let us lock the PC"
	}
	defer tok.Close()
	sysdir, _ := windows.GetSystemDirectory()
	if sysdir == "" {
		sysdir = filepath.Join(os.Getenv("SystemRoot"), "System32")
	}
	exe := filepath.Join(sysdir, "rundll32.exe")
	cmd := windows.StringToUTF16Ptr(`"` + exe + `" user32.dll,LockWorkStation`)
	si := windows.StartupInfo{Desktop: windows.StringToUTF16Ptr(`winsta0\default`)}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(tok, windows.StringToUTF16Ptr(exe), cmd, nil, nil, false,
		windows.CREATE_NO_WINDOW, nil, windows.StringToUTF16Ptr(sysdir), &si, &pi); err != nil {
		if inj.LockDirect() {
			return ""
		}
		return "Windows didn't let us lock the PC"
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return ""
}

// waitForStopEvent calls f when the service signals agentStopEvent. No-op if the event does
// not exist (run mode, or an older service).
func waitForStopEvent(f func()) {
	h, err := windows.OpenEvent(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(agentStopEvent))
	if err != nil {
		return
	}
	go func() {
		defer windows.CloseHandle(h)
		if ev, _ := windows.WaitForSingleObject(h, windows.INFINITE); ev == windows.WAIT_OBJECT_0 {
			f()
		}
	}()
}

// normalize fills defaults and cleans values typed by hand into neiner-remote.json.
func (c *Config) normalize() {
	c.Server = strings.TrimSpace(c.Server)
	c.Server = strings.TrimRight(c.Server, "/")
	if c.Server != "" && !strings.Contains(c.Server, "://") {
		c.Server = "https://" + c.Server
	}
	c.Key = strings.TrimSpace(c.Key)
	c.Name = strings.TrimSpace(c.Name)
	c.Helper = strings.TrimSpace(c.Helper)
	if c.ID == "" {
		c.ID = machineID()
	}
	if c.Name == "" {
		c.Name, _ = os.Hostname()
	}
	if c.Helper == "" {
		c.Helper = "Support"
	}
}

// placeholderProblem reports settings that were never filled in.
func (c *Config) placeholderProblem() bool {
	return c.Key == "" || c.Server == "" || strings.Contains(c.Key, "PASTE_HOST_KEY_HERE") ||
		strings.Contains(strings.ToUpper(c.Server), "YOURNAME")
}
