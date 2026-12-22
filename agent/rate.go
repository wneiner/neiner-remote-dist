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
	q := r.queueMs(buffered, rttMs)
	switch {
	case q > rateSlackMs:
		if now.Sub(r.lastCut) > time.Duration(200+rttMs)*time.Millisecond { // give the last cut time to show
			r.lastCut = now
			r.wall = r.kbps
			r.kbps = min(r.kbps*0.9, max(r.drained*0.95, r.kbps*0.5))
		}
	case r.wall > 0 && r.kbps > r.wall*0.85 && now.Sub(r.lastCut) < 12*time.Second:
		r.kbps *= 1.005 // close to where it went wrong last time
	case float64(sent)*8/ms > r.kbps*0.3: // room, and we're using it
		r.kbps *= 1.08
	default: // little is happening; a big change should find room, so creep up
		r.kbps *= 1.03
	}
	r.kbps = min(max(r.kbps, rateFloorKbps), ceiling)
	return r.kbps
}
