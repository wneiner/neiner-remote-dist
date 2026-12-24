package main

// Pictures and files on the clipboard, and the terminal, against the real Windows.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

const winforms = "Add-Type -AssemblyName System.Windows.Forms,System.Drawing;"

type richMsg struct {
	T     string
	ID    int64
	W, H  int
	Size  int64
	N     int
	Files []struct {
		Path, Name string
		Size       int64
	}
}

func (a *attack) richClip(ctl *webrtc.DataChannel, check func(bool, string), say func(string, ...any)) {
	for len(a.files) > 0 {
		<-a.files
	}
	for len(a.rich) > 0 {
		<-a.rich
	}
	put := func(name string, data []byte, n, of int, pic bool) fileMsg {
		a.send(map[string]any{"put": name, "size": len(data), "id": 900 + n, "clip": []int{n, of}, "pic": pic})
		for i := 0; i < len(data); i += 60000 {
			a.file.Send(data[i:min(i+60000, len(data))])
		}
		a.send(map[string]any{"end": true})
		f, _ := a.next(20 * time.Second)
		return f
	}
	a.mu.Lock()
	check(strings.Join(a.old, "|") == "from before", fmt.Sprintf("what was copied before the session is marked as old: %q", a.old))
	a.mu.Unlock()
	next := func() (m richMsg) {
		select {
		case m = <-a.rich:
		case <-time.After(6 * time.Second):
		}
		return m
	}
	// ---- to the PC
	img := image.NewNRGBA(image.Rect(0, 0, 640, 400))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7 / 3)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	img.Set(5, 7, color.NRGBA{10, 200, 30, 255})
	img.Set(6, 7, color.NRGBA{0, 0, 0, 0})
	var b bytes.Buffer
	png.Encode(&b, img)
	f := put("picture.png", b.Bytes(), 1, 1, true)
	out := ps(winforms + `$i=[Windows.Forms.Clipboard]::GetImage(); $p=$i.GetPixel(5,7); $q=$i.GetPixel(6,7); "$($i.Width)x$($i.Height) $($p.R),$($p.G),$($p.B) $($q.R),$($q.G),$($q.B) png=$([Windows.Forms.Clipboard]::GetDataObject().GetFormats() -contains 'PNG') files=$([Windows.Forms.Clipboard]::ContainsFileDropList())"`)
	check(f.PutOK != "" && out == "640x400 10,200,30 255,255,255 png=True files=False", "a picture lands on their clipboard, for old and new programs: "+out+f.Error)
	_, err := os.Stat(f.PutOK)
	check(os.IsNotExist(err), "and leaves no file behind")
	put("eins.txt", []byte("one"), 1, 2, false)
	f = put("Straße 2.txt", []byte("zwei"), 2, 2, false)
	out = ps(`$d='C:\nr-paste'; Remove-Item $d -Recurse -ErrorAction SilentlyContinue; $null=mkdir $d; $l=@(Get-Clipboard -Format FileDropList|% {$_}); $l|Copy-Item -Destination $d; ($l|% {Split-Path "$_" -Leaf}) -join '|'; (Get-ChildItem $d|sort Length|% {Get-Content $_.FullName}) -join '|'`)
	check(strings.Fields(strings.ReplaceAll(out, " ", "_"))[0] == "eins.txt|Straße_2.txt" && strings.HasSuffix(out, "one|zwei"), "files land there as if copied in Explorer: "+strings.ReplaceAll(out, "\r\n", " / ")+f.Error)
	f = put("junk.png", []byte("not a picture"), 1, 1, true)
	check(f.Error != "" && f.PutOK == "", "something that isn't a picture is refused: "+f.Error)
	f = put("late.txt", []byte("x"), 2, 2, false) // the second of two, and no first
	say("half a batch: %+v", f.PutOK+f.Error)

	// ---- from the PC
	ctl.SendText(`{"cmd":"clip2","on":true}`)
	time.Sleep(800 * time.Millisecond)
	for len(a.rich) > 0 {
		<-a.rich
	}
	ps(winforms + `$i=New-Object Drawing.Bitmap 321,123; $g=[Drawing.Graphics]::FromImage($i); $g.Clear([Drawing.Color]::FromArgb(12,34,56)); $i.SetPixel(3,2,[Drawing.Color]::Red); [Windows.Forms.Clipboard]::SetImage($i); Start-Sleep 1`)
	m := next()
	check(m.T == "clippic" && m.W == 321 && m.H == 123, fmt.Sprintf("a picture copied there is announced: %+v", m))
	fetch := func(id int64) (data []byte, e string) {
		a.send(map[string]any{"getpic": id, "id": 950})
		for {
			f, ok := a.next(15 * time.Second)
			switch {
			case !ok:
				return data, "no answer"
			case f.bin != nil:
				data = append(data, f.bin...)
			case f.Error != "":
				return data, f.Error
			case f.End:
				return data, ""
			}
		}
	}
	data, e := fetch(m.ID)
	got, derr := png.Decode(bytes.NewReader(data))
	check(e == "" && derr == nil && int64(len(data)) == m.Size && got.Bounds().Dx() == 321 && fmt.Sprint(got.At(3, 2)) == "{255 0 0 255}" && fmt.Sprint(got.At(4, 2)) == "{12 34 56 255}", fmt.Sprintf("and arrives pixel by pixel (%d bytes, %v %s)", len(data), derr, e))
	os.WriteFile(`C:\nr-paste\copied there.txt`, []byte("12345"), 0o644)
	out = ps(winforms + `$l=New-Object Collections.Specialized.StringCollection; $null='C:\nr-paste\copied there.txt','C:\nr-paste\eins.txt','C:\nr-paste'|% {$l.Add($_)}; [Windows.Forms.Clipboard]::SetFileDropList($l); Start-Sleep 1; "$($Error -join '; ') $([Windows.Forms.Clipboard]::GetDataObject().GetFormats($false) -join ',') $([Windows.Forms.Clipboard]::GetFileDropList() -join '|')"`)
	say("copied files: %s", out)
	m = next()
	check(m.T == "clipfiles" && m.N == 2 && len(m.Files) == 2 && m.Files[0].Path == `C:\nr-paste\copied there.txt` && m.Files[0].Size == 5, fmt.Sprintf("files copied there are named, folders left out: %+v", m))
	_, e = fetch(1)
	check(e != "", "a picture that is no longer there: "+e)
	for len(a.clip) > 0 {
		<-a.clip
	}
	ps(winforms + `$d=New-Object Windows.Forms.DataObject; $d.SetData('ExcludeClipboardContentFromMonitorProcessing',[IO.MemoryStream]::new([byte[]](0,0,0,0))); $d.SetText('hunter2'); [Windows.Forms.Clipboard]::SetDataObject($d,$true); Start-Sleep 1`)
	say("a private one offers: %s", ps(winforms+`[Windows.Forms.Clipboard]::GetDataObject().GetFormats($false) -join ', '`))
	select {
	case s := <-a.clip:
		check(false, "what a password manager copies stays there: "+s)
	case <-time.After(2500 * time.Millisecond):
		check(ps("Get-Clipboard") == "hunter2", "what a password manager copies stays there")
	}
	ps(`Set-Clipboard 'plain again'`)
	select {
	case s := <-a.clip:
		check(s == "plain again", "and ordinary text still comes over: "+s)
	case <-time.After(6 * time.Second):
		check(false, "and ordinary text still comes over")
	}
	left, _ := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp", "neiner-remote-paste", "*"))
	say("paste folders left: %d", len(left))
}

