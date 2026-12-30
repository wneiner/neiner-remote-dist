package main

import (
	"os"
	"runtime"
	"testing"
	"time"

	"neinerremote/native"
)

// The text beam turns the colors under it around. As a plain black line it can't be seen on a dark window, so it has to come
// with a white edge, whichever way the screen is read.
func TestRealTextBeam(t *testing.T) {
	if os.Getenv("REAL_WINDOWS") == "" {
		t.Skip("REAL_WINDOWS isn't set")
	}
	load, cp, set, all := user32.NewProc("LoadCursorW"), user32.NewProc("CopyIcon"), user32.NewProc("SetSystemCursor"), user32.NewProc("SystemParametersInfoW")
	beam, _, _ := load.Call(0, 32513)
	for _, id := range []uintptr{32512, 32513} { // whatever is under the pointer
		c, _, _ := cp.Call(beam)
		if r, _, e := set.Call(c, id); r == 0 {
			t.Fatal("SetSystemCursor:", e)
		}
	}
	defer all.Call(0x57, 0, 0, 0) // the usual ones back
	defer native.PlayMute(0)
	fin := make(chan bool)
	go func() {
		defer close(fin)
		runtime.LockOSThread()
		defer native.Close()
		for _, mute := range []int{0, 2} {
			native.Close()
			native.PlayMute(mute)
			open, black, white, size := false, 0, 0, ""
			for t0 := time.Now(); time.Since(t0) < 8*time.Second && (black == 0 || white == 0 || time.Since(t0) < 4*time.Second); {
				if !open {
					if _, err := native.Open(0, 30, 4000, 1920, 1080); err != nil {
						time.Sleep(100 * time.Millisecond)
						continue
					}
					open = true
				}
				(&Injector{}).send(mouseIn(1, 0, 0, mMove))
				if _, _, err := native.Frame(20); err != nil {
					open = false
				}
				c := native.GetCursor(true)
				black, white = 0, 0
				for i := 0; i+3 < len(c.RGBA); i += 4 {
					if c.RGBA[i+3] > 200 && c.RGBA[i] < 40 {
						black++
					} else if c.RGBA[i+3] > 200 && c.RGBA[i] > 215 {
						white++
					}
				}
				size = native.Status()
			}
			if t.Logf("mute %d: %d black dots, %d white ones; %s", mute, black, white, size); black < 10 || white < 10 {
				t.Errorf("the text beam can't be seen on every background")
			}
		}
	}()
	select {
	case <-fin:
	case <-time.After(60 * time.Second):
		t.Fatal("it hangs")
	}
}
