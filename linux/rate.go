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
	rateFloorKbps = 800
	rateSlackMs   = 45  // queue we accept on top of the round trip
	rateHoldMs    = 140 // past this, let the next frame wait instead of joining the queue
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
func (r *rateControl) updateRTP(now time.Time, dt time.Duration, sent int, loss, rttMs, baseMs, ceiling float64) float64 {
	if r.kbps == 0 {
		r.kbps = min(rateStartKbps, ceiling)
	}
	r.step(now, loss > 0.04 || rttMs > baseMs*1.5+60, r.kbps*0.75, rttMs+800, float64(sent)*8/max(float64(dt.Milliseconds()), 1))
	r.kbps = min(max(r.kbps, rateFloorKbps), ceiling)
	return r.kbps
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
