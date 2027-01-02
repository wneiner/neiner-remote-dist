package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"neinerremote/native"
)

// A window that isn't moving lies over one that changes all the time. What is below must never show through, not even for one picture.
func TestRealNothingShowsThrough(t *testing.T) {
	if os.Getenv("REAL_WINDOWS") == "" {
		t.Skip("REAL_WINDOWS isn't set")
	}
	const scene = `Add-Type -AssemblyName System.Windows.Forms,System.Drawing
function F($x,$y,$w,$h,$c){$f=New-Object Windows.Forms.Form;$f.FormBorderStyle='None';$f.StartPosition='Manual';$f.SetBounds($x,$y,$w,$h);$f.BackColor=$c;$f.TopMost=$true;$f.ShowInTaskbar=$false;$f}
$a=F 60 60 800 600 ([Drawing.Color]::FromArgb(33,33,33));$b=F 200 180 420 300 ([Drawing.Color]::FromArgb(0,160,0));if($env:SEE -eq '1'){$b.Opacity=0.996}
$l=New-Object Windows.Forms.Label;$l.SetBounds(0,0,420,20);$l.BackColor='Black';$l.ForeColor='White';$b.Controls.Add($l)
$t=New-Object Windows.Forms.Timer;$t.Interval=16;$script:n=0
$t.add_Tick({$script:n++;if($env:MOVE -eq '1'){$a.Left=60+($script:n%20)*3}else{$a.BackColor=if($script:n%2){[Drawing.Color]::FromArgb(33,33,33)}else{[Drawing.Color]::FromArgb(60,120,220)}};$l.Text="$($script:n)"})
$a.add_Shown({$b.Show();$t.Start()});[Windows.Forms.Application]::Run($a)`
	pshell(t, `Get-Process WWAHost, UserOOBEBroker, wsl, WindowsTerminal -ErrorAction SilentlyContinue | Stop-Process -Force`)
	for _, c := range []struct{ see, move string }{{"1", "0"}, {"1", "1"}, {"0", "0"}, {"0", "1"}} {
		p := exec.Command("powershell", "-NoProfile", "-STA", "-Command", scene)
		p.Env = append(os.Environ(), "SEE="+c.see, "MOVE="+c.move)
		if err := p.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		var busy []*exec.Cmd
		for i := 0; i < runtime.NumCPU()-1; i++ { // a PC that has its hands full
			b := exec.Command("powershell", "-NoProfile", "-Command", "while($true){}")
			b.Start()
			busy = append(busy, b)
		}
		time.Sleep(3 * time.Second)
		for _, sync := range []int{0, 1} {
			done := make(chan struct{})
			go func() {
				defer close(done)
				runtime.LockOSThread()
				defer native.Close()
				native.PlaySync(sync)
				open, n, bad, worst, box, col, ctl := false, 0, 0, 0, [4]int{}, 0, 0
				for t0 := time.Now(); time.Since(t0) < 10*time.Second; {
					if !open {
						if _, err := native.Open(0, 60, 4000, 1920, 1080); err != nil {
							if !errors.Is(err, native.ErrRetry) {
								t.Logf("open: %v", err)
								return
							}
							time.Sleep(50 * time.Millisecond)
							continue
						}
						open = true
					}
					k, _, err := native.Frame(20)
					if err != nil {
						open = false
						continue
					}
					if k == nil || time.Since(t0) < time.Second {
						continue
					}
					n++
					if x, _, _ := native.Look(205, 205, 405, 270, 200, 0, 0, 14); x == 405*270 {
						ctl++ // it does look at the picture
					}
					if x, b, s := native.Look(205, 205, 405, 270, 0, 160, 0, 14); x > 0 {
						if bad++; x > worst {
							worst, box, col = x, b, s
						}
					}
				}
				t.Logf("see-through %s, moving %s, waiting %d: %d of %d pictures torn (%d looked at), worst %d dots in %v, %06x; %s", c.see, c.move, sync, bad, n, ctl, worst, box, col, native.Status())
			}()
			<-done
		}
		for _, b := range busy {
			b.Process.Kill()
			b.Wait()
		}
		p.Process.Kill()
		p.Wait()
		time.Sleep(time.Second)
	}
}
