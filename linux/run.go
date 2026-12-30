//go:build linux

package main

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type signalMsg struct {
	T    string          `json:"t"`
	Sid  string          `json:"sid"`
	Opts Settings        `json:"opts"`
	Data json.RawMessage `json:"data"`
	Age  float64         `json:"age"`
}

// connecting tracks a peer whose offer is still being built; signals for it wait here.
type connecting struct {
	started time.Time
	sigs    []json.RawMessage
}

var lastAlive atomic.Int64

func alive() { lastAlive.Store(time.Now().UnixNano()) }

// keepAlive tells systemd that the loop above still turns. When it doesn't, systemd starts the app afresh.
func keepAlive() {
	s := os.Getenv("NOTIFY_SOCKET")
	os.Unsetenv("NOTIFY_SOCKET") // it's ours: commands started later would talk to systemd in our name
	if s == "" {
		return
	}
	for {
		if time.Since(time.Unix(0, lastAlive.Load())) < 2*time.Minute {
			if c, err := net.Dial("unixgram", s); err == nil {
				c.Write([]byte("WATCHDOG=1"))
				c.Close()
			}
		}
		time.Sleep(30 * time.Second)
	}
}

func (s *Streamer) helperName() string { s.mu.Lock(); defer s.mu.Unlock(); return s.helper }
func (s *Streamer) setHelper(n string) { s.mu.Lock(); s.helper = n; s.mu.Unlock() }

func runAgent() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("no config: %v", err)
	}
	gUseOverlay, setupUser = cfg.UseOverlay, cfg.User
	alive()
	markOffline()
	log.Printf("agent %s on %s for %q (%s) -> %s, person %s", version, distro(), cfg.Name, cfg.ID, cfg.Server, person().Name)
	sig := &Signal{cfg: cfg, client: &http.Client{Timeout: 30 * time.Second}}
	st := NewStreamer(cfg)
	var once sync.Once
	shutdown := func(reason string) {
		once.Do(func() {
			log.Printf("shutting down: %s", reason)
			st.Shutdown(reason)
			endTerms()
			saveHistory()
			os.Exit(0)
		})
	}
	go watchUpdate(cfg)
	go updateManager(cfg, st, shutdown)
	go keepHistory()
	go watchHealth(cfg)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ch
		sayBye(cfg)
		shutdown("neiner//remote on that machine is restarting")
	}()

	var mu sync.Mutex
	peers := map[string]*Peer{}
	pending := map[string]*connecting{}
	tomb := map[string]time.Time{} // sids that said bye (possibly before their peer existed)
	handle := func(resp hostMsgs) {
		if resp.Helper != "" && resp.Helper != st.helperName() {
			st.setHelper(resp.Helper)
			if disk, err := loadConfig(); err == nil {
				disk.Helper = resp.Helper
				saveConfig(disk)
			}
		}
		if len(resp.Cmds) > 0 {
			runTileCmds(resp.Cmds, sig, cfg, st)
		}

		now := time.Now()
		mu.Lock()
		for k, t := range tomb {
			if now.Sub(t) > 2*time.Minute {
				delete(tomb, k)
			}
		}
		mu.Unlock()

		for _, m := range resp.Msgs {
			sid := m.Sid
			if sid == "" {
				continue
			}
			switch m.T {
			case "connect":
				if m.Age > 30000 {
					log.Printf("connect %s ignored: %.0f ms old", sid, m.Age)
					continue
				}
				mu.Lock()
				_, live := peers[sid]
				_, busy := pending[sid]
				_, dead := tomb[sid]
				if live || busy || dead {
					mu.Unlock()
					continue
				}
				pending[sid] = &connecting{started: now}
				mu.Unlock()
				log.Printf("connect request %s", sid)
				go func(sid string, opts Settings) {
					p, err := st.newPeer(sid, opts, sig.ICE(), sig)
					mu.Lock()
					pc := pending[sid]
					delete(pending, sid)
					_, dead := tomb[sid]
					if err == nil && !dead {
						peers[sid] = p
					}
					mu.Unlock()
					if err != nil {
						log.Printf("peer %s: %v", sid, err)
						if !dead {
							sig.Send(sid, map[string]any{"type": "error", "msg": "That PC couldn't start the connection. Please try again."})
						}
						return
					}
					if dead {
						p.Close("viewer left")
						return
					}
					if pc != nil {
						for _, d := range pc.sigs {
							p.handleSignal(d)
						}
					}
				}(sid, m.Opts)
			case "signal":
				mu.Lock()
				if p := peers[sid]; p != nil {
					mu.Unlock()
					p.handleSignal(m.Data)
				} else if pc := pending[sid]; pc != nil {
					if len(pc.sigs) < 256 {
						pc.sigs = append(pc.sigs, m.Data)
					}
					mu.Unlock()
				} else {
					mu.Unlock()
				}
			case "bye":
				mu.Lock()
				tomb[sid] = now
				p := peers[sid]
				delete(peers, sid)
				mu.Unlock()
				if p != nil {
					p.Close("viewer left")
				}
			}
		}
		// forget closed peers
		mu.Lock()
		for k, p := range peers {
			if p.closed.Load() {
				delete(peers, k)
			}
		}
		mu.Unlock()
	}
	go watchNet()
	go keepAlive()
	talkToServer(sig, cfg, st, handle)
}

func (p *Peer) onCtl(b []byte) {
	var m struct {
		Cmd  string  `json:"cmd"`
		Text string  `json:"text"`
		More bool    `json:"more"`
		TS   float64 `json:"ts"`
		ID   int     `json:"id"`
		Settings
	}
	if json.Unmarshal(b, &m) != nil {
		return
	}
	switch m.Cmd {
	case "settings":
		p.s.apply(m.Settings)
		p.s.broadcastInfo()
	case "lock":
		go sh("loginctl", "lock-sessions")
	case "clip":
		if p.clipBuf.Len() < 4<<20 {
			p.clipBuf.WriteString(m.Text)
		}
		if !m.More {
			text := p.clipBuf.String()
			p.clipBuf.Reset()
			go func() { p.sendCtl(map[string]any{"t": "clipset", "ok": p.s.clipIn(text)}) }()
		}
	case "typing?":
		go func() { p.sendCtl(map[string]any{"t": "typing", "on": p.s.typingHere(), "n": m.ID}) }()
	case "lost":
		p.lossSeen(m.TS)
	case "keyframe":
		if p.wantsKey(time.Now()) {
			requestKeyframe()
		}
	case "getlog":
		p.sendCtl(map[string]any{"t": "log", "which": "agent", "data": tailLog()})
	case "ping":
		p.lastPing.Store(time.Now().UnixNano())
		p.sendCtl(map[string]any{"t": "pong", "ts": m.TS})
	case "bye":
		go p.Close("viewer left")
	}
}
