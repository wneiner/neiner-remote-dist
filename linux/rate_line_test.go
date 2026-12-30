package main

import (
	"math/rand"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// A busy screen over a real connection with a slow line that queues for seconds, as phone networks do. The rate that never
// gives way loses the connection, ours keeps it.
func TestRateKeepsWeakLine(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	play := func(name string, mbit float64, fixed float64) (lost bool, worst time.Duration, kbps float64) {
		var tr *webrtc.TrackLocalStaticSample
		var gone atomic.Bool
		var got atomic.Int64
		l := newLineWith(t, mbit, 60*time.Millisecond, 0, 12, func(l *line) {
			tr, _ = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000}, "v", "s")
			l.a.AddTrack(tr)
			l.b.OnTrack(func(r *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
				b := make([]byte, 1600)
				for {
					n, _, err := r.Read(b)
					if err != nil {
						return
					}
					got.Add(int64(n))
				}
			})
			l.b.OnICEConnectionStateChange(func(s webrtc.ICEConnectionState) {
				if s == webrtc.ICEConnectionStateDisconnected || s == webrtc.ICEConnectionStateFailed {
					gone.Store(true)
				}
			})
		})
		r, j := &rateControl{}, &jamProbe{}
		rttNow, base, sent := 60.0, 60.0, 0
		start := time.Now()
		last, lastBR, lastStat := start, start, start
		rate := r.updateRTP(start, 250*time.Millisecond, 0, 0, base, base, 20000)
		for time.Since(start) < 20*time.Second {
			now := time.Now()
			j.look(now, l.dc.BufferedAmount() > 0, func() { l.dc.SendText(`{"id":0,"op":"q"}`) })
			rt := j.roundTrip(now, rttNow, base, false)
			if now.Sub(lastStat) > time.Second {
				lastStat = now
				if st, ok := l.a.SCTP().Transport().ICETransport().GetSelectedCandidatePairStats(); ok && st.CurrentRoundTripTime > 0 {
					rttNow = st.CurrentRoundTripTime * 1000
				}
				worst = max(worst, time.Duration(rt)*time.Millisecond)
			}
			if now.Sub(lastBR) > 250*time.Millisecond {
				rate = r.updateRTP(now, now.Sub(lastBR), sent, 0, rt, base, 20000)
				lastBR, sent = now, 0
			}
			if fixed > 0 {
				rate = fixed
			}
			if gap := now.Sub(last); gap > 33*time.Millisecond && (fixed > 0 || !r.holdRTP(rt, base) || gap > rateHoldRTP*time.Millisecond) {
				b := make([]byte, int(rate*33/8))
				rand.Read(b)
				copy(b, []byte{0, 0, 0, 1, 0x41})
				tr.WriteSample(media.Sample{Data: b, Duration: 33 * time.Millisecond})
				last = now
				sent += len(b)
			}
			time.Sleep(4 * time.Millisecond)
		}
		kbps = float64(got.Load()) * 8 / 20000
		t.Logf("%-28s lost %v, round trip up to %v, %.0f kbps arrived", name, gone.Load(), worst, kbps)
		return gone.Load(), worst, kbps
	}
	if lost, _, _ := play("1.5 Mbps, always 10 Mbps", 1.5, 10000); !lost {
		t.Log("(the line held even so)")
	}
	for _, m := range []float64{1, 2, 10} {
		if lost, _, k := play("ours", m, 0); lost || k < m*350 {
			t.Errorf("%v Mbps: lost %v, %.0f kbps", m, lost, k)
		}
	}
}
