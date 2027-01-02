package main

// A line as bad as wanted, for tests/lab: LAB=delay ms one way,share lost,kbit/s,packets the router holds,ms uneven. While
// /tmp/lab_dead exists nothing gets through at all.

import (
	"fmt"
	"math/rand"
	"net"
	"os"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

type pkt struct {
	b  []byte
	a  net.Addr
	at time.Time
}
type badConn struct {
	net.PacketConn
	in         chan pkt
	mu         [2]sync.Mutex
	free       [2]time.Time
	q          [2]chan pkt
	delay, jit time.Duration
	loss, kbps float64
	limit      int
	second     sync.Map
	toOld      sync.Map // the checks sent to the old way: these get no answer, those to the new one do
}

func (c *badConn) push(d int, b []byte, a net.Addr) {
	c.mu[d].Lock()
	defer c.mu[d].Unlock()
	now := time.Now()
	if _, err := os.Stat("/tmp/lab_dead"); err == nil {
		return
	}
	if rand.Float64() < c.loss {
		return
	}
	if c.free[d].Before(now) {
		c.free[d] = now
	}
	if c.kbps > 0 {
		if float64(c.free[d].Sub(now).Milliseconds())*c.kbps/8 > float64(c.limit*1200) {
			return
		}
		c.free[d] = c.free[d].Add(time.Duration(float64(len(b)+28) * 8 / c.kbps * 1e6))
	}
	at := c.free[d].Add(c.delay)
	if c.jit > 0 {
		at = at.Add(time.Duration(rand.Int63n(int64(2*c.jit))) - c.jit)
	}
	select {
	case c.q[d] <- pkt{append([]byte(nil), b...), a, at}:
	default:
	}
}

// With LABTWO=1 the browser turns to another way once /tmp/lab_two exists, as a phone at home does that has two: everything it
// asks and sends comes from there, and checks of the old one get no answer. What is sent to the old one still arrives.
var labTwo = os.Getenv("LABTWO") != ""

const twoUp = 7 // the second way: the same address, this many ports higher

func (c *badConn) WriteTo(b []byte, a net.Addr) (int, error) {
	if labTwo {
		if v, ok := c.second.Load(a.String()); ok {
			a = v.(net.Addr)
		} else if len(b) >= 20 && b[0] == 0 && b[1] == 1 {
			c.toOld.Store(string(b[8:20]), true)
		}
	}
	c.push(0, b, a)
	return len(b), nil
}
func (c *badConn) ReadFrom(b []byte) (int, net.Addr, error) {
	p, ok := <-c.in
	if !ok {
		return 0, nil, net.ErrClosed
	}
	if _, err := os.Stat("/tmp/lab_two"); labTwo && err == nil {
		if len(p.b) >= 20 && p.b[0] == 1 && p.b[1] == 1 { // the answer to a check
			if _, old := c.toOld.Load(string(p.b[8:20])); old {
				return c.ReadFrom(b)
			}
		}
		if u, ok := p.a.(*net.UDPAddr); ok {
			to := &net.UDPAddr{IP: u.IP, Port: u.Port + twoUp}
			c.second.Store(to.String(), p.a)
			p.a = to
		}
	}
	return copy(b, p.b), p.a, nil
}

var labMux = sync.OnceValue(func() func(*webrtc.SettingEngine) {
	var dl, ji, li int
	var lo, kb float64
	if n, _ := fmt.Sscanf(os.Getenv("LAB"), "%d,%f,%f,%d,%d", &dl, &lo, &kb, &li, &ji); n < 5 {
		return func(*webrtc.SettingEngine) {}
	}
	u, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		panic(err)
	}
	u.(*net.UDPConn).SetReadBuffer(4 << 20)
	c := &badConn{PacketConn: u, in: make(chan pkt, 9000), delay: time.Duration(dl) * time.Millisecond, jit: time.Duration(ji) * time.Millisecond, loss: lo, kbps: kb, limit: li}
	for d := range c.q {
		c.q[d] = make(chan pkt, 9000)
		d := d
		go func() {
			for p := range c.q[d] {
				time.Sleep(time.Until(p.at))
				if d == 0 {
					u.WriteTo(p.b, p.a)
				} else {
					c.in <- p
				}
			}
		}()
	}
	go func() {
		b := make([]byte, 2000)
		for {
			n, a, err := u.ReadFrom(b)
			if err != nil {
				return
			}
			c.push(1, b[:n], a)
		}
	}()
	mux := webrtc.NewICEUDPMux(nil, c) // one for all: two would take each other's packets
	return func(se *webrtc.SettingEngine) { se.SetICEUDPMux(mux) }
})
