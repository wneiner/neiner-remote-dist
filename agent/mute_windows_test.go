package main

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"neinerremote/native"
)

// A PC whose monitor is off: the fast way to capture works without an error and delivers nothing. The picture has to come
// anyway, from the other way, and the fast way has to be taken again once it delivers.
func TestRealMuteScreen(t *testing.T) {
	if os.Getenv("REAL_WINDOWS") == "" {
		t.Skip("REAL_WINDOWS isn't set")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread() // never unlocked, see videoLoop
		defer native.Close()
		open := false
		run := func(d time.Duration, enough func(n int) bool) (n int, first time.Duration) {
			t0 := time.Now()
			for time.Since(t0) < d && !enough(n) {
				if !open {
					if _, err := native.Open(0, 30, 4000, 1920, 1080); err != nil {
						t.Logf("open: %v", err)
						if !errors.Is(err, native.ErrRetry) {
							return
						}
						time.Sleep(100 * time.Millisecond)
						continue
					}
					open = true
				}
				p, _, err := native.Frame(20)
				if err != nil {
					t.Logf("%5.1f s: %v", time.Since(t0).Seconds(), err)
					open = false
				} else if p != nil {
					if n++; n == 1 {
						first = time.Since(t0)
					}
				}
			}
			return
		}
		n, first := run(5*time.Second, func(n int) bool { return n > 3 })
		t.Logf("as it is: %d pictures, the first after %v: %s", n, first, native.Status())
		fast := strings.HasPrefix(native.Status(), "dxgi")
		if n == 0 {
			t.Error("no picture at all")
		}
		native.Close()
		open = false
		native.PlayMute(2)
		n, first = run(6*time.Second, func(n int) bool { return n > 10 })
		(&Injector{}).send(mouseIn(2, 0, 0, mMove)) // the keys of an earlier test may have put the pointer away
		run(400*time.Millisecond, func(int) bool { return false })
		t.Logf("monitor off: %d pictures, the first after %v: %s", n, first, native.Status())
		if n < 5 || first > 4*time.Second || !strings.HasPrefix(native.Status(), "gdi") {
			t.Error("the picture stays away")
		}
		if c := native.GetCursor(true); c.Serial == 0 || c.W < 8 || c.H < 8 || len(c.RGBA) != c.W*c.H*4 || c.Visible == 0 {
			t.Errorf("the pointer without the fast way: %dx%d, %d bytes, number %d, visible %d", c.W, c.H, len(c.RGBA), c.Serial, c.Visible)
		} else {
			n := 0
			for i := 3; i < len(c.RGBA); i += 4 {
				if c.RGBA[i] > 0 {
					n++
				}
			}
			if t.Logf("the pointer: %dx%d, tip at %d,%d, %d dots", c.W, c.H, c.HotX, c.HotY, n); n < 20 || n > c.W*c.H*9/10 {
				t.Error("that's no pointer")
			}
		}
		// only the text cursor blinks on a test machine: that needs no full speed, and a new viewer still gets one at once
		run(3*time.Second, func(int) bool { return false })
		if n, _ = run(4*time.Second, func(int) bool { return false }); n < 2 || n > 45 {
			t.Errorf("a screen where only the cursor blinks: %d pictures in 4 s, %s", n, native.Status())
		} else {
			t.Logf("only the cursor blinks: %d pictures in 4 s", n)
		}
		native.ForceKeyframe()
		if n, first = run(2*time.Second, func(n int) bool { return n > 0 }); n == 0 || first > 700*time.Millisecond {
			t.Errorf("a fresh picture on demand: %d after %v", n, first)
		}
		if !fast {
			t.Log("fast capture doesn't work on this machine anyway")
			return
		}
		run(40*time.Second, func(int) bool { return strings.HasPrefix(native.Status(), "dxgi") })
		if n, _ = run(5*time.Second, func(n int) bool { return n > 3 }); n == 0 || !strings.HasPrefix(native.Status(), "dxgi") {
			t.Errorf("it doesn't go back to the fast way: %d pictures, %s", n, native.Status())
		}
		t.Logf("monitor on again: %s", native.Status())
	}()
	select {
	case <-done:
	case <-time.After(90 * time.Second):
		t.Fatal("it hangs")
	}
}
