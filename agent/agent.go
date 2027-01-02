//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"neinerremote/native"
)

// ============================================================ signaling

type Signal struct {
	cfg    *Config
	client *http.Client

	iceMu  sync.Mutex
	ice    []webrtc.ICEServer
	iceEnd time.Time
}

const iceCacheTTL = 6 * time.Hour

func (s *Signal) post(path string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", s.cfg.Server+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.key())
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (s *Signal) Send(sid string, data any) {
	if err := s.post("/api/host/send", map[string]any{"id": s.cfg.ID, "sid": sid, "data": data}, nil); err != nil {
		log.Printf("signal send: %v", err)
	}
}

// ICE returns the ways out for a connection: the list from the server, or public STUN without one.
func (s *Signal) ICE() []webrtc.ICEServer {
	s.iceMu.Lock()
	ice, fresh := s.ice, time.Now().Before(s.iceEnd)
	s.iceMu.Unlock()
	if ice != nil && fresh {
		return ice
	}
	return s.fetchICE()
}

// keepICE renews the list before it runs out, so that nobody who connects waits for it.
func (s *Signal) keepICE() {
	for {
		s.iceMu.Lock()
		soon := time.Until(s.iceEnd) < 30*time.Minute
		s.iceMu.Unlock()
		if soon {
			s.fetchICE()
		}
		time.Sleep(10 * time.Minute)
	}
}

func (s *Signal) fetchICE() []webrtc.ICEServer {
	s.iceMu.Lock()
	old := s.ice
	s.iceMu.Unlock()
	fallback := []webrtc.ICEServer{{URLs: []string{"stun:stun.cloudflare.com:3478"}}}
	var out struct {
		IceServers []struct {
			URLs       any    `json:"urls"`
			Username   string `json:"username"`
			Credential string `json:"credential"`
		} `json:"iceServers"`
	}
	req, err := http.NewRequest("GET", s.cfg.Server+"/api/ice", nil)
	if err != nil {
		return fallback
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.key())
	resp, err := s.client.Do(req)
	if err != nil {
		log.Printf("ice: %v", err)
		if old != nil {
			return old // stale beats nothing
		}
		return fallback
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&out) != nil {
		if old != nil {
			return old
		}
		return fallback
	}
	var servers []webrtc.ICEServer
	for _, is := range out.IceServers {
		var urls []string
		switch u := is.URLs.(type) {
		case string:
			urls = []string{u}
		case []any:
			for _, x := range u {
				if s, ok := x.(string); ok {
					urls = append(urls, s)
				}
			}
		}
		good := urls[:0]
		for _, u := range urls {
			if usableRoute(u, is.Username, is.Credential) {
				good = append(good, u)
			} else {
				log.Printf("ice: left out %q", u)
			}
		}
		if urls = good; len(urls) > 0 {
			servers = append(servers, webrtc.ICEServer{URLs: urls, Username: is.Username, Credential: is.Credential})
		}
	}
	if len(servers) == 0 {
		return fallback
	}
	ttl := 10 * time.Minute // no relay in it: the server couldn't get one just now
	for _, x := range servers {
		if strings.HasPrefix(x.URLs[0], "turn") {
			ttl = iceCacheTTL
		}
	}
	s.iceMu.Lock()
	s.ice, s.iceEnd = servers, time.Now().Add(ttl)
	s.iceMu.Unlock()
	return servers
}

// ============================================================ streamer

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

const (
	pingTimeout    = 5 * time.Second
	keyframeMinGap = 300 * time.Millisecond
	cursorRefresh  = 250 * time.Millisecond
	captureToastIv = 10 * time.Second
)

type Streamer struct {
	blocking chan struct{} // somebody paused the keyboard and mouse there, or let go of them
	mu       sync.Mutex
	video    *webrtc.TrackLocalStaticSample
	audio    *webrtc.TrackLocalStaticSample
	peers    map[string]*Peer
	filers   map[string]*Peer // who only looks through the files
	settings Settings
	info     native.Info
	stopV    chan struct{}
	stopA    chan struct{}
	doneV    chan struct{} // closed when the current/last video loop has fully exited
	doneA    chan struct{} // same for audio (the native code is single-instance)
	reopen   chan struct{}
	inj      *Injector
	clip     *Clipboard
	clipPic  struct { // what was copied last, until the next thing is; mu guards it
		id  int64
		png []byte
	}
	banner               *Banner
	showMu               sync.Mutex   // the count on screen is always the last one
	stopped              atomic.Int64 // when the person at the PC ended it, unix nanoseconds
	viewers              atomic.Int32
	name                 string
	lastRate, lastRateAt atomic.Int64 // kbps of the last viewer, and when
	frames               atomic.Int64
	bytes                atomic.Int64
	target               atomic.Int64

	shapeID    uint64 // which one that is (mu)
	lastShape  []byte // last {t:"shape"} JSON, re-sent to new viewers (mu)
	lastCurPkt []byte // last 0x81 cursor packet (mu)

	// capture status, surfaced in the heartbeat so a host can be diagnosed from the
	// dashboard without a live session (mu).
	capState   string // "ok" | "opening" | "failed"
	capErr     string // last capture-open error, "" when ok
	capDesktop string // input desktop at last open (Default / Winlogon)
	capGDI     bool   // true when the sign-in GDI fallback is in use

	// video thread only
	lastVideoWrite time.Time
	lastCapToast   time.Time
	vseq           uint32 // WebCodecs frame sequence; monotonic, never reset (clients resync on keyframes)
	vsps, vpps     []byte // last SPS/PPS NALs seen (Annex B, incl. start code), re-sent with keyframes
	vstart         time.Time
	sharp          *sharpSender
	wcTargets      []*Peer // scratch reused each frame by sendWC (video goroutine only)
}

func NewStreamer(cfg *Config) *Streamer {
	v, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "neiner")
	// Separate stream id: browsers would otherwise lip-sync (delay) video to audio.
	a, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "audio", "neiner-audio")
	s := &Streamer{video: v, audio: a, peers: map[string]*Peer{}, reopen: make(chan struct{}, 1), name: cfg.Name,
		settings: Settings{}.norm()}
	s.inj = NewInjector(func() {
		s.toastAll("warn", "Windows gave the person at the PC their mouse and keyboard back (Ctrl+Alt+Del or a locked screen does that)")
		s.broadcastInfo()
	})
	s.sharp = newSharpSender(s)
	s.clip = NewClipboard(func() bool { return s.viewers.Load() > 0 }, func() bool { return s.richClip() != nil }, s.sendClip, s.sendClipPicture, s.sendClipFiles)
	stopHelp, viewing = s.localStop, func() bool { return s.viewers.Load() > 0 }
	s.banner = NewBanner(cfg.Helper, s.localStop)
	s.blocking = make(chan struct{}, 1)
	go s.watchdog()
	return s
}