// shell is one terminal, seen from the viewer.
type shell struct {
	dc   *webrtc.DataChannel
	mu   sync.Mutex
	out  bytes.Buffer
	msgs []map[string]any
	n    int
}

func (s *shell) text() string { s.mu.Lock(); defer s.mu.Unlock(); return s.out.String() }

func (s *shell) msg(key string) (v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.msgs {
		if x, ok := m[key]; ok {
			v = x
		}
	}
	return v
}

func newShell(pc *webrtc.PeerConnection, first map[string]any) *shell {
	yes := true
	s := &shell{}
	s.dc, _ = pc.CreateDataChannel("term", &webrtc.DataChannelInit{Ordered: &yes})
	s.dc.OnMessage(func(m webrtc.DataChannelMessage) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if m.IsString {
			var v map[string]any
			json.Unmarshal(m.Data, &v)
			s.msgs = append(s.msgs, v)
			return
		}
		s.n += len(m.Data)
		s.out.Write(m.Data)
	})
	s.dc.OnOpen(func() { b, _ := json.Marshal(first); s.dc.SendText(string(b)) })
	return s
}

func (s *shell) say(v any)    { b, _ := json.Marshal(v); s.dc.SendText(string(b)) }
func (s *shell) typ(t string) { s.dc.Send([]byte(t)) }
func (s *shell) sees(t string, d time.Duration) bool {
	return holds(d, func() bool { return strings.Contains(s.text(), t) })
}

