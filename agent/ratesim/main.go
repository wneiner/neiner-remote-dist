//go:build ignore

// ratesim measures rate.go over a simulated link: ratesim new|old <Mbps> <round trip ms> <loss %>.
// Copy ../rate.go next to it first.
package main

import (
	"encoding/binary"
	"fmt"
	"github.com/pion/logging"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/webrtc/v4"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}

type lossy struct {
	vnet.NIC
	p float64
}

func main() {
	mode := os.Args[1]
	mbps, _ := strconv.ParseFloat(os.Args[2], 64)
	rtt, _ := strconv.Atoi(os.Args[3])
	loss, _ := strconv.ParseFloat(os.Args[4], 64)
	ceil := 80000.0
	var mu sync.Mutex
	var busy time.Time
	lf := logging.NewDefaultLoggerFactory()
	lf.DefaultLogLevel = logging.LogLevelDisabled
	r, e := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.0.0.0/24", MinDelay: time.Duration(rtt/2) * time.Millisecond, LoggerFactory: lf, QueueSize: 100000})
	must(e)
	na, _ := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"10.0.0.1"}})
	nb, _ := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"10.0.0.2"}})
	must(r.AddNet(na))
	must(r.AddNet(nb))
	// bottleneck: drop-tail queue of 150 ms in front of the link, random loss
	r.AddChunkFilter(func(c vnet.Chunk) bool {
		if c.SourceAddr().String()[:8] != "10.0.0.1" {
			return true
		}
		mu.Lock()
		defer mu.Unlock()
		n := time.Now()
		if busy.Before(n) {
			busy = n
		}
		if busy.Sub(n) > 150*time.Millisecond || rand.Float64()*100 < loss {
			return false
		}
		busy = busy.Add(time.Duration(float64(len(c.UserData())+40)*8/mbps) * time.Microsecond)
		return true
	})
	must(r.Start())
	mk := func(n *vnet.Net) *webrtc.PeerConnection {
		s := webrtc.SettingEngine{}
		s.SetNet(n)
		s.LoggerFactory = lf
		if mode == "new" {
			c, _ := strconv.Atoi(os.Getenv("CW"))
			s.SetSCTPRTOMax(350 * time.Millisecond)
			if c > 0 {
				s.SetSCTPMinCwnd(uint32(c) << 10)
			}
		}
		p, e := webrtc.NewAPI(webrtc.WithSettingEngine(s)).NewPeerConnection(webrtc.Configuration{})
		must(e)
		return p
	}
	a, b := mk(na), mk(nb)
	un := false
	in := &webrtc.DataChannelInit{Ordered: &un}
	if mode == "old" {
		z := uint16(0)
		in.MaxRetransmits = &z
	} else {
		z := uint16(300)
		in.MaxPacketLifeTime = &z
	}
	d, e := a.CreateDataChannel("v", in)
	must(e)
	type fr struct {
		t0           time.Time
		n, got, size int
		done         time.Duration
	}
	fs := map[uint32]*fr{}
	b.OnDataChannel(func(x *webrtc.DataChannel) {
		x.OnMessage(func(m webrtc.DataChannelMessage) {
			q := binary.LittleEndian.Uint32(m.Data)
			mu.Lock()
			f := fs[q]
			f.got++
			if f.got == f.n {
				f.done = time.Since(f.t0)
			}
			mu.Unlock()
		})
	})
	o, _ := a.CreateOffer(nil)
	g := webrtc.GatheringCompletePromise(a)
	a.SetLocalDescription(o)
	<-g
	b.SetRemoteDescription(*a.LocalDescription())
	n, _ := b.CreateAnswer(nil)
	g = webrtc.GatheringCompletePromise(b)
	b.SetLocalDescription(n)
	<-g
	a.SetRemoteDescription(*b.LocalDescription())
	for d.ReadyState() != webrtc.DataChannelStateOpen {
		time.Sleep(10 * time.Millisecond)
	}
	rc := &rateControl{}
	rate := 7200.0
	chunk := 60000
	if mode == "new" {
		rate = rateStartKbps
		chunk = chunkNew
	}
	sent := 0
	st := time.Now()
	last := st
	held := 0
	var sum float64
	cnt := 0
	seq := uint32(0)
	for time.Since(st) < 20*time.Second {
		time.Sleep(16 * time.Millisecond)
		now := time.Now()
		buf := int(d.BufferedAmount())
		if mode == "new" {
			if dt := now.Sub(last); dt >= 250*time.Millisecond {
				rate = rc.update(now, dt, sent, buf, float64(rtt), ceil)
				sent = 0
				last = now
			}
			if rc.kbps > 0 && rc.queueMs(buf, float64(rtt)) > rateHoldMs {
				held++
				continue
			}
		}
		if time.Since(st) > 5*time.Second {
			sum += rate
			cnt++
		}
		size := int(rate * 1000 / 8 / 60 * (0.6 + 0.8*rand.Float64()))
		f := &fr{t0: now, size: size, n: (size + chunk - 1) / chunk}
		mu.Lock()
		fs[seq] = f
		mu.Unlock()
		for i := 0; i < f.n; i++ {
			k := min(chunk, size-i*chunk)
			m := make([]byte, max(k, 16))
			binary.LittleEndian.PutUint32(m, seq)
			d.Send(m)
			sent += len(m)
		}
		seq++
	}
	time.Sleep(time.Second)
	mu.Lock()
	var l []float64
	bad := 0
	by := 0
	for _, f := range fs {
		if f.t0.Sub(st) < 5*time.Second {
			continue
		}
		if f.done == 0 {
			bad++
		} else {
			by += f.size
			l = append(l, float64(f.done.Milliseconds()))
		}
	}
	sort.Float64s(l)
	if len(l) == 0 {
		fmt.Println(mode, "nothing arrived")
		return
	}
	fmt.Printf("%-4s link %3.0f Mbps, %3d ms, %.1f%% loss: target %5.1f Mbps, delivered %5.1f, frames broken %4.1f%%, frame delay %3.0f ms typical %3.0f worst 5%%, fps %.0f\n", mode, mbps, rtt, loss, sum/float64(cnt)/1000, float64(by)*8/15/1e6, 100*float64(bad)/float64(bad+len(l)), l[len(l)/2], l[len(l)*95/100], float64(len(l))/15)
}

const chunkNew = 60000
