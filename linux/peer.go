//go:build linux

package main

// A connection to one viewer (agent/agent.go has the same for Windows).

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

type Settings struct {
	Monitor int    `json:"monitor"`
	FPS     int    `json:"fps"`
	Kbps    int    `json:"kbps"` // ceiling; congestion control picks the actual rate
	MaxW    int    `json:"maxw"`
	MaxH    int    `json:"maxh"`
	Audio   bool   `json:"audio"`
	Perf    string `json:"perf"`            // "" = balanced (adaptive), "ultra" = LAN/low-latency (start near ceiling)
	Vmode   string `json:"vmode"`           // "" = RTP video track, "wc" = WebCodecs: H.264 AUs over a data channel
	Again   bool   `json:"again,omitempty"` // only when connecting: the page does this by itself, nobody tapped Connect
	Late    bool   `json:"late,omitempty"`  // only when connecting: this viewer takes addresses after the offer
	Files   bool   `json:"files,omitempty"` // only when connecting: the file browser, without the screen
}

func (s Settings) norm() Settings {
	s.Late, s.Again, s.Files = false, false, false
	if s.FPS <= 0 {
		s.FPS = 60
	}
	if s.FPS > 144 {
		s.FPS = 144
	}
	if s.Kbps <= 0 {
		s.Kbps = 20000
	}
	if s.Kbps < 500 {
		s.Kbps = 500
	}
	if s.Kbps > 100000 {
		s.Kbps = 100000
	}
	// 0 is "no limit"; anything tiny is a mistake no encoder can work with
	if s.MaxW < 0 || s.MaxW > 16384 {
		s.MaxW = 0
	} else if s.MaxW > 0 {
		s.MaxW = max(s.MaxW, 320)
	}
	if s.MaxH < 0 || s.MaxH > 16384 {
		s.MaxH = 0
	} else if s.MaxH > 0 {
		s.MaxH = max(s.MaxH, 200)
	}
	if s.Monitor < 0 {
		s.Monitor = 0
	}
	if s.Perf != "ultra" {
		s.Perf = ""
	}
	if s.Vmode != "wc" {
		s.Vmode = ""
	}
	return s
}

// sendRate updates and returns this viewer's rate in kbps. Video thread only.
func (p *Peer) sendRate(now time.Time, ceiling float64) float64 {
	if p.wc && (p.vs == nil || p.vs.ReadyState() != webrtc.DataChannelStateOpen) {
		return min(rateStartKbps, ceiling)
	}
	if now.Sub(p.rttAt) > time.Second {
		p.rttAt = now
		if st, ok := p.pc.SCTP().Transport().ICETransport().GetSelectedCandidatePairStats(); ok && st.CurrentRoundTripTime > 0 {
			first := p.rttNow == 0
			p.rttNow = st.CurrentRoundTripTime * 1000
			if first || p.rttNow < p.rttMs {
				p.rttMs = p.rttNow // the shortest one is the road itself, without queues
			} else {
				p.rttMs += (p.rttNow - p.rttMs) * 0.02
			}
		}
	}
	p.roadMs.Store(int64(p.rttMs))
	dt := now.Sub(p.rateAt)
	p.rateAt = now
	if dt > time.Second {
		dt = 250 * time.Millisecond
	}
	var r float64
	p.rate.shared = 0
	if now.UnixNano()-fsSentAt.Load() < int64(time.Second) {
		p.rate.shared = 130
	}
	if p.wc {
		p.rate.line.lost = 0
		if pm, on := p.losing(now); on {
			p.rate.line.lost = pm / 1000
		}
		r = p.rate.update(now, dt, p.wcSent, int(p.vs.BufferedAmount()), p.rttMs, ceiling)
	} else {
		r = p.rate.updateRTP(now, dt, p.wcSent+int(p.tw.extra.Swap(0)), float64(p.loss.Load())/256, p.jam.roundTrip(now, p.rttNow, p.rttMs, p.tw.lossy(now)), p.rttMs, ceiling)
	}
	p.wcSent = 0
	p.s.lastRate.Store(int64(r))
	p.s.lastRateAt.Store(now.UnixNano())
	if p.wc {
		r *= p.rate.share(p.losing(now))
	} else {
		r *= p.tw.look(now, float64(p.loss.Load())/256, r)
	}
	return r
}

