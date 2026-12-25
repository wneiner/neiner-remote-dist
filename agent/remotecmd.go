//go:build windows

package main

// Tile commands: actions queued from a PC's dashboard tile and picked up on the
// agent's regular check-in, so nobody has to open a remote session to run them.
// Results go back to the worker and show on the tile.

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
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"neinerremote/native"

	"golang.org/x/sys/windows"
)

type tileCmd struct {
	ID  int64  `json:"id"`
	Cmd string `json:"cmd"`
	Arg string `json:"arg"`
}

// forceUpdateCheck makes updateManager check for an update on its next pass.
var forceUpdateCheck atomic.Bool

var (
	kernel32x              = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes     = kernel32x.NewProc("GetSystemTimes")
	procGlobalMemoryStatus = kernel32x.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64     = kernel32x.NewProc("GetTickCount64")
	wtsapi                 = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSSendMessageW    = wtsapi.NewProc("WTSSendMessageW")
	procWTSLogoffSession   = wtsapi.NewProc("WTSLogoffSession")
)

var (
	doneMu   sync.Mutex
	doneCmds []int64 // the last few hundred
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
		c := c
		if !firstTime(c.ID) {
			log.Printf("tile cmd %d %s came twice, done once", c.ID, c.Cmd)
			continue
		}
		var out string
		var err error
		if c.Cmd == "chat" { // quick, and messages must appear in the order they were written
			out, err = execTileCmd(c, st, cfg)
		}
		go func() {
			if c.Cmd != "chat" {
				out, err = execTileCmd(c, st, cfg)
			}
			ok := err == nil
			if err != nil {
				if out != "" {
					out += "\n"
				}
				out += "error: " + err.Error()
			}
			log.Printf("tile cmd %d %s: ok=%v", c.ID, c.Cmd, ok)
			for try := 1; ; try++ { // whoever asked is waiting for this, so one lost request isn't the end of it
				perr := sig.post("/api/host/cmdresult", map[string]any{"id": cfg.ID, "cmdId": c.ID, "ok": ok, "out": out}, nil)
				if perr == nil || try == 5 {
					break
				}
				log.Printf("tile cmd %d result post: %v", c.ID, perr)
				time.Sleep(time.Duration(try*try) * time.Second)
			}
			if ok && c.Cmd == "restart-agent" {
				time.Sleep(time.Second)
				os.Exit(0) // the service relaunches the agent
			}
		}()
	}
}

func execTileCmd(c tileCmd, st *Streamer, cfg *Config) (string, error) {
	switch c.Cmd {
	case "wake":
		return wakePC(c.Arg)
	case "peek":
		return peekScreen()
	case "chat":
		text := strings.TrimSpace(c.Arg)
		if text == "" {
			return "", fmt.Errorf("empty message")
		}
		if !theChat.Show(text) { // no chat window on this PC: a plain pop-up still gets through
			return sendUserMessage("neiner//remote", text)
		}
		return "shown", nil
	case "programs":
		return programsJSON()
	case "end":
		return endProgram(c.Arg)
	case "history":
		return historyJSON(time.Now()), nil
	case "checkup":
		return checkupJSON(cfg)
	case "fix":
		return runFix(c.Arg, cfg)
	case "helpicon":
		return setHelpIcon(c.Arg == "on", cfg.Helper)
	case "captest":
		return st.screenTest(), nil
	case "stats":
		b, _ := json.MarshalIndent(systemStats(true), "", "  ")
		return string(b), nil
	case "lock":
		if msg := lockPC(st.inj); msg != "" {
			return "", fmt.Errorf("%s", msg)
		}
		return "locked", nil
	case "message":
		text := strings.TrimSpace(c.Arg)
		if text == "" {
			return "", fmt.Errorf("empty message")
		}
		return sendUserMessage("neiner//remote", text)
	case "reboot":
		return runCapture(30*time.Second, "shutdown.exe", "/r", "/t", "10", "/c", "Restarting from neiner//remote")
	case "shutdown":
		return runCapture(30*time.Second, "shutdown.exe", "/s", "/t", "10", "/c", "Shutting down from neiner//remote")
	case "logoff":
		sid := windows.WTSGetActiveConsoleSessionId()
		r, _, e := procWTSLogoffSession.Call(0, uintptr(sid), 0)
		if r == 0 {
			return "", e
		}
		return "signed out", nil
	case "restart-agent":
		return "restarting the agent", nil
	case "check-update":
		forceUpdateCheck.Store(true)
		return "checking for an update now; it installs when nobody is connected", nil
	case "getlog":
		which, data := tailLog(c.Arg)
		return "===== " + which + ".log =====\n" + data, nil
	case "run":
		if strings.TrimSpace(c.Arg) == "" {
			return "", fmt.Errorf("empty command")
		}
		return runPS(90*time.Second, c.Arg)
	case "processes":
		return runPS(30*time.Second, `Get-Process | Sort-Object CPU -Descending | Select-Object -First 30 Id, ProcessName, @{n='CPU(s)';e={[math]::Round($_.CPU,1)}}, @{n='MemMB';e={[math]::Round($_.WorkingSet64/1MB)}} | Format-Table -AutoSize | Out-String -Width 200`)
	case "kill":
		pid := strings.TrimSpace(c.Arg)
		if !allDigits(pid) || pid == "0" {
			return "", fmt.Errorf("%q isn't a process ID. It's the number in the first column of Top processes", pid)
		}
		return runPS(30*time.Second, "Stop-Process -Id "+pid+" -Force -PassThru | Select-Object Id, ProcessName | Out-String")
	case "services":
		return runPS(30*time.Second, `Get-Service | Where-Object StartType -eq 'Automatic' | Sort-Object Status, DisplayName | Select-Object Status, Name, DisplayName | Format-Table -AutoSize | Out-String -Width 200`)
	}
	return "", fmt.Errorf("unknown command %q", c.Cmd)
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func runPS(timeout time.Duration, script string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(script)), "param") { // that one has to come first
		// Without this, names with accents and dashes arrive as question marks.
		script = "try{[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false}catch{};$ProgressPreference='SilentlyContinue';" + script
	}
	return runCapture(timeout, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
}

