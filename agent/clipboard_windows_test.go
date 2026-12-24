package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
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
	if os.Getenv("REAL_CLIPBOARD") == "" {
		t.Skip("REAL_CLIPBOARD isn't set")
	}
	got := make(chan string, 20)
	NewClipboard(func() bool { return true }, func() bool { return true },
		func(s string) { got <- "text " + s },
		func(b []byte, w, h int) { got <- fmt.Sprintf("picture %dx%d", w, h) },
		func(l []string) { got <- "files " + strings.Join(l, "|") })
	time.Sleep(time.Second)
	const forms = "Add-Type -AssemblyName System.Windows.Forms,System.Drawing;"
	dir := t.TempDir()
	os.WriteFile(dir+`\one.txt`, []byte("1"), 0o644)
	os.WriteFile(dir+`\zwei ß.txt`, []byte("2"), 0o644)
	for _, c := range []struct{ what, script, want string }{
		{"text", `Set-Clipboard 'hello'`, "text hello"},
		{"picture", forms + `[Windows.Forms.Clipboard]::SetImage((New-Object Drawing.Bitmap 32,20))`, "picture 32x20"},
		{"files, PowerShell's way", `Set-Clipboard -Path (Get-ChildItem '` + dir + `').FullName`, "files " + dir + `\one.txt|` + dir + `\zwei ß.txt`},
		{"files, Windows Forms' way", forms + `$l=New-Object Collections.Specialized.StringCollection; $null=$l.Add('` + dir + `\one.txt'); [Windows.Forms.Clipboard]::SetFileDropList($l)`, "files " + dir + `\one.txt`},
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
}