// jammed looks after the viewers on the "Compatible" path: is one of their lines so full that the next picture had
// better wait? Video thread only.
func (s *Streamer) jammed(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	bad := false
	for _, p := range s.peers {
		if p.wc || p.ctl == nil || !p.ready.Load() || p.closed.Load() {
			continue
		}
		p.jam.look(now, p.ctl.BufferedAmount() > 0, func() { p.ctl.SendText(`{"t":"q"}`) })
		bad = bad || p.rate.holdRTP(p.jam.roundTrip(now, p.rttNow, p.rttMs, p.tw.lossy(now)), p.rttMs)
	}
	return bad && now.Sub(s.lastVideoWrite) < rateHoldRTP*time.Millisecond
}

// firstRate: a viewer whose line just broke off starts below what it had then. Starting at full speed again would
// break a weak line off again, over and over.
func (s *Streamer) firstRate(opts Settings) float64 {
	last := float64(s.lastRate.Load())
	if !opts.Again || last == 0 || time.Since(time.Unix(0, s.lastRateAt.Load())) > 2*time.Minute {
		return 0
	}
	return max(last*0.7, rateFloorRTP)
}

// ============================================================ peers

type Peer struct {
	jam            jamProbe
	lostPm, lostAt atomic.Int64 // what the page reports, see spare.go
	rate           rateControl  // speed of the "Fast" path; video thread only
	rateAt         time.Time
	rttMs          float64 // of the road itself
	rttNow         float64
	loss           atomic.Uint32 // share of packets lost lately, in 1/256 ("Compatible" path)
	rttAt          time.Time
	wcSent         int             // bytes since the last rate update
	clipBuf        strings.Builder // parts of a long clipboard text; ctl messages come one at a time
	sid            string
	pc             *webrtc.PeerConnection
	ctl, inp       *webrtc.DataChannel
	born           time.Time
	late           bool                // the viewer takes addresses that come after the offer
	vs             *webrtc.DataChannel // WebCodecs video stream (nil unless opts.vmode == "wc")
	wc             bool
	s              *Streamer
	ready          atomic.Bool // ctl channel open
	wantAudio      atomic.Bool
	connected      atomic.Bool
	closed         atomic.Bool
	restarting     atomic.Bool  // an ICE restart is in flight
	restarted      atomic.Int64 // when the last one went out
	keyAt          atomic.Int64 // when a whole picture last went out to this viewer ("Fast")
	tw             *twice       // the "Compatible" path on a line that loses packets
	way            *follow      // which way the viewer uses
	askedKey       atomic.Bool
	roadMs         atomic.Int64 // the round trip, for other threads
	sig            *Signal
	lastPing       atomic.Int64 // unix nanos of the last ctl ping
	once           sync.Once
	connTimer      *time.Timer

	sigMu        sync.Mutex
	remoteSet    bool
	pendingCands []webrtc.ICECandidateInit
}

func newAPI(tw *twice, way *follow) (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	fb := []webrtc.RTCPFeedback{{Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"}}
	for i, prof := range []string{"42e01f", "42001f", "640c1f", "4d001f"} {
		if err := m.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
				SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + prof, RTCPFeedback: fb},
			PayloadType: webrtc.PayloadType(102 + i*2),
		}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	if err := m.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2,
			SDPFmtpLine: "minptime=10;useinbandfec=1;stereo=1;sprop-stereo=1"},
		PayloadType: 111,
	}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	reg := &interceptor.Registry{}
	reg.Add(tw) // first, so it sits right at the line
	if err := webrtc.RegisterDefaultInterceptors(m, reg); err != nil {
		return nil, err
	}
	se := webrtc.SettingEngine{}
	se.SetICETimeouts(5*time.Second, 25*time.Second, 1*time.Second) // gone for good only after half a minute: see follow.go
	se.SetICEBindingRequestHandler(way.asked)
	// It asks five times a second on every way, and by default gives each up after seven times. When a line drops for a few
	// seconds the search begins while it's still dead, so it has to go on for longer than that.
	se.SetICEMaxBindingRequests(60)
	se.SetSTUNGatherTimeout(1500 * time.Millisecond)
	// Browsers hide their local address, so their best path always counts as "reflexive", and by
	// default the library sits on such a path for a full second in case a nicer one turns up.
	se.SetSrflxAcceptanceMinWait(150 * time.Millisecond)
	se.SetPrflxAcceptanceMinWait(150 * time.Millisecond)
	// Our own rate control sets the pace (rate.go); without a floor, one lost packet makes the
	// data channel crawl. Measured with agent/ratesim.
	se.SetSCTPMinCwnd(sctpWindow)
	se.SetSCTPCwndCAStep(sctpStep)
	se.SetSCTPRTOMax(350 * time.Millisecond)
	// Overlay networks (Tailscale, ZeroTier) and the CGNAT range 100.64.0.0/10 are left out unless asked for: the
	// viewer is a browser that's almost never on the same overlay, so they are dead ends that can still be picked
	// for a moment and then drop, killing the session. The rest of what is left out: see ifaces.go.
	byName, byIP := ways(gUseOverlay)
	se.SetInterfaceFilter(byName)
	se.SetIPFilter(byIP)
	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(reg), webrtc.WithSettingEngine(se)), nil
}

