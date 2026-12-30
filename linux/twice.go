package main

// On the "Compatible" path a lost packet holds the picture up until the browser has asked for it again: a round trip and a half.
// Far away, with one in a hundred lost, that is a small stop every second. So while a line loses packets, each one of the
// picture is sent a second time a moment later. The browser throws away what it has already (the same number, the same
// encryption), and only when both got lost does it have to wait. A picture of a desktop is small enough for that.

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

const (
	twiceGap  = 22 * time.Millisecond // losses come in bunches: not right behind the first
	twiceKeep = 90 * time.Second      // after that a look at how the line does without
	twiceMin  = 900                   // kbps; a line that can't carry more has no room for it
)

type twice struct {
	interceptor.NoOp
	on    atomic.Bool
	extra atomic.Int64 // bytes sent on top
	mu    sync.Mutex
	queue []again
	busy  bool

	until time.Time // video thread only, like the rest
	seen  time.Time
}

type again struct {
	at time.Time
	h  rtp.Header
	b  []byte
	w  interceptor.RTPWriter
}

func (t *twice) NewInterceptor(string) (interceptor.Interceptor, error) { return t, nil }

func (t *twice) BindLocalStream(info *interceptor.StreamInfo, w interceptor.RTPWriter) interceptor.RTPWriter {
	if len(info.MimeType) < 5 || info.MimeType[:5] != "video" {
		return w
	}
	return interceptor.RTPWriterFunc(func(h *rtp.Header, b []byte, a interceptor.Attributes) (int, error) {
		n, err := w.Write(h, b, a)
		if err == nil && t.on.Load() {
			t.later(again{time.Now().Add(twiceGap), h.Clone(), append([]byte(nil), b...), w})
		}
		return n, err
	})
}

func (t *twice) later(p again) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.queue) > 2000 {
		return // a picture that big is better off without
	}
	t.queue = append(t.queue, p)
	if !t.busy {
		t.busy = true
		go t.run()
	}
}

func (t *twice) run() {
	for {
		t.mu.Lock()
		if len(t.queue) == 0 {
			t.busy, t.queue = false, nil
			t.mu.Unlock()
			return
		}
		p := t.queue[0]
		t.queue = t.queue[1:]
		t.mu.Unlock()
		time.Sleep(time.Until(p.at))
		p.w.Write(&p.h, p.b, nil)
		t.extra.Add(int64(len(p.b)))
	}
}

// look decides, a few times a second, whether it's worth it. loss is what the browser reports, 0 to 1: with everything sent
// twice there is next to none, so it stays on for a while. It says how much of the rate is left for the picture itself.
func (t *twice) look(now time.Time, loss, kbps float64) float64 {
	if loss > 0.003 {
		if now.Sub(t.seen) < 20*time.Second && now.Sub(t.seen) > 1500*time.Millisecond || loss > 0.02 { // once is no habit
			t.until = now.Add(twiceKeep)
		}
		if now.Sub(t.seen) > 1500*time.Millisecond {
			t.seen = now
		}
	}
	t.on.Store(now.Before(t.until) && kbps > twiceMin)
	if t.on.Load() {
		return 0.55
	}
	return 1
}

// lossy: packets got lost lately.
func (t *twice) lossy(now time.Time) bool {
	return now.Before(t.until) || now.Sub(t.seen) < 30*time.Second
}