func terminals(pc *webrtc.PeerConnection, check func(bool, string), say func(string, ...any)) {
	open := func(as, sh string) map[string]any {
		return map[string]any{"open": map[string]any{"as": as, "shell": sh, "cols": 100, "rows": 30}}
	}
	t0 := time.Now()
	s := newShell(pc, open("admin", "ps"))
	check(s.sees("PS C:\\", 25*time.Second), fmt.Sprintf("a terminal opens, with a prompt after %v: %v %q", time.Since(t0).Round(time.Millisecond), s.msg("err"), tail(s.text(), 200)))
	say("runs as %v (%v), could run as %v", s.msg("as"), s.msg("who"), s.msg("can"))
	s.typ("whoami; (whoami /groups) -match 'S-1-16-' -replace '.*(S-1-16-\\d+).*','L=$1'; $Host.UI.RawUI.WindowSize.Width; [string][char]0x20ac+'uro '+(6*7)\r")
	ok := s.sees("€uro 42", 20*time.Second)
	check(ok && strings.Contains(s.text(), "L=S-1-16-12288") && !strings.Contains(strings.ToLower(s.text()), `nt authority\system`), "as the person signed in, with full rights, and no letter gets lost: "+tail(s.text(), 260))
	check(strings.Contains(s.text(), "\n100") || strings.Contains(s.text(), "100\r"), "at the size it is looked at")
	s.say(map[string]any{"size": []int{77, 20}})
	time.Sleep(500 * time.Millisecond)
	s.typ("'w='+$Host.UI.RawUI.WindowSize.Width\r")
	check(s.sees("w=77", 8*time.Second), "and follows when that changes")
	s.typ("ping -t 127.0.0.1\r")
	check(s.sees("127.0.0.1:", 8*time.Second), "a program that never ends")
	s.typ("\x03")
	time.Sleep(700 * time.Millisecond)
	s.typ("'still '+'here'\r")
	check(s.sees("still here", 8*time.Second), "stops at Ctrl+C")

	// ---- a lot of text: everything arrives, and quickly
	s.mu.Lock()
	s.n = 0
	s.mu.Unlock()
	t0 = time.Now()
	s.typ("cmd /c 'for /L %i in (1,1,20000) do @echo line %i of a long list that goes on and on'; 'the '+'end'\r")
	ok = s.sees("the end", 90*time.Second)
	check(ok && strings.Contains(s.text(), "line 20000 of"), fmt.Sprintf("20,000 lines, %d KB in %v", s.n/1024, time.Since(t0).Round(100*time.Millisecond)))

	// ---- the connection breaks, the work goes on
	id, _ := s.msg("id").(string)
	s.typ("Clear-Host; 'before '+'it'; Start-Sleep 4; 'mean'+'while'; $pid\r")
	s.sees("before it", 8*time.Second)
	s.dc.Close()
	time.Sleep(6 * time.Second)
	s2 := newShell(pc, map[string]any{"attach": id, "cols": 90, "rows": 25})
	check(s2.sees("meanwhile", 10*time.Second) && s2.sees("before it", time.Second), fmt.Sprintf("back after a break: it went on, and everything is there (%v)", s2.msg("err")))
	s2.typ("'still '+'the same '+$pid; exit 7\r")
	check(holds(10*time.Second, func() bool { return s2.msg("exit") != nil }) && fmt.Sprint(s2.msg("exit")) == "7", fmt.Sprintf("the end is reported, with its code (%v)", s2.msg("exit")))
	s3 := newShell(pc, map[string]any{"attach": id})
	check(holds(8*time.Second, func() bool { return s3.msg("err") != nil }) && s3.msg("over") == true, fmt.Sprintf("one that has ended can't be opened again: %v", s3.msg("err")))
	s3.dc.Close()

	// ---- the other ways to run it
	s = newShell(pc, open("system", "cmd"))
	s.sees(">", 10*time.Second)
	s.typ("whoami\r")
	check(s.sees(`nt authority\system`, 10*time.Second), "as SYSTEM, in the Command Prompt: "+tail(s.text(), 160))
	s.typ("start /b ping -n 300 127.0.0.1 > nul\r")
	time.Sleep(time.Second)
	s.say(map[string]any{"kill": true})
	check(holds(10*time.Second, func() bool { return s.msg("exit") != nil }), "it can be ended from here")
	check(holds(12*time.Second, func() bool {
		return ps(`@(Get-CimInstance Win32_Process -Filter "name='ping.exe'"|? CommandLine -match '-n 300').Count`) == "0"
	}), "with what it had running")
	s = newShell(pc, open("nonsense", "nonsense"))
	check(s.sees("PS C:\\", 20*time.Second), "a request that makes no sense gets an ordinary one")
	for i := 0; i < 3000; i++ {
		s.dc.Send([]byte{byte(i), byte(i * 7), 0xff, 27})
	}
	s.dc.SendText("{")
	s.dc.SendText(`{"size":[-5,99999999]}`)
	s.dc.SendText(`{"open":{"as":"admin"}}`)
	time.Sleep(time.Second)
	s.dc.Send([]byte("\x03"))
	s.say(map[string]any{"kill": true})
	holds(10*time.Second, func() bool { return s.msg("exit") != nil })
	var many []*shell
	refused := 0
	for i := 0; i < 10; i++ {
		many = append(many, newShell(pc, open("system", "cmd")))
	}
	time.Sleep(6 * time.Second)
	for _, m := range many {
		if e := m.msg("err"); e != nil {
			refused++
			say("refused: %v", e)
		}
		m.say(map[string]any{"kill": true})
	}
	check(refused == 2, fmt.Sprintf("eight at a time and no more (%d of 10 refused)", refused))
	other, _ := pc.CreateDataChannel("shell", nil)
	check(holds(8*time.Second, func() bool { return other.ReadyState() == webrtc.DataChannelStateClosed }), "nothing else can be opened from here: "+other.ReadyState().String())
	check(holds(20*time.Second, func() bool {
		return ps(`@(Get-CimInstance Win32_Process -Filter "name='cmd.exe'"|? {(Get-CimInstance Win32_Process -Filter "ProcessId=$($_.ParentProcessId)").Name -eq 'neiner-remote.exe'}).Count`) == "0"
	}), "and none is left behind")
}

func holds(d time.Duration, f func() bool) bool {
	for end := time.Now().Add(d); ; time.Sleep(100 * time.Millisecond) {
		if f() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func tail(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	return s[max(0, len(s)-n):]
}
