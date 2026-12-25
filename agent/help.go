//go:build windows

package main

// Asking for help: one click in the tray menu, or on a desktop icon the helper can put there,
// and the helper's phone buzzes. The chat window opens so there's room to say what's wrong.

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procFindWindow    = user32.NewProc("FindWindowW")
	procAllowSetFg    = user32.NewProc("AllowSetForegroundWindow")
	procMessageBox    = user32.NewProc("MessageBoxW")
	procGetConsoleWnd = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")
	helpAsked         uintptr // registered message the desktop icon sends to the tray window
	helpMu            sync.Mutex
	helpAt            time.Time
	sendHelp          func() (told int, err error) // set by runAgent
	helpIconMu        sync.Mutex
	helpIconSeen      bool
	helpIconAt        time.Time
)

const helpMsgName = "NeinerRemoteAskForHelp"

// askForHelp tells the helper that the person here wants help. Safe to click twice.
func askForHelp() {
	helpMu.Lock()
	again := time.Since(helpAt) < time.Minute
	if !again {
		helpAt = time.Now()
	}
	helpMu.Unlock()
	theChat.post(2) // room to write what's wrong, whatever happens to the message
	if again || sendHelp == nil {
		return
	}
	who := theChat.who()
	theChat.push("You", "I need some help, please.")
	theChat.post(0)
	go func() {
		told, err := 0, error(nil)
		for i := 0; i < 3; i++ {
			if told, err = sendHelp(); err == nil {
				break
			}
			time.Sleep(2 * time.Second)
		}
		switch {
		case err != nil:
			log.Printf("help: %v", err)
			helpMu.Lock()
			helpAt = time.Time{} // trying again right away is fine
			helpMu.Unlock()
			theChat.push("neiner//remote", "That didn't go through. Check the internet connection, or call "+who+".")
		case told > 0:
			theChat.push("neiner//remote", who+" has been told. You can write what's wrong here.")
		default:
			theChat.push("neiner//remote", who+" will see this on the dashboard. If it's urgent, call.")
		}
		theChat.post(0)
	}()
}

// helpCommand is what the desktop icon runs, as the signed-in person: it nudges the tray
// window of the running app and is gone again.
func helpCommand() {
	if w, _, _ := procGetConsoleWnd.Call(); w != 0 {
		procShowWindow.Call(w, swHide)
	}
	msg, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(helpMsgName))))
	h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(trayClass))), 0)
	if h != 0 {
		procAllowSetFg.Call(^uintptr(0)) // let the chat window come to the front
		if r, _, _ := procPostMessageW.Call(h, msg, 0, 0); r != 0 {
			return
		}
	}
	procMessageBox.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neiner//remote isn't running right now. Restart this PC and try again, or call the person who helps you."))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("neiner//remote"))), 0x40)
}

func helpIconName(helper string) string {
	helper = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*.`, r) {
			return -1
		}
		return r
	}, helper))
	if helper == "" {
		return "Get help.lnk"
	}
	return "Get help from " + helper + ".lnk"
}

func publicDesktop() string {
	if d, err := windows.KnownFolderPath(windows.FOLDERID_PublicDesktop, 0); err == nil {
		return d
	}
	return `C:\Users\Public\Desktop`
}

// helpIcons lists ours, whatever the helper was called when it was made.
func helpIcons() []string {
	all, _ := filepath.Glob(filepath.Join(publicDesktop(), "Get help*.lnk"))
	var m []string
	for _, p := range all { // "Get help with the printer" is somebody else's
		if b, err := os.ReadFile(p); err == nil && (bytes.Contains(b, []byte("neiner-remote.exe")) || bytes.Contains(b, wide("neiner-remote.exe"))) {
			m = append(m, p)
		}
	}
	return m
}

func wide(s string) (b []byte) {
	for i := 0; i < len(s); i++ {
		b = append(b, s[i], 0)
	}
	return b
}

// hasHelpIcon is asked with every heartbeat, so it only looks now and then.
func hasHelpIcon() bool {
	helpIconMu.Lock()
	defer helpIconMu.Unlock()
	if time.Since(helpIconAt) > 5*time.Minute {
		helpIconSeen, helpIconAt = len(helpIcons()) > 0, time.Now()
	}
	return helpIconSeen
}

// renameHelper takes over the name set on the dashboard. The name is in a dozen places on
// screen, so the app starts over with it, unless somebody is connected: then it's used next time.
func renameHelper(name string, busy func() bool, restart func(string)) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 40 {
		return
	}
	configMu.Lock()
	defer configMu.Unlock()
	disk, err := loadConfig()
	if err != nil || disk.Helper == name {
		return
	}
	disk.Helper = name
	if err := saveConfig(disk); err != nil {
		log.Printf("helper name: %v", err)
		return
	}
	log.Printf("helper name: now %q", name)
	if !busy() {
		restart("neiner//remote on that PC is starting over with a new name")
	}
}

// refreshHelpIcon gives a desktop icon made under an earlier name the current one.
func refreshHelpIcon(helper string) {
	if m := helpIcons(); len(m) > 0 && (len(m) > 1 || filepath.Base(m[0]) != helpIconName(helper)) {
		out, err := setHelpIcon(true, helper)
		log.Printf("help icon: %s (%v)", out, err)
	}
}

func setHelpIcon(on bool, helper string) (string, error) {
	defer func() { helpIconMu.Lock(); helpIconAt = time.Time{}; helpIconMu.Unlock() }()
	for _, p := range helpIcons() {
		os.Remove(p)
	}
	if !on {
		return "The help icon is gone from their desktop.", nil
	}
	exe := filepath.Join(installDir, "neiner-remote.exe")
	if _, err := os.Stat(exe); err != nil {
		return "", err
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	p := filepath.Join(publicDesktop(), helpIconName(helper))
	// Window style 7: the icon's program shows nothing of its own.
	out, err := runPS(40*time.Second, `$ErrorActionPreference='Stop';$s=(New-Object -ComObject WScript.Shell).CreateShortcut(`+q(p)+`);$s.TargetPath=`+q(exe)+
		`;$s.Arguments='help';$s.WindowStyle=7;$s.IconLocation=`+q(exe+",0")+`;$s.Description='Let your helper know you need a hand';$s.Save()`)
	if err != nil {
		log.Printf("help icon: %s", out)
	}
	return said(err, "Their desktop now has a \u201c"+strings.TrimSuffix(filepath.Base(p), ".lnk")+"\u201d icon.", "Windows wouldn't create the icon")
}