func (s *Streamer) broadcastRaw(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.peers {
		if p.ready.Load() {
			p.ctl.SendText(string(b))
		}
	}
}

// shapesKept is how many pointer shapes a viewer is trusted to remember; its page keeps 64.
const shapesKept = 48

// sendShape shows a viewer the pointer's shape. One it has had before is only named: a pointer that goes back and forth
// between arrow and hand, or the busy circle with its many pictures, took 5 KB each time. Holding s.mu.
func (p *Peer) sendShape(id uint64, full []byte) {
	if !p.ready.Load() || full == nil {
		return
	}
	if p.shapes[id] {
		p.ctl.SendText(fmt.Sprintf(`{"t":"shape","id":"%016x"}`, id))
		return
	}
	if p.shapes == nil || len(p.shapes) >= shapesKept {
		p.shapes = map[uint64]bool{}
	}
	p.shapes[id] = true
	p.ctl.SendText(string(full))
}

func (s *Streamer) broadcast(v map[string]any) {
	b, _ := json.Marshal(v)
	s.broadcastRaw(b)
}

// richClip is everyone who takes pictures and files off the clipboard.
func (s *Streamer) richClip() (ps []*Peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.peers {
		if p.richOn.Load() {
			ps = append(ps, p)
		}
	}
	return ps
}

func (s *Streamer) sendClipPicture(png []byte, w, h int, old bool) {
	s.mu.Lock()
	s.clipPic.id, s.clipPic.png = time.Now().UnixMilli(), png
	id := s.clipPic.id
	s.mu.Unlock()
	for _, p := range s.richClip() {
		p.sendCtl(map[string]any{"t": "clippic", "id": id, "w": w, "h": h, "size": len(png), "old": old})
	}
}

func (s *Streamer) clipPicture(id int64) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clipPic.id != id {
		return nil
	}
	return s.clipPic.png
}

