// e2eviewer plays the part of the browser in the Windows end-to-end test: it connects
// to a locked PC, saves the video it gets, types the password and waits for the desktop.
//
//	e2eviewer <server> <password> <out.h264>
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/h264writer"
)

const sid = "e2e-session"

var server string

func post(path string, v any) {
	b, _ := json.Marshal(v)
	if r, err := http.Post(server+path, "application/json", bytes.NewReader(b)); err == nil {
		r.Body.Close()
	}
}

func main() {
	server = os.Args[1]
	password := os.Args[2]
	out, err := h264writer.New(os.Args[3])
	if err != nil {
		panic(err)
	}
	var mu sync.Mutex
	desktop, keys := "", (*webrtc.DataChannel)(nil)
	var ctl *webrtc.DataChannel
	var frames atomic.Int64
	start := time.Now()
	say := func(f string, a ...any) {
		fmt.Printf("viewer %5.1fs frame %4d: %s\n", time.Since(start).Seconds(), frames.Load(), fmt.Sprintf(f, a...))
	}

	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		panic(err)
	}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) { say("connection %s", s) })
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		var last uint32
		for {
			p, _, err := t.ReadRTP()
			if err != nil {
				return
			}
			if t.Kind() == webrtc.RTPCodecTypeVideo {
				if p.Timestamp != last && len(p.Payload) > 0 {
					last = p.Timestamp
					frames.Add(1)
				}
				out.WriteRTP(p)
			}
		}
	})
	pc.OnDataChannel(func(d *webrtc.DataChannel) {
		switch d.Label() {
		case "keys":
			d.OnOpen(func() { mu.Lock(); keys = d; mu.Unlock() })
		case "ctl":
			d.OnOpen(func() { mu.Lock(); ctl = d; mu.Unlock() })
			d.OnMessage(func(m webrtc.DataChannelMessage) {
				var v struct{ T, Desktop, Msg, Encoder string }
				json.Unmarshal(m.Data, &v)
				if v.T == "info" {
					mu.Lock()
					if v.Desktop != desktop {
						desktop = v.Desktop
						say("PC says: showing the %s desktop, %s", desktop, v.Encoder)
					}
					mu.Unlock()
				} else if v.T == "toast" {
					say("PC says: %s", v.Msg)
				}
			})
		}
	})
	desk := func() string { mu.Lock(); defer mu.Unlock(); return desktop }
	go func() { // liveness, as the browser does
		for range time.Tick(time.Second) {
			mu.Lock()
			c := ctl
			mu.Unlock()
			if c != nil {
				c.SendText(fmt.Sprintf(`{"cmd":"ping","ts":%d}`, time.Now().UnixMilli()))
			}
		}
	}()

	post("/t/host", map[string]any{"t": "connect", "sid": sid, "opts": map[string]any{"fps": 30, "kbps": 4000, "maxw": 1280, "maxh": 1280}})
	go func() {
		for {
			r, err := http.Get(server + "/t/client")
			if err != nil {
				time.Sleep(300 * time.Millisecond)
				continue
			}
			var msgs []struct{ Type, SDP, Msg string }
			json.NewDecoder(r.Body).Decode(&msgs)
			r.Body.Close()
			for _, m := range msgs {
				if m.Type != "offer" {
					say("signal %s %s", m.Type, m.Msg)
					continue
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: m.SDP}); err != nil {
					say("offer: %v", err)
					continue
				}
				ans, err := pc.CreateAnswer(nil)
				if err != nil {
					say("answer: %v", err)
					continue
				}
				done := webrtc.GatheringCompletePromise(pc)
				pc.SetLocalDescription(ans)
				select {
				case <-done:
				case <-time.After(3 * time.Second):
				}
				post("/t/host", map[string]any{"t": "signal", "sid": sid, "data": map[string]any{"type": "answer", "sdp": pc.LocalDescription().SDP}})
			}
			time.Sleep(200 * time.Millisecond)
		}
	}()

	wait := func(d time.Duration, f func() bool) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if f() {
				return true
			}
		}
		return false
	}
	fail := 0
	check := func(ok bool, what string) {
		if ok {
			fmt.Println("PASS ", what)
		} else {
			fmt.Println("FAIL ", what)
			fail++
		}
	}
	key := func(sc byte) {
		mu.Lock()
		k := keys
		mu.Unlock()
		if k != nil {
			k.Send([]byte{5, 1, sc, 0})
			time.Sleep(60 * time.Millisecond)
			k.Send([]byte{5, 0, sc, 0})
		}
	}
	check(wait(40*time.Second, func() bool { return frames.Load() > 3 && desk() != "" }), "video arrives from the locked PC")
	check(desk() == "Winlogon", "connected while the PC is locked")
	time.Sleep(5 * time.Second)
	say("MARK locked")
	key(0x39) // space lifts the clock screen
	time.Sleep(2 * time.Second)
	mu.Lock()
	k, c := keys, ctl
	mu.Unlock()
	if c != nil {
		c.SendText(`{"cmd":"cad"}`) // Windows Server wants Ctrl+Alt+Del first
	}
	time.Sleep(4 * time.Second)
	say("MARK password box")
	if k != nil {
		k.Send(append([]byte{6}, password...))
	}
	time.Sleep(2 * time.Second)
	say("MARK password typed")
	key(0x1C)
	check(wait(30*time.Second, func() bool { return desk() == "Default" }), "typed the password and got to the desktop")
	n := frames.Load()
	time.Sleep(6 * time.Second)
	say("MARK desktop")
	check(frames.Load() > n, "video keeps going after unlocking, same session")
	post("/t/host", map[string]any{"t": "bye", "sid": sid})
	pc.Close()
	out.Close()
	os.Exit(fail)
}
