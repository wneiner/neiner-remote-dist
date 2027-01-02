package main

// The hostile half of the end-to-end test: junk on every channel, awkward file names, folders
// and texts too big for one message, transfers cut off halfway, and a flood of input. After each
// of these the PC must still be fine and the good requests must still work.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/pion/webrtc/v4"
)

type fileMsg struct {
	Ls, Parent, Error, Name string
	Meta                    *string
	PutOK                   string `json:"put_ok"`
	Size, ID                int64
	End, More               bool
	Entries                 []struct {
		Name string
		Dir  bool
		Size int64
	}
	bin  []byte
	size int
}

type attack struct {
	mu      sync.Mutex
	file    *webrtc.DataChannel
	files   chan fileMsg
	clip    chan string
	old     []string // copied before anyone was watching
	rich    chan richMsg
	clipBuf strings.Builder
	clipMax int
	blocked bool

	watching int
	target   float64
	infos    int
	shape    map[string]any
	known    map[string]map[string]any
	named    int
	shapes   string // every size seen
}

func newAttack() *attack {
	return &attack{files: make(chan fileMsg, 100000), clip: make(chan string, 16), rich: make(chan richMsg, 64)}
}

func (a *attack) onFile(m webrtc.DataChannelMessage) {
	var f fileMsg
	if m.IsString {
		json.Unmarshal(m.Data, &f)
	} else {
		f.bin = append([]byte(nil), m.Data...)
	}
	f.size = len(m.Data)
	a.files <- f
}

func (a *attack) onCtl(b []byte) {
	var m struct {
		T, Text       string
		More, Blocked bool
		Old           bool
		Viewers       int
	}
	json.Unmarshal(b, &m)
	a.mu.Lock()
	defer a.mu.Unlock()
	switch m.T {
	case "info":
		a.blocked, a.watching = m.Blocked, m.Viewers
		a.infos++
	case "shape":
		var sh map[string]any
		json.Unmarshal(b, &sh)
		id, _ := sh["id"].(string)
		if a.known == nil {
			a.known = map[string]map[string]any{}
		}
		if sh["w"] == nil { // one from before, only named
			a.named++
			sh = a.known[id]
		}
		a.known[id], a.shape = sh, sh
		a.shapes += fmt.Sprintf(" %vx%v", a.shape["w"], a.shape["h"])
	case "clippic", "clipfiles":
		var r richMsg
		json.Unmarshal(b, &r)
		a.rich <- r
	case "hstats":
		var h struct{ Target float64 }
		json.Unmarshal(b, &h)
		a.target = h.Target
	case "clip":
		a.clipMax = max(a.clipMax, len(b))
		a.clipBuf.WriteString(m.Text)
		if !m.More {
			a.clip <- a.clipBuf.String()
			if m.Old {
				a.old = append(a.old, a.clipBuf.String())
			}
			a.clipBuf.Reset()
		}
	}
}

func (a *attack) isBlocked() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.blocked }

func (a *attack) viewers() int { a.mu.Lock(); defer a.mu.Unlock(); return a.watching }

// second is another viewer in a process of its own: it watches for a moment and then dies.
func second() {
	sid = "e2e-second"
	pc, _ := webrtc.NewPeerConnection(webrtc.Configuration{})
	var frames, key atomic.Int64
	pc.OnDataChannel(func(d *webrtc.DataChannel) {
		d.OnMessage(func(m webrtc.DataChannelMessage) {
			if d.Label() == "vstream" && len(m.Data) > 16 && m.Data[2] == 0 && m.Data[3] == 0 { // the first part of a picture
				frames.Add(1)
				key.Add(int64(m.Data[1] & 1))
			}
		})
	})
	post("/t/host", map[string]any{"t": "connect", "sid": sid, "opts": map[string]any{"fps": 30, "kbps": 4000, "maxw": 1280, "maxh": 1280, "vmode": "wc"}})
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && (frames.Load() < 30 || key.Load() == 0); time.Sleep(200 * time.Millisecond) {
		r, err := http.Get(server + "/t/client?" + sid)
		if err != nil {
			continue
		}
		var msgs []struct{ Type, SDP string }
		json.NewDecoder(r.Body).Decode(&msgs)
		r.Body.Close()
		for _, m := range msgs {
			if m.Type != "offer" {
				continue
			}
			pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: m.SDP})
			ans, _ := pc.CreateAnswer(nil)
			done := webrtc.GatheringCompletePromise(pc)
			pc.SetLocalDescription(ans)
			select {
			case <-done:
			case <-time.After(3 * time.Second):
			}
			post("/t/host", map[string]any{"t": "signal", "sid": sid, "data": map[string]any{"type": "answer", "sdp": pc.LocalDescription().SDP}})
		}
	}
	fmt.Printf("%d frames, %d of them whole pictures", frames.Load(), key.Load())
	if frames.Load() < 30 || key.Load() == 0 {
		os.Exit(1)
	}
	os.Exit(0) // no goodbye
}

