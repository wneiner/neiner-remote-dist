//go:build windows

package main

// Exact pixels. The video is H.264, which is quick but softens small text, colored text most of
// all. Whatever part of the screen holds still for a moment is therefore sent again as lossless
// tiles that the viewer lays over the video, and taken away the instant that part changes.
//
// Changes travel on the control channel and tiles on their own channel, so a queue of tiles can
// never delay a change. Every tile carries the change count it was read at; the viewer drops a
// tile that is older than the last change to its spot.

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"

	"neinerremote/native"
)

const (
	sharpStillMs = 300      // how long a part must hold still first
	sharpAheadMs = 15       // tiles may queue this long on the way to a viewer, no longer: the live picture is behind them
	sharpMaxTile = 60 << 10 // photos: the video is good enough, and a message must stay under 64 KB
	sharpEvery   = 25 * time.Millisecond
)

type sharpJob struct {
	gen   uint32
	tiles []native.Tile
}

type sharpSender struct {
	s       *Streamer
	jobs    chan sharpJob
	gen     atomic.Uint32
	restart atomic.Bool // a viewer joined: send everything again
	last    time.Time
	w, h    int
	credit  float64 // bytes we may send now (video thread adds, encoder subtracts through spent)
	spent   atomic.Int64
	again   []staleNote
}

// A lost "this part changed" leaves an old exact part lying on the moving picture until it was sent again. So the news
// also goes out on the channel that doesn't wait for anything, three times in a row. Hearing it twice does no harm.
type staleNote struct {
	pkt  []byte
	next time.Time
	left int
}

func stalePackets(gen uint32, idx []int) (out [][]byte) {
	for len(idx) > 0 {
		n := min(len(idx), 500) // fits one packet
		b := make([]byte, 5+2*n)
		b[0] = 0x82
		binary.LittleEndian.PutUint32(b[1:], gen)
		for i, v := range idx[:n] {
			binary.LittleEndian.PutUint16(b[5+2*i:], uint16(v))
		}
		out, idx = append(out, b), idx[n:]
	}
	return
}

func newSharpSender(s *Streamer) *sharpSender {
	x := &sharpSender{s: s, jobs: make(chan sharpJob, 2)}
	go x.encode()
	return x
}

func (x *sharpSender) viewers() (on int, clear bool) {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	clear = true
	for _, p := range x.s.peers {
		if p.sharpOn.Load() && p.sharpCh != nil && p.sharpCh.ReadyState() == webrtc.DataChannelStateOpen {
			on++
			if p.sharpCh.BufferedAmount() > x.room(p) {
				clear = false
			}
		}
	}
	return
}

// room is how many bytes of tiles may be on the way: what the line carries in one round trip, and a little.
func (x *sharpSender) room(p *Peer) uint64 {
	kbps, ms := float64(x.s.target.Load())*0.6, float64(p.roadMs.Load())+sharpAheadMs
	return uint64(min(max(kbps/8*ms, 16<<10), 512<<10))
}

// reset tells viewers the screen was reopened, possibly at another size. Video thread.
func (x *sharpSender) reset(w, h int) {
	x.w, x.h = w, h
	x.restart.Store(false)
	native.SharpReset()
	x.s.broadcast(map[string]any{"t": "tiles", "w": w, "h": h, "size": native.TileSize, "g": x.gen.Add(1)})
}

// tick runs on the video thread after every capture attempt, and says whether it has work in hand.
func (x *sharpSender) tick(now time.Time) bool {
	if x.restart.Load() {
		x.reset(x.w, x.h)
	}
	if stale := native.SharpStale(); len(stale) > 0 {
		g := x.gen.Add(1)
		x.s.broadcast(map[string]any{"t": "stale", "i": stale, "g": g})
		for _, b := range stalePackets(g, stale) {
			x.again = append(x.again, staleNote{b, now, 3})
		}
	}
	if len(x.again) > 0 {
		keep := x.again[:0]
		for _, a := range x.again {
			if !now.Before(a.next) {
				x.s.broadcastInput(a.pkt)
				a.left--
				a.next = now.Add(12 * time.Millisecond)
			}
			if a.left > 0 {
				keep = append(keep, a)
			}
		}
		x.again = keep
	}
	dt := now.Sub(x.last)
	if dt < sharpEvery {
		return false
	}
	x.last = now
	on, clear := x.viewers()
	if on == 0 {
		return false
	}
	// Use at most 60% of what the connection can take, saved up for no more than a quarter second.
	rate := float64(x.s.target.Load()) * 1000 / 8 * 0.6
	x.credit += rate*min(dt.Seconds(), 0.25) - float64(x.spent.Swap(0))
	x.credit = min(x.credit, rate/4)
	if x.credit < 0 || !clear || len(x.jobs) == cap(x.jobs) || x.s.wcBacklog() > rateSlackMs {
		return false
	}
	if tiles := native.SharpNext(sharpStillMs, 16); len(tiles) > 0 {
		x.jobs <- sharpJob{x.gen.Load(), tiles}
		return true
	}
	return len(x.again) > 0
}

func (x *sharpSender) encode() {
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	var buf bytes.Buffer
	for j := range x.jobs {
		for _, t := range j.tiles {
			img := &image.RGBA{Pix: t.Pix, Stride: native.TileSize * 4, Rect: image.Rect(0, 0, t.W, t.H)}
			buf.Reset()
			var head [6]byte
			binary.LittleEndian.PutUint32(head[:], j.gen)
			binary.LittleEndian.PutUint16(head[4:], uint16(t.Idx))
			buf.Write(head[:])
			if enc.Encode(&buf, img) != nil || buf.Len() > sharpMaxTile {
				continue
			}
			x.spent.Add(int64(buf.Len()))
			x.s.mu.Lock()
			var to []*Peer
			for _, p := range x.s.peers {
				if p.sharpOn.Load() && p.sharpCh != nil && p.sharpCh.ReadyState() == webrtc.DataChannelStateOpen {
					to = append(to, p)
				}
			}
			x.s.mu.Unlock()
			for _, p := range to { // one by one, not a whole batch at once
				for end := time.Now().Add(time.Second); p.sharpCh.BufferedAmount() > x.room(p) && !p.closed.Load() && time.Now().Before(end); {
					time.Sleep(2 * time.Millisecond)
				}
				p.sharpCh.Send(buf.Bytes())
			}
		}
	}
}
