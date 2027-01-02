package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"testing"
	"time"

	"neinerremote/native"
)

func shown(t *testing.T, name string, pix []byte, w, h int) {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = pix[i+2], pix[i+1], pix[i], 255
	}
	var b bytes.Buffer
	jpeg.Encode(&b, m, &jpeg.Options{Quality: 60})
	t.Logf("JPG %s %s", name, base64.StdEncoding.EncodeToString(b.Bytes()))
}

// A browser window with words that stand still, something moving next to them, and a window that opens and closes behind it.
func TestStripsNothingShowsThrough(t *testing.T) {
	if os.Getenv("REAL_STRIPS") == "" {
		t.Skip("REAL_STRIPS isn't set")
	}
	dir := t.TempDir()
	html := filepath.Join(dir, "a.html")
	os.WriteFile(html, []byte(`<title>nrtear</title><style>body{margin:0;background:#181818;color:#ddd;font:17px Segoe UI;overflow:hidden}p{margin:24px 50px}
.s{background:linear-gradient(90deg,#666,#fff,#666) 0 0/200% 100%;-webkit-background-clip:text;color:transparent;animation:s 1.5s linear infinite}@keyframes s{to{background-position:-200% 0}}
.d{width:10px;height:10px;border-radius:5px;background:#c65;animation:d 1s infinite alternate;margin:16px 50px}@keyframes d{to{opacity:.3}}
.l{overflow:auto;height:420px;will-change:transform}</style><div class=d></div><div class=l><p>Used your computer, ran 3 commands, and something else<p style="will-change:opacity">The bar is running and it is being tested here. Something keeps nudging the mouse there, so if that is you, hands off for about five minutes and it will go faster.<p class=s>Using your computer, running a command in the background<p id=n>0</div><script>let i=0;setInterval(()=>n.textContent=++i+" s",1000)</script>`), 0o644)
	edge := `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`
	pshell(t, `Get-Process WWAHost, UserOOBEBroker, wsl, WindowsTerminal -ErrorAction SilentlyContinue | Stop-Process -Force; (New-Object -ComObject WScript.Shell).SendKeys('{ESC}')`)
	b := exec.Command(edge, "--user-data-dir="+filepath.Join(dir, "p"), "--no-first-run", "--no-default-browser-check", "--window-position=150,120", "--window-size=640,520", "--app=file:///"+filepath.ToSlash(html))
	b.Start()
	defer b.Process.Kill()
	behind := exec.Command("powershell", "-NoProfile", "-STA", "-Command", `Add-Type -AssemblyName System.Windows.Forms,System.Drawing
Add-Type 'using System;using System.Runtime.InteropServices;public class W{[DllImport("user32.dll",CharSet=CharSet.Unicode)]public static extern IntPtr FindWindow(string c,string t);[DllImport("user32.dll")]public static extern bool SetWindowPos(IntPtr h,IntPtr a,int x,int y,int w,int g,uint f);}'
for($i=0;$i -lt 90;$i++){$h=[W]::FindWindow('Chrome_WidgetWin_1','nrtear');if($h -ne [IntPtr]::Zero){break};Start-Sleep 1};Start-Sleep 8;[void][W]::SetWindowPos($h,[IntPtr](-1),150,120,640,520,0x40);"window $h"
Set-Content "$env:TEMP\nrtear.txt" "$h"
$a=New-Object Windows.Forms.Form;$a.StartPosition='Manual';$a.SetBounds(40,40,900,690);$a.BackColor=[Drawing.Color]::FromArgb(33,33,33);$a.Text='behind'
$t=New-Object Windows.Forms.Timer;$t.Interval=700;$t.add_Tick({$a.WindowState=if($a.WindowState -eq 'Normal'){'Minimized'}else{'Normal'}});$a.add_Shown({$t.Start()});
$fs=@();$k=0;foreach($q in 0..7){$f=New-Object Windows.Forms.Form;$f.StartPosition='Manual';$f.SetBounds(20+20*$q,60+40*$q,820,300);$f.BackColor=[Drawing.Color]::FromArgb(33,33,33);$f.Text="b$q";$f.Show();$fs+=$f}
$u=New-Object Windows.Forms.Timer;$u.Interval=15;$u.add_Tick({$script:k++;$n=0;foreach($f in $fs){$n++;if($script:k%60 -eq 0){Get-Process wsl,WindowsTerminal,OpenConsole -ErrorAction SilentlyContinue|Stop-Process -Force};if($script:k%12 -eq 0){$h=[W]::FindWindow('Chrome_WidgetWin_1','nrtear');[void][W]::SetWindowPos($h,[IntPtr](-1),150,120,640,520,0x10)};$f.Top=80+34*$n+[int](60*[Math]::Sin($script:k/5+$n))}});$u.Start()
[Windows.Forms.Application]::Run($a)`)
	mark := filepath.Join(os.Getenv("TEMP"), "nrtear.txt")
	os.Remove(mark)
	behind.Start()
	defer behind.Process.Kill()
	for i := 0; i < 120; i++ {
		if got, err := os.ReadFile(mark); err == nil {
			t.Logf("RESULT window %s after %d s", bytes.TrimSpace(got), i)
			break
		}
		time.Sleep(time.Second)
	}
	time.Sleep(6 * time.Second)
	total := map[string][3]int{}
	for load := 0; load < 2; load++ {
		var busy []*exec.Cmd
		for i := 0; i < load*(runtime.NumCPU()-1); i++ {
			c := exec.Command("powershell", "-NoProfile", "-Command", "while($true){}")
			c.Start()
			busy = append(busy, c)
		}
		pshell(t, `Get-Process wsl, WindowsTerminal, OpenConsole -ErrorAction SilentlyContinue | Stop-Process -Force`)
		time.Sleep(3 * time.Second)
		for mode := 0; mode < 14; mode++ {
			off := 1 - mode%2
			drag := mode >= 12
			name := []string{"held back", "as it is"}[off]
			done := make(chan struct{})
			go func() {
				defer close(done)
				runtime.LockOSThread()
				defer native.Close()
				native.PlaySpots(off)
				native.PlaySpots(2)
				x, y, w, h := 170, 190, 590, 145 // the words that stand still
				if drag {
					x, y, w, h = 790, 100, 130, 500 // where the moving windows can be seen
				}
				defer native.PlaySpots(0)
				open, n := false, 0
				seen := map[string]int{}
				for t0 := time.Now(); time.Since(t0) < 8*time.Second; {
					if !open {
						if _, err := native.Open(0, 60, 4000, 1920, 1080); err != nil {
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
					if k == nil || time.Since(t0) < 2*time.Second {
						continue
					}
					if p := native.Region(x, y, w, h); p != nil {
						n++
						seen[string(p)]++
					}
				}
				if drag {
					t.Logf("RESULT load %d, %s: windows moving in plain sight, %d pictures, %d different, held back %d times", load, name, n, len(seen), native.PlaySpots(2))
					i := 0
					for k := range seen {
						if i++; i < 7 {
							shown(t, "drag", []byte(k), w, h)
						}
					}
					return
				}
				most, kinds := "", 0
				for k, c := range seen {
					if c > seen[most] {
						most = k
					}
				}
				bad := 0
				for k, c := range seen {
					d := 0
					for i := 0; i < len(k); i += 4 {
						if dd := int(k[i+1]) - int(most[i+1]); dd > 5 || dd < -5 {
							d++
						}
					}
					if d > 300 {
						bad += c
						if kinds++; kinds < 2 {
							shown(t, "odd", []byte(k), w, h)
						}
					}
				}
				x3 := total[name]
				total[name] = [3]int{x3[0] + bad, x3[1] + n, x3[2] + native.PlaySpots(off)}
				t.Logf("RESULT load %d, %s: %d of %d pictures odd; %s", load, name, bad, n, native.Status())
			}()
			<-done
		}
		for _, c := range busy {
			c.Process.Kill()
			c.Wait()
		}
	}
	t.Logf("RESULT odd, pictures, spots caught: %v", total)
	was, is := total["as it is"], total["held back"]
	if is[0] > is[1]/20 || was[0] > was[1]/20 {
		t.Log("RESULT another window was in front, this run says nothing")
	} else if is[0]*1000 > is[1]*3 {
		t.Errorf("%d of %d pictures had something showing through", is[0], is[1])
	}
}

// How much later does something show up because wide changes are held back? Looks at one dot, on the screen itself and in our picture.
func TestStripsShowSoon(t *testing.T) {
	if os.Getenv("REAL_STRIPS") == "" {
		t.Skip("REAL_STRIPS isn't set")
	}
	u, g := syscall.NewLazyDLL("user32.dll"), syscall.NewLazyDLL("gdi32.dll")
	getDC, getPixel := u.NewProc("GetDC"), g.NewProc("GetPixel")
	pshell(t, `Get-Process WWAHost, UserOOBEBroker, wsl, WindowsTerminal, OpenConsole -ErrorAction SilentlyContinue | Stop-Process -Force; (New-Object -ComObject WScript.Shell).SendKeys('{ESC}')`)
	for _, what := range []string{"page", "raise"} {
		c := exec.Command("powershell", "-NoProfile", "-STA", "-Command", `Add-Type -AssemblyName System.Windows.Forms,System.Drawing
Add-Type 'using System;using System.Runtime.InteropServices;public class W{[DllImport("user32.dll")]public static extern bool SetWindowPos(IntPtr h,IntPtr a,int x,int y,int w,int g,uint f);}'
function F($c,$n){$f=New-Object Windows.Forms.Form;$f.StartPosition='Manual';$f.SetBounds(100,100,700,500);$f.BackColor=$c;$f.Text=$n;$f.ShowInTaskbar=$false;$f.Show();$f}
$a=F ([Drawing.Color]::FromArgb(200,40,40)) 'a';$b=F ([Drawing.Color]::FromArgb(40,40,200)) 'b';$k=0
[void][W]::SetWindowPos($a.Handle,[IntPtr](-1),0,0,0,0,0x13);[void][W]::SetWindowPos($b.Handle,[IntPtr](-1),0,0,0,0,0x13)
$t=New-Object Windows.Forms.Timer;$t.Interval=900;$t.add_Tick({$script:k++
if('`+what+`' -eq 'page'){$b.BackColor=if($script:k%2){[Drawing.Color]::FromArgb(200,40,40)}else{[Drawing.Color]::FromArgb(40,40,200)}}
else{$w=if($script:k%2){$a}else{$b};[void][W]::SetWindowPos($w.Handle,[IntPtr](-1),0,0,0,0,0x13)}});$t.Start();[Windows.Forms.Application]::Run()`)
		c.Start()
		time.Sleep(8 * time.Second)
		for _, mode := range []string{"as it is", "held back", "held back, the viewer did something"} {
			done := make(chan struct{})
			go func() {
				defer close(done)
				runtime.LockOSThread()
				defer native.Close()
				if mode == "as it is" {
					native.PlaySpots(1)
				}
				defer native.PlaySpots(0)
				if _, err := native.Open(0, 60, 4000, 1920, 1080); err != nil {
					t.Error(err)
					return
				}
				dc, _, _ := getDC.Call(0)
				red := func(r, b int) bool { return r > b }
				real := func() bool { v, _, _ := getPixel.Call(dc, 420, 380); return red(int(v&255), int(v>>16&255)) }
				var late []float64
				was, at, waiting := real(), time.Now(), false
				for t0 := time.Now(); time.Since(t0) < 20*time.Second; {
					if r := real(); r != was {
						was, at, waiting = r, time.Now(), true
						if mode != "as it is" && mode != "held back" {
							native.Kick()
						}
					}
					if _, _, err := native.Frame(2); err != nil {
						t.Log(err)
						return
					}
					if p := native.Region(420, 380, 1, 1); waiting && p != nil && red(int(p[2]), int(p[0])) == was {
						late, waiting = append(late, float64(time.Since(at).Microseconds())/1000), false
					}
				}
				sort.Float64s(late)
				if len(late) < 10 {
					t.Errorf("RESULT soon, %s, %s: only %d changes seen", what, mode, len(late))
					return
				}
				mid, worst := late[len(late)/2], late[len(late)-2]
				t.Logf("RESULT soon, %s, %s: %d changes, typical %.0f ms, slowest but one %.0f ms", what, mode, len(late), mid, worst)
				if what == "raise" && mid > 45 || mode == "held back, the viewer did something" && mid > 90 {
					t.Errorf("%s, %s: shows up %.0f ms late", what, mode, mid)
				}
			}()
			<-done
		}
		c.Process.Kill()
		c.Wait()
	}
}