func (a *attack) next(d time.Duration) (fileMsg, bool) {
	select {
	case f := <-a.files:
		return f, true
	case <-time.After(d):
		return fileMsg{}, false
	}
}

func (a *attack) send(v any) { b, _ := json.Marshal(v); a.file.SendText(string(b)) }

// put uploads data and returns the PC's answer.
func (a *attack) put(name, dir string, data []byte, size int, id int) fileMsg {
	a.send(map[string]any{"put": name, "dir": dir, "size": size, "id": id})
	for i := 0; i < len(data); i += 60000 {
		a.file.Send(data[i:min(i+60000, len(data))])
	}
	a.send(map[string]any{"end": true})
	f, _ := a.next(20 * time.Second)
	return f
}

// get downloads path; id tells its answers from an earlier one's.
func (a *attack) get(path string, id int64) (data []byte, errText string) {
	a.send(map[string]any{"get": path, "id": id})
	mine := false
	for {
		f, ok := a.next(20 * time.Second)
		switch {
		case !ok:
			return data, "no answer"
		case f.bin != nil:
			if mine {
				data = append(data, f.bin...)
			}
		case f.ID != id:
		case f.Meta != nil:
			mine = true
		case f.Error != "":
			return data, f.Error
		case f.End:
			return data, ""
		}
	}
}

func (a *attack) list(p string) (names int, msgs, biggest int, errText string) {
	a.send(map[string]any{"ls": p})
	for {
		f, ok := a.next(30 * time.Second)
		if !ok {
			return names, msgs, biggest, "no answer"
		}
		if f.Ls == "" {
			continue
		}
		msgs++
		names += len(f.Entries)
		biggest = max(biggest, f.size)
		if !f.More {
			return names, msgs, biggest, f.Error
		}
	}
}

