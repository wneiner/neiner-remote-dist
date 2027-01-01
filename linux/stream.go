//go:build linux

package main

// The picture: looked at so many times a second, packed as H.264 and sent to everyone watching.

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"neinerlinux/native"
)

func norm16(v, size int) uint16 {
	if size <= 0 {
		return 0
	}
	f := (float64(v) + 0.5) / float64(size) * 65535
	if f < 0 {
		f = 0
	}
	if f > 65535 {
		f = 65535
	}
	return uint16(f)
}

func fnvHex(b []byte) string {
	h := fnv.New64a()
	h.Write(b)
	return fmt.Sprintf("%016x", h.Sum64())
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

var (
	lastKeyReq atomic.Int64 // throttles keyframe requests on lossy lines
	wantKey    atomic.Bool
)

func requestKeyframe() {
	now := time.Now().UnixNano()
	if now-lastKeyReq.Load() < int64(300*time.Millisecond) {
		return
	}
	lastKeyReq.Store(now)
	wantKey.Store(true)
}

const (
	wcChunk  = 16000            // max payload bytes per data-channel message
	wcHdr    = 16               // chunk header size
	wcBufCap = 12 * 1024 * 1024 // per-peer send-buffer cap; skip a frame for a peer past this
	nalSPS   = 7
	nalPPS   = 8
	nalIDR   = 5
)

// nalType returns the H.264 NAL type of a NAL body (first byte after the start code).
func nalType(b []byte) byte {
	if len(b) == 0 {
		return 0
	}
	return b[0] & 0x1f
}

// scanAnnexB calls fn for each NAL unit in an Annex B buffer, giving the slice
// that spans the start code plus the NAL body (so callers can re-emit verbatim).
func scanAnnexB(b []byte, fn func(nal []byte)) {
	n := len(b)
	// find first start code
	i := 0
	for i+3 <= n && !(b[i] == 0 && b[i+1] == 0 && b[i+2] == 1) {
		i++
	}
	for i+3 <= n {
		start := i // points at 00 00 01
		body := i + 3
		// next start code
		j := body
		for j+3 <= n && !(b[j] == 0 && b[j+1] == 0 && b[j+2] == 1) {
			j++
		}
		end := n
		if j+3 <= n {
			end = j
			// a 4-byte start code (00 00 00 01) belongs to the next NAL
			if end > start && b[end-1] == 0 {
				end--
			}
		}
		fn(b[start:end])
		if j+3 > n {
			break
		}
		i = j
	}
}

// wcPrepare inspects an access unit, updates the SPS/PPS cache, and returns the
// bytes to transmit (prepending cached SPS/PPS to a keyframe that lacks them)
// plus whether it is a keyframe. Called only from the single video goroutine.
func (s *Streamer) wcPrepare(au []byte) (out []byte, key bool) {
	var hasSPS, hasPPS, hasIDR bool
	scanAnnexB(au, func(nal []byte) {
		switch nalType(nal[3:]) {
		case nalSPS:
			s.vsps = append(s.vsps[:0], nal...)
			hasSPS = true
		case nalPPS:
			s.vpps = append(s.vpps[:0], nal...)
			hasPPS = true
		case nalIDR:
			hasIDR = true
		}
	})
	key = hasIDR
	if key && !(hasSPS && hasPPS) && len(s.vsps) > 0 && len(s.vpps) > 0 {
		out = make([]byte, 0, len(s.vsps)+len(s.vpps)+len(au))
		out = append(out, s.vsps...)
		out = append(out, s.vpps...)
		out = append(out, au...)
		return out, key
	}
	return au, key
}

// sendWC fans one access unit out to every WebCodecs peer as chunked messages.
func (s *Streamer) sendWC(au []byte, ts time.Time) {
	// Reuse a scratch slice (this runs only on the single video goroutine) so a
	// stream at up to 144 fps doesn't allocate a peer list every frame.
	targets := s.wcTargets[:0]
	s.mu.Lock()
	for _, p := range s.peers {
		if p.wc && p.vs != nil && p.vs.ReadyState() == webrtc.DataChannelStateOpen {
			targets = append(targets, p)
		}
	}
	s.mu.Unlock()
	s.wcTargets = targets
	if len(targets) == 0 {
		return
	}
	if s.vstart.IsZero() {
		s.vstart = ts
	}
	payload, key := s.wcPrepare(au)
	seq := s.vseq
	s.vseq++
	micros := uint32(ts.Sub(s.vstart).Microseconds())

	flags := byte(0)
	if key {
		flags = 1
	}
	var whole, small, spare [][]byte // cut once, whoever watches
	for _, p := range targets {
		if p.vs.BufferedAmount() > wcBufCap {
			continue // this peer is backed up; drop the frame, it will resync on the next keyframe
		}
		parts, extra, fl := whole, [][]byte(nil), flags
		if lost, on := p.losing(ts); on {
			if small == nil {
				small = cut(payload, sparePart)
				spare = spareParts(small, spareCount(len(small), lost))
			}
			parts, extra, fl = small, spare, flags|2
		} else if whole == nil {
			whole = cut(payload, wcChunk)
			parts = whole
		}
		n, win, until := 0, p.rate.window(p.rttMs), time.Now().Add(400*time.Millisecond)
		for idx := 0; idx < len(parts)+len(extra); idx++ {
			var body []byte
			if idx < len(parts) {
				body = parts[idx]
			} else {
				body = extra[idx-len(parts)]
			}
			msg := make([]byte, wcHdr+len(body))
			msg[0] = 1 // version
			msg[1] = fl
			binary.LittleEndian.PutUint16(msg[2:], uint16(idx))
			binary.LittleEndian.PutUint16(msg[4:], uint16(len(parts)))
			binary.LittleEndian.PutUint16(msg[6:], uint16(len(extra))) // spare parts, see spare.go
			binary.LittleEndian.PutUint32(msg[8:], seq)
			binary.LittleEndian.PutUint32(msg[12:], micros)
			copy(msg[wcHdr:], body)
			// Not more at once than the line can hold: the rest of a big picture follows as the first parts arrive.
			for p.vs.BufferedAmount() > 0 && int(p.vs.BufferedAmount())+len(msg) > win && !p.closed.Load() && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if err := p.vs.Send(msg); err != nil {
				break
			}
			n += len(msg)
		}
		p.wcSent += n
		if n > 0 {
			p.rate.line.put(time.Now(), n)
			if key {
				p.keyAt.Store(time.Now().UnixNano())
			}
		}
	}
}

// countRTP notes how much went to the viewers on the "Compatible" path. Video thread only.
func (s *Streamer) countRTP(n int) {
	s.mu.Lock()
	for _, p := range s.peers {
		if !p.wc {
			p.wcSent += n
		}
	}
	s.mu.Unlock()
}

// wcBacklog is the longest queue, in ms, among viewers on the "Fast" path. Video thread only.
func (s *Streamer) wcBacklog() float64 {
	worst := 0.0
	for _, p := range s.wcTargets {
		if p.rate.kbps > 0 && !p.closed.Load() {
			now := time.Now()
			p.rate.line.look(now, int(p.vs.BufferedAmount()))
			worst = max(worst, p.rate.line.waiting(now, p.rttMs)-p.rate.shared)
		}
	}
	return worst
}

// ============================================================ streamer

type Streamer struct {
	kick                 chan struct{} // a viewer does something, so the screen is about to change
	mu                   sync.Mutex
	video                *webrtc.TrackLocalStaticSample
	peers                map[string]*Peer
	filers               map[string]*Peer // who only looks through the files
	settings             Settings
	stopV                chan struct{}
	doneV                chan struct{}
	reopen               chan struct{}
	inj                  *Injector
	lastRate, lastRateAt atomic.Int64 // kbps of the last viewer, and when
	viewers              atomic.Int32
	name                 string
	helper               string
	frames               atomic.Int64
	bytes                atomic.Int64
	target               atomic.Int64
	clipIn               func(string) bool

	info       native.Info
	outW, outH int
	lastShape  []byte
	beam       atomic.Bool // the pointer is the one for text
	lastCurPkt []byte
	capState   string
	capErr     string

	// video goroutine only
	lastVideoWrite time.Time
	lastCapToast   time.Time
	vseq           uint32
	vsps, vpps     []byte
	vstart         time.Time
	wcTargets      []*Peer
}

func NewStreamer(cfg *Config) *Streamer {
	v, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "neiner")
	s := &Streamer{video: v, peers: map[string]*Peer{}, reopen: make(chan struct{}, 1), kick: make(chan struct{}, 1), name: cfg.Name, helper: cfg.Helper, settings: Settings{}.norm(), inj: NewInjector(), clipIn: setClipboard}
	go s.watchdog()
	return s
}

