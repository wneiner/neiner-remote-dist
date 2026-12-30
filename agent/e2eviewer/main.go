// e2eviewer plays the part of the browser in the Windows end-to-end test: it connects
// to a locked PC, saves the video it gets, types the password and waits for the desktop.
//
//	e2eviewer <server> <password> <out.h264>
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

var sid, server = "e2e-session", ""

func post(path string, v any) {
	b, _ := json.Marshal(v)
	if r, err := http.Post(server+path, "application/json", bytes.NewReader(b)); err == nil {
		r.Body.Close()
	}
}

func main() {
	server = os.Args[1]
	if os.Args[2] == "second" {
		second()
		return
	}
	password := os.Args[2]
	out, err := os.Create(os.Args[3])
	if err != nil {
		panic(err)
	}
	var mu sync.Mutex
	desktop, keys := "", (*webrtc.DataChannel)(nil)
	var ctl *webrtc.DataChannel
	var frames atomic.Int64
	at := newAttack()
	x := &extras{min: map[int]uint32{}, have: map[int]bool{}, cursor: make(chan [2]int, 256)}
	start := time.Now()
	say := func(f string, a ...any) {
		fmt.Printf("viewer %5.1fs frame %4d: %s\n", time.Since(start).Seconds(), frames.Load(), fmt.Sprintf(f, a...))
	}

	ps("Set-Clipboard 'from before'")
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		panic(err)
	}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) { say("connection %s", s) })
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			if _, _, err := t.ReadRTP(); err != nil {
				return
			}
		}
	})
	type au struct {
		parts [][]byte
		got   int
	}
	pend, next, broken := map[uint32]*au{}, uint32(0), 0
	ready := map[uint32][]byte{}
	onVideo := func(b []byte) { // one data channel, one goroutine
		idx, count, seq := binary.LittleEndian.Uint16(b[2:]), binary.LittleEndian.Uint16(b[4:]), binary.LittleEndian.Uint32(b[8:])
		if frames.Load() == 0 && len(ready) == 0 && len(pend) == 0 {
			next = seq
		}
		e := pend[seq]
		if e == nil {
			e = &au{parts: make([][]byte, count)}
			pend[seq] = e
		}
		e.parts[idx] = append([]byte(nil), b[16:]...)
		if e.got++; e.got == int(count) {
			ready[seq] = bytes.Join(e.parts, nil)
			delete(pend, seq)
		}
		if len(ready) > 60 {
			broken++
			next++
		}
		for f, ok := ready[next]; ok; f, ok = ready[next] {
			out.Write(f)
			delete(ready, next)
			next++
			frames.Add(1)
		}
	}
	pc.OnDataChannel(func(d *webrtc.DataChannel) {
		switch d.Label() {
		case "input":
			d.OnOpen(func() { x.mu.Lock(); x.inp = d; x.mu.Unlock() })
			d.OnMessage(func(m webrtc.DataChannelMessage) { x.onInput(m.Data) })
		case "file":
			d.OnOpen(func() { at.mu.Lock(); at.file = d; at.mu.Unlock() })
			d.OnMessage(at.onFile)
		case "vstream":
			d.OnMessage(func(m webrtc.DataChannelMessage) { onVideo(m.Data) })
		case "sharp":
			d.OnMessage(func(m webrtc.DataChannelMessage) { x.onTile(m.Data) })
		case "keys":
			d.OnOpen(func() { mu.Lock(); keys = d; mu.Unlock() })
		case "ctl":
			d.OnOpen(func() { mu.Lock(); ctl = d; mu.Unlock() })
			d.OnMessage(func(m webrtc.DataChannelMessage) {
				var v struct{ T, Desktop, Msg, Encoder string }
				json.Unmarshal(m.Data, &v)
				x.onCtl(m.Data)
				at.onCtl(m.Data)
				if v.T == "info" {
					mu.Lock()
					if v.Desktop != desktop {
						desktop = v.Desktop
						say("PC says: showing the %s desktop, %s", desktop, v.Encoder)
					}
					mu.Unlock()
				} else if v.T == "toast" {
					say("PC says: %s", v.Msg)
				}
			})
		}
	})
	desk := func() string { mu.Lock(); defer mu.Unlock(); return desktop }
	go func() { // liveness, as the browser does
		for range time.Tick(time.Second) {
			mu.Lock()
			c := ctl
			mu.Unlock()
			if c != nil {
				c.SendText(fmt.Sprintf(`{"cmd":"ping","ts":%d}`, time.Now().UnixMilli()))
			}
		}
	}()

	post("/t/host", map[string]any{"t": "connect", "sid": sid, "opts": map[string]any{"fps": 30, "kbps": 4000, "maxw": 1280, "maxh": 1280, "vmode": "wc"}})
	go func() {
		for {
			r, err := http.Get(server + "/t/client?" + sid)
			if err != nil {
				time.Sleep(300 * time.Millisecond)
				continue
			}
			var msgs []struct{ Type, SDP, Msg string }
			json.NewDecoder(r.Body).Decode(&msgs)
			r.Body.Close()
			for _, m := range msgs {
				if m.Type != "offer" {
					say("signal %s %s", m.Type, m.Msg)
					continue
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: m.SDP}); err != nil {
					say("offer: %v", err)
					continue
				}
				ans, err := pc.CreateAnswer(nil)
				if err != nil {
					say("answer: %v", err)
					continue
				}
				done := webrtc.GatheringCompletePromise(pc)
				pc.SetLocalDescription(ans)
				select {
				case <-done:
				case <-time.After(3 * time.Second):
				}
				post("/t/host", map[string]any{"t": "signal", "sid": sid, "data": map[string]any{"type": "answer", "sdp": pc.LocalDescription().SDP}})
			}
			time.Sleep(200 * time.Millisecond)
		}
	}()

	wait := func(d time.Duration, f func() bool) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if f() {
				return true
			}
		}
		return false
	}
	fail := 0
	check := func(ok bool, what string) {
		if ok {
			fmt.Println("PASS ", what)
		} else {
			fmt.Println("FAIL ", what)
			fail++
		}
	}
	key := func(sc byte) {
		mu.Lock()
		k := keys
		mu.Unlock()
		if k != nil {
			k.Send([]byte{5, 1, sc, 0})
			time.Sleep(60 * time.Millisecond)
			k.Send([]byte{5, 0, sc, 0})
		}
	}
	check(wait(40*time.Second, func() bool { return frames.Load() > 3 && desk() != "" }), "video arrives from the locked PC")
	check(desk() == "Winlogon", "connected while the PC is locked")
	time.Sleep(5 * time.Second)
	say("MARK locked")
	key(0x39) // space lifts the clock screen
	time.Sleep(2 * time.Second)
	mu.Lock()
	k, c := keys, ctl
	mu.Unlock()
	if c != nil {
		c.SendText(`{"cmd":"cad"}`) // Windows Server wants Ctrl+Alt+Del first
	}
	time.Sleep(4 * time.Second)
	say("MARK password box")
	if k != nil {
		k.Send(append([]byte{6}, password...))
	}
	time.Sleep(2 * time.Second)
	say("MARK password typed")
	key(0x1C)
	check(wait(30*time.Second, func() bool { return desk() == "Default" }), "typed the password and got to the desktop")
	n := frames.Load()
	time.Sleep(6 * time.Second)
	say("MARK desktop")
	check(frames.Load() > n, "video keeps going after unlocking, same session")
	x.run(c, check, say)
	x.mu.Lock()
	inp := x.inp
	x.mu.Unlock()
	at.run(c, k, inp, frames.Load, desk, key, check, say)
	terminals(pc, check, say)

	// a UAC prompt: see it, answer Yes from here
	os.Remove(`C:\uac.txt`)
	ps := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", `C:\asker.ps1`)
	for _, e := range os.Environ() { // the newer PowerShell running this test leaves its own module path behind
		if !strings.HasPrefix(strings.ToUpper(e), "PSMODULEPATH=") {
			ps.Env = append(ps.Env, e)
		}
	}
	say("asked for admin rights: %v", ps.Start()) // waits for the answer, so don't wait for it
	check(wait(30*time.Second, func() bool { return desk() == "Winlogon" }), "UAC prompt appears")
	n = frames.Load()
	time.Sleep(4 * time.Second)
	say("MARK uac prompt")
	check(frames.Load() > n, "sees the UAC prompt")
	// Caps Lock is on over there and off here, again and again
	caps := func() bool {
		ch := make(chan bool)
		go func() {
			runtime.LockOSThread()
			r, _, _ := user32.NewProc("GetKeyState").Call(0x14)
			ch <- r&1 != 0
		}()
		return <-ch
	}
	wrong := ""
	for i := 0; i < 15; i++ {
		key(58)
		time.Sleep(150 * time.Millisecond)
		wait(2*time.Second, caps) // a busy test machine takes longer now and then
		a := caps()
		k.Send([]byte{8, 1, 0})
		time.Sleep(150 * time.Millisecond)
		if b := caps(); !a || b {
			wrong += fmt.Sprintf(" %d:%v,%v", i, a, b)
		}
	}
	check(wrong == "", "Caps Lock follows the viewer's on the UAC prompt, 15 times of 15"+wrong)
	// key by key this time, with Caps Lock left on over there and off on the viewer's side
	key(58)
	time.Sleep(300 * time.Millisecond)
	k.Send([]byte{8, 1, 0})
	for _, r := range password {
		sc, shift := usKey(r)
		if shift {
			k.Send([]byte{5, 1, 42, 0})
		}
		k.Send([]byte{5, 1, sc, 0})
		k.Send([]byte{5, 0, sc, 0})
		if shift {
			k.Send([]byte{5, 0, 42, 0})
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(time.Second)
	say("MARK uac password typed")
	key(0x1C)
	check(wait(20*time.Second, func() bool { b, _ := os.ReadFile(`C:\uac.txt`); return len(b) > 0 }), "answers the UAC prompt with a password, Caps Lock was on over there")
	check(wait(15*time.Second, func() bool { return desk() == "Default" }), "and is back on the desktop")
	post("/t/host", map[string]any{"t": "bye", "sid": sid})
	pc.Close()
	out.Close()
	os.Exit(fail)
}

// extras checks the parts that are about accuracy: exact pixels, exact pointer, reading text,
// and drawing on the screen.
type extras struct {
	mu     sync.Mutex
	inp    *webrtc.DataChannel
	img    *image.RGBA
	size   int
	w, h   int
	base   uint32
	min    map[int]uint32
	have   map[int]bool
	bytes  int
	text   chan string
	cursor chan [2]int
}

func (x *extras) onInput(b []byte) {
	if len(b) >= 6 && b[0] == 0x81 {
		select {
		case x.cursor <- [2]int{int(binary.LittleEndian.Uint16(b[1:])), int(binary.LittleEndian.Uint16(b[3:]))}:
		default:
		}
	}
}

func (x *extras) onCtl(b []byte) {
	var m struct {
		T          string
		W, H, Size int
		G          uint32
		I          []int
		Text, Err  string
	}
	json.Unmarshal(b, &m)
	x.mu.Lock()
	defer x.mu.Unlock()
	switch m.T {
	case "tiles":
		x.w, x.h, x.size, x.base = m.W, m.H, m.Size, m.G
		x.img = image.NewRGBA(image.Rect(0, 0, m.W, m.H))
		x.min, x.have, x.bytes = map[int]uint32{}, map[int]bool{}, 0
	case "stale":
		for _, i := range m.I {
			x.min[i] = m.G
			delete(x.have, i)
		}
	case "ocr":
		if x.text != nil {
			select {
			case x.text <- m.Text + m.Err:
			default: // nobody is waiting for it
			}
		}
	}
}

func (x *extras) onTile(b []byte) {
	g, i := binary.LittleEndian.Uint32(b), int(binary.LittleEndian.Uint16(b[4:]))
	t, err := png.Decode(bytes.NewReader(b[6:]))
	x.mu.Lock()
	defer x.mu.Unlock()
	if err != nil || x.img == nil || g < x.base || g < x.min[i] {
		return
	}
	cols := (x.w + x.size - 1) / x.size
	at := image.Pt(i%cols*x.size, i/cols*x.size)
	draw.Draw(x.img, t.Bounds().Add(at), t, image.Point{}, draw.Src)
	x.have[i] = true
	x.bytes += len(b)
}

func shot() image.Image {
	exec.Command("powershell", "-NoProfile", "-Command", "Add-Type -AssemblyName System.Windows.Forms,System.Drawing; Add-Type -Namespace W -Name D -MemberDefinition '[DllImport(\"user32.dll\")] public static extern bool SetProcessDPIAware();'; $null=[W.D]::SetProcessDPIAware(); $b=[Windows.Forms.Screen]::PrimaryScreen.Bounds; $i=New-Object Drawing.Bitmap $b.Width,$b.Height; [Drawing.Graphics]::FromImage($i).CopyFromScreen(0,0,0,0,$i.Size); $i.Save(\"$pwd\\shot.png\")").Run()
	f, err := os.Open("shot.png")
	if err != nil {
		return nil
	}
	defer f.Close()
	i, _ := png.Decode(f)
	return i
}

func (x *extras) run(c *webrtc.DataChannel, check func(bool, string), say func(string, ...any)) {
	c.SendText(`{"cmd":"sharp","on":true}`)
	total, same, all, tiles := 0, 0, 0, 0
	// something may move on their screen just as the picture is taken, a window that opens after signing in
	for try := 0; try < 4 && (total == 0 || tiles < total*85/100); try++ {
		t0 := time.Now()
		for time.Since(t0) < 40*time.Second {
			time.Sleep(200 * time.Millisecond)
			x.mu.Lock()
			if x.size > 0 {
				total = ((x.w + x.size - 1) / x.size) * ((x.h + x.size - 1) / x.size)
			}
			n := len(x.have)
			x.mu.Unlock()
			if total > 0 && n >= total*97/100 {
				break
			}
		}
		x.mu.Lock()
		say("exact pixels: %d of %d tiles, %dx%d, %d KB, in %.1f s", len(x.have), total, x.w, x.h, x.bytes/1024, time.Since(t0).Seconds())
		x.mu.Unlock()
		ref := shot()
		time.Sleep(1500 * time.Millisecond)
		x.mu.Lock()
		same, all, tiles = 0, 0, len(x.have)
		if ref != nil && x.img != nil {
			cols := (x.w + x.size - 1) / x.size
			for i := range x.have {
				for yy := i / cols * x.size; yy < min(x.h, (i/cols+1)*x.size); yy++ {
					for xx := i % cols * x.size; xx < min(x.w, (i%cols+1)*x.size); xx++ {
						all++
						if color.RGBAModel.Convert(ref.At(xx, yy)) == x.img.RGBAAt(xx, yy) {
							same++
						}
					}
				}
			}
		}
		if x.img != nil {
			if f, err := os.Create("exact.png"); err == nil {
				png.Encode(f, x.img)
				f.Close()
			}
		}
		x.mu.Unlock()
		say("still exact a moment later: %d of %d tiles", tiles, total)
	}
	say("MARK exact")
	say("compared with a screenshot taken on the PC: %d of %d pixels identical (%.3f%%)", same, all, 100*float64(same)/float64(max(all, 1)))
	check(total > 0 && tiles >= total*85/100, "exact pixels cover the still screen")
	check(all > 0 && float64(same) >= 0.99*float64(all), "and they match the PC's own screenshot")

	// pointer: 200 random pixels, each must land exactly there
	exact, got := 0, 0
	var lag []float64
	x.mu.Lock()
	W, H, inp := x.w, x.h, x.inp
	x.mu.Unlock()
	for k := 0; k < 200 && inp != nil && W > 0; k++ {
		px, py := rand.Intn(W), rand.Intn(H)
		nx, ny := (float64(px)+.5)/float64(W)*65535, (float64(py)+.5)/float64(H)*65535
		b := []byte{1, 0, 0, 0, 0}
		binary.LittleEndian.PutUint16(b[1:], uint16(nx))
		binary.LittleEndian.PutUint16(b[3:], uint16(ny))
		for len(x.cursor) > 0 {
			<-x.cursor
		}
		s := time.Now()
		inp.Send(b)
		dead := time.After(400 * time.Millisecond)
		last, hit := [2]int{-1, -1}, false
	wait:
		for {
			select {
			case p := <-x.cursor:
				last = [2]int{p[0] * W / 65536, p[1] * H / 65536}
				if last == [2]int{px, py} {
					hit = true
					break wait
				}
			case <-dead:
				break wait
			}
		}
		if last[0] >= 0 {
			got++
		}
		if hit {
			exact++
			lag = append(lag, float64(time.Since(s).Microseconds())/1000)
		} else if k < 40 {
			say("pointer: wanted %d,%d got %v", px, py, last)
		}
	}
	sort.Float64s(lag)
	if len(lag) > 0 {
		say("pointer: %d of 200 on the exact pixel, there and back in %.1f ms typical, %.1f ms at worst 5%%", exact, lag[len(lag)/2], lag[len(lag)*95/100])
	}
	check(exact >= 198, "the pointer lands on the exact pixel")

	x.mu.Lock()
	x.text = make(chan string, 1)
	x.mu.Unlock()
	t0 := time.Now()
	c.SendText(`{"cmd":"ocr","rect":[30000,20000,65535,65535]}`)
	select {
	case t := <-x.text:
		say("read text in %.1f s: %q", time.Since(t0).Seconds(), t)
		check(strings.Contains(strings.ToLower(t), "message number 8") && !strings.Contains(t, "CLIXML"), "copies text out of the picture")
	case <-time.After(40 * time.Second):
		check(false, "copies text out of the picture")
	}

	c.SendText(`{"cmd":"ink","id":7,"color":16711935,"pts":[6000,30000,9000,30000]}`)
	c.SendText(`{"cmd":"ink","id":7,"color":16711935,"pts":[14000,30000,20000,45000]}`)
	time.Sleep(700 * time.Millisecond)
	pink := func() (n int) {
		if i := shot(); i != nil {
			for y := i.Bounds().Min.Y; y < i.Bounds().Max.Y; y++ {
				for xx := i.Bounds().Min.X; xx < i.Bounds().Max.X; xx++ {
					if color.RGBAModel.Convert(i.At(xx, y)) == (color.RGBA{255, 0, 255, 255}) {
						n++
					}
				}
			}
		}
		return
	}
	on := pink()
	time.Sleep(8 * time.Second)
	off := pink()
	say("drawing: %d pixels while drawn, %d after it fades", on, off)
	check(on > 500, "drawing shows on the PC")
	check(off == 0, "and goes away by itself")
}

// usKey says which key, by its place on a US keyboard, types r and whether Shift is needed.
func usKey(r rune) (byte, bool) {
	const plain, shifted = "1234567890-=\x00\x00qwertyuiop[]\x00\x00asdfghjkl;'`\x00\\zxcvbnm,./", "!@#$%^&*()_+\x00\x00QWERTYUIOP{}\x00\x00ASDFGHJKL:\"~\x00|ZXCVBNM<>?"
	if i := strings.IndexRune(plain, r); i >= 0 {
		return byte(i + 2), false
	}
	return byte(strings.IndexRune(shifted, r) + 2), true
}
