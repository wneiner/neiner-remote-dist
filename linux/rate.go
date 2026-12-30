package main

import "time"

// rateControl decides how much video to send to a viewer on the "Fast" path, where frames travel
// over a data channel and the usual bandwidth estimator sees nothing (Firefox reports nothing at
// all). It watches how long our own bytes take to be confirmed (lineMeter): longer than the road needs means a
// queue is building, so slow down to what really gets through; otherwise speed up.
type rateControl struct {
	kbps    float64
	lastCut time.Time
	lastBuf int
	drained float64 // kbps that got through lately, smoothed
	wall    float64 // the rate that last built a queue: approach it gently
	line    lineMeter
	shared  float64 // ms of queue that somebody else makes on purpose: a file that is being copied keeps the line full
}

// lineMeter measures the queue in front of a viewer on the "Fast" path by the clock: when was it sent, when was it
// confirmed. (Dividing what is on its way by the rate we aim for says nothing: one big picture of a 4K screen looked
// like a jam, the rate was cut, the next one looked worse, and a perfectly good line ended at the slowest rate.)
type lineMeter struct {
	sent  int64
	marks []lineMark
	base  float64 // ms something takes without a queue
	least float64 // ms the quickest one took since the last look at the rate, -1: none came back
	road  float64 // ms there and back, as the connection itself measures it
	lost  float64 // share of the packets that get lost
}

type lineMark struct {
	end int64
	at  time.Time
	big bool // more than two packets: small things are confirmed late on purpose, they say nothing about the line
}

func (m *lineMeter) put(now time.Time, n int) {
	m.sent += int64(n)
	if k := len(m.marks); k > 0 && m.marks[k-1].at.Equal(now) { // the same picture, in parts
		m.marks[k-1].end, m.marks[k-1].big = m.sent, true
		return
	}
	m.marks = append(m.marks, lineMark{m.sent, now, n > 3000})
}

// look is called often, with what isn't confirmed yet.
func (m *lineMeter) look(now time.Time, buffered int) {
	done := m.sent - int64(buffered)
	// What got lost and is on its way once more counts as unconfirmed long after everything around it arrived.
	spare := int64(1300)
	if m.lost > 0.003 {
		spare += max(1300, int64(float64(buffered)*min(m.lost*4, 0.5)))
	}
	k := 0
	for ; k < len(m.marks); k++ {
		// A lone last packet is confirmed up to 200 ms late, on purpose: every second one goes at once. All but that one
		// is as good as all.
		if m.marks[k].big && m.marks[k].end-spare > done || !m.marks[k].big && m.marks[k].end > done {
			break
		}
		if !m.marks[k].big {
			continue
		}
		took := float64(now.Sub(m.marks[k].at).Microseconds()) / 1000
		// Nothing is quicker than the road. When it looks like that, something older was given up and its bytes were
		// counted for this one. Taken for real, everything after it seemed late, and the rate ended at its minimum.
		took = max(took, m.road*0.9)
		if m.base == 0 || took < m.base {
			m.base = took
		} else {
			m.base += (took - m.base) * 0.0005 // the road may have become longer
		}
		if m.least < 0 || took < m.least {
			m.least = took
		}
	}
	m.marks = append(m.marks[:0], m.marks[k:]...)
}

// waiting is how much longer than usual the oldest unconfirmed picture is on its way, in ms.
func (m *lineMeter) waiting(now time.Time, rttMs float64) float64 {
	if len(m.marks) == 0 {
		return 0
	}
	usual := m.base
	if usual == 0 {
		usual = rttMs + 100 // nothing came back yet
	}
	if !m.marks[0].big {
		usual += 220 // a browser may take 200 ms to confirm a single small packet
	}
	return float64(now.Sub(m.marks[0].at).Microseconds())/1000 - usual
}

const (
	rateStartKbps = 12000
	rateStartRTP  = 4000 // the "Compatible" path hears late about a queue, so it starts lower
	rateFloorKbps = 800
	rateFloorRTP  = 300
	rateJamMs     = 350       // this much more than the usual round trip is a real jam, not a hiccup
	rateSlackMs   = 45        // queue we accept on top of the round trip
	rateHoldRTP   = 1000      // ms the next picture waits at most while a jam clears
	rateHoldMs    = 140       // past this, let the next frame wait instead of joining the queue
	rateQueueMs   = 40        // queue that one big picture may make
	sctpWindow    = 320 << 10 // the transport's own window, at least; measured: more drowns weak lines, less starves long ones
	sctpStep      = 8 << 10   // and how quickly it grows back after a loss
)

// update takes the bytes handed to the channel and the bytes now unacknowledged, every dt.
func (r *rateControl) update(now time.Time, dt time.Duration, sent, buffered int, rttMs, ceiling float64) float64 {
	if r.kbps == 0 {
		r.kbps = min(rateStartKbps, ceiling)
	}
	r.line.road = rttMs
	r.line.look(now, buffered)
	over := r.line.waiting(now, rttMs)
	if r.line.least >= 0 {
		over = r.line.least - r.line.base // even the quickest one was late
	}
	r.line.least = -1
	ms := max(float64(dt.Milliseconds()), 1)
	out := float64(sent+r.lastBuf-buffered) * 8 / ms
	r.lastBuf = buffered
	if out > 0 {
		r.drained += (out - r.drained) * 0.4
	}
	// Asking for less than what gets through anyway helps nobody: a big, busy screen can't be made any smaller, and
	// once the scrolling stops the picture would stay ugly. Pictures wait then (see rateHoldMs) instead.
	if over > rateSlackMs+r.shared && r.kbps < r.drained*0.7 {
		over = 0
		sent = 0
	}
	r.step(now, over > rateSlackMs+r.shared, max(r.drained*0.95, r.kbps*0.5), rttMs, float64(sent)*8/ms)
	r.kbps = min(max(r.kbps, rateFloorKbps), ceiling)
	return r.kbps
}