func (s *Streamer) broadcast(v map[string]any) {
	b, _ := json.Marshal(v)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.peers {
		if p.ready.Load() {
			p.ctl.SendText(string(b))
		}
	}
}

func (s *Streamer) broadcastInput(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastCurPkt = b
	for _, p := range s.peers {
		if p.ready.Load() && p.inp != nil && p.inp.ReadyState() == webrtc.DataChannelStateOpen {
			p.inp.Send(b)
		}
	}
}

func (s *Streamer) infoMsg() map[string]any {
	mons := native.Monitors()
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{"t": "info", "name": s.name, "version": version, "os": "linux", "monitors": mons, "monitor": s.settings.Monitor, "settings": s.settings,
		"w": s.info.W, "h": s.info.H, "outw": s.outW, "outh": s.outH, "encoder": "OpenH264", "hw": false, "desktop": "Default", "gdi": false, "secure": false, "blocked": false,
		"text": onTextConsole(), "noScreen": len(mons) == 0, "viewers": int(s.viewers.Load()), "user": person().Name}
}
func (s *Streamer) broadcastInfo() { s.broadcast(s.infoMsg()) }

func (s *Streamer) join(p *Peer) {
	s.mu.Lock()
	if _, ok := s.peers[p.sid]; ok || p.closed.Load() {
		s.mu.Unlock()
		return
	}
	s.peers[p.sid] = p
	n := int32(len(s.peers))
	s.viewers.Store(n)
	if s.stopV == nil {
		s.stopV = make(chan struct{})
		prev := s.doneV
		s.doneV = make(chan struct{})
		go s.videoLoop(s.stopV, prev, s.doneV)
	}
	s.mu.Unlock()
	wantKey.Store(true)
	log.Printf("viewer %s joined (%d watching)", p.sid, n)
	if n == 1 { // whoever sits there should know
		who := s.helper
		if who == "" {
			who = "Someone"
		}
		go tell("neiner//remote", who+" is connected to this machine and can see the screen.", false)
	}
	s.broadcastInfo()
}

