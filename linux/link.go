//go:build linux

package main

// The line to the server, the same way the Windows app does it (agent/line.go).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

type Signal struct {
	cfg    *Config
	client *http.Client

	iceMu  sync.Mutex
	ice    []webrtc.ICEServer
	iceEnd time.Time
}

const iceCacheTTL = 6 * time.Hour

func (s *Signal) post(path string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", s.cfg.Server+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.key())
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (s *Signal) Send(sid string, data any) {
	if err := s.post("/api/host/send", map[string]any{"id": s.cfg.ID, "sid": sid, "data": data}, nil); err != nil {
		log.Printf("signal send: %v", err)
	}
}

// ICE returns the ways out for a connection: the list from the server, or public STUN without one.
func (s *Signal) ICE() []webrtc.ICEServer {
	s.iceMu.Lock()
	ice, fresh := s.ice, time.Now().Before(s.iceEnd)
	s.iceMu.Unlock()
	if ice != nil && fresh {
		return ice
	}
	return s.fetchICE()
}

// keepICE renews the list before it runs out, so that nobody who connects waits for it.
func (s *Signal) keepICE() {
	for {
		s.iceMu.Lock()
		soon := time.Until(s.iceEnd) < 30*time.Minute
		s.iceMu.Unlock()
		if soon {
			s.fetchICE()
		}
		time.Sleep(10 * time.Minute)
	}
}

func (s *Signal) fetchICE() []webrtc.ICEServer {
	s.iceMu.Lock()
	old := s.ice
	s.iceMu.Unlock()
	fallback := []webrtc.ICEServer{{URLs: []string{"stun:stun.cloudflare.com:3478"}}}
	var out struct {
		IceServers []struct {
			URLs       any    `json:"urls"`
			Username   string `json:"username"`
			Credential string `json:"credential"`
		} `json:"iceServers"`
	}
	req, err := http.NewRequest("GET", s.cfg.Server+"/api/ice", nil)
	if err != nil {
		return fallback
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.key())
	resp, err := s.client.Do(req)
	if err != nil {
		log.Printf("ice: %v", err)
		if old != nil {
			return old // stale beats nothing
		}
		return fallback
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&out) != nil {
		if old != nil {
			return old
		}
		return fallback
	}
	var servers []webrtc.ICEServer
	for _, is := range out.IceServers {
		var urls []string
		switch u := is.URLs.(type) {
		case string:
			urls = []string{u}
		case []any:
			for _, x := range u {
				if s, ok := x.(string); ok {
					urls = append(urls, s)
				}
			}
		}
		good := urls[:0]
		for _, u := range urls {
			if usableRoute(u, is.Username, is.Credential) {
				good = append(good, u)
			} else {
				log.Printf("ice: left out %q", u)
			}
		}
		if urls = good; len(urls) > 0 {
			servers = append(servers, webrtc.ICEServer{URLs: urls, Username: is.Username, Credential: is.Credential})
		}
	}
	if len(servers) == 0 {
		return fallback
	}
	ttl := 10 * time.Minute // no relay in it: the server couldn't get one just now
	for _, x := range servers {
		if strings.HasPrefix(x.URLs[0], "turn") {
			ttl = iceCacheTTL
		}
	}
	s.iceMu.Lock()
	s.ice, s.iceEnd = servers, time.Now().Add(ttl)
	s.iceMu.Unlock()
	return servers
}

type hostMsgs struct {
	Msgs []signalMsg `json:"msgs"`
	Cmds []tileCmd   `json:"cmds"`

	OK     bool   `json:"ok"`     // the check-in is on record over there
	Helper string `json:"helper"` // the helper's name, when it's set on the dashboard
}

const (
	linePing  = 20 * time.Second
	lineQuiet = 45 * time.Second // no answer for this long: the line is dead
)

var errLineRefused = errors.New("key not accepted")

// holdLine opens the line and serves it until it breaks. up runs once it is open.
func holdLine(cfg *Config, st *Streamer, up, onRecord func(), handle func(hostMsgs)) error {
	u, err := url.Parse(cfg.Server)
	if err != nil {
		return err
	}
	u.Scheme = strings.Replace(u.Scheme, "http", "ws", 1)
	u.Path, u.RawQuery = "/api/host/ws", "id="+url.QueryEscape(cfg.ID)
	d := websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: 15 * time.Second,
		NetDialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}).DialContext}
	c, resp, err := d.Dial(u.String(), http.Header{"Authorization": {"Bearer " + cfg.key()}, "X-Agent-Version": {version}})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return errLineRefused
		}
		return err
	}
	defer c.Close()
	c.SetReadLimit(1 << 20)

	send := func(b []byte) error {
		c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return c.WriteMessage(websocket.TextMessage, b)
	}
	beat := func(first bool) ([]byte, error) {
		info, _ := json.Marshal(heartbeat(cfg, st))
		b, _ := json.Marshal(map[string]any{"t": "hb", "name": cfg.Name, "info": json.RawMessage(info), "first": first})
		return info, send(b)
	}
	last, err := beat(true)
	if err != nil {
		return err
	}
	up()

	var heard atomic.Int64
	var recorded atomic.Bool
	again := 0
	heard.Store(time.Now().UnixNano())
	gone := make(chan error, 1)
	go func() {
		for {
			_, b, err := c.ReadMessage()
			if err != nil {
				gone <- err
				return
			}
			heard.Store(time.Now().UnixNano())
			if string(b) == "pong" {
				continue
			}
			var m hostMsgs
			if json.Unmarshal(b, &m) == nil {
				if m.OK {
					recorded.Store(true)
					onRecord()
				}
				handle(m)
			}
		}
	}()

	const step = 5 * time.Second
	t := time.NewTicker(step)
	defer t.Stop()
	pinged, sent, prev := time.Now(), time.Now(), time.Now()
	var asked time.Time // the network changed: this line has to answer now, or it's replaced
	for {
		alive()
		select {
		case err := <-gone:
			return err
		case <-netChanged:
			if asked.IsZero() {
				asked = time.Now()
				if err := send([]byte("ping")); err != nil {
					return err
				}
			}
			continue
		case <-t.C:
		}
		if !asked.IsZero() {
			if heard.Load() >= asked.UnixNano() { // equal counts: Windows' clock moves in steps, and the answer can be quicker
				asked = time.Time{}
			} else if time.Since(asked) > 7*time.Second {
				return errors.New("the network changed and this line didn't survive it")
			}
		}
		now := time.Now().Round(0) // wall clock: it keeps counting while the PC sleeps
		if d := now.Sub(prev.Round(0)); d > 6*step {
			return errors.New("the PC was asleep")
		} else if d < -step { // all the waiting below counts on this clock
			return errors.New("the PC's clock was set back")
		}
		prev = now
		if now.Sub(time.Unix(0, heard.Load())) > lineQuiet {
			return errors.New("no answer from the server")
		}
		if now.Sub(pinged) >= linePing {
			pinged = now
			if err := send([]byte("ping")); err != nil {
				return err
			}
		}
		if !recorded.Load() && again < 40 && now.Sub(sent) >= 15*time.Second { // the server didn't manage to write it down
			again++
			sent = now
			if last, err = beat(true); err != nil {
				return err
			}
			continue
		}
		info, _ := json.Marshal(heartbeat(cfg, st))
		if since := now.Sub(sent); (!bytes.Equal(info, last) && since >= 10*time.Second) || since >= 5*time.Minute {
			sent = now
			if last, err = beat(false); err != nil {
				return err
			}
		}
	}
}