// gUseOverlay lets a host opt back into advertising overlay/CGNAT candidates
// (set via config "use_overlay": true). Off by default.
var gUseOverlay bool

// isCGNAT reports whether ip is in 100.64.0.0/10 (RFC 6598), which Tailscale and
// similar overlays use.
func isCGNAT(ip net.IP) bool {
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127
}

// candTag summarizes a candidate for the log: its type and whether it's on an
// overlay/CGNAT address.
func candTag(c *webrtc.ICECandidate) string {
	if c == nil {
		return "none"
	}
	tag := fmt.Sprintf("%s %s:%d", c.Typ, c.Address, c.Port)
	if ip := net.ParseIP(c.Address); ip != nil && isCGNAT(ip) {
		tag += " [CGNAT/overlay]"
	}
	return tag
}

// logSelectedPair records which ICE candidate pair actually carried the media,
// so a flaky session can be traced to host/srflx/relay and to Tailscale.
func logSelectedPair(sid string, pc *webrtc.PeerConnection) {
	sctp := pc.SCTP()
	if sctp == nil {
		return
	}
	dtls := sctp.Transport()
	if dtls == nil {
		return
	}
	ice := dtls.ICETransport()
	if ice == nil {
		return
	}
	pair, err := ice.GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return
	}
	log.Printf("peer %s ICE pair: local=%s  remote=%s", sid, candTag(pair.Local), candTag(pair.Remote))
}