func (s *Streamer) leave(sid string) {
	s.mu.Lock()
	delete(s.filers, sid)
	if _, ok := s.peers[sid]; !ok {
		s.mu.Unlock()
		return
	}
	delete(s.peers, sid)
	n := int32(len(s.peers))
	s.viewers.Store(n)
	if n == 0 && s.stopV != nil {
		close(s.stopV)
		s.stopV = nil
	}
	s.mu.Unlock()
	s.inj.Handle([]byte{7}) // no key stays down
	log.Printf("viewer %s left (%d watching)", sid, n)
	if n > 0 {
		s.broadcastInfo()
	}
}

// watchdog closes viewers that have gone silent.
func (s *Streamer) watchdog() {
	for {
		time.Sleep(5 * time.Second)
		s.mu.Lock()
		var dead []*Peer
		for _, p := range s.peers {
			if t := p.lastPing.Load(); t > 0 && time.Since(time.Unix(0, t)) > 45*time.Second {
				dead = append(dead, p)
			}
		}
		s.mu.Unlock()
		for _, p := range dead {
			log.Printf("peer %s: no sign of life for 45 s", p.sid)
			p.Close("The viewer stopped answering")
		}
	}
}

func (s *Streamer) Shutdown(reason string) {
	s.mu.Lock()
	ps := make([]*Peer, 0, len(s.peers))
	for _, p := range s.peers {
		ps = append(ps, p)
	}
	s.mu.Unlock()
	for _, p := range ps {
		p.Close(reason)
	}
	if len(ps) > 0 {
		time.Sleep(400 * time.Millisecond)
	}
}