// talkToServer keeps this PC reachable, forever.
func talkToServer(sig *Signal, cfg *Config, st *Streamer, handle func(hostMsgs)) {
	var confirm sync.Once // on record at the server: this build works, so a pending update is final
	onRecord := func() { confirm.Do(confirmUpdate) }
	confirmed := false
	online := func() {
		markOnline()
		if !confirmed {
			confirmed = true
			go tradeKey(sig, cfg)
			go sig.keepICE()
		}
	}
	fails, lineFails := 0, 0
	var nextLine time.Time
	for {
		alive()
		if !time.Now().Before(nextLine) {
			opened := time.Time{}
			err := holdLine(cfg, st, func() { opened = time.Now(); fails = 0; log.Printf("line open"); online() }, onRecord, handle)
			log.Printf("line: %v", err)
			sig.client.CloseIdleConnections() // what broke the line broke these too
			if !opened.IsZero() && time.Since(opened) > time.Minute {
				lineFails = 0
			}
			if lineFails++; lineFails > 1 || opened.IsZero() {
				nextLine = time.Now().Add(min(time.Duration(lineFails)*10*time.Second, 5*time.Minute))
			} else {
				time.Sleep(500 * time.Millisecond)
				continue
			}
		}
		var resp hostMsgs
		if err := sig.post("/api/host/poll", map[string]any{"id": cfg.ID, "name": cfg.Name, "info": heartbeat(cfg, st)}, &resp); err != nil {
			log.Printf("check-in: %v", err)
			if fails++; fails >= 3 {
				markOffline()
			}
			wait := min(time.Second<<min(fails-1, 6), 15*time.Second)
			if strings.Contains(err.Error(), "HTTP 401") && takeNewKey(cfg) { // setup ran again and gave this machine another one
				fails, lineFails, nextLine = 0, 0, time.Time{}
				continue
			}
			if strings.Contains(err.Error(), "HTTP 401") && fails > 5 {
				wait = 2 * time.Minute // removed from the dashboard, or the key was retired
			}
			sig.client.CloseIdleConnections()
			if waitNet(wait) {
				lineFails, nextLine = 0, time.Time{}
			}
			continue
		}
		if fails > 0 { // back after an outage: straight to the fast line
			log.Printf("back online after %d failed check-ins", fails)
			lineFails, nextLine = 0, time.Time{}
		}
		fails = 0
		onRecord()
		online()
		handle(resp)
	}
}