func runCapture(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, sys32(name), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.WaitDelay = 3 * time.Second // a program it left running must not keep us waiting for its output
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	s := strings.TrimRight(strings.ToValidUTF8(string(out), "?"), "\r\n ")
	if ctx.Err() == context.DeadlineExceeded {
		return s, fmt.Errorf("timed out after %s", timeout)
	}
	if len(s) > 50000 {
		s = strings.ToValidUTF8(s[:50000], "") + "\n… (truncated)"
	}
	return s, err
}

// peekScreen returns a small picture of the screen for the dashboard tile. The person at
// the PC gets a note, so nobody is looked at without knowing.
func peekScreen() (string, error) {
	pix, w, h, err := native.Peek(720, 480)
	if err != nil {
		return "", err
	}
	img := &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	var b bytes.Buffer
	for q := 62; ; q -= 14 {
		b.Reset()
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q}); err != nil {
			return "", err
		}
		if b.Len() <= 42000 || q <= 20 { // the worker keeps at most 60,000 characters
			break
		}
	}
	if b.Len() > 44000 {
		return "", fmt.Errorf("the picture was too big to send")
	}
	theTray.Balloon("neiner//remote", theTray.helperName()+" took a quick look at this screen.")
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

// sendUserMessage pops a message box on the signed-in user's screen without
// waiting for them to click it.
func sendUserMessage(title, text string) (string, error) {
	text = strings.ReplaceAll(text, "\x00", "")
	sid := windows.WTSGetActiveConsoleSessionId()
	t, _ := windows.UTF16FromString(title)
	m, _ := windows.UTF16FromString(text)
	var resp uint32
	r, _, e := procWTSSendMessageW.Call(0, uintptr(sid),
		uintptr(unsafe.Pointer(&t[0])), uintptr(len(t)*2),
		uintptr(unsafe.Pointer(&m[0])), uintptr(len(m)*2),
		0x40 /* MB_ICONINFORMATION */, 0, uintptr(unsafe.Pointer(&resp)), 0 /* don't wait */)
	if r == 0 {
		return "", e
	}
	return "message shown", nil
}

// ---------------------------------------------------------------- stats

type memStatusEx struct {
	Length, MemoryLoad                     uint32
	TotalPhys, AvailPhys                   uint64
	TotalPageFile, AvailPageFile           uint64
	TotalVirtual, AvailVirtual, AvailExtVt uint64
}

var (
	statsMu     sync.Mutex
	statsCache  map[string]any
	statsAt     time.Time
	cpuIdlePrev uint64
	cpuTotPrev  uint64
)

func ft(f windows.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }

// cpuPercent returns overall CPU use since the previous call (or over 300 ms the first time).
func cpuPercent() float64 {
	read := func() (idle, total uint64) {
		var i, k, u windows.Filetime
		procGetSystemTimes.Call(uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u)))
		return ft(i), ft(k) + ft(u)
	}
	if cpuTotPrev == 0 {
		cpuIdlePrev, cpuTotPrev = read()
		time.Sleep(300 * time.Millisecond)
	}
	idle, tot := read()
	di, dt := idle-cpuIdlePrev, tot-cpuTotPrev
	cpuIdlePrev, cpuTotPrev = idle, tot
	if dt == 0 {
		return 0
	}
	return float64(int((1-float64(di)/float64(dt))*1000)) / 10
}

// memUse is the memory in use and in all, in GB.
func memUse() (used, total float64) {
	ms := memStatusEx{}
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, _ := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&ms))); r == 0 {
		return 0, 0
	}
	return float64(int(float64(ms.TotalPhys-ms.AvailPhys)/(1<<30)*10)) / 10, float64(int(float64(ms.TotalPhys)/(1<<30)*10)) / 10
}

// systemStats returns a small stats snapshot; cached for 60 s unless fresh is set.
func systemStats(fresh bool) map[string]any {
	statsMu.Lock()
	defer statsMu.Unlock()
	if !fresh && statsCache != nil && time.Since(statsAt) < 60*time.Second {
		return statsCache
	}
	m := map[string]any{"cpu": cpuPercent()}
	if used, total := memUse(); total > 0 {
		m["memUsedGB"], m["memTotalGB"] = used, total
	}
	var free, total, totalFree uint64
	if windows.GetDiskFreeSpaceEx(windows.StringToUTF16Ptr(`C:\`), &free, &total, &totalFree) == nil && total > 0 {
		m["diskFreeGB"] = free / (1 << 30)
		m["diskTotalGB"] = total / (1 << 30)
	}
	if r, _, _ := procGetTickCount64.Call(); r != 0 {
		m["uptimeH"] = float64(int(float64(r)/3600000*10)) / 10
	}
	if h, err := os.Hostname(); err == nil {
		m["host"] = h
	}
	statsCache, statsAt = m, time.Now()
	return m
}