func (s *Streamer) newPeer(sid string, opts Settings, ice []webrtc.ICEServer, sig *Signal) (*Peer, error) {
	born := time.Now()
	if !opts.Files {
		s.apply(opts)
	}
	n := opts.norm()
	tw := &twice{}
	way := &follow{}
	api, err := newAPI(tw, way)
	if err != nil {
		return nil, err
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: ice})
	if err != nil { // better without the list than not at all
		log.Printf("peer %s: with the server's routes: %v", sid, err)
		if pc, err = api.NewPeerConnection(webrtc.Configuration{}); err != nil {
			return nil, err
		}
	}
	if t := pc.SCTP(); t != nil && t.Transport() != nil {
		t.Transport().ICETransport().OnSelectedCandidatePairChange(way.picked)
	}
	p := &Peer{sid: sid, pc: pc, s: s, rttMs: 60, born: born, sig: sig, tw: tw, way: way}
	p.wantAudio.Store(opts.Audio)
	p.late = opts.Late
	// Never keep a half-open peer around: if it isn't connected in 30 s, drop it.
	p.connTimer = time.AfterFunc(30*time.Second, func() {
		if !p.connected.Load() {
			log.Printf("peer %s: not connected after 30s, closing", sid)
			p.Close("The connection could not be set up in time")
		}
	})
	if n.Perf == "ultra" { // a wired LAN: start near the limit instead of feeling the way up
		p.rate.kbps = float64(n.Kbps) * 0.9
	}
	if k := s.firstRate(opts); k > 0 {
		p.rate.kbps = k
	}

	if opts.Files { // somebody looks through the files: no picture, no input
		return s.newFilePeer(p, sig)
	}

	p.wc = n.Vmode == "wc"
	if !p.wc {
		// Classic path: the browser decodes an RTP H.264 track via its <video> element.
		vt, err := pc.AddTrack(s.video)
		if err != nil {
			p.Close("setup failed")
			return nil, err
		}
		go readRTCP(vt, &p.loss)
	}

	ordered := true
	unordered, zero := false, uint16(0)
	p.ctl, err = pc.CreateDataChannel("ctl", &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		p.Close("setup failed")
		return nil, err
	}
	p.inp, _ = pc.CreateDataChannel("input", &webrtc.DataChannelInit{Ordered: &unordered, MaxRetransmits: &zero})
	keys, _ := pc.CreateDataChannel("keys", &webrtc.DataChannelInit{Ordered: &ordered})
	fdc, _ := pc.CreateDataChannel("file", &webrtc.DataChannelInit{Ordered: &ordered})
	if p.inp == nil || keys == nil || fdc == nil {
		p.Close("setup failed")
		return nil, errors.New("could not create data channels")
	}
	if p.wc {
		// WebCodecs path: raw H.264 access units chunked over an unordered channel. A lost
		// packet is sent again for up to 300 ms, because losing a frame costs far more: the
		// viewer then needs a whole new picture, which is slow and blocky.
		life := uint16(2500) // ms; a whole picture of a big screen takes a second and more on a weak line, and the end of it must not expire while it waits its turn
		p.vs, err = pc.CreateDataChannel("vstream", &webrtc.DataChannelInit{Ordered: &unordered, MaxPacketLifeTime: &life})
		if err != nil || p.vs == nil {
			p.Close("setup failed")
			return nil, errors.New("could not create video channel")
		}
		p.vs.OnOpen(func() { requestKeyframe() }) // fresh IDR so the new decoder can start immediately
	}

	quick := &quickKeys{do: s.inj.Handle}
	p.inp.OnMessage(func(m webrtc.DataChannelMessage) {
		if len(m.Data) > 0 && m.Data[0] == 9 {
			quick.fromQuick(m.Data)
			return
		}
		if len(m.Data) == 1 && m.Data[0] == 10 { // "are you there?"
			p.inp.Send([]byte{0x83})
			return
		}
		s.inj.Handle(m.Data)
		select {
		case s.kick <- struct{}{}:
		default:
		}
	})
	p.inp.OnOpen(func() {
		s.mu.Lock()
		cur := s.lastCurPkt
		s.mu.Unlock()
		if cur != nil {
			p.inp.Send(cur)
		}
	})
	keys.OnMessage(func(m webrtc.DataChannelMessage) { quick.fromSure(m.Data) })
	p.ctl.OnOpen(func() {
		p.lastPing.Store(time.Now().UnixNano())
		p.ready.Store(true)
		p.sendCtl(s.infoMsg())
		s.mu.Lock()
		shape, cur := s.lastShape, s.lastCurPkt
		s.mu.Unlock()
		if shape != nil {
			p.ctl.SendText(string(shape))
		}
		if cur != nil && p.inp.ReadyState() == webrtc.DataChannelStateOpen {
			p.inp.Send(cur)
		}
	})
	p.ctl.OnMessage(func(m webrtc.DataChannelMessage) { p.onCtl(m.Data) })
	NewFileChannel(fdc)
	pc.OnDataChannel(func(dc *webrtc.DataChannel) { // the only ones a viewer may open
		if dc.Label() == "term" {
			ServeTerm(dc)
		} else if dc.Label() == "fs" {
			ServeFS(dc)
		} else {
			dc.Close()
		}
	})

	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		log.Printf("peer %s: %s", sid, st)
		way.state(st)
		switch st {
		case webrtc.PeerConnectionStateConnected:
			p.connected.Store(true)
			logSelectedPair(sid, pc)
			s.join(p)
		case webrtc.PeerConnectionStateDisconnected:
			// A blip, not a death yet. Drive an ICE restart from here (we are the
			// offerer, so the browser can't do it) to rebuild the path before it
			// fails outright.
			go func() {
				time.Sleep(1500 * time.Millisecond) // give a transient blip a chance to self-heal
				if p.pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					p.restartICE()
				}
			}()
		case webrtc.PeerConnectionStateFailed:
			p.Close("The connection was lost")
		case webrtc.PeerConnectionStateClosed:
			p.Close("closed")
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		p.Close("setup failed")
		return nil, err
	}
	if err := p.sendOffer(sig, offer); err != nil {
		p.Close("setup failed")
		return nil, err
	}
	return p, nil
}

