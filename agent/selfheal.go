//go:build windows

package main

// Self-healing: a neiner//remote PC must never need a person at the keyboard
// to recover from a bad update or a stopped service.
//
//  1. Windows recovery policy restarts the service after any failure, including
//     a deliberate failure exit (that is how an update restarts into the new exe).
//  2. A scheduled task ("NeinerRemote Watchdog", SYSTEM, every 2 minutes):
//       - restores neiner-remote.exe from .old if it is missing,
//       - rolls back to .old if an update has not checked in within 5 minutes,
//       - starts the service if it is not running.
//  Both are (re)applied on every service start, so every install heals itself.

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	restartEventName = `Global\NeinerRemoteRestart`
	watchdogTask     = "NeinerRemote Watchdog"
)

// signalServiceRestart asks the running service to exit as a failure so the
// recovery policy restarts it (used after an in-place exe swap).
func signalServiceRestart() error {
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windows.StringToUTF16Ptr(restartEventName))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}

// restartRequests returns a channel that fires when an update asks the service to restart.
func restartRequests() <-chan struct{} {
	ch := make(chan struct{}, 1)
	h, err := windows.CreateEvent(nil, 0, 0, windows.StringToUTF16Ptr(restartEventName))
	if err != nil {
		log.Printf("restart event: %v", err)
		return ch
	}
	go func() {
		if ev, _ := windows.WaitForSingleObject(h, windows.INFINITE); ev == windows.WAIT_OBJECT_0 {
			ch <- struct{}{}
		}
	}()
	return ch
}

// ensureSelfHeal (re)applies the recovery policy and the watchdog task. Called on
// every service start; failures are logged, never fatal.
func ensureSelfHeal() {
	if m, err := mgr.Connect(); err == nil {
		if s, err := m.OpenService(serviceName); err == nil {
			if err := s.SetRecoveryActions([]mgr.RecoveryAction{
				{Type: mgr.ServiceRestart, Delay: 2 * time.Second},
				{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
				{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
			}, 3600); err != nil {
				log.Printf("selfheal: recovery actions: %v", err)
			}
			if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
				log.Printf("selfheal: non-crash recovery: %v", err)
			}
			s.Close()
		}
		m.Disconnect()
	}
	if err := installWatchdog(); err != nil {
		log.Printf("selfheal: watchdog: %v", err)
	} else {
		log.Printf("selfheal: recovery policy and watchdog in place")
	}
}

func watchdogScriptPath() string { return filepath.Join(dataDir, "nr-watchdog.ps1") }

func watchdogScript() string {
	exe := filepath.Join(installDir, "neiner-remote.exe")
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	return strings.Join([]string{
		"$ErrorActionPreference = 'SilentlyContinue'",
		"$svc = " + q(serviceName),
		"$exe = " + q(exe),
		"$old = $exe + '.old'",
		"$pend = " + q(updatePendingPath()),
		"$rb = " + q(updateRolledBackPath()),
		"$log = " + q(filepath.Join(dataDir, "watchdog.log")),
		"function L($m) { Add-Content -Path $log -Value ((Get-Date -Format s) + ' ' + $m) }",
		"if (-not (Test-Path $exe) -and (Test-Path $old)) { L 'exe missing, restoring .old'; Copy-Item $old $exe -Force }",
		"if ((Test-Path $pend) -and (Test-Path $old) -and (((Get-Date) - (Get-Item $pend).LastWriteTime).TotalMinutes -gt 5)) {",
		"  $what = (Get-Content $pend -Raw).Trim()",
		"  L ('update ' + $what + ' never checked in; rolling back')",
		"  Stop-Service $svc -Force",
		"  Get-Process neiner-remote | Stop-Process -Force",
		"  Start-Sleep 2",
		"  Copy-Item $old $exe -Force",
		"  Set-Content $rb ('rolled back ' + $what + ' at ' + (Get-Date -Format s))",
		"  Remove-Item $pend -Force",
		"}",
		"$s = Get-Service $svc",
		"if ($s -and $s.Status -ne 'Running' -and $s.Status -ne 'StartPending') { L ('service ' + $s.Status + ', starting'); Start-Service $svc }",
		"if (Test-Path $log) { $l = Get-Content $log -Tail 200; Set-Content $log $l }",
		"",
	}, "\r\n")
}

func installWatchdog() error {
	if err := os.WriteFile(watchdogScriptPath(), []byte(watchdogScript()), 0o644); err != nil {
		return err
	}
	tr := `powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File ` + watchdogScriptPath()
	out, err := exec.Command("schtasks", "/create", "/f", "/tn", watchdogTask, "/sc", "minute", "/mo", "2",
		"/ru", "SYSTEM", "/rl", "HIGHEST", "/tr", tr).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func removeWatchdog() {
	exec.Command("schtasks", "/delete", "/f", "/tn", watchdogTask).Run()
	os.Remove(watchdogScriptPath())
}
