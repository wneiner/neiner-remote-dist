package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/webrtc/v4"
)

// line is a file browser and a PC with a line between them that is as slow and as far as it is told to be.
type line struct {
	t     *testing.T
	a, b  *webrtc.PeerConnection
	dc    *webrtc.DataChannel
	mu    sync.Mutex
	wait  map[uint32]chan map[string]any
	bytes map[uint32]*bytes.Buffer
	n     uint32
}

func newLine(t *testing.T, mbit float64, rtt time.Duration, loss float64) *line {
	return newLineWith(t, mbit, rtt, loss, .12, nil) // room for 120 ms, like a router at home
}

func newLineWith(t *testing.T, mbit float64, rtt time.Duration, loss, room float64, prep func(*line)) *line {
	lf := logging.NewDefaultLoggerFactory()
	lf.DefaultLogLevel = logging.LogLevelDisabled
	wan, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.0.0.0/24", QueueSize: 1 << 16, MinDelay: rtt / 2, LoggerFactory: lf})
	if err != nil {
		t.Fatal(err)
	}
	rnd, mu := rand.New(rand.NewSource(1)), sync.Mutex{}
	if loss > 0 {
		wan.AddChunkFilter(func(vnet.Chunk) bool { mu.Lock(); defer mu.Unlock(); return rnd.Float64() >= loss })
	}
	mk := func(ip string) *webrtc.PeerConnection {
		n, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{ip}})
		if err != nil {
			t.Fatal(err)
		}
		q, err := vnet.NewQueue(n, vnet.NewTBFQueue(int(mbit*1e6), 64<<10, int64(max(64<<10, mbit*1e6/8*room))))
		if err != nil {
			t.Fatal(err)
		}
		if err = wan.AddNet(q); err != nil {
			t.Fatal(err)
		}
		se := webrtc.SettingEngine{}
		se.SetNet(n)
		se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
		se.SetICETimeouts(5*time.Second, 15*time.Second, time.Second)
		se.SetSCTPRTOMax(350 * time.Millisecond)
		if os.Getenv("NOCWND") == "" {
			se.SetSCTPMinCwnd(sctpWindow)
			se.SetSCTPCwndCAStep(sctpStep)
		}
		pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		return pc
	}
	l := &line{t: t, a: mk("10.0.0.1"), b: mk("10.0.0.2"), wait: map[uint32]chan map[string]any{}, bytes: map[uint32]*bytes.Buffer{}}
	if err = wan.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.a.Close(); l.b.Close(); wan.Stop() })
	if prep != nil {
		prep(l)
	}
	l.b.OnDataChannel(ServeFS)
	l.dc, _ = l.a.CreateDataChannel("fs", nil)
	open := make(chan struct{})
	l.dc.OnOpen(func() { close(open) })
	l.dc.OnMessage(func(m webrtc.DataChannelMessage) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !m.IsString {
			id := binary.LittleEndian.Uint32(m.Data)
			if l.bytes[id] == nil {
				l.bytes[id] = &bytes.Buffer{}
			}
			l.bytes[id].Write(m.Data[4:])
			return
		}
		var j map[string]any
		json.Unmarshal(m.Data, &j)
		if c := l.wait[uint32(j["id"].(float64))]; c != nil {
			c <- j
		}
	})
	say := func(x, y *webrtc.PeerConnection) {
		g := webrtc.GatheringCompletePromise(x)
		var d webrtc.SessionDescription
		if x.RemoteDescription() == nil {
			d, _ = x.CreateOffer(nil)
		} else {
			d, _ = x.CreateAnswer(nil)
		}
		x.SetLocalDescription(d)
		<-g
		if err := y.SetRemoteDescription(*x.LocalDescription()); err != nil {
			t.Fatal(err)
		}
	}
	say(l.a, l.b)
	say(l.b, l.a)
	select {
	case <-open:
	case <-time.After(20 * time.Second):
		t.Fatal("no connection")
	}
	return l
}

func (l *line) ask(op string, args map[string]any) (uint32, chan map[string]any) {
	l.mu.Lock()
	l.n++
	id, c := l.n, make(chan map[string]any, 4096)
	l.wait[id] = c
	l.mu.Unlock()
	args["id"], args["op"] = id, op
	b, _ := json.Marshal(args)
	l.dc.SendText(string(b))
	return id, c
}

func (l *line) until(c chan map[string]any, key string) map[string]any {
	for {
		select {
		case m := <-c:
			if m["err"] != nil || m[key] != nil {
				return m
			}
		case <-time.After(60 * time.Second):
			l.t.Fatal("no answer: " + key)
		}
	}
}

func TestLine(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	dir, err := os.MkdirTemp("/tmp", "nrline") // files are read as the person signed in, who has to get there
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o755)
	defer os.RemoveAll(dir)
	for _, x := range []struct {
		name string
		mbit float64
		rtt  time.Duration
		loss float64
		size int
		open time.Duration // a folder opens within this while a file is on its way
	}{
		{"home network", 300, 4 * time.Millisecond, 0, 60 << 20, 700 * time.Millisecond},
		{"good line", 50, 30 * time.Millisecond, 0, 20 << 20, 900 * time.Millisecond},
		{"far away", 50, 150 * time.Millisecond, 0, 20 << 20, 1200 * time.Millisecond},
		{"bad wifi", 20, 40 * time.Millisecond, .01, 8 << 20, 1200 * time.Millisecond},
		{"slow line", 5, 60 * time.Millisecond, 0, 3 << 20, 1500 * time.Millisecond},
	} {
		t.Run(x.name, func(t *testing.T) {
			l := newLine(t, x.mbit, x.rtt, x.loss)
			f := filepath.Join(dir, strings.ReplaceAll(x.name, " ", "-"))
			want := make([]byte, x.size)
			rand.New(rand.NewSource(2)).Read(want)
			os.WriteFile(f, want, 0o644)
			t0 := time.Now()
			id, c := l.ask("read", map[string]any{"path": f})
			fin := make(chan map[string]any, 1)
			go func() { fin <- l.until(c, "end") }()
			var slow time.Duration
			n := 0
			for busy := true; busy; {
				select {
				case m := <-fin:
					busy = false
					if m["err"] != nil {
						t.Fatal(m["err"])
					}
				case <-time.After(250 * time.Millisecond):
					t1 := time.Now()
					_, c := l.ask("ls", map[string]any{"path": dir})
					l.until(c, "list")
					slow = max(slow, time.Since(t1))
					n++
				}
			}
			took := time.Since(t0).Seconds()
			l.mu.Lock()
			same := bytes.Equal(l.bytes[id].Bytes(), want)
			l.mu.Unlock()
			got := float64(x.size) * 8 / 1e6 / took
			fmt.Printf("%-13s %6.1f of %3.0f Mbit/s, a folder opens in at most %v (%d tries)\n", x.name, got, x.mbit, slow.Round(time.Millisecond), n)
			if !same {
				t.Error("not the same bytes")
			}
			if slow > x.open {
				t.Errorf("a folder took %v to open", slow)
			}
			if x.mbit <= 50 && x.loss == 0 && got < x.mbit*.6 {
				t.Errorf("only %.1f of %.0f Mbit/s", got, x.mbit)
			}
		})
	}
}
