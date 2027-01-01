//go:build windows

package main

// The line to the server: one WebSocket held open, so a request to connect gets here in
// milliseconds. When it can't get through (a proxy, a server update) the PC falls back to
// checking in over plain HTTPS and keeps trying the line in between.

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"neinerremote/native"
)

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

// heartbeat is what the dashboard shows about this PC.
func heartbeat(cfg *Config, st *Streamer) map[string]any {
	h := map[string]any{"version": version, "monitors": len(native.Monitors()), "viewers": st.viewers.Load(), "user": consoleUser(),
		"own": strings.HasPrefix(cfg.key(), "pc1.")}
	for k, v := range st.capInfo() {
		h[k] = v
	}
	h["input"] = st.inj.status() // which desktop keyboard/mouse reach, and why not
	if mac := primaryMAC(); mac != "" {
		h["mac"] = mac // so another PC on the same network can wake this one
	}
	if w := wakeState(); w.Why != "" || len(w.Macs) > 0 {
		h["wol"] = w
	}
	h["stats"] = systemStats(false) // CPU / RAM / disk / uptime for the dashboard tile (refreshed each minute)
	if ps := problems.Load(); ps != nil && len(*ps) > 0 {
		h["problems"] = *ps // from the last checkup
	}
	if hasHelpIcon() {
		h["helpIcon"] = true
	}
	if rb := rolledBackInfo(); rb != "" {
		h["rolledBack"] = rb // the watchdog undid a bad update; surfaced in the dashboard
	}
	if b := getUpdBlock(); b != nil {
		h["updateBlocked"] = map[string]string{"v": b.V, "why": b.Why} // it was tried and doesn't run here
	}
	return h
}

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
		since := now.Sub(sent)
		if since < 10*time.Second {
			continue
		}
		if info, _ := json.Marshal(heartbeat(cfg, st)); !bytes.Equal(info, last) || since >= 5*time.Minute {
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
		theTray.SetOnline(true)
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
				theTray.SetOnline(false)
			}
			wait := min(time.Second<<min(fails-1, 6), 15*time.Second)
			if strings.Contains(err.Error(), "HTTP 401") && takeNewKey(cfg) { // setup ran again and gave this PC another one
				fails, lineFails, nextLine = 0, 0, time.Time{}
				continue
			}
			if strings.Contains(err.Error(), "HTTP 401") && fails > 5 {
				wait = 2 * time.Minute // removed from the dashboard, or the key was retired
				theTray.SetStatus(trayRemoved)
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

// takeNewKey picks up the key in the settings if it isn't the one in use. When setup gets a new key and then can't go on,
// the program that runs would otherwise be locked out until the PC restarts.
func takeNewKey(cfg *Config) bool {
	disk, err := loadConfig()
	if err != nil || disk.Key == "" || disk.Key == cfg.key() || disk.ID != "" && disk.ID != cfg.ID {
		return false
	}
	cfg.setKey(disk.Key)
	log.Printf("own key: took the new one from the settings")
	return true
}

// sayBye tells the dashboard why this PC is about to be gone, so it doesn't have to guess.
func sayBye(why string, max time.Duration) {
	cfg, err := loadConfig()
	if err != nil {
		return
	}
	sig := &Signal{cfg: cfg, client: &http.Client{Timeout: max}}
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
	configMu.Lock()
	defer configMu.Unlock()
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