// sendClipFiles tells viewers which files were copied. They fetch what they want like any other file.
func (s *Streamer) sendClipFiles(paths []string, old bool) {
	type file struct {
		Path string `json:"path"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	var fs []file
	n := 0
	asUser(func() {
		for _, p := range paths {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				if n++; len(fs) < 50 {
					fs = append(fs, file{p, filepath.Base(p), st.Size()})
				}
			}
		}
	})
	s.mu.Lock()
	s.clipPic.id, s.clipPic.png = 0, nil
	s.mu.Unlock()
	log.Printf("clipboard: %d copied, %d of them files", len(paths), n)
	if n == 0 {
		return // only folders
	}
	for _, p := range s.richClip() {
		p.sendCtl(map[string]any{"t": "clipfiles", "files": fs, "n": n, "old": old})
	}
}

func (s *Streamer) broadcastInput(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.peers {
		if p.ready.Load() && p.inp != nil && p.inp.ReadyState() == webrtc.DataChannelStateOpen {
			p.inp.Send(b)
		}
	}
}

// A message on a data channel may be 64 KB at most, so longer text goes out in parts.
const (
	clipMax  = 1000000 // characters
	clipPart = 10000   // characters; six bytes each at worst
)

func (s *Streamer) sendClip(t string, old bool) {
	r := []rune(t)
	if len(r) > clipMax {
		s.toastAll("warn", "They copied a very long text, too long to bring over. Save it as a file and download that")
		return
	}
	for len(r) > clipPart {
		s.broadcast(map[string]any{"t": "clip", "text": string(r[:clipPart]), "more": true})
		r = r[clipPart:]
	}
	s.broadcast(map[string]any{"t": "clip", "text": string(r), "old": old})
}

func (s *Streamer) toastAll(level, msg string) {
	s.broadcast(map[string]any{"t": "toast", "level": level, "msg": msg})
}

func (s *Streamer) infoMsg() map[string]any {
	s.mu.Lock()
	in, st := s.info, s.settings
	s.mu.Unlock()
	blocked, _ := s.inj.Blocked()
	mons := native.Monitors()
	if mons == nil {
		mons = []native.Monitor{}
	}
	return map[string]any{"t": "info", "name": s.name, "version": version, "monitors": mons, "monitor": st.Monitor,
		"settings": st, "w": in.SrcW, "h": in.SrcH, "outw": in.OutW, "outh": in.OutH,
		"encoder": in.Encoder, "hw": in.Hardware, "desktop": in.Desktop, "gdi": in.GDI,
		"secure":  in.Desktop != "" && !strings.EqualFold(in.Desktop, "Default"),
		"blocked": blocked, "viewers": int(s.viewers.Load()), "user": consoleUser()}
}

func (s *Streamer) broadcastInfo() { s.broadcast(s.infoMsg()) }

func (s *Streamer) join(p *Peer) {
	s.mu.Lock()
	if _, ok := s.peers[p.sid]; ok || p.closed.Load() { // looked at in here: Close may be running, and it only takes out who is in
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
	s.busy()
	s.updateAudio()
	s.showViewers()
	native.ForceKeyframe()
	log.Printf("viewer %s joined (%d watching)", p.sid, n)
	s.broadcastInfo()
}

func (s *Streamer) showViewers() {
	s.showMu.Lock()
	defer s.showMu.Unlock()
	n := int(s.viewers.Load())
	s.banner.SetViewers(n)
	theTray.Connected(n)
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
	s.busy()
	s.updateAudio()
	s.inj.ReleaseAll()
	s.showViewers()
	if blocked, by := s.inj.Blocked(); blocked && (by == sid || n == 0) {
		log.Printf("releasing blocked input (viewer %s left)", sid)
		s.inj.BlockLocal(false, "")
	}
	log.Printf("viewer %s left (%d watching)", sid, n)
	s.broadcastInfo()
}

// busy tells the parts that look around a few times a second whether anybody is here. With nobody they rest, and a while
// later the memory goes back to Windows.
func (s *Streamer) busy() {
	on := s.viewers.Load() > 0
	s.inj.Watched(on)
	s.clip.Look()
	if !on {
		time.AfterFunc(20*time.Second, func() {
			if s.viewers.Load() == 0 {
				restMemory()
			}
		})
	}
}

// setBlock changes the local input block and tells every viewer.
func (s *Streamer) setBlock(on bool, sid string) bool {
	got := s.inj.BlockLocal(on, sid)
	select {
	case s.blocking <- struct{}{}: // the watchdog looks after it
	default:
	}
	s.broadcastInfo()
	return got == on
}

// watchdog releases blocked input when nobody is watching or no viewer has pinged for 5 s.
func (s *Streamer) watchdog() {
	for {
		blocked, by := s.inj.Blocked()
		if !blocked {
			<-s.blocking
			continue
		}
		time.Sleep(time.Second)
		s.mu.Lock()
		n := len(s.peers)
		var newest int64
		if p := s.peers[by]; p != nil { // whoever paused it has to be there; somebody else watching doesn't count
			newest = p.lastPing.Load()
		}
		s.mu.Unlock()
		if n == 0 || time.Since(time.Unix(0, newest)) > pingTimeout {
			log.Printf("releasing blocked input (viewers=%d, no ping for %v)", n, time.Since(time.Unix(0, newest)).Round(time.Second))
			s.setBlock(false, "")
			if n > 0 {
				s.toastAll("warn", "Lost contact for a moment, so the person at the PC can use their mouse and keyboard again")
			}
		}
	}
}

// DisconnectAll closes every viewer with a reason they will see.
func (s *Streamer) DisconnectAll(reason string) {
	s.mu.Lock()
	ps := make([]*Peer, 0, len(s.peers))
	for _, p := range s.peers {
		ps = append(ps, p)
	}
	for _, p := range s.filers {
		ps = append(ps, p)
	}
	s.mu.Unlock()
	for _, p := range ps {
		p.Close(reason)
	}
}

// localStop is the person at the PC saying no. It holds even when the viewer never hears of it: input is theirs
// again, terminals end, and a page that reconnects by itself is turned away until somebody taps Connect.
func (s *Streamer) localStop() {
	log.Printf("disconnect requested by the person at the PC")
	s.stopped.Store(time.Now().UnixNano())
	s.inj.BlockLocal(false, "")
	s.DisconnectAll("disconnected by the person at the PC")
	s.inj.ReleaseAll()
	endTerms()
}

// Shutdown says goodbye to every viewer and releases the local input block.
func (s *Streamer) Shutdown(reason string) {
	s.DisconnectAll(reason)
	s.inj.BlockLocal(false, "")
	s.inj.ReleaseAll()
	endTerms()
	time.Sleep(400 * time.Millisecond) // let the bye messages leave
}

func (s *Streamer) updateAudio() {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := false
	for _, p := range s.peers {
		if p.wantAudio.Load() {
			want = true
		}
	}
	if want && s.stopA == nil {
		s.stopA = make(chan struct{})
		prev := s.doneA
		s.doneA = make(chan struct{})
		go s.audioLoop(s.stopA, prev, s.doneA)
	} else if !want && s.stopA != nil {
		close(s.stopA)
		s.stopA = nil
	}
}

func (s *Streamer) apply(n Settings) {
	n = n.norm()
	if mons := native.Monitors(); len(mons) > 0 && n.Monitor > len(mons)-1 {
		n.Monitor = len(mons) - 1
	} else if len(mons) == 0 {
		n.Monitor = 0
	}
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

func (s *Streamer) setCap(state, errStr, desktop string, gdi bool) {
	s.mu.Lock()
	s.capState, s.capErr, s.capGDI = state, errStr, gdi
	if desktop != "" {
		s.capDesktop = desktop
	}
	s.mu.Unlock()
}

// capInfo returns the current capture status for the heartbeat so the dashboard can
// show why a host is black without opening a session or reading its files.
func (s *Streamer) capInfo() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]any{"cap": s.capState, "gdi": s.capGDI}
	if v := native.Status(); v != "" && s.viewers.Load() > 0 {
		m["capHow"] = v
	}
	if s.capErr != "" {
		m["capErr"] = s.capErr
	}
	if s.capDesktop != "" {
		m["desktop"] = s.capDesktop
	}
	return m
}

func (s *Streamer) captureToast(why error) {
	if time.Since(s.lastCapToast) < captureToastIv {
		return
	}
	s.lastCapToast = time.Now()
	s.toastAll("warn", "Can't show this PC's screen yet, still trying. Reason: "+strings.TrimPrefix(why.Error(), native.ErrRetry.Error()+": "))
}

func (s *Streamer) videoLoop(stop, prev, done chan struct{}) {
	defer close(done)
	if prev != nil {
		<-prev // the previous loop must have released the capture state
	}
	captureMu.Lock()
	defer captureMu.Unlock()
	s.inj.Wake() // a sleeping display has nothing to capture
	var retrySince time.Time
	for {
		select {
		case <-stop:
			return
		default:
		}
		// Every open gets a brand new OS thread. Moving to the lock / sign-in / UAC
		// desktop is only allowed for a thread that owns no windows, and the encoder
		// leaves hidden ones behind on whatever thread it ran.
		fin := make(chan struct{})
		go func() {
			defer close(fin)
			runtime.LockOSThread() // never unlocked: Go retires the thread
			defer native.Close()
			s.captureOnce(stop, &retrySince)
		}()
		<-fin
	}
}

// captureMu guards the single native capture state between streaming and the screen test.
var captureMu sync.Mutex

// captureOnce opens capture and encodes until something requires a reopen.
func (s *Streamer) captureOnce(stop chan struct{}, retrySince *time.Time) {
	// A settings change queued before this open is already included in it.
	select {
	case <-s.reopen:
	default:
	}
	s.mu.Lock()
	st := s.settings
	s.mu.Unlock()
	startKbps := st.Kbps / 2
	if startKbps > rateStartKbps {
		startKbps = rateStartKbps
	}
	s.mu.Lock()
	for _, p := range s.peers { // the first picture is the biggest: not faster than the weakest line is known to be
		if k := int(p.rate.kbps); k > 0 {
			startKbps = min(startKbps, k)
		} else if !p.wc {
			startKbps = min(startKbps, rateStartRTP)
		}
	}
	s.mu.Unlock()
	info, err := native.Open(st.Monitor, st.FPS, startKbps, st.MaxW, st.MaxH)
	if err != nil {
		if errors.Is(err, native.ErrRetry) {
			if retrySince.IsZero() {
				log.Printf("capture: %v (retrying)", err)
				*retrySince = time.Now()
				s.inj.Wake()
			} else if time.Since(*retrySince) > 3*time.Second {
				s.captureToast(err)
			}
			s.setCap("opening", err.Error(), "", false)
			time.Sleep(50 * time.Millisecond)
		} else {
			log.Printf("capture open: %v", err)
			s.setCap("failed", err.Error(), "", false)
			s.captureToast(err)
			time.Sleep(time.Second)
		}
		return
	}
	*retrySince = time.Time{}
	log.Printf("capture %dx%d -> %dx%d @%d on %s, encoder %q hw=%v gdi=%v", info.SrcW, info.SrcH, info.OutW, info.OutH, st.FPS, info.Desktop, info.Encoder, info.Hardware, info.GDI)
	s.setCap("ok", "", info.Desktop, info.GDI)
	s.mu.Lock()
	s.info = info
	s.mu.Unlock()
	s.inj.SetMonitor(monRect{info.Left, info.Top, info.SrcW, info.SrcH})
	s.broadcastInfo()
	s.sharp.reset(info.SrcW, info.SrcH)
	s.encodeLoop(stop, info, startKbps)
}

// screenTest checks what this PC can show right now, lock screen included: both capture
// methods, then (if nobody is connected) two seconds of the real stream.
func (s *Streamer) screenTest() string {
	s.inj.Wake()
	time.Sleep(500 * time.Millisecond)
	out := "gdi:  " + native.GrabTest() + "\n" + native.DXGITest() + "\nkeyboard/mouse " + s.inj.status() + " (screen is on " + s.inj.inputDesk() + ")\n"
	if !captureMu.TryLock() {
		return out + "stream: in use, " + native.Status()
	}
	defer captureMu.Unlock()
	ch := make(chan string, 1)
	go func() {
		runtime.LockOSThread() // never unlocked, see videoLoop
		defer native.Close()
		var frames, bytes, opens int
		var last string
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
			info, err := native.Open(0, 30, 4000, 1920, 1080)
			if err != nil {
				last = err.Error()
				time.Sleep(200 * time.Millisecond)
				if errors.Is(err, native.ErrRetry) {
					continue
				}
				break
			}
			opens++
			last = fmt.Sprintf("%dx%d %s", info.OutW, info.OutH, info.Encoder)
			open := time.Now()
			reopen := false
			for time.Since(open) < 2500*time.Millisecond {
				pkt, _, err := native.Frame(20)
				if err != nil {
					last, reopen = err.Error(), true
					break
				}
				if pkt != nil {
					frames++
					bytes += len(pkt)
				}
			}
			if !reopen {
				break
			}
		}
		ch <- fmt.Sprintf("stream: %d frames, %d KB, opens=%d, %s; %s", frames, bytes/1024, opens, last, native.Status())
	}()
	return out + <-ch
}

func (s *Streamer) encodeLoop(stop chan struct{}, info native.Info, startKbps int) {
	s.frames.Store(0)
	s.bytes.Store(0)
	lastBR := time.Now()
	lastStats := time.Now()
	curSerial := -1
	lastX, lastY, lastVis := -1<<30, -1<<30, -1
	var lastPosSent time.Time
	applied := startKbps
	held := time.Now()
	s.target.Store(int64(startKbps))
	// congestion control: lowest estimate among viewers, capped by the user's ceiling. Goes on while a picture waits.
	pace := func(now time.Time) {
		if now.Sub(lastBR) <= 250*time.Millisecond {
			return
		}
		lastBR = now
		s.mu.Lock()
		ceiling := s.settings.Kbps
		target := ceiling
		for _, p := range s.peers {
			target = min(target, int(p.sendRate(now, float64(ceiling))))
		}
		s.mu.Unlock()
		target = min(max(target, rateFloorRTP), ceiling)
		if applied == 0 || abs(target-applied)*20 > applied {
			native.SetBitrate(target)
			applied = target
			s.target.Store(int64(target))
		}
	}
	moved := time.Now() // when something last happened on the screen, as far as this can tell
	for {
		select {
		case <-stop:
			return
		case <-s.reopen:
			return
		default:
		}
		// A viewer whose line is backed up gets the next picture a moment later rather than a
		// queue of stale ones: fewer frames, each of them sharp and current.
		if s.jammed(time.Now()) || s.wcBacklog() > rateHoldMs && time.Since(held) < 400*time.Millisecond {
			pace(time.Now())
			time.Sleep(3 * time.Millisecond)
			continue
		}
		held = time.Now()
		wait := 20 // Windows says at once when something changes; this is only how often we look around in between
		if held.Sub(moved) > 2*time.Second {
			wait = 100
		}
		pkt, _, err := native.Frame(wait)
		if err != nil {
			log.Printf("capture: %v", err)
			time.Sleep(20 * time.Millisecond)
			return
		}
		now := time.Now()
		if s.sharp.tick(now) { // before the frame goes out: changed parts drop their exact pixels first
			moved = now
		}
		if pkt != nil {
			// Advance the RTP clock by the real elapsed time (empty payload = SkipSamples),
			// then send the frame stamped "now".
			if !s.lastVideoWrite.IsZero() {
				s.video.WriteSample(media.Sample{Duration: now.Sub(s.lastVideoWrite)})
			}
			s.lastVideoWrite = now
			s.video.WriteSample(media.Sample{Data: pkt})
			s.sendWC(pkt, now)
			s.countRTP(len(pkt))
			s.frames.Add(1)
			s.bytes.Add(int64(len(pkt)))
			if len(pkt) > 3000 {
				moved = now
			}
		}

		// cursor shape
		c := native.GetCursor(false)
		if c.Serial != curSerial {
			c = native.GetCursor(true)
			curSerial = c.Serial
			if c.W > 0 && c.H > 0 && len(c.RGBA) == c.W*c.H*4 {
				id := fnv64(c.RGBA, c.W, c.HotX, c.HotY)
				m := map[string]any{"t": "shape", "id": fmt.Sprintf("%016x", id), "w": c.W, "h": c.H, "hx": c.HotX, "hy": c.HotY}
				if len(c.RGBA) <= 40000 {
					m["rgba"] = base64.StdEncoding.EncodeToString(c.RGBA)
				} else { // an enlarged pointer (accessibility setting) doesn't fit in one message as it is
					var pb bytes.Buffer
					png.Encode(&pb, &image.NRGBA{Pix: c.RGBA, Stride: c.W * 4, Rect: image.Rect(0, 0, c.W, c.H)})
					m["png"] = base64.StdEncoding.EncodeToString(pb.Bytes())
				}
				b, _ := json.Marshal(m)
				s.mu.Lock()
				s.lastShape, s.shapeID = b, id
				for _, p := range s.peers {
					p.sendShape(id, b)
				}
				s.mu.Unlock()
				lastPosSent = time.Time{} // and the quick way, right now
			}
		}
		// cursor position: hotspot, re-sent every 250 ms (the input channel is lossy)
		hx, hy := c.X+c.HotX, c.Y+c.HotY
		refresh := cursorRefresh
		if now.Sub(moved) > 2*time.Second {
			refresh = 4 * cursorRefresh
		}
		if hx != lastX || hy != lastY || c.Visible != lastVis || now.Sub(lastPosSent) >= refresh {
			if hx != lastX || hy != lastY {
				moved = now
			}
			lastX, lastY, lastVis, lastPosSent = hx, hy, c.Visible, now
			b := make([]byte, 14)
			b[0] = 0x81
			binary.LittleEndian.PutUint16(b[1:], norm16(hx, info.SrcW))
			binary.LittleEndian.PutUint16(b[3:], norm16(hy, info.SrcH))
			b[5] = byte(c.Visible)
			s.mu.Lock()
			binary.BigEndian.PutUint64(b[6:], s.shapeID) // a viewer who knows this shape needn't wait for the sure way
			s.lastCurPkt = b
			s.mu.Unlock()
			s.broadcastInput(b)
		}

		pace(now)
		if now.Sub(lastStats) >= time.Second {
			el := now.Sub(lastStats).Seconds()
			lastStats = now
			pf := native.Perf()
			s.broadcast(map[string]any{"t": "hstats", "fps": float64(s.frames.Swap(0)) / el,
				"drawn": math.Round(pf[0] / el), "got": math.Round(pf[1] / el), "enc": math.Round(pf[3]/max(pf[2], 1)*10) / 10,
				"busy": [3]float64{math.Round(pf[3] / el), math.Round(pf[4] / el), math.Round(pf[5] / el)}, // ms per second: encoding, waiting, copying
				"kbps": float64(s.bytes.Swap(0)) * 8 / 1000 / el, "target": s.target.Load()})
		}
	}
}

func (s *Streamer) audioLoop(stop, prev, done chan struct{}) {
	defer close(done)
	if prev != nil {
		<-prev
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer native.AudioClose()
	buf := make([]byte, 1500)
	said := ""
	say := func(m string) { // once: a PC without speakers fails every three seconds, for hours
		if m != said {
			said = m
			log.Print(m)
		}
	}
	for {
		select {
		case <-stop:
			return
		default:
		}
		if err := native.AudioOpen(128); err != nil {
			say(fmt.Sprintf("audio: %v", err))
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for {
			select {
			case <-stop:
				return
			default:
			}
			pkt, silent, err := native.AudioRead(buf, 50)
			if err != nil {
				say(fmt.Sprintf("audio: %v (reopening)", err))
				time.Sleep(500 * time.Millisecond)
				break
			}
			if silent > 0 { // nothing goes out, but the clock of the sound goes on
				s.audio.WriteSample(media.Sample{Duration: time.Duration(silent) * 10 * time.Millisecond})
			}
			if pkt != nil {
				s.audio.WriteSample(media.Sample{Data: pkt, Duration: 10 * time.Millisecond})
			}
		}
	}
}

// norm16 maps a pixel to 0..65535 at the pixel's center.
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

func fnv64(b []byte, more ...int) uint64 {
	h := fnv.New64a()
	h.Write(b)
	for _, v := range more {
		h.Write([]byte{byte(v), byte(v >> 8)})
	}
	return h.Sum64()
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// lastKeyReq throttles keyframe requests (PLI/FIR storms on lossy links).
var lastKeyReq atomic.Int64

func requestKeyframe() {
	now := time.Now().UnixNano()
	if now-lastKeyReq.Load() < int64(keyframeMinGap) {
		return
	}
	lastKeyReq.Store(now)
	native.ForceKeyframe()
}

// ============================================================ WebCodecs video transport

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
	rttMs          float64      // of the road itself
	roadMs         atomic.Int64 // the same for other threads
	rttNow         float64
	loss           atomic.Uint32 // share of packets lost lately, in 1/256 ("Compatible" path)
	rttAt          time.Time
	wcSent         int                 // bytes since the last rate update
	sharpCh        *webrtc.DataChannel // exact pixels, see sharp.go
	sharpOn        atomic.Bool
	richOn         atomic.Bool // takes pictures and files off the clipboard
	ocrBusy        atomic.Bool
	typing         atomic.Int64    // the newest question, 0 when none is open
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
	shapes         map[uint64]bool // pointer shapes this viewer has (s.mu)
	restarting     atomic.Bool     // an ICE restart is in flight
	restarted      atomic.Int64    // when the last one went out
	keyAt          atomic.Int64    // when a whole picture last went out to this viewer ("Fast")
	tw             *twice          // the "Compatible" path on a line that loses packets
	way            *follow         // which way the viewer uses
	askedKey       atomic.Bool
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
	if as, err := pc.AddTrack(s.audio); err == nil {
		go readRTCP(as, nil)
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
		cur := s.lastCurPkt
		p.shapes = nil
		p.sendShape(s.shapeID, s.lastShape)
		s.mu.Unlock()
		if cur != nil && p.inp.ReadyState() == webrtc.DataChannelStateOpen {
			p.inp.Send(cur)
		}
	})
	p.ctl.OnMessage(func(m webrtc.DataChannelMessage) { p.onCtl(m.Data) })
	NewFileChannel(fdc, s.clip, s.clipPicture)
	pc.OnDataChannel(func(dc *webrtc.DataChannel) { // the only ones a viewer may open
		if dc.Label() == "term" {
			ServeTerm(dc)
		} else if dc.Label() == "fs" {
			ServeFS(dc)
		} else {
			dc.Close()
		}
	})
	p.sharpCh, _ = pc.CreateDataChannel("sharp", &webrtc.DataChannelInit{Ordered: &ordered})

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
			theTray.Balloon("neiner//remote", theTray.helperName()+" is looking at files on this PC.")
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

func (p *Peer) onCtl(b []byte) {
	var m struct {
		Cmd   string  `json:"cmd"`
		Text  string  `json:"text"`
		More  bool    `json:"more"` // clip: another part follows
		On    bool    `json:"on"`
		TS    float64 `json:"ts"`
		Which string  `json:"which"`
		Lines int     `json:"lines"`
		ID    int     `json:"id"`    // ink: stroke
		Color uint32  `json:"color"` // ink: 0xRRGGBB
		Pts   []int   `json:"pts"`   // ink: x, y, x, y... 0..65535 over the monitor
		Rect  [4]int  `json:"rect"`  // ocr: x0, y0, x1, y1, same units
		Settings
	}
	if json.Unmarshal(b, &m) != nil {
		return
	}
	s := p.s
	switch m.Cmd {
	case "settings":
		p.wantAudio.Store(m.Audio)
		s.apply(m.Settings)
		s.updateAudio()
		s.broadcastInfo()
	case "cad":
		s.inj.OwnSAS()
		if err := requestSAS(); err != nil {
			log.Printf("cad: %v", err)
			p.toast("warn", "Ctrl+Alt+Del only works when neiner//remote is installed as a service on that PC")
		}
		s.broadcastInfo()
	case "lock":
		go func() {
			if msg := lockPC(s.inj); msg != "" {
				p.toast("warn", msg)
			}
		}()
	case "clip":
		if p.clipBuf.Len() < 4<<20 {
			p.clipBuf.WriteString(m.Text)
		}
		if !m.More {
			text := p.clipBuf.String()
			p.clipBuf.Reset()
			go func() { p.sendCtl(map[string]any{"t": "clipset", "ok": s.clip.SetNow(text)}) }() // the viewer waits with V until it's there
		}
	case "typing?": // a tap on a phone: does it want a keyboard now
		if p.typing.Swap(int64(m.ID)) == 0 {
			go func() {
				for { // another tap while Windows was thinking: that one counts
					n := p.typing.Load()
					p.sendCtl(map[string]any{"t": "typing", "on": s.inj.editing(), "n": n})
					if p.typing.CompareAndSwap(n, 0) {
						return
					}
				}
			}()
		}
	case "lost":
		p.lossSeen(m.TS)
	case "shape?": // it doesn't have the one it was told to show
		p.s.mu.Lock()
		p.shapes = nil
		p.sendShape(p.s.shapeID, p.s.lastShape)
		p.s.mu.Unlock()
	case "keyframe":
		if p.wantsKey(time.Now()) {
			requestKeyframe()
		}
	case "sharp": // this viewer can show exact pixels where the screen holds still
		if p.sharpOn.Swap(m.On) != m.On && m.On {
			s.sharp.restart.Store(true)
		}
	case "clip2": // and this one can take pictures and files, not only text
		p.richOn.Store(m.On)
	case "rec": // the person at the PC should know
		if m.On {
			theTray.Balloon("neiner//remote", theTray.helperName()+" started recording this screen.")
		}
	case "ink":
		theInk.Add(m.ID, m.Color, m.Pts, s.inj.monitor())
	case "ocr":
		if p.ocrBusy.CompareAndSwap(false, true) {
			go func() {
				defer p.ocrBusy.Store(false)
				text, err := readText(s.inj.monitor(), m.Rect)
				if err != nil {
					log.Printf("read text: %v", err)
					p.sendCtl(map[string]any{"t": "ocr", "err": err.Error()})
					return
				}
				p.sendCtl(map[string]any{"t": "ocr", "text": text})
			}()
		}
	case "block":
		if m.On {
			if !s.setBlock(true, p.sid) {
				p.toast("warn", "Windows didn't let us block the keyboard and mouse on that PC")
			}
		} else {
			s.setBlock(false, "")
		}
	case "getlog":
		// Pull the tail of a log file back over the control channel so the host can be
		// diagnosed from the dashboard without touching its filesystem. Works even when
		// capture is failing (the sign-in screen), because the control channel is up.
		which, data := tailLog(m.Which)
		p.sendCtl(map[string]any{"t": "log", "which": which, "data": data})
	case "ping":
		p.lastPing.Store(time.Now().UnixNano())
		p.sendCtl(map[string]any{"t": "pong", "ts": m.TS})
	case "bye":
		go p.Close("viewer left")
	}
}

func (p *Peer) toast(level, msg string) {
	p.sendCtl(map[string]any{"t": "toast", "level": level, "msg": msg})
}

// tailLog returns the last ~24 KB of one of the agent's own log files, for remote
// diagnosis over the control channel. which is clamped to a known log name so a
// viewer can't read arbitrary files.
func tailLog(which string) (string, string) {
	switch which {
	case "service", "run", "install":
	default:
		which = "agent"
	}
	const maxBytes = 24000
	path := filepath.Join(dataDir, which+".log")
	f, err := os.Open(path)
	if err != nil {
		return which, "(no " + which + ".log yet: " + err.Error() + ")"
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return which, "(stat failed: " + err.Error() + ")"
	}
	size := fi.Size()
	start := int64(0)
	if size > maxBytes {
		start = size - maxBytes
	}
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && err.Error() != "EOF" {
		return which, "(read failed: " + err.Error() + ")"
	}
	out := string(buf)
	if start > 0 {
		if i := strings.IndexByte(out, '\n'); i >= 0 && i < len(out)-1 {
			out = out[i+1:] // drop the partial first line
		}
		out = "… (truncated to last 24 KB)\n" + out
	}
	return which, out
}

// ============================================================ main loop

type signalMsg struct {
	T    string          `json:"t"`
	Sid  string          `json:"sid"`
	Opts Settings        `json:"opts"`
	Data json.RawMessage `json:"data"`
	Age  float64         `json:"age"`
}

// connecting tracks a peer whose offer is still being built; signals for it wait here.
type connecting struct {
	started time.Time
	sigs    []json.RawMessage
}

func runAgent(foreground bool) {
	setDPIAware()
	cfg, err := loadConfig()
	if err != nil && foreground {
		if c, e := readConfigFile(sideConfigPath()); e == nil {
			cfg, err = c, nil
		}
	}
	if err != nil {
		log.Fatalf("no config: %v (run install first, or put neiner-remote.json next to the exe)", err)
	}
	if cfg.placeholderProblem() {
		log.Fatalf("config still has placeholder server/key values; fill in neiner-remote.json")
	}
	gUseOverlay = cfg.UseOverlay
	log.Printf("agent %s for %q (%s) -> %s (overlay candidates: %v)", version, cfg.Name, cfg.ID, cfg.Server, gUseOverlay)

	NewTray(cfg.Helper)                    // persistent tray presence on the user's desktop
	cleanupUpdate()                        // clear stale downloads (the previous exe stays for rollback)
	if v := takeUpdatedMarker(); v != "" { // we just came back from a self-update
		theTray.Balloon("neiner//remote", "Updated to the latest version (v"+v+").")
		theTray.SetStatus("Ready")
	}
	sig := &Signal{cfg: cfg, client: &http.Client{Timeout: 30 * time.Second, Transport: serverTransport()}}
	st := NewStreamer(cfg)
	go updateManager(cfg, st) // signed self-update, applied only while idle
	NewInk()
	NewChat(cfg.Helper, func(text string) error {
		if err := sig.post("/api/host/chat", map[string]any{"id": cfg.ID, "text": text}, nil); err != nil {
			return err
		}
		st.broadcast(map[string]any{"t": "chat"}) // viewers fetch it right away instead of on their next check
		return nil
	})

	sendHelp = func() (int, error) {
		var r struct{ Told int }
		err := sig.post("/api/host/chat", map[string]any{"id": cfg.ID, "text": "I need some help, please.", "help": true}, &r)
		if err == nil {
			st.broadcast(map[string]any{"t": "chat"})
		}
		return r.Told, err
	}
	go keepHistory()
	time.AfterFunc(90*time.Second, func() {
		if st.viewers.Load() == 0 {
			restMemory()
		}
	})
	go watchHealth(cfg, sig)
	go refreshHelpIcon(cfg.Helper)

	var shutOnce sync.Once
	shutdown := func(reason string) {
		shutOnce.Do(func() {
			log.Printf("shutting down: %s", reason)
			theTray.remove() // take the tray icon down cleanly (also on update restart)
			st.Shutdown(reason)
			saveHistory()
			os.Exit(0)
		})
	}
	waitForStopEvent(func() { shutdown("neiner//remote on that PC is restarting") })
	if foreground {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt)
		go func() {
			<-ch
			shutdown("neiner//remote on that PC was stopped")
		}()
	}

	var mu sync.Mutex
	peers := map[string]*Peer{}
	pending := map[string]*connecting{}
	tomb := map[string]time.Time{} // sids that said bye (possibly before their peer existed)
	handle := func(resp hostMsgs) {
		if resp.Helper != "" && resp.Helper != cfg.Helper && !foreground {
			go renameHelper(resp.Helper, func() bool { return st.viewers.Load() > 0 }, shutdown)
		}
		if len(resp.Cmds) > 0 {
			runTileCmds(resp.Cmds, sig, cfg, st)
		}

		now := time.Now()
		mu.Lock()
		for k, t := range tomb {
			if now.Sub(t) > 2*time.Minute {
				delete(tomb, k)
			}
		}
		mu.Unlock()

		for _, m := range resp.Msgs {
			sid := m.Sid
			if sid == "" {
				continue
			}
			switch m.T {
			case "connect":
				if m.Age > 30000 {
					log.Printf("connect %s ignored: %.0f ms old", sid, m.Age)
					continue
				}
				if m.Opts.Again && time.Since(time.Unix(0, st.stopped.Load())) < 30*time.Minute {
					log.Printf("connect %s refused: the person at the PC ended it", sid)
					go sig.Send(sid, map[string]any{"type": "error", "final": true, "msg": "The person at that PC ended the session. Tap Retry to ask again."})
					continue
				}
				mu.Lock()
				_, live := peers[sid]
				_, busy := pending[sid]
				_, dead := tomb[sid]
				if live || busy || dead {
					mu.Unlock()
					continue
				}
				pending[sid] = &connecting{started: now}
				mu.Unlock()
				log.Printf("connect request %s", sid)
				go func(sid string, opts Settings) {
					p, err := st.newPeer(sid, opts, sig.ICE(), sig)
					mu.Lock()
					pc := pending[sid]
					delete(pending, sid)
					_, dead := tomb[sid]
					if err == nil && !dead {
						peers[sid] = p
					}
					mu.Unlock()
					if err != nil {
						log.Printf("peer %s: %v", sid, err)
						if !dead {
							sig.Send(sid, map[string]any{"type": "error", "msg": "That PC couldn't start the connection. Please try again."})
						}
						return
					}
					if dead {
						p.Close("viewer left")
						return
					}
					if pc != nil {
						for _, d := range pc.sigs {
							p.handleSignal(d)
						}
					}
				}(sid, m.Opts)
			case "signal":
				mu.Lock()
				if p := peers[sid]; p != nil {
					mu.Unlock()
					p.handleSignal(m.Data)
				} else if pc := pending[sid]; pc != nil {
					if len(pc.sigs) < 256 {
						pc.sigs = append(pc.sigs, m.Data)
					}
					mu.Unlock()
				} else {
					mu.Unlock()
				}
			case "bye":
				mu.Lock()
				tomb[sid] = now
				p := peers[sid]
				delete(peers, sid)
				mu.Unlock()
				if p != nil {
					p.Close("viewer left")
				}
			}
		}
		// forget closed peers
		mu.Lock()
		for k, p := range peers {
			if p.closed.Load() {
				delete(peers, k)
			}
		}
		mu.Unlock()
	}
	startKeepalive(foreground)
	talkToServer(sig, cfg, st, handle)
}
