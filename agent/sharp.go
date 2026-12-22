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
	sharpBacklog = 96 << 10 // bytes waiting in a viewer's channel before we pause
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
			if p.sharpCh.BufferedAmount() > sharpBacklog {
				clear = false
			}
		}
	}
	return
}

// reset tells viewers the screen was reopened, possibly at another size. Video thread.
func (x *sharpSender) reset(w, h int) {
	x.w, x.h = w, h
	x.restart.Store(false)
	native.SharpReset()
	x.s.broadcast(map[string]any{"t": "tiles", "w": w, "h": h, "size": native.TileSize, "g": x.gen.Add(1)})
}

// tick runs on the video thread after every capture attempt.
func (x *sharpSender) tick(now time.Time) {
	if x.restart.Load() {
		x.reset(x.w, x.h)
	}
	if stale := native.SharpStale(); len(stale) > 0 {
		x.s.broadcast(map[string]any{"t": "stale", "i": stale, "g": x.gen.Add(1)})
	}
	dt := now.Sub(x.last)
	if dt < sharpEvery {
		return
	}
	x.last = now
	on, clear := x.viewers()
	if on == 0 {
		return
	}
	// Use at most 60% of what the connection can take, saved up for no more than a quarter second.
	rate := float64(x.s.target.Load()) * 1000 / 8 * 0.6
	x.credit += rate*min(dt.Seconds(), 0.25) - float64(x.spent.Swap(0))
	x.credit = min(x.credit, rate/4)
	if x.credit < 0 || !clear || len(x.jobs) == cap(x.jobs) {
		return
	}
	if tiles := native.SharpNext(sharpStillMs, 16); len(tiles) > 0 {
		x.jobs <- sharpJob{x.gen.Load(), tiles}
	}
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
			for _, p := range to {
				p.sharpCh.Send(buf.Bytes())
			}
		}
	}
}