func ps(script string) string {
	u := utf16.Encode([]rune("$ProgressPreference='SilentlyContinue';[Console]::OutputEncoding=[Text.Encoding]::UTF8;" + script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[i*2], b[i*2+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell", "-NoProfile", "-STA", "-OutputFormat", "Text", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "PSMODULEPATH=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	out, _ := cmd.Output()
	return strings.TrimRight(string(out), "\r\n")
}

var (
	user32  = syscall.NewLazyDLL("user32.dll")
	keyDown = user32.NewProc("GetAsyncKeyState")
)

func (a *attack) run(ctl, keys, inp *webrtc.DataChannel, frames func() int64, desk func() string, key func(byte), check func(bool, string), say func(string, ...any)) {
	wait := func(d time.Duration, f func() bool) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if f() {
				return true
			}
		}
		return false
	}
	alive := func(after string) {
		a.mu.Lock()
		n := a.infos
		a.mu.Unlock()
		f := frames()
		ctl.SendText(`{"cmd":"settings","fps":30,"kbps":4000,"maxw":1280,"maxh":1280,"vmode":"wc"}`)
		ctl.SendText(`{"cmd":"keyframe"}`)
		check(wait(15*time.Second, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.infos > n && frames() > f+3 }), "still answers and still sends pictures after "+after)
	}

	// ---- junk
	for _, s := range []string{"", "{", "null", "[]", "5", `"x"`, `{"cmd":5}`, `{"cmd":"nope"}`, `{"cmd":"clip"}`, `{"cmd":"clip","text":5}`, `{"cmd":"ink"}`, `{"cmd":"ink","id":1,"pts":[1]}`,
		`{"cmd":"ink","id":-9,"color":4294967295,"pts":[-5,99999999,1e3,5,7]}`, `{"cmd":"ink","id":1e300,"pts":[1,2]}`, `{"cmd":"ocr"}`, `{"cmd":"ocr","rect":[1,2]}`, `{"cmd":"ocr","rect":[99999,-5,0,0]}`, `{"cmd":"getlog","which":"..\\..\\Windows\\win"}`,
		`{"cmd":"settings","fps":-1,"kbps":-1,"maxw":-1,"maxh":-1,"monitor":-1}`, `{"cmd":"settings","fps":100000,"kbps":2000000000,"maxw":1,"maxh":1,"monitor":99,"perf":"zz","vmode":"zz"}`, `{"cmd":"settings","maxw":2147483647,"maxh":2147483647}`, `{"cmd":"block"}`, `{"cmd":"rec"}`, `{"cmd":"sharp"}`, `{"cmd":"ping"}`} {
		ctl.SendText(s)
	}
	ctl.Send([]byte{0, 1, 2, 255})
	for _, b := range [][]byte{{}, {0}, {1}, {1, 2}, {2, 1}, {3}, {3, 9, 1, 0}, {3, 255, 1, 1, 0}, {3, 0, 1, 1}, {4}, {4, 1, 1}, {5}, {5, 1}, {6}, {6, 0xff, 0xfe, 0xc0}, {8}, {99, 1, 2, 3}, {255}} {
		keys.Send(b)
		inp.Send(b)
	}
	keys.SendText("x")
	keys.Send([]byte{7}) // let go of everything
	for _, s := range []string{"", "{", "null", "5", `{"put":""}`, `{"end":true}`, `{"cancel":true}`, `{"cancel":true}`, `{"get":""}`, `{"ls":5}`, `{"size":-1}`} {
		a.file.SendText(s)
	}
	a.file.Send(make([]byte, 50000))
	alive("junk on every channel")

	// ---- folders
	big := `C:\nr-big`
	os.MkdirAll(big, 0o755)
	for i := 0; i < 3000; i++ {
		os.WriteFile(filepath.Join(big, fmt.Sprintf("a rather long file name so it adds up %04d.txt", i)), nil, 0o644)
	}
	for len(a.files) > 0 {
		<-a.files
	}
	n, m, mx, e := a.list(big)
	say("3,000 files listed as %d in %d messages, the biggest %d bytes %s", n, m, mx, e)
	check(n == 3000 && e == "" && mx < 65000, "lists a folder with 3,000 files")
	n, m, mx, e = a.list(`C:\Windows\System32`)
	say("System32: %d in %d messages %s", n, m, e)
	check(n > 1000 && e == "", "lists System32")
	_, _, _, e = a.list(`C:\does\not\exist`)
	check(e != "" && e != "no answer", "a folder that isn't there: says so")
	n, _, _, e = a.list("drives")
	check(n > 0 && e == "", "lists the drives")
	// a network folder that is out of reach: the rest goes on, and its late answer doesn't replace a newer one
	a.send(map[string]any{"ls": `\\10.255.255.1\gone`})
	time.Sleep(300 * time.Millisecond)
	t1 := time.Now()
	a.send(map[string]any{"ls": `C:\Windows`})
	late := ""
	for {
		f, ok := a.next(25 * time.Second)
		if !ok {
			break
		}
		if f.Ls != "" && late == "" {
			say("C:\\Windows came after %v, with %s", time.Since(t1).Round(time.Millisecond), f.Ls)
			check(f.Ls == `C:\Windows` && time.Since(t1) < 3*time.Second, "a network folder that is gone doesn't hold up the next one")
			late = "none"
		} else if f.Ls != "" && !f.More && f.Ls != `C:\Windows` {
			late = f.Ls
		}
	}
	check(late == "none", "and its late answer stays away "+late)

	// ---- uploads
	dir := `C:\nr-up`
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	data := make([]byte, 200000)
	rand.Read(data)
	bad := ""
	for i, t := range [][2]string{{"plain.bin", "plain.bin"}, {"plain.bin", "plain (1).bin"}, {"NUL", "_NUL"}, {"con.txt", "_con.txt"}, {"dots. . .", "dots"}, {`..\..\Windows\evil.txt`, "evil.txt"}, {"12:30 a?*.txt", "12_30 a__.txt"},
		{"\U0001F600 é ж.txt", "\U0001F600 é ж.txt"}, {strings.Repeat("n", 300) + ".txt", strings.Repeat("n", 176) + ".txt"}} {
		r := a.put(t[0], dir, data, len(data), 100+i)
		got, _ := os.ReadFile(filepath.Join(dir, t[1]))
		if r.Name != t[1] || r.ID != int64(100+i) || string(got) != string(data) {
			bad += fmt.Sprintf(" [%.20q -> %q %s, %d bytes on disk]", t[0], r.Name, r.Error, len(got))
		}
	}
	check(bad == "", "nine awkward file names all arrive whole"+bad)
	r := a.put("empty.txt", dir, nil, 0, 120)
	check(r.PutOK != "", "an empty file arrives "+r.Error)
	r = a.put("short.bin", dir, data[:1000], 5000, 121)
	_, serr := os.Stat(dir + `\short.bin`)
	check(r.Error != "" && os.IsNotExist(serr), "a file cut short is not kept")
	r = a.put("x.txt", `Q:\nope`, data, len(data), 122)
	check(r.Error != "", "an impossible folder: says so")
	a.send(map[string]any{"put": "half.bin", "dir": dir, "size": 1 << 30, "id": 123})
	a.file.Send(data[:60000])
	a.send(map[string]any{"cancel": true})
	time.Sleep(700 * time.Millisecond)
	_, serr = os.Stat(dir + `\half.bin`)
	check(os.IsNotExist(serr), "a cancelled upload leaves nothing behind")

	// ---- downloads
	for len(a.files) > 0 {
		<-a.files
	}
	src := make([]byte, 30<<20)
	rand.Read(src)
	os.WriteFile(dir+`\down.bin`, src, 0o644)
	got, e := a.get(dir+`\down.bin`, 200)
	check(e == "" && sha256.Sum256(got) == sha256.Sum256(src), "30 MB down, byte for byte "+e)
	bad = ""
	for i := int64(0); i < 5; i++ { // cancelled, and the next one asked for in the same breath
		a.send(map[string]any{"get": dir + `\down.bin`, "id": 300 + i})
		time.Sleep(time.Duration(i*15) * time.Millisecond)
		a.send(map[string]any{"cancel": true})
		small, e := a.get(dir+`\plain.bin`, 400+i)
		if e != "" || !strings.HasSuffix(string(small), string(data)) {
			bad += fmt.Sprintf(" [%d: %q, %d bytes]", i, e, len(small))
		}
	}
	check(bad == "", "cancel, then the next download right away"+bad)
	_, e = a.get(`C:\nr-up`, 500)
	check(strings.Contains(e, "folder"), "downloading a folder: says so")
	_, e = a.get(`C:\nope.txt`, 501)
	check(e != "" && e != "no answer", "downloading nothing: says so")

	h, herr := syscall.CreateFile(syscall.StringToUTF16Ptr(dir+`\down.bin`), syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	_, e = a.get(dir+`\down.bin`, 502)
	check(herr == nil && strings.Contains(e, "open in another program"), "a file somebody has open: says so")
	syscall.CloseHandle(h)
	if _, err := os.Stat(`V:\`); err == nil { // a tiny disk made for this test
		r = a.put("toobig.bin", `V:\`, src, len(src), 503)
		_, serr = os.Stat(`V:\toobig.bin`)
		check(strings.Contains(r.Error, "full") && os.IsNotExist(serr), "their disk is full: says so and cleans up: "+r.Error)
		for len(a.files) > 0 {
			<-a.files
		}
		r = a.put("fits.bin", `V:\`, data, len(data), 504)
		check(r.PutOK != "", "and a file that fits still arrives "+r.Error)
	} else {
		say("no small disk to fill up: %v", err)
	}

	aim := 0.0
	wait(15*time.Second, func() bool { a.mu.Lock(); defer a.mu.Unlock(); aim = a.target; return aim > 3500 }) // files went over the same line just now; this viewer allows 4000
	check(aim > 3500, fmt.Sprintf("on a perfect line it doesn't slow itself down: %.0f kbps", aim))

	// ---- somebody else connects too, then disappears without a word
	moving := exec.Command("powershell", "-NoProfile", "-STA", "-Command", `Add-Type -AssemblyName System.Windows.Forms; $f=New-Object Windows.Forms.Form; $f.TopMost=$true; $f.Text='moving'; $l=New-Object Windows.Forms.Label; $l.Dock='Fill'; $l.Font=New-Object Drawing.Font('Consolas',40); $f.Controls.Add($l); $k=0; $t=New-Object Windows.Forms.Timer; $t.Interval=100; $t.add_Tick({$script:k++; $l.Text="$k"}); $f.add_Shown({$t.Start()}); [Windows.Forms.Application]::Run($f)`)
	merr := moving.Start() // both count pictures, and a screen on which nothing happens has none
	moves := frames()
	wait(20*time.Second, func() bool { return frames() > moves+10 })
	f0 := frames()
	out, serr := exec.Command(os.Args[0], server, "second").CombinedOutput()
	if merr == nil {
		moving.Process.Kill()
		moving.Wait()
	}
	say("second viewer: %s", strings.TrimSpace(string(out)))
	check(serr == nil, "a second viewer gets its own picture")
	check(frames() > f0+20, "and the first one's goes on")
	check(wait(5*time.Second, func() bool { return a.viewers() == 2 }), "the PC counts two")
	t0 := time.Now()
	check(wait(40*time.Second, func() bool { return a.viewers() == 1 }), "and notices when one vanishes")
	say("noticed after %.0f s", time.Since(t0).Seconds())

	// ---- clipboard
	long := strings.Repeat("Zeile é 😀 0123456789\r\n", 12000)
	os.WriteFile(`C:\nr-clip.txt`, []byte(long), 0o644)
	for len(a.clip) > 0 {
		<-a.clip
	}
	ps(`Add-Type -AssemblyName System.Windows.Forms; [Windows.Forms.Clipboard]::SetText([IO.File]::ReadAllText('C:\nr-clip.txt',[Text.Encoding]::UTF8))`)
	select {
	case t := <-a.clip:
		say("clipboard: %d bytes, biggest message %d", len(t), a.clipMax)
		check(t == long && a.clipMax < 65000, "264,000 copied characters come over whole")
	case <-time.After(10 * time.Second):
		check(false, "264,000 copied characters come over whole (nothing came)")
	}
	back := strings.Repeat("back ж 😀\t", 20000)
	rs := []rune(back)
	for i := 0; i < len(rs); i += 9000 {
		b, _ := json.Marshal(map[string]any{"cmd": "clip", "text": string(rs[i:min(i+9000, len(rs))]), "more": i+9000 < len(rs)})
		ctl.SendText(string(b))
	}
	time.Sleep(1500 * time.Millisecond)
	ps(`Add-Type -AssemblyName System.Windows.Forms; [IO.File]::WriteAllText('C:\nr-clip2.txt',[Windows.Forms.Clipboard]::GetText())`)
	b2, _ := os.ReadFile(`C:\nr-clip2.txt`)
	check(string(b2) == back, fmt.Sprintf("180,000 characters land on their clipboard whole (%d of %d bytes)", len(b2), len(back)))
	a.richClip(ctl, check, say)

	// ---- keys in a flood of mouse moves
	stop := make(chan struct{})
	go func() {
		for i := uint16(0); ; i++ {
			select {
			case <-stop:
				return
			default:
				inp.Send([]byte{1, byte(i), byte(i >> 8), byte(i), byte(i >> 8)})
			}
		}
	}()
	for i := 0; i < 200; i++ {
		keys.Send([]byte{5, 1, 42, 0})
		keys.Send([]byte{5, 0, 42, 0})
	}
	close(stop)
	time.Sleep(2 * time.Second)
	st, _, _ := keyDown.Call(0x10)
	check(st&0x8000 == 0, "Shift isn't stuck after 200 presses in a flood of mouse moves")

	// ---- an enlarged pointer, as some people set it to find it again
	big2 := exec.Command("powershell", "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-File", `C:\bigptr.ps1`)
	os.WriteFile(`C:\bigptr.ps1`, []byte(`Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $b=New-Object Drawing.Bitmap 240,240; $g=[Drawing.Graphics]::FromImage($b); $g.Clear([Drawing.Color]::Red); $g.FillEllipse([Drawing.Brushes]::Lime,20,20,200,200); $f=New-Object Windows.Forms.Form; $f.TopMost=$true; $f.StartPosition='Manual'; $f.Location='100,100'; $f.Size='600,500'; Add-Type 'using System;using System.Runtime.InteropServices;public class K{[StructLayout(LayoutKind.Sequential)]struct I{public bool icon;public int x,y;public IntPtr mask,color;}[DllImport("user32.dll")]static extern IntPtr CreateIconIndirect(ref I i);[DllImport("user32.dll")]public static extern IntPtr SetCursor(IntPtr h);[DllImport("gdi32.dll")]static extern IntPtr CreateBitmap(int w,int h,uint p,uint b,byte[] d);public static IntPtr Make(IntPtr c,int n){I i=new I();i.icon=false;i.x=i.y=5;i.color=c;i.mask=CreateBitmap(n,n,1,1,new byte[n*n/8]);return CreateIconIndirect(ref i);}}'; $cur=[K]::Make($b.GetHbitmap(),240); $t=New-Object Windows.Forms.Timer; $t.Interval=9000; $t.Add_Tick({$f.Close()}); $t.Start(); $f.Add_Shown({$f.Activate(); 'shown ' + $f.Bounds + ' cursor ' + $f.Cursor.Size | Out-Host}); $f.Add_MouseMove({if(!$script:m){$script:m=1; 'mouse over it, cursor ' + $cur | Out-Host}; $null=[K]::SetCursor($cur)}); $null=$f.ShowDialog()`), 0o644)
	var big2out bytes.Buffer
	big2.Stdout, big2.Stderr = &big2out, &big2out
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "PSMODULEPATH=") {
			big2.Env = append(big2.Env, e)
		}
	}
	big2.Start()
	ok := wait(8*time.Second, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		w, _ := a.shape["w"].(float64)
		inp.Send([]byte{1, byte(rand.Intn(255)), 100, byte(rand.Intn(255)), 110})
		return w > 110
	})
	a.mu.Lock()
	say("big pointer: arrived=%v %vx%v png=%v, sizes seen:%s", ok, a.shape["w"], a.shape["h"], a.shape["png"] != nil, a.shapes[max(0, len(a.shapes)-30):])
	pb, _ := base64.StdEncoding.DecodeString(fmt.Sprint(a.shape["png"]))
	pic, perr := png.Decode(bytes.NewReader(pb))
	a.mu.Unlock()
	if !ok { // this machine shrinks every pointer to 32 pixels, so there is nothing to look at
		say("no big pointer on this machine")
	} else {
		check(perr == nil && pic.Bounds().Dx() == 240 && fmt.Sprint(pic.At(120, 120)) == "{0 255 0 255}", fmt.Sprintf("a pointer of 240 pixels comes over right (%v)", perr))
	}
	big2.Wait()
	say("the window with the big pointer: %s", strings.Join(strings.Fields(big2out.String()), " "))

	// ---- blocking their mouse and keyboard
	ctl.SendText(`{"cmd":"block","on":true}`)
	check(wait(5*time.Second, a.isBlocked), "their mouse and keyboard can be blocked")
	time.Sleep(3 * time.Second)
	check(a.isBlocked(), "and stay blocked")
	ctl.SendText(`{"cmd":"cad"}`)
	if wait(10*time.Second, func() bool { return desk() == "Winlogon" }) {
		time.Sleep(time.Second)
		key(1) // Escape
		check(wait(10*time.Second, func() bool { return desk() == "Default" }), "Ctrl+Alt+Del screen opens and closes")
		time.Sleep(2 * time.Second)
		check(a.isBlocked(), "still blocked after our own Ctrl+Alt+Del")
	} else {
		check(false, "Ctrl+Alt+Del screen opens")
	}
	ctl.SendText(`{"cmd":"block","on":false}`)
	check(wait(5*time.Second, func() bool { return !a.isBlocked() }), "and can be given back")
	alive("all of that")
}
