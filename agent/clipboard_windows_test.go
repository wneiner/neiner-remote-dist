package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"neinerremote/native"
)

func pshell(t *testing.T, script string) string {
	u := utf16.Encode([]rune("$ProgressPreference='SilentlyContinue';" + script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[i*2], b[i*2+1] = byte(c), byte(c>>8)
	}
	out, err := exec.Command("powershell", "-NoProfile", "-STA", "-OutputFormat", "Text", "-EncodedCommand", base64.StdEncoding.EncodeToString(b)).CombinedOutput()
	if err != nil {
		t.Logf("powershell: %v %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// offered is what is on the clipboard right now.
func offered() string {
	var l []string
	runtime.LockOSThread() // whoever opens the clipboard has to be the one who closes it
	defer runtime.UnlockOSThread()
	if !openClip(0) {
		return "can't open"
	}
	defer procCloseClipboard.Call()
	enum, name := user32.NewProc("EnumClipboardFormats"), user32.NewProc("GetClipboardFormatNameW")
	for f, _, _ := enum.Call(0); f != 0; f, _, _ = enum.Call(f) {
		var b [80]uint16
		n, _, _ := name.Call(f, uintptr(unsafe.Pointer(&b[0])), 80)
		l = append(l, fmt.Sprintf("%d %s", f, string(utf16.Decode(b[:n]))))
	}
	return strings.Join(l, ", ")
}

// The real clipboard of a real Windows. Only where that is meant: it overwrites what is on it.
func TestRealClipboard(t *testing.T) {
	if os.Getenv("REAL_WINDOWS") == "" {
		t.Skip("REAL_WINDOWS isn't set")
	}
	got := make(chan string, 20)
	var on atomic.Bool
	on.Store(true)
	defer func() { on.Store(false); time.Sleep(time.Second) }() // Windows can't take two that look at once in one program
	cb := NewClipboard(on.Load, func() bool { return true },
		func(s string, _ bool) { got <- "text " + s },
		func(b []byte, w, h int, _ bool) { got <- fmt.Sprintf("picture %dx%d", w, h) },
		func(l []string, _ bool) { got <- "files " + strings.Join(l, "|") })
	time.Sleep(time.Second)
	const forms = "Add-Type -AssemblyName System.Windows.Forms,System.Drawing;"
	dir := `C:\nr-clip` // not the usual one, that has a short name on these machines
	os.MkdirAll(dir, 0o755)
	defer os.RemoveAll(dir)
	os.WriteFile(dir+`\one.txt`, []byte("1"), 0o644)
	os.WriteFile(dir+`\zwei ß.txt`, []byte("2"), 0o644)
	for _, c := range []struct{ what, script, want string }{
		{"text", `Set-Clipboard 'hello'`, "text hello"},
		{"picture", forms + `[Windows.Forms.Clipboard]::SetImage((New-Object Drawing.Bitmap 32,20))`, "picture 32x20"},
		{"files, PowerShell's way", `Set-Clipboard -Path (Get-ChildItem '` + dir + `').FullName`, "files " + dir + `\one.txt|` + dir + `\zwei ß.txt`},
		{"files, Windows Forms' way", forms + `$l=New-Object Collections.Specialized.StringCollection; $null=$l.Add('` + dir + `\one.txt'); [Windows.Forms.Clipboard]::SetFileDropList($l)`, "files " + dir + `\one.txt`},
		{"files and a folder", forms + `$l=New-Object Collections.Specialized.StringCollection; $null='` + dir + `\one.txt','` + dir + `\zwei ß.txt','` + dir + `'|% {$l.Add($_)}; [Windows.Forms.Clipboard]::SetFileDropList($l); Start-Sleep 1`, "files " + dir + `\one.txt|` + dir + `\zwei ß.txt|` + dir},
		{"a password, Windows Forms' way", forms + `$d=New-Object Windows.Forms.DataObject; $d.SetData('ExcludeClipboardContentFromMonitorProcessing',[IO.MemoryStream]::new([byte[]](0,0,0,0))); $d.SetText('hunter2'); [Windows.Forms.Clipboard]::SetDataObject($d,$true)`, ""},
		{"text again", `Set-Clipboard 'after'`, "text after"},
	} {
		out := pshell(t, c.script)
		have := ""
		select {
		case have = <-got:
		case <-time.After(3 * time.Second):
		}
		t.Logf("%s: got %q, offered: %s %s", c.what, have, offered(), out)
		if have != c.want {
			t.Errorf("%s: got %q, want %q", c.what, have, c.want)
		}
	}
	// What comes from here must not make the next program that copies something wait for us.
	for i, how := range []func(){func() { cb.Set("ours") }, func() { cb.SetFiles([]string{dir + `\one.txt`}) }} {
		how()
		time.Sleep(500 * time.Millisecond)
		out := pshell(t, forms+`Set-Clipboard 'warm'; [Windows.Forms.Clipboard]::GetText()`) // loads everything
		how()
		time.Sleep(500 * time.Millisecond)
		out = pshell(t, forms+`$null=[Windows.Forms.Clipboard]::ContainsText(); $w=[Diagnostics.Stopwatch]::StartNew(); [Windows.Forms.Clipboard]::SetText('theirs'); $w.ElapsedMilliseconds`)
		ms, _ := strconv.Atoi(out)
		t.Logf("%d: copying after us took %s ms", i, out)
		if ms > 1000 || out == "" {
			t.Errorf("copying something after us takes %s ms", out)
		}
	}
}

// Caps Lock, asked after threads that have been used before got an outdated idea of it.
func TestRealLockKey(t *testing.T) {
	if os.Getenv("REAL_WINDOWS") == "" {
		t.Skip("REAL_WINDOWS isn't set")
	}
	state := user32.NewProc("GetKeyState")
	old := func() bool { // the way it was asked before
		ch := make(chan bool)
		go func() {
			runtime.LockOSThread()
			r, _, _ := state.Call(0x14)
			ch <- r&1 != 0
		}()
		return <-ch
	}
	press := func() {
		procSendInput.Call(2, uintptr(unsafe.Pointer(&[]rawInput{keyIn(0, 58, kScancode), keyIn(0, 58, kScancode|kUp)}[0])), unsafe.Sizeof(rawInput{}))
		time.Sleep(200 * time.Millisecond)
	}
	wrongOld := 0
	for i := 0; i < 20; i++ {
		var wg sync.WaitGroup
		for k := 0; k < 12; k++ { // threads that know the state of now
			wg.Add(1)
			go func() {
				defer wg.Done()
				runtime.LockOSThread()
				state.Call(0x14)
				time.Sleep(20 * time.Millisecond)
				runtime.UnlockOSThread()
			}()
		}
		wg.Wait()
		press()
		want := i%2 == 0
		if old() != want {
			wrongOld++
		}
		if got := native.KeyOn(0, 0x14); got != want {
			t.Errorf("round %d: Caps Lock is %v, read as %v", i, want, got)
		}
	}
	t.Logf("the old way was wrong %d times of 20", wrongOld)
}

func TestSeenCrossesThePipe(t *testing.T) {
	var b bytes.Buffer
	want := []clipSeen{{Seq: 7, Text: "x\u2028\"é\n"}, {Seq: 8, Files: []string{`C:\a b\ß.txt`}}, {Seq: 9}, {Seq: 4294967295, pic: []byte("\x89PNG")}}
	for _, s := range want {
		writeSeen(&b, s, s.pic)
	}
	for _, w := range want {
		s, err := readSeen(&b)
		if err != nil || s.Seq != w.Seq || s.Text != w.Text || strings.Join(s.Files, "|") != strings.Join(w.Files, "|") || string(s.pic) != string(w.pic) {
			t.Errorf("%+v came over as %+v %v", w, s, err)
		}
	}
	if _, err := readSeen(strings.NewReader("\xff\xff\xff\xff\x00\x00\x00\x00")); err == nil || err == io.EOF {
		t.Errorf("nonsense: %v", err)
	}
}

// What was there before anyone was watching, and what is copied twice.
func TestRealClipboardOldAndTwice(t *testing.T) {
	if os.Getenv("REAL_WINDOWS") == "" {
		t.Skip("REAL_WINDOWS isn't set")
	}
	const forms = "Add-Type -AssemblyName System.Windows.Forms,System.Drawing;"
	pic := forms + `$i=New-Object Drawing.Bitmap 40,30; [Windows.Forms.Clipboard]::SetImage($i); Start-Sleep -Milliseconds 700; [Windows.Forms.Clipboard]::SetImage($i)`
	got := make(chan string, 20)
	var on atomic.Bool
	defer on.Store(false)
	cb := NewClipboard(on.Load, func() bool { return true },
		func(s string, old bool) { got <- fmt.Sprint(s, " ", old) },
		func(_ []byte, w, h int, old bool) { got <- fmt.Sprint(w, "x", h, " ", old) },
		func(l []string, old bool) { got <- fmt.Sprint(l, " ", old) })
	time.Sleep(time.Second)
	all := func() (l []string) {
		for {
			select {
			case s := <-got:
				l = append(l, s)
			case <-time.After(2 * time.Second):
				return l
			}
		}
	}
	for _, c := range []struct {
		script string
		on     bool
		want   string
	}{
		{`Set-Clipboard 'early'`, false, "[]"},
		{``, true, "[early true]"},
		{`Set-Clipboard 'early'`, true, "[early false]"},
		{`Set-Clipboard 'early'`, true, "[]"},
		{pic, true, "[40x30 false]"},
		{`Set-Clipboard 'early'`, true, "[early false]"},
		{`Set-Clipboard 'gone'`, false, "[]"},
		{``, true, "[gone true]"},
	} {
		on.Store(c.on)
		cb.Look()
		if c.script != "" {
			time.Sleep(400 * time.Millisecond)
			pshell(t, c.script)
		}
		if l := fmt.Sprint(all()); l != c.want {
			t.Errorf("%q, watching %v: got %s, want %s", c.script, c.on, l, c.want)
		}
	}
}
