package main

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The desktop changes under the typing, as with a UAC prompt or the sign-in screen: no key may get lost or stay down.
func TestRealKeysAcrossDesktops(t *testing.T) {
	createDesktop, switchDesktop := user32.NewProc("CreateDesktopW"), user32.NewProc("SwitchDesktop")
	home, _, e := procOpenInputDesktop.Call(0, 0, 0x10000000)
	if home == 0 {
		t.Skip("no screen here:", e)
	}
	name, _ := windows.UTF16PtrFromString("NrTest")
	other, _, e := createDesktop.Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x10000000, 0)
	if other == 0 {
		t.Skip("no second desktop here:", e)
	}
	defer procCloseDesktop.Call(other)
	if r, _, e := switchDesktop.Call(other); r == 0 {
		t.Skip("can't switch here:", e)
	}
	stop, done := make(chan bool), make(chan int)
	go func() {
		n := 0
		for {
			select {
			case <-stop:
				switchDesktop.Call(home)
				done <- n
				return
			case <-time.After(23 * time.Millisecond):
				n++
				switchDesktop.Call([]uintptr{home, other}[n%2])
			}
		}
	}()
	in := &Injector{pressed: map[uint16]bool{}, buttons: map[byte]bool{}}
	plain, sure := 0, 0
	fin := make(chan bool)
	go func() {
		runtime.LockOSThread() // and never let go: it belongs to another desktop now
		in.attach()
		for i := 0; i < 400; i++ {
			k := keyIn(0x87, 0, []uint32{0, kUp}[i%2]) // F24
			if n, _, _ := procSendInput.Call(1, uintptr(unsafe.Pointer(&k)), unsafe.Sizeof(k)); n != 1 {
				plain++
				in.attach()
			}
			time.Sleep(time.Millisecond)
		}
		for i := 0; i < 400; i++ {
			in.sendSure(keyIn(0x87, 0, []uint32{0, kUp}[i%2]))
			if !in.refused.IsZero() {
				sure++
				in.refused = time.Time{}
			}
			time.Sleep(time.Millisecond)
		}
		close(fin)
	}()
	<-fin
	stop <- true
	t.Logf("%d changes of desktop: %d of 400 keys refused at first, %d lost now", <-done, plain, sure)
	if sure > 0 {
		t.Errorf("%d keys lost", sure)
	}
}