// takeNewKey picks up the key in the settings if it isn't the one in use: setup got a new one and couldn't go on.
func takeNewKey(cfg *Config) bool {
	disk, err := loadConfig()
	if err != nil || disk.Key == "" || disk.Key == cfg.key() || disk.ID != "" && disk.ID != cfg.ID {
		return false
	}
	cfg.setKey(disk.Key)
	log.Printf("own key: took the new one from the settings")
	return true
}

// sayBye tells the dashboard why this machine is about to be gone, so it doesn't have to guess.
func sayBye(cfg *Config) {
	why := "stopped"
	if out, _ := exec.Command("systemctl", "is-system-running").Output(); strings.TrimSpace(string(out)) == "stopping" {
		why = "off"
	}
	sig := &Signal{cfg: cfg, client: &http.Client{Timeout: 2 * time.Second}}
	if err := sig.post("/api/host/bye", map[string]any{"id": cfg.ID, "why": why}, nil); err != nil {
		log.Printf("bye (%s): %v", why, err)
	}
}

// tradeKey swaps the key every PC used to share for one that is only this PC's.
func tradeKey(sig *Signal, cfg *Config) {
	if strings.HasPrefix(cfg.key(), "pc1.") {
		return
	}
	var r struct{ Key string }
	if err := sig.post("/api/host/rekey", map[string]any{"id": cfg.ID}, &r); err != nil || !strings.HasPrefix(r.Key, "pc1.") {
		log.Printf("own key: not available yet (%v)", err)
		return
	}
	disk, err := loadConfig()
	if err != nil {
		return // running without an installed config: nothing to save it in
	}
	disk.Key = r.Key
	if err := saveConfig(disk); err != nil {
		log.Printf("own key: couldn't save it: %v", err)
		return
	}
	cfg.setKey(r.Key)
	log.Printf("own key: this PC now has its own")
}

func markOnline()  { os.WriteFile(filepath.Join(dataDir, "online"), []byte(version), 0o600) }
func markOffline() { os.Remove(filepath.Join(dataDir, "online")) }

// netChanged gets a word when an address appeared or went, so a dead line is noticed at once.
var netChanged = make(chan struct{}, 1)

func watchNet() {
	was := ""
	for {
		time.Sleep(3 * time.Second)
		as, _ := net.InterfaceAddrs()
		var b strings.Builder
		for _, x := range as {
			if n, ok := x.(*net.IPNet); ok && n.IP.IsGlobalUnicast() {
				b.WriteString(n.String() + " ")
			}
		}
		if s := b.String(); s != was {
			if was != "" {
				select {
				case netChanged <- struct{}{}:
				default:
				}
			}
			was = s
		}
	}
}

func waitNet(d time.Duration) bool {
	select {
	case <-netChanged:
		return true
	case <-time.After(d):
		alive()
		return false
	}
}