// newFilePeer is a connection for the file browser alone. It leaves the screen as it is: nothing is captured, and a
// viewer who watches isn't disturbed.
func (s *Streamer) newFilePeer(p *Peer, sig *Signal) (*Peer, error) {
	var err error
	ordered := true
	if p.ctl, err = p.pc.CreateDataChannel("ctl", &webrtc.DataChannelInit{Ordered: &ordered}); err != nil {
		p.Close("setup failed")
		return nil, err
	}
	p.ctl.OnOpen(func() { p.ready.Store(true); p.sendCtl(s.infoMsg()) })
	p.ctl.OnMessage(func(m webrtc.DataChannelMessage) { p.onCtl(m.Data) })
	p.pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == "fs" {
			ServeFS(dc)
		} else {
			dc.Close()
		}
	})
	p.pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		log.Printf("files %s: %s", p.sid, st)
		p.way.state(st)
		switch st {
		case webrtc.PeerConnectionStateConnected:
			if p.connected.Swap(true) {
				return
			}
			logSelectedPair(p.sid, p.pc)
			s.mu.Lock()
			if s.filers == nil {
				s.filers = map[string]*Peer{}
			}
			s.filers[p.sid] = p
			s.mu.Unlock()
			log.Printf("files %s: %s looks at the files here", p.sid, s.helperName())
			go func() {
				for !p.closed.Load() {
					stayAwake()
					time.Sleep(30 * time.Second)
				}
			}()
		case webrtc.PeerConnectionStateDisconnected:
			go func() {
				time.Sleep(1500 * time.Millisecond) // give a transient blip a chance to self-heal
				if p.pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					p.restartICE()
				}
			}()
		case webrtc.PeerConnectionStateFailed:
			p.Close("The connection was lost")
		case webrtc.PeerConnectionStateClosed:
			p.Close("closed")
		}
	})
	offer, err := p.pc.CreateOffer(nil)
	if err == nil {
		err = p.sendOffer(sig, offer)
	}
	if err != nil {
		p.Close("setup failed")
		return nil, err
	}
	return p, nil
}

// sendOffer sends the offer as soon as the PC knows its public address. Network adapters that lead
// nowhere (VPNs, virtual machines) or a slow name lookup would hold it up for seconds; what they still
// find goes after it.
func (p *Peer) sendOffer(sig *Signal, offer webrtc.SessionDescription) error {
	var mu sync.Mutex
	var after []webrtc.ICECandidateInit
	sent, known := false, make(chan struct{}, 1)
	p.pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		if c.Typ != webrtc.ICECandidateTypeHost {
			select {
			case known <- struct{}{}:
			default:
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if !sent || !p.late {
			return // it's in the offer, or the viewer wouldn't know what to do with it
		}
		if after = append(after, c.ToJSON()); len(after) == 1 { // they tend to come in bunches
			time.AfterFunc(80*time.Millisecond, func() {
				mu.Lock()
				cs := after
				after = nil
				mu.Unlock()
				if p.pc.ConnectionState() != webrtc.PeerConnectionStateConnected && !p.closed.Load() {
					sig.Send(p.sid, map[string]any{"type": "cand", "cs": cs})
				}
			})
		}
	})
	gathered := webrtc.GatheringCompletePromise(p.pc)
	if err := p.pc.SetLocalDescription(offer); err != nil {
		return err
	}
	wait := 2500 * time.Millisecond
	if p.late {
		wait = 300 * time.Millisecond
	}
	most := time.After(wait)
	select {
	case <-gathered:
	case <-most:
	case <-known:
		select {
		case <-gathered:
		case <-time.After(150 * time.Millisecond):
		}
	}
	if p.closed.Load() {
		return errors.New("closed while gathering")
	}
	p.sigMu.Lock()
	p.remoteSet = false // the answer to this one is still to come
	p.sigMu.Unlock()
	mu.Lock()
	sent = true
	sdp := p.pc.LocalDescription().SDP
	mu.Unlock()
	log.Printf("peer %s: offer after %d ms, %d addresses", p.sid, time.Since(p.born).Milliseconds(), strings.Count(sdp, "a=candidate:"))
	if p.connected.Load() && time.Since(time.Unix(0, p.lastPing.Load())) < 2*time.Second { // it's still heard: then this way is quicker, and a page that noticed nothing gets it too
		p.sendCtl(map[string]any{"t": "offer", "sdp": sdp})
	}
	sig.Send(p.sid, map[string]any{"type": "offer", "sdp": sdp})
	return nil
}

// wantsKey: every page asks for a whole picture when it opens, and by then one is on its way already. The answer to a question
// that crossed it would be a second one, and on a weak line each of them takes seconds.
func (p *Peer) wantsKey(now time.Time) bool {
	first, at := !p.askedKey.Swap(true), p.keyAt.Load()
	return at == 0 || !first && now.UnixNano()-at > p.roadMs.Load()*1e6
}

