package main

// A phone at home can reach a PC in two ways at once, and the two ends may settle on different ones. The library here only
// watches the way it picked itself: when nothing comes in there, it calls the connection lost after five seconds and hangs up
// after twenty, although all the while the picture goes out and every tap arrives on the other. Sessions from a phone ended
// like that every 34 seconds. The browser shows which way it uses, because it asks on it, every few seconds, whether it may
// go on. So when our own way has gone quiet and the browser asks on another, we go there too.

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

const followQuiet = 2500 * time.Millisecond

type follow struct {
	mu    sync.Mutex
	on    string                   // the way in use, "" until there is one
	heard map[string]ice.Candidate // the browser's ends that asked something, by address
	quiet bool                     // the connection counts as lost
	n     int
}

func followKey(addr string, port int) string { return fmt.Sprintf("%s|%d", addr, port) }

// picked: the library settled on a way.
func (f *follow) picked(c *webrtc.ICECandidatePair) {
	if c == nil || c.Remote == nil {
		return
	}
	f.mu.Lock()
	f.on = followKey(c.Remote.Address, int(c.Remote.Port))
	f.mu.Unlock()
}

// again: a new search begins. The library settles on a way first, and only then is there one to leave: jumping on the
// browser's first question would skip telling it which way was chosen, and it waits a second for that.
func (f *follow) again() {
	f.mu.Lock()
	f.on, f.heard, f.quiet = "", nil, false
	f.mu.Unlock()
}

func (f *follow) state(st webrtc.PeerConnectionState) {
	f.mu.Lock()
	f.quiet = st == webrtc.PeerConnectionStateDisconnected
	f.mu.Unlock()
}

// asked: the browser checks a way. True: use this one from now on. It runs in the library's own loop, so it only looks.
func (f *follow) asked(_ *stun.Message, _, remote ice.Candidate, _ *ice.CandidatePair) bool {
	return f.ask(followKey(remote.Address(), remote.Port()), remote, time.Now())
}

func (f *follow) ask(key string, remote ice.Candidate, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.heard == nil || len(f.heard) > 200 {
		f.heard = map[string]ice.Candidate{}
	}
	f.heard[key] = remote
	if f.on == "" || f.on == key {
		return false
	}
	if old := f.heard[f.on]; old != nil {
		if now.Sub(old.LastReceived()) < followQuiet {
			return false
		}
	} else if !f.quiet {
		return false
	}
	f.on = key
	if f.n++; f.n < 20 {
		log.Printf("line: the viewer is on another way now, going along")
	}
	return true
}

// offerNo is the number an offer carries: "o=- 123 4 IN IP4 0.0.0.0" is the fourth. Every new one has a higher one.
func offerNo(sdp string) string {
	if _, l, ok := strings.Cut(sdp, "o="); ok {
		if f := strings.Fields(l); len(f) > 2 {
			return f[2]
		}
	}
	return ""
}
