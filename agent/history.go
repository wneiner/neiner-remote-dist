//go:build windows

package main

// The last 24 hours of processor and memory use, one sample a minute, kept on the PC itself.
// Nothing is sent anywhere until the dashboard asks. A gap means the PC was off or asleep.

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const histLen = 24 * 60

type sample struct {
	min      uint32 // minutes since 1970
	cpu, mem uint8  // percent
}

var hist struct {
	sync.Mutex
	at [histLen]sample // by minute, modulo a day
}

func histPath() string { return filepath.Join(dataDir, "history.bin") }

func keepHistory() {
	if b, err := os.ReadFile(histPath()); err == nil && len(b) == histLen*6 {
		hist.Lock()
		for i := range hist.at {
			e := b[i*6:]
			hist.at[i] = sample{binary.LittleEndian.Uint32(e), min(e[4], 100), min(e[5], 100)}
		}
		hist.Unlock()
	}
	for n := 1; ; n++ {
		time.Sleep(time.Minute)
		s := systemStats(false)
		used, _ := s["memUsedGB"].(float64)
		total, _ := s["memTotalGB"].(float64)
		cpu, _ := s["cpu"].(float64)
		if total <= 0 {
			continue
		}
		histAdd(time.Now(), cpu, used/total*100)
		if n%5 == 0 {
			saveHistory()
		}
	}
}

func histAdd(t time.Time, cpu, mem float64) {
	pc := func(v float64) uint8 { return uint8(min(max(v+.5, 0), 100)) }
	m := uint32(t.Unix() / 60)
	hist.Lock()
	hist.at[m%histLen] = sample{m, pc(cpu), pc(mem)}
	hist.Unlock()
}

func saveHistory() {
	b := make([]byte, 0, histLen*6)
	hist.Lock()
	for _, s := range hist.at {
		b = append(binary.LittleEndian.AppendUint32(b, s.min), s.cpu, s.mem)
	}
	hist.Unlock()
	if tmp := histPath() + ".new"; os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, histPath())
	}
}

// historyJSON: two strings of 1440 bytes, oldest first, 255 where there is nothing.
func historyJSON(now time.Time) string {
	m := uint32(now.Unix() / 60)
	cpu, mem := make([]byte, histLen), make([]byte, histLen)
	hist.Lock()
	for i := range cpu {
		want := m - histLen + 1 + uint32(i)
		cpu[i], mem[i] = 255, 255
		if s := hist.at[want%histLen]; s.min == want {
			cpu[i], mem[i] = s.cpu, s.mem
		}
	}
	hist.Unlock()
	b, _ := json.Marshal(map[string]any{"end": int64(m) * 60000, "cpu": base64.StdEncoding.EncodeToString(cpu), "mem": base64.StdEncoding.EncodeToString(mem)})
	return string(b)
}
