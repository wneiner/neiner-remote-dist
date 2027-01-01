//go:build windows

package main

// Coming back after the network was gone. Three things help here:
//   - Windows says when an address changes (Wi-Fi is back, another network), so there's no
//     waiting for the next try;
//   - old connections are dropped or checked, because after an outage they look fine and lead nowhere;
//   - the loop that keeps this PC reachable shows a sign of life. When that stops, the agent
//     ends itself, and if it can't even do that the service does, and starts a new one.

import (
	"log"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

const agentAliveEvent = `Global\NeinerRemoteAgentAlive`

const (
	stuckSelf    = 4 * time.Minute // longer than any wait the loop makes on purpose
	stuckService = 6 * time.Minute
	stuckStart   = 5 * time.Minute // from its start to the first sign of life
)

var (
	netChanged = make(chan struct{}, 1)
	beats      atomic.Int64
	aliveEv    windows.Handle

	procNotifyAddrChange = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("NotifyAddrChange")
)

// alive is called on every round of the loop that talks to the server.
func alive() {
	beats.Add(1)
	if aliveEv != 0 {
		windows.SetEvent(aliveEv)
	}
}

var procSetWorkingSet = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetProcessWorkingSetSize")

// restMemory gives back what a session needed, and lets Windows have the pages that nobody looks at while nothing happens.
func restMemory() {
	debug.FreeOSMemory()
	procSetWorkingSet.Call(uintptr(windows.CurrentProcess()), ^uintptr(0), ^uintptr(0))
}

func watchNetwork() {
	for {
		if r, _, _ := procNotifyAddrChange.Call(0, 0); r != 0 { // returns when an address comes or goes
			log.Printf("network changes: can't be watched (%d)", r)
			return
		}
		time.Sleep(time.Second) // they come in bursts
		select {
		case netChanged <- struct{}{}:
		default:
		}
		time.Sleep(4 * time.Second)
	}
}

// waitNet waits d, or until the network changes. True: it changed.
func waitNet(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-netChanged:
		return true
	case <-t.C:
		return false
	}
}

// guardLoop ends an agent whose loop has stopped, leaving the reason in the log. It counts
// rounds, not the clock, so a PC that slept isn't taken for one that hangs.
func guardLoop() {
	const step = 15 * time.Second
	last, still := beats.Load(), time.Duration(0)
	for {
		time.Sleep(step)
		if n := beats.Load(); n != last {
			last, still = n, 0
			continue
		}
		if still += step; still >= stuckSelf {
			b := make([]byte, 128<<10)
			log.Printf("no sign of life for %v, starting over. Where everything was:\n%s", still, b[:runtime.Stack(b, true)])
			os.Exit(4) // the service starts a new one
		}
	}
}

func startKeepalive(foreground bool) {
	go watchNetwork()
	if foreground {
		return // nobody would start it again
	}
	if h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windows.StringToUTF16Ptr(agentAliveEvent)); err == nil {
		aliveEv = h
	}
	go guardLoop()
}

// serverTransport finds out by itself that a connection is dead.
func serverTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second}
	return t
}