func (s *Streamer) apply(n Settings) {
	n = n.norm()
	n.Monitor = min(n.Monitor, max(len(native.Monitors())-1, 0))
	s.mu.Lock()
	old := s.settings
	s.settings = n
	s.mu.Unlock()
	if old.Monitor != n.Monitor || old.FPS != n.FPS || old.MaxW != n.MaxW || old.MaxH != n.MaxH {
		select {
		case s.reopen <- struct{}{}:
		default:
		}
	}
}

func (s *Streamer) setCap(state, why string) {
	s.mu.Lock()
	s.capState, s.capErr = state, why
	s.mu.Unlock()
}

func (s *Streamer) capInfo() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]any{}
	if s.capState != "" {
		m["cap"] = s.capState
	}
	if s.capErr != "" {
		m["capErr"] = s.capErr
	}
	return m
}

func (s *Streamer) videoLoop(stop, prev, done chan struct{}) {
	defer close(done)
	if prev != nil {
		<-prev
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer native.EncClose()
	defer native.Close()
	s.inj.Wake()
	var asleep time.Time
	woken := 0
	for {
		select {
		case <-stop:
			return
		default:
		}
		why := s.capture(stop)
		if why == nil {
			asleep = time.Time{}
			continue
		}
		if why == native.ErrAsleep { // someone wants to see it, so it is woken, and only when that doesn't help they hear about it
			if asleep.IsZero() {
				asleep, woken = time.Now(), 0
				log.Printf("the screen is asleep, waking it")
			}
			if time.Since(asleep) < 12*time.Second {
				s.inj.WakeUp(woken%5 == 0 && woken < 15) // five times Shift would switch sticky keys on
				woken++
				select {
				case <-stop:
					return
				case <-time.After(600 * time.Millisecond):
				}
				continue
			}
		} else {
			asleep = time.Time{}
		}
		s.setCap("failed", why.Error())
		if time.Since(s.lastCapToast) > 15*time.Second {
			s.lastCapToast = time.Now()
			log.Printf("screen: %v", why)
			if len(native.Monitors()) == 0 {
				s.broadcast(map[string]any{"t": "toast", "level": "warn", "msg": "This machine has no screen to show. The terminal under Tools works."})
			} else {
				s.broadcast(map[string]any{"t": "toast", "level": "warn", "msg": "Can't show this screen: " + why.Error() + ". The terminal under Tools works."})
			}
		}
		select {
		case <-stop:
			return
		case <-time.After(700 * time.Millisecond):
		}
	}
}

func fitIn(w, h, mw, mh int) (int, int) {
	f := 1.0
	if mw > 0 && w > mw {
		f = float64(mw) / float64(w)
	}
	if mh > 0 && float64(h)*f > float64(mh) {
		f = float64(mh) / float64(h)
	}
	if m := 3840.0 / float64(max(w, h)); m < f { // what the encoder and most viewers can take
		f = m
	}
	return max(int(float64(w)*f)&^1, 16), max(int(float64(h)*f)&^1, 16)
}

// capture shows one screen until something about it changes (nil) or it can't go on.
func (s *Streamer) capture(stop chan struct{}) error {
	select {
	case <-s.reopen:
	default:
	}
	s.mu.Lock()
	set := s.settings
	s.mu.Unlock()
	if err := native.Open(set.Monitor); err != nil {
		return err
	}
	info, _, err := native.Grab()
	if err == native.ErrSize {
		return nil
	} else if err != nil {
		return err
	}
	ow, oh := fitIn(info.W, info.H, set.MaxW, set.MaxH)
	fps := min(set.FPS, 60)
	kbps := min(set.Kbps, 12000)
	if err := native.EncOpen(info.W, info.H, ow, oh, fps, kbps, min(max(runtime.NumCPU()-1, 1), 4)); err != nil {
		return err
	}
	s.mu.Lock()
	s.info, s.outW, s.outH = info, ow, oh
	s.mu.Unlock()
	s.inj.SetScreen(set.Monitor)
	s.setCap("ok", "")
	log.Printf("screen %d: %dx%d -> %dx%d @%d, %s, text console %v", set.Monitor, info.W, info.H, ow, oh, fps, native.How(), onTextConsole())
	s.broadcastInfo()
	wantKey.Store(true)

	s.target.Store(int64(kbps))
	s.frames.Store(0)
	s.bytes.Store(0)
	step := time.Second / time.Duration(fps)
	applied := kbps
	var curID uint32
	sawCur, first := false, true
	refine := 0
	lastRef, lastBR, lastStats, lastPos, lastText := time.Now(), time.Now(), time.Now(), time.Time{}, time.Now()
	wasText := onTextConsole()
	var posWas [3]int
	moved := time.Now() // when something last changed or a viewer did something
	var busyGrab, busyEnc time.Duration
	grabs, changedN, encs, fails := 0, 0, 0, 0
	next := time.Now()
	for {
		select {
		case <-stop:
			return nil
		case <-s.reopen:
			return nil
		default:
		}
		pace := step // nothing moves and nobody does anything: fewer looks are enough, and what a viewer does ends the wait
		if time.Since(moved) > 2*time.Second {
			pace = max(step, 50*time.Millisecond)
		}
		if d := time.Until(next); d > 0 && pace == step {
			time.Sleep(d)
			next = next.Add(step)
		} else if d > 0 {
			t := time.NewTimer(d)
			select {
			case <-t.C:
			case <-s.kick:
				moved = time.Now()
				t.Stop()
			}
			next = time.Now().Add(pace)
		} else {
			next = time.Now().Add(pace)
		}
		select {
		case <-s.kick:
			moved = time.Now()
		default:
		}
		t0 := time.Now()
		in, changed, err := native.Grab()
		if err == native.ErrSize {
			return nil
		} else if err != nil { // between two pictures of a desktop that is starting, this happens for a moment
			if fails++; fails > 20 || err == native.ErrAsleep && fails > 4 {
				return err
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		fails = 0
		now := time.Now()
		busyGrab += now.Sub(t0)
		grabs++
		if changed {
			changedN++
			moved = now
			refine = 6 // the picture gets a few more rounds, until it is sharp
		}
		held := s.jammed(now) || s.wcBacklog() > rateHoldMs && !wantKey.Load()
		soft := refine > 0 && !changed && now.Sub(lastRef) > 60*time.Millisecond
		if (changed || first || soft || wantKey.Load()) && held {
			refine = 6 // it goes out as soon as the line is free
		} else if changed || first || soft || wantKey.Load() {
			first = false
			if !changed {
				refine--
			}
			lastRef = now
			pkt, _, err := native.Encode(wantKey.Swap(false))
			if err != nil {
				return err
			}
			busyEnc += time.Since(now)
			encs++
			if len(pkt) > 0 {
				if !s.lastVideoWrite.IsZero() {
					s.video.WriteSample(media.Sample{Duration: now.Sub(s.lastVideoWrite)})
				}
				s.lastVideoWrite = now
				s.video.WriteSample(media.Sample{Data: pkt})
				s.sendWC(pkt, now)
				s.countRTP(len(pkt))
				s.frames.Add(1)
				s.bytes.Add(int64(len(pkt)))
			}
		}

		// The pointer. Some graphics drivers draw it into the picture; then an empty shape goes out, or there would be two.
		if in.CurID != curID || !sawCur {
			curID, sawCur = in.CurID, true
			pix, w, h, hx, hy := native.Cursor(in.CurW, in.CurH), in.CurW, in.CurH, in.HotX, in.HotY
			if pix == nil {
				pix, w, h, hx, hy = make([]byte, 4), 1, 1, 0, 0
			} else {
				s.beam.Store(isBeam(pix, w, h, hx, hy))
				pix, w, h, hx, hy = trimCursor(pix, w, h, hx, hy)
			}
			m := map[string]any{"t": "shape", "id": fnvHex(pix), "w": w, "h": h, "hx": hx, "hy": hy, "rgba": base64.StdEncoding.EncodeToString(pix)}
			b, _ := json.Marshal(m)
			s.mu.Lock()
			s.lastShape = b
			s.mu.Unlock()
			s.broadcast(m)
		}
		px, py := s.inj.Pointer()
		vis := 1
		if in.CurW > 0 && in.HotX|in.HotY != 0 {
			px, py = int(norm16(in.CurX+in.HotX, in.W)), int(norm16(in.CurY+in.HotY, in.H))
		} else if wasText {
			vis = 0
		}
		if p := [3]int{px, py, vis}; p != posWas || now.Sub(lastPos) > time.Second || now.Sub(moved) < 2*time.Second && now.Sub(lastPos) > 250*time.Millisecond {
			posWas, lastPos = p, now
			b := make([]byte, 6)
			b[0] = 0x81
			binary.LittleEndian.PutUint16(b[1:], uint16(px))
			binary.LittleEndian.PutUint16(b[3:], uint16(py))
			b[5] = byte(vis)
			s.broadcastInput(b)
		}

		if now.Sub(lastBR) > 250*time.Millisecond {
			lastBR = now
			s.mu.Lock()
			ceiling := s.settings.Kbps
			target := ceiling
			for _, p := range s.peers {
				target = min(target, int(p.sendRate(now, float64(ceiling))))
			}
			s.mu.Unlock()
			target = min(max(target, rateFloorRTP), ceiling)
			if abs(target-applied)*20 > applied {
				native.EncBitrate(target)
				applied = target
				s.target.Store(int64(target))
			}
		}
		if now.Sub(lastText) > time.Second {
			lastText = now
			if t := onTextConsole(); t != wasText {
				wasText = t
				s.broadcastInfo()
			}
		}
		if now.Sub(lastStats) >= time.Second {
			el := now.Sub(lastStats).Seconds()
			lastStats = now
			ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
			s.broadcast(map[string]any{"t": "hstats", "fps": float64(s.frames.Swap(0)) / el, "drawn": math.Round(float64(changedN) / el), "got": math.Round(float64(grabs) / el),
				"enc": math.Round(ms(busyEnc)/float64(max(encs, 1))*10) / 10, "busy": [3]float64{math.Round(ms(busyEnc) / el), 0, math.Round(ms(busyGrab) / el)},
				"kbps": float64(s.bytes.Swap(0)) * 8 / 1000 / el, "target": s.target.Load()})
			busyEnc, busyGrab, grabs, changedN, encs = 0, 0, 0, 0, 0
		}
	}
}

// trimCursor cuts the empty border off: graphics cards keep a 32-pixel pointer in a 64 or 256-pixel square, too big for a browser.
func trimCursor(p []byte, w, h, hx, hy int) ([]byte, int, int, int, int) {
	r, b := 0, 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if p[(y*w+x)*4+3] != 0 {
				r, b = max(r, x+1), max(b, y+1)
			}
		}
	}
	r, b = min(max(r, hx+1, 1), 100, w), min(max(b, hy+1, 1), 100, h)
	out := make([]byte, 0, r*b*4)
	for y := 0; y < b; y++ {
		out = append(out, p[y*w*4:(y*w+r)*4]...)
	}
	return out, r, b, hx, hy
}

// isBeam: the pointer over text is a thin upright line, held in the middle. The arrows for making a window taller are
// too, but they are wide well before the middle.
func isBeam(p []byte, w, h, hx, hy int) bool {
	l, r, t, b := w, 0, h, 0
	on := func(x, y int) bool { return p[(y*w+x)*4+3] > 60 }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if on(x, y) {
				l, r, t, b = min(l, x), max(r, x+1), min(t, y), max(b, y+1)
			}
		}
	}
	bw, bh := r-l, b-t
	if bh < 10 || bw < 1 || bw*10 > bh*8 || abs(2*hx-l-r) > max(4, bw/2) || hy < t+bh/5 || hy > b-bh/5 {
		return false
	}
	lo, hi := w, 0
	for y := t + bh/5; y < b-bh/5; y++ {
		a, z := w, 0
		for x := l; x < r; x++ {
			if on(x, y) {
				a, z = min(a, x), max(z, x+1)
			}
		}
		lo, hi = min(lo, z-a), max(hi, z-a)
	}
	return lo > 0 && hi-lo <= max(1, bh/16) && hi*3 <= bh
}

