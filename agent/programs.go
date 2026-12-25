//go:build windows

package main

// The running programs, the way a person thinks of them: Chrome is one line, not thirty.

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type program struct {
	Exe  string   `json:"exe"`
	Name string   `json:"name"`
	CPU  float64  `json:"cpu"`           // percent of the whole PC, over about a second
	Mem  uint64   `json:"mem"`           // MB
	N    int      `json:"n"`             // how many processes
	IDs  []string `json:"ids"`           // which ones: pid, and when it started, since Windows uses a pid again
	Sys  bool     `json:"sys,omitempty"` // part of Windows (or us): can't be ended from here
}

var procMemInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

type memCounters struct {
	Cb, PageFaults                                                uint32
	PeakWS, WS, PeakPaged, Paged, PeakNonPaged, NonPaged, PF, PPF uintptr
	Private                                                       uintptr
}

// Ending one of these takes Windows down with it, or our own connection.
var neverEnd = map[string]bool{"system": true, "registry": true, "memory compression": true, "secure system": true, "smss.exe": true, "csrss.exe": true,
	"wininit.exe": true, "winlogon.exe": true, "services.exe": true, "lsass.exe": true, "lsaiso.exe": true, "svchost.exe": true, "dwm.exe": true, "fontdrvhost.exe": true,
	"logonui.exe": true, "sihost.exe": true, "neiner-remote.exe": true, "[system process]": true}

type proc struct {
	pid, session uint32
	exe, path    string
	cpu          uint64 // 100 ns units used so far
	start        uint64
	mem          uint64
}

func snapshot() (map[uint32]proc, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	out := map[uint32]proc{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		if e.ProcessID == 0 {
			continue
		}
		p := proc{pid: e.ProcessID, exe: windows.UTF16ToString(e.ExeFile[:])}
		windows.ProcessIdToSessionId(p.pid, &p.session)
		if ph, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.pid); err == nil {
			var c, x, k, u windows.Filetime
			if windows.GetProcessTimes(ph, &c, &x, &k, &u) == nil {
				p.cpu, p.start = ft(k)+ft(u), ft(c)
			}
			m := memCounters{}
			m.Cb = uint32(unsafe.Sizeof(m))
			if r, _, _ := procMemInfo.Call(uintptr(ph), uintptr(unsafe.Pointer(&m)), uintptr(m.Cb)); r != 0 {
				p.mem = uint64(min(m.WS, m.Private)) // what it holds itself, not what it shares with others
			}
			var buf [1024]uint16
			n := uint32(len(buf))
			if windows.QueryFullProcessImageName(ph, 0, &buf[0], &n) == nil {
				p.path = windows.UTF16ToString(buf[:n])
			}
			windows.CloseHandle(ph)
		}
		out[p.pid] = p
	}
	return out, nil
}

