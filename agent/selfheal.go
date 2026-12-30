//go:build windows

package main

// Self-healing: a neiner//remote PC must never need a person at the keyboard
// to recover from a bad update or a stopped service.
//
//  1. Windows recovery policy restarts the service after any failure, including
//     a deliberate failure exit (that is how an update restarts into the new exe).
//  2. A scheduled task ("NeinerRemote Watchdog", SYSTEM, every 2 minutes):
//       - restores neiner-remote.exe from .old if it is missing,
//       - rolls back to .old if an update fails to check in on 4 runs during which
//         the server was reachable (sleep and lost internet don't count against it),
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
	h := ownEvent(restartEventName, 0)
	if h == 0 {
		return ch // the watchdog task restarts the service instead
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

func watchdogScriptPath() string { return filepath.Join(installDir, "watchdog.ps1") }

func watchdogScript(server string) string {
	exe := filepath.Join(installDir, "neiner-remote.exe")
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	return strings.Join([]string{
		"$ErrorActionPreference = 'SilentlyContinue'",
		"$svc = " + q(serviceName),
		"$exe = " + q(exe),
		"$old = $exe + '.old'",
		"$pend = " + q(updatePendingPath()),
		"$rb = " + q(updateRolledBackPath()),
		"$ticks = " + q(filepath.Join(dataDir, "nr-update-ticks")),
		"$server = " + q(server),
		"$cfg = " + q(configPath),
		"$log = " + q(filepath.Join(dataDir, "watchdog.log")),
		"function L($m) { Add-Content -Path $log -Value ((Get-Date -Format s) + ' ' + $m) }",
		"if (-not (Test-Path $exe) -and (Test-Path $old)) { L 'exe missing, restoring .old'; Copy-Item $old $exe -Force }",
		"$n = 0",
		"if ((Test-Path $pend) -and (Test-Path $old)) {",
		"  $n = [int](Get-Content $ticks)",
		"  $up = $false",
		"  try { [Net.ServicePointManager]::SecurityProtocol = 'Tls12'; $up = (Invoke-WebRequest -UseBasicParsing -TimeoutSec 20 -Uri ($server + '/up')).StatusCode -eq 200 } catch { }", // it can take a check-in, not just show a page
		"  if ($up) { $n++; Set-Content $ticks $n }",
		"} else { Remove-Item $ticks -Force }",
		"if ($n -ge 4 -and (Test-Path $pend)) {",
		"  $what = (Get-Content $pend -Raw).Trim()",
		"  L ('update ' + $what + ' never checked in; rolling back')",
		"  Stop-Service $svc -Force",
		"  Get-Process neiner-remote | Stop-Process -Force",
		"  Start-Sleep 2",
		"  $tmp = $exe + '.back'",
		"  Copy-Item $old $tmp -Force",
		"  $want = (Get-FileHash $old).Hash",
		"  if ($want -and (Get-FileHash $tmp).Hash -eq $want) { Move-Item $tmp $exe -Force }",
		"  if ($want -and (Get-FileHash $exe).Hash -eq $want) {", // only a version that is really back ends this; anything else is tried again
		"  Set-Content $rb ('rolled back ' + $what + ' at ' + (Get-Date -Format s))",
		"  Remove-Item $pend, $ticks -Force",
		"  } else { L 'putting the old version back did not work, trying again' }",
		"}",
		"$s = Get-Service $svc",
		"if ($s -and $s.Status -ne 'Running' -and $s.Status -ne 'StartPending') { L ('service ' + $s.Status + ', starting'); Start-Service $svc }",
		// Windows Defender can take the app and its service away. Nothing is put back against its will, but the dashboard
		// has to know, or this looks like a PC that is turned off.
		"$told = " + q(filepath.Join(dataDir, "nr-gone-told")),
		"if ($s) { Remove-Item $told -Force }",
		"elseif ((Test-Path $cfg) -and (-not (Test-Path $told) -or (Get-Item $told).LastWriteTime -lt (Get-Date).AddHours(-6))) {",
		"  $c = Get-Content $cfg -Raw | ConvertFrom-Json",
		"  $av = @(Get-MpThreatDetection | Where-Object { \"$($_.Resources)\" -match 'neiner-remote' }).Count",
		"  $why = if ($av) { 'defender' } else { 'gone' }",
		"  try { [Net.ServicePointManager]::SecurityProtocol = 'Tls12'; $null = Invoke-RestMethod -TimeoutSec 20 -Method Post -Uri ($c.server.TrimEnd('/') + '/api/host/bye') -Headers @{ Authorization = 'Bearer ' + $c.key } -ContentType 'application/json' -Body (@{ id = $c.id; why = $why } | ConvertTo-Json); Set-Content $told $why; L ('service is gone (' + $why + '), told the dashboard') } catch { }",
		"}",
		"if (Test-Path $log) { $l = Get-Content $log -Tail 200; Set-Content $log $l }",
		"",
	}, "\r\n")
}

// watchdogXML is a full task definition because "schtasks /create /sc minute" makes a
// task that doesn't run on battery, which would leave an unplugged laptop unguarded.
func watchdogXML() string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Keeps neiner//remote running and undoes a bad update.</Description></RegistrationInfo>
  <Triggers><TimeTrigger><Repetition><Interval>PT2M</Interval><StopAtDurationEnd>false</StopAtDurationEnd></Repetition><StartBoundary>2026-01-01T00:00:00</StartBoundary><Enabled>true</Enabled></TimeTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <Hidden>true</Hidden>
    <ExecutionTimeLimit>PT5M</ExecutionTimeLimit>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + sys32("powershell.exe") + `</Command><Arguments>-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File "` + watchdogScriptPath() + `"</Arguments></Exec></Actions>
</Task>`
}

func installWatchdog() error {
	server := ""
	if cfg, err := loadConfig(); err == nil {
		server = cfg.Server
	}
	if err := os.WriteFile(watchdogScriptPath(), []byte(watchdogScript(server)), 0o644); err != nil {
		return err
	}
	u, err := windows.UTF16FromString(watchdogXML())
	if err != nil {
		return err
	}
	b := []byte{0xFF, 0xFE}
	for _, c := range u[:len(u)-1] {
		b = append(b, byte(c), byte(c>>8))
	}
	xml := filepath.Join(dataDir, "nr-watchdog.xml")
	if err := os.WriteFile(xml, b, 0o644); err != nil {
		return err
	}
	defer os.Remove(xml)
	os.Remove(filepath.Join(dataDir, "nr-watchdog.ps1")) // where it was before 0.3.15
	out, err := exec.Command(sys32("schtasks.exe"), "/create", "/f", "/tn", watchdogTask, "/xml", xml).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func removeWatchdog() {
	exec.Command(sys32("schtasks.exe"), "/delete", "/f", "/tn", watchdogTask).Run()
	os.Remove(watchdogScriptPath())
}