// typingHere says whether what was just clicked is a place to type. The text console always is.
func (s *Streamer) typingHere() bool {
	if onTextConsole() {
		return true
	}
	for range 4 {
		time.Sleep(80 * time.Millisecond)
		if s.beam.Load() {
			return true
		}
	}
	return false
}

// screenTest looks at the screen for the dashboard and says what it finds.
func screenTest(rounds int) string {
	var o strings.Builder
	mons := native.Monitors()
	for _, m := range mons {
		fmt.Fprintf(&o, "screen %d: %s, %dx%d\n", m.I+1, m.Name, m.W, m.H)
	}
	if len(mons) == 0 {
		return "No screen is switched on here. That is normal for a server without a monitor; the terminal works all the same."
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer native.Close()
	defer native.EncClose()
	for _, m := range mons {
		if err := native.Open(m.I); err != nil {
			fmt.Fprintf(&o, "screen %d: %v\n", m.I+1, err)
			continue
		}
		in, _, err := native.Grab()
		if err != nil {
			fmt.Fprintf(&o, "screen %d: %v\n", m.I+1, err)
			continue
		}
		lit := 0
		px := native.Peek(64, 36)
		for _, v := range px {
			if v > 12 {
				lit++
			}
		}
		t := time.Now()
		for i := 0; i < rounds; i++ {
			native.Grab()
		}
		grab := time.Since(t) / time.Duration(max(rounds, 1))
		if err := native.EncOpen(in.W, in.H, in.W&^1, in.H&^1, 30, 8000, min(max(runtime.NumCPU()-1, 1), 4)); err != nil {
			fmt.Fprintf(&o, "screen %d: %v\n", m.I+1, err)
			continue
		}
		t = time.Now()
		b, _, err := native.Encode(true)
		fmt.Fprintf(&o, "screen %d: works (%s), %d%% lit, a look takes %.1f ms, packing %.1f ms, %d KB, pointer %dx%d %v\n", m.I+1, native.How(), lit*100/max(len(px), 1), float64(grab.Microseconds())/1000, float64(time.Since(t).Microseconds())/1000, len(b)/1024, in.CurW, in.CurH, err)
	}
	fmt.Fprintf(&o, "text console: %v, person: %s", onTextConsole(), person().Name)
	return o.String()
}