// window is how many bytes may be on their way at once: what the line carries in the time there and back, and a little
// queue. The transport's own window alone is no help: after a loss it crawls on a long line, and on a weak one its minimum is
// already far too much, so that a big picture drowns in the router's queue.
func (r *rateControl) window(rttMs float64) int {
	road := rttMs
	if r.line.base > 0 {
		road = min(road, r.line.base)
	}
	return max(24<<10, int(max(r.kbps, r.drained)/8*(road+rateQueueMs)))
}

// share is how much of the rate is left for the picture itself, next to spare parts and what goes around each packet.
func (r *rateControl) share(lost float64, spare bool) float64 {
	if !spare {
		return 0.95
	}
	return 0.8 / (1 + float64(spareCount(100, lost))/100)
}

// updateRTP is the same for the "Compatible" path, where all we get back is loss and round trip.
// The usual estimator (GCC) isn't used: it ties the rate to what was sent lately, so on a mostly
// still desktop one hiccup drops it to its minimum and it needs a minute to climb back.
//
// Phone networks queue for seconds instead of dropping anything, and a browser that hears nothing for five seconds
// gives the line up. So a jam cuts the rate hard right away, again and again until the round trip comes down.
func (r *rateControl) updateRTP(now time.Time, dt time.Duration, sent int, loss, rttMs, baseMs, ceiling float64) float64 {
	if r.kbps == 0 {
		r.kbps = min(rateStartRTP, ceiling)
	}
	if rttMs > baseMs+rateJamMs {
		if now.Sub(r.lastCut) > 450*time.Millisecond {
			if now.Sub(r.lastCut) > 5*time.Second { // the first cut of this jam: what was too much
				r.wall = r.kbps
			}
			r.lastCut = now
			if rttMs > baseMs+2*rateJamMs {
				r.kbps *= 0.4
			} else {
				r.kbps *= 0.65 // just beginning
			}
		}
	} else {
		r.step(now, loss > 0.09 || loss > 0.04 && rttMs > baseMs*1.2+20 || rttMs > baseMs*1.5+60, r.kbps*0.75, rttMs+800, float64(sent)*8/max(float64(dt.Milliseconds()), 1))
	}
	r.kbps = min(max(r.kbps, rateFloorRTP), ceiling)
	return r.kbps
}

// holdRTP: the queue has to drain first, the next picture waits.
func (r *rateControl) holdRTP(rttMs, baseMs float64) bool { return rttMs > baseMs+rateJamMs }

// jamProbe notices a jam quickly. The browser itself is only asked for the round trip once a second, so every fifth of a
// second a tiny message goes along on a channel whose bytes count as unsent until the other side has confirmed them.
type jamProbe struct {
	sentAt time.Time // of the one that is out, zero: none
	last   float64   // ms the last one took
	base   float64   // ms it takes without a jam
	nextAt time.Time
}

// look is called often. pending: is anything unconfirmed; send puts the next one on its way.
func (j *jamProbe) look(now time.Time, pending bool, send func()) {
	if !j.sentAt.IsZero() && !pending {
		j.last = float64(now.Sub(j.sentAt).Microseconds()) / 1000
		j.sentAt = time.Time{}
		if j.base == 0 || j.last < j.base {
			j.base = j.last
		} else {
			j.base += (j.last - j.base) * 0.01
		}
	}
	if j.sentAt.IsZero() && !pending && !now.Before(j.nextAt) {
		j.sentAt, j.nextAt = now, now.Add(200*time.Millisecond)
		send()
	}
}

// roundTrip corrects the round trip that is known when the probe says there is a jam. Below that it says nothing:
// browsers take up to 200 ms to confirm something small.
// On a line that loses packets the probe gets lost as well, and only goes out once more after a while: that is no jam.
func (j *jamProbe) roundTrip(now time.Time, rttMs, baseMs float64, lossy bool) float64 {
	least := float64(rateJamMs)
	if lossy {
		least += 400 + baseMs
	}
	took := j.last
	if !j.sentAt.IsZero() {
		took = max(took, float64(now.Sub(j.sentAt).Microseconds())/1000)
	}
	if over := took - max(j.base, baseMs); took > 0 && over > least {
		return max(rttMs, baseMs+over)
	}
	return rttMs
}

// step cuts the rate when the line is congested (to no less than floor), else raises it.
func (r *rateControl) step(now time.Time, congested bool, floor, settleMs, usedKbps float64) {
	switch {
	case congested:
		if now.Sub(r.lastCut) > time.Duration(200+settleMs)*time.Millisecond { // give the last cut time to show
			r.lastCut = now
			r.wall = r.kbps
			r.kbps = min(r.kbps*0.9, floor)
		}
	case r.wall > 0 && r.kbps > r.wall*0.85 && now.Sub(r.lastCut) < 12*time.Second:
		r.kbps *= 1.005 // close to where it went wrong last time
	case usedKbps > r.kbps*0.3: // room, and we're using it
		r.kbps *= 1.08
	default: // little is happening; a big change should find room, so creep up
		r.kbps *= 1.03
	}
}
