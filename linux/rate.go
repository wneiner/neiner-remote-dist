package main

import "time"

// rateControl decides how much video to send to a viewer on the "Fast" path, where frames travel
// over a data channel and the usual bandwidth estimator sees nothing (Firefox reports nothing at
// all). It watches how long our own bytes sit unacknowledged: more than the round trip means a
// queue is building, so slow down to what really gets through; otherwise speed up.
type rateControl struct {
	kbps    float64
	lastCut time.Time
	lastBuf int
	drained float64 // kbps that got through lately, smoothed
	wall    float64 // the rate that last built a queue: approach it gently
}

const (
	rateStartKbps = 12000
	rateStartRTP  = 4000 // the "Compatible" path hears late about a queue, so it starts lower
	rateFloorKbps = 800
	rateFloorRTP  = 300
	rateJamMs     = 350  // this much more than the usual round trip is a real jam, not a hiccup
	rateSlackMs   = 45   // queue we accept on top of the round trip
	rateHoldRTP   = 1000 // ms the next picture waits at most while a jam clears
	rateHoldMs    = 140  // past this, let the next frame wait instead of joining the queue
)

// queueMs is how long buffered bytes take to get out, beyond the round trip they always need.
func (r *rateControl) queueMs(buffered int, rttMs float64) float64 {
	return float64(buffered)*8/max(r.kbps, 1) - rttMs
}

// update takes the bytes handed to the channel and the bytes now unacknowledged, every dt.
func (r *rateControl) update(now time.Time, dt time.Duration, sent, buffered int, rttMs, ceiling float64) float64 {
	if r.kbps == 0 {
		r.kbps = min(rateStartKbps, ceiling)
	}
	ms := max(float64(dt.Milliseconds()), 1)
	out := float64(sent+r.lastBuf-buffered) * 8 / ms
	r.lastBuf = buffered
	if out > 0 {
		r.drained += (out - r.drained) * 0.4
	}
	r.step(now, r.queueMs(buffered, rttMs) > rateSlackMs, max(r.drained*0.95, r.kbps*0.5), rttMs, float64(sent)*8/ms)
	r.kbps = min(max(r.kbps, rateFloorKbps), ceiling)
	return r.kbps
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
		r.step(now, loss > 0.04 || rttMs > baseMs*1.5+60, r.kbps*0.75, rttMs+800, float64(sent)*8/max(float64(dt.Milliseconds()), 1))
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
func (j *jamProbe) roundTrip(now time.Time, rttMs, baseMs float64) float64 {
	took := j.last
	if !j.sentAt.IsZero() {
		took = max(took, float64(now.Sub(j.sentAt).Microseconds())/1000)
	}
	if over := took - max(j.base, baseMs); took > 0 && over > rateJamMs {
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
