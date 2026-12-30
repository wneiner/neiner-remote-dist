package main

import (
	"testing"
	"time"
)

// playRTP plays a busy screen over a line of so many kbps with a deep queue in front of it, as phone networks have.
// Everything waits in the same queue: the browser's own check once a second, and our probe. It returns the longest
// queue in ms, how long the browser heard nothing at the longest, and what got through on average after ten seconds.
func playRTP(r *rateControl, line func(t int) float64, base float64, secs int) (queue, silent, through float64) {
	type packet struct{ sent, back float64 }
	var checks []packet
	probe := packet{-1, -1}
	const dt = 10.0 // ms
	j := &jamProbe{}
	q, sent, rtt, lastBack, got, held := 0.0, 0.0, base, 0.0, 0.0, 0.0
	at := func(t float64) time.Time { return time.Unix(1000, int64(t*1e6)) }
	kbps := r.updateRTP(at(0), 250*time.Millisecond, 0, 0, base, base, 20000)
	for t := 0.0; t < float64(secs)*1000; t += dt {
		c := line(int(t))
		if now := j.roundTrip(at(t), rtt, base, false); !r.holdRTP(now, base) || t-held >= rateHoldRTP { // else the next picture waits
			held = t
			q += kbps * dt / 8
			sent += kbps * dt / 8
		}
		out := min(q, c*dt/8)
		q -= out
		if t > 10000 {
			got += out
		}
		late := q * 8 / c
		queue = max(queue, late)
		if int(t)%1000 == 0 {
			checks = append(checks, packet{t, t + late + base})
		}
		for len(checks) > 0 && checks[0].back <= t {
			rtt, lastBack = checks[0].back-checks[0].sent, checks[0].back
			checks = checks[1:]
		}
		silent = max(silent, t-lastBack)
		if probe.back >= 0 && probe.back <= t {
			probe.back = -1
		}
		j.look(at(t), probe.back >= 0, func() { probe = packet{t, t + late + base + 100} })
		if int(t)%250 == 0 && t > 0 {
			kbps = r.updateRTP(at(t), 250*time.Millisecond, int(sent), 0, j.roundTrip(at(t), rtt, base, false), base, 20000)
			sent = 0
		}
	}
	return queue, silent, got * 8 / (float64(secs)*1000 - 10000)
}

func TestRateOnWeakLines(t *testing.T) {
	flat := func(k float64) func(int) float64 { return func(int) float64 { return k } }
	for _, c := range []struct {
		name         string
		line         func(int) float64
		first        float64 // what it starts with, 0: the usual
		queue, least float64
	}{
		{"1 Mbps", flat(1000), 0, 3500, 500},
		{"1 Mbps, after it broke off", flat(1000), 700, 900, 500},
		{"2 Mbps", flat(2000), 0, 2500, 1000},
		{"6 Mbps", flat(6000), 0, 900, 3300},
		{"40 Mbps", flat(40000), 0, 50, 17000},
		{"8 Mbps, then the phone leaves the Wi-Fi: 1.5", func(t int) float64 {
			if t > 15000 {
				return 1500
			}
			return 8000
		}, 0, 4500, 1000},
	} {
		r := &rateControl{kbps: c.first}
		q, s, k := playRTP(r, c.line, 60, 60)
		t.Logf("%-48s queue up to %5.0f ms, no answer for %5.0f ms, %6.0f kbps got through", c.name, q, s, k)
		if q > c.queue || s > 5000 || k < c.least {
			t.Errorf("%s: a browser gives the line up after 5 s without an answer", c.name)
		}
	}
}