func listPrograms() ([]program, error) {
	a, err := snapshot()
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	time.Sleep(900 * time.Millisecond)
	b, err := snapshot()
	if err != nil {
		return nil, err
	}
	whole := float64(time.Since(t0).Nanoseconds()/100) * float64(runtime.NumCPU())
	windir := strings.ToLower(windowsDir()) + `\`
	by := map[string]*program{}
	for pid, p := range b {
		k := strings.ToLower(p.exe)
		g := by[k]
		if g == nil {
			g = &program{Exe: p.exe, Name: fileTitle(p.path), Sys: true}
			if g.Name == "" {
				g.Name = strings.TrimSuffix(p.exe, ".exe")
			}
			by[k] = g
		}
		g.N++
		g.IDs = append(g.IDs, procID(p))
		g.Mem += p.mem
		if q, ok := a[pid]; ok && q.start == p.start && p.cpu > q.cpu {
			g.CPU += float64(p.cpu-q.cpu) / whole * 100
		}
		if !neverEnd[k] && !(p.session == 0 && strings.HasPrefix(strings.ToLower(p.path), windir)) && p.path != "" {
			g.Sys = false
		}
	}
	out := make([]program, 0, len(by))
	for _, g := range by {
		g.Mem >>= 20
		g.CPU = min(float64(int(g.CPU*10+.5))/10, 100)
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if x, y := out[i].CPU*20+float64(out[i].Mem)/100, out[j].CPU*20+float64(out[j].Mem)/100; x != y {
			return x > y
		}
		return out[i].Exe < out[j].Exe
	})
	return out, nil
}

func programsJSON() (string, error) {
	ps, err := listPrograms()
	if err != nil {
		return "", err
	}
	cpu := 0.0
	for _, p := range ps {
		cpu += p.CPU
	}
	used, total := memUse() // not systemStats: a new number there would send a heartbeat each time
	b, err := json.Marshal(map[string]any{"cpu": min(cpu, 100), "used": used, "total": total, "programs": ps[:min(len(ps), 120)]})
	return string(b), err
}

func procID(p proc) string { return fmt.Sprintf("%d.%x", p.pid, p.start) }

// endProgram ends one program: the very processes the helper saw in the list. Pages from before 0.4.4 only send its name.
func endProgram(arg string) (string, error) {
	exe, only := arg, map[string]bool(nil)
	if strings.HasPrefix(strings.TrimSpace(arg), "{") {
		var q struct {
			Exe string   `json:"exe"`
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal([]byte(arg), &q); err != nil || len(q.IDs) == 0 {
			return "", fmt.Errorf("that request was damaged")
		}
		exe, only = q.Exe, map[string]bool{}
		for _, id := range q.IDs {
			only[id] = true
		}
	}
	k := strings.ToLower(strings.TrimSpace(exe))
	if k == "" || neverEnd[k] {
		return "", fmt.Errorf("Windows needs %s, so it can't be ended", exe)
	}
	ps, err := snapshot()
	if err != nil {
		return "", err
	}
	n, left := 0, 0
	for _, p := range ps {
		if strings.ToLower(p.exe) != k || only != nil && !only[procID(p)] {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.pid)
		if err == nil {
			var c, x, kt, ut windows.Filetime // the handle holds on to it, so this is still the one we looked at
			if p.start != 0 && windows.GetProcessTimes(h, &c, &x, &kt, &ut) == nil && uint64(c.HighDateTime)<<32|uint64(c.LowDateTime) != p.start {
				windows.CloseHandle(h)
				continue
			}
			err = windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
		if err == nil {
			n++
		} else if err != windows.ERROR_INVALID_PARAMETER { // that one ended by itself meanwhile
			left++
		}
	}
	switch {
	case left > 0 && n == 0:
		return "", fmt.Errorf("Windows wouldn't let go of %s", exe)
	case left > 0:
		return fmt.Sprintf("Ended %d of %d parts of %s. Windows wouldn't let go of the rest.", n, n+left, exe), nil
	case n == 0:
		return "It wasn't running any more.", nil
	}
	return "Ended " + exe + ".", nil
}

func windowsDir() string {
	if d, err := windows.GetSystemWindowsDirectory(); err == nil {
		return d
	}
	return `C:\Windows`
}

var (
	titleMu sync.Mutex
	titles  = map[string]string{}
)

// fileTitle is the name a program gives itself ("Google Chrome"), "" when it has none.
func fileTitle(path string) string {
	if path == "" {
		return ""
	}
	titleMu.Lock()
	defer titleMu.Unlock()
	if t, ok := titles[path]; ok {
		return t
	}
	if len(titles) > 2000 {
		titles = map[string]string{}
	}
	t := readTitle(path)
	titles[path] = t
	return t
}

func readTitle(path string) string {
	var zero windows.Handle
	n, err := windows.GetFileVersionInfoSize(path, &zero)
	if err != nil || n == 0 {
		return ""
	}
	b := make([]byte, n)
	if windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&b[0])) != nil {
		return ""
	}
	var p unsafe.Pointer
	var l uint32
	if windows.VerQueryValue(unsafe.Pointer(&b[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&p), &l) != nil || l < 4 {
		return ""
	}
	lang := *(*[2]uint16)(p)
	if windows.VerQueryValue(unsafe.Pointer(&b[0]), fmt.Sprintf(`\StringFileInfo\%04x%04x\FileDescription`, lang[0], lang[1]), unsafe.Pointer(&p), &l) != nil || l == 0 {
		return ""
	}
	t := strings.TrimSpace(windows.UTF16ToString(unsafe.Slice((*uint16)(p), l)))
	if r := []rune(t); len(r) > 60 {
		t = string(r[:60])
	}
	return t
}