// restartICE rebuilds the ICE path after a disconnect by sending a fresh offer
// with new ICE credentials. The host is the offerer, so this must come from
// here; the browser resumes polling for the re-offer and answers it.
func (p *Peer) restartICE() {
	if p.closed.Load() || !p.connected.Load() || !p.restarting.CompareAndSwap(false, true) {
		return
	}
	defer p.restarting.Store(false)
	if time.Since(time.Unix(0, p.restarted.Load())) < 3*time.Second {
		return // both sides noticed; one is enough
	}
	p.restarted.Store(time.Now().UnixNano())
	if l := p.pc.LocalDescription(); l != nil && p.pc.SignalingState() == webrtc.SignalingStateHaveLocalOffer {
		// The last offer has had no answer yet: either of them got lost. Until one comes there can't be another offer, so it goes out again.
		log.Printf("peer %s: no answer yet, asking again", p.sid)
		p.sig.Send(p.sid, map[string]any{"type": "offer", "sdp": l.SDP})
		return
	}
	p.way.again()
	offer, err := p.pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
	if err != nil {
		log.Printf("peer %s: ice-restart offer: %v", p.sid, err)
		return
	}
	p.born = time.Now()
	if err := p.sendOffer(p.sig, offer); err != nil {
		log.Printf("peer %s: ice-restart offer: %v", p.sid, err)
		return
	}
	log.Printf("peer %s: ICE restart offer sent", p.sid)
}

// handleSignal applies the browser's answer and trickled candidates.
func (p *Peer) handleSignal(raw json.RawMessage) {
	var d struct {
		Type string                   `json:"type"`
		SDP  string                   `json:"sdp"`
		C    *webrtc.ICECandidateInit `json:"c"`
		No   string                   `json:"no"` // which offer an answer is for
	}
	if json.Unmarshal(raw, &d) != nil {
		return
	}
	p.sigMu.Lock()
	defer p.sigMu.Unlock()
	switch d.Type {
	case "again": // the viewer hears nothing any more: another network, a router that forgot. Don't wait to notice it here too
		log.Printf("peer %s: the viewer hears nothing", p.sid)
		go p.restartICE()
	case "answer":
		if p.remoteSet {
			return
		}
		if l := p.pc.LocalDescription(); d.No != "" && l != nil && d.No != offerNo(l.SDP) {
			log.Printf("answer %s: for an offer that is no longer wanted", p.sid)
			return
		}
		if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: d.SDP}); err != nil {
			log.Printf("answer %s: %v", p.sid, err)
			return
		}
		p.remoteSet = true
		for _, c := range p.pendingCands {
			if err := p.pc.AddICECandidate(c); err != nil {
				log.Printf("candidate %s: %v", p.sid, err)
			}
		}
		p.pendingCands = nil
	case "cand":
		if d.C == nil || d.C.Candidate == "" { // end of candidates
			return
		}
		if !p.remoteSet {
			if len(p.pendingCands) < 200 {
				p.pendingCands = append(p.pendingCands, *d.C)
			}
			return
		}
		if err := p.pc.AddICECandidate(*d.C); err != nil {
			log.Printf("candidate %s: %v", p.sid, err)
		}
	}
}

func readRTCP(sender *webrtc.RTPSender, loss *atomic.Uint32) {
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		if loss == nil {
			continue
		}
		for _, p := range pkts {
			switch p := p.(type) {
			case *rtcp.ReceiverReport:
				for _, r := range p.Reports {
					loss.Store(uint32(r.FractionLost))
				}
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				requestKeyframe()
			}
		}
	}
}

func (p *Peer) sendCtl(v any) bool {
	if !p.ready.Load() || p.ctl == nil {
		return false
	}
	b, _ := json.Marshal(v)
	return p.ctl.SendText(string(b)) == nil
}

// Close tells the viewer why (best effort), leaves the streamer and tears the connection down.
func (p *Peer) Close(reason string) {
	p.once.Do(func() {
		p.closed.Store(true)
		if p.connTimer != nil {
			p.connTimer.Stop()
		}
		sent := false
		if p.pc.ConnectionState() == webrtc.PeerConnectionStateConnected {
			sent = p.sendCtl(map[string]any{"t": "bye", "reason": reason})
		}
		p.ready.Store(false)
		p.s.leave(p.sid)
		go func() {
			if sent {
				time.Sleep(200 * time.Millisecond) // let the bye go out before SCTP shuts down
			}
			p.pc.Close()
		}()
	})
}
