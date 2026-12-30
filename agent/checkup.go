//go:build windows

package main

// The checkup: looks at what usually goes wrong on a family PC and, where it can, offers the
// fix. It runs when the dashboard asks and once a day by itself, so a problem shows up on the
// dashboard before anyone has to call about it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Three scripts side by side: one that hangs (a sick drive, a dead print server) only costs its own part.
const (
	psWin = `$ErrorActionPreference='SilentlyContinue';$o=@{}
$now=(Get-Date).ToUniversalTime()
$d=(New-Object -ComObject Microsoft.Update.AutoUpdate).Results.LastInstallationSuccessDate
if($d -and $d.Year -gt 2010){$o.wu=($now-$d).TotalDays}
$h=Get-HotFix|Where-Object{$_.InstalledOn}|Sort-Object InstalledOn|Select-Object -Last 1
if($h){$x=($now-$h.InstalledOn).TotalDays;if($x -lt 0){$x=0};if($o.wu -eq $null -or $x -lt $o.wu){$o.wu=$x}}
$o.reboot=(Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending') -or (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired')
$m=Get-MpComputerStatus;if($m){$o.mp=@{on=[bool]$m.AntivirusEnabled;rt=[bool]$m.RealTimeProtectionEnabled;age=[int]$m.AntivirusSignatureAge}}
$o.av=@(Get-CimInstance -Namespace root/SecurityCenter2 AntiVirusProduct|Where-Object{$_.displayName -notmatch 'Defender' -and ($_.productState -band 0x1000)}|ForEach-Object{"$($_.displayName)"})
$o.own=@(Get-MpThreatDetection|Where-Object{"$($_.Resources)" -match 'neiner-remote'}).Count
$o.spared=[bool]((Get-MpPreference).ExclusionPath|Where-Object{$_ -like '*\NeinerRemote*'})
$o.threats=@(Get-MpThreat|Where-Object{$_.IsActive}|Select-Object -First 3|ForEach-Object{"$($_.ThreatName)"})
$o.fw=@(Get-NetFirewallProfile|Where-Object{"$($_.Enabled)" -eq 'False'}|ForEach-Object{"$($_.Name)"})
$t=(Get-Date).AddDays(-14)
$o.bsod=@(Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='Microsoft-Windows-WER-SystemErrorReporting';Id=1001;StartTime=$t} -MaxEvents 50).Count
$o.power=@(Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='Microsoft-Windows-Kernel-Power';Id=41;StartTime=$t} -MaxEvents 50).Count
$o.apps=@(Get-WinEvent -FilterHashtable @{LogName='Application';ProviderName='Application Error';Id=1000;StartTime=(Get-Date).AddDays(-7)} -MaxEvents 200|ForEach-Object{"$($_.Properties[0].Value)"}|Group-Object|Sort-Object Count -Descending|Select-Object -First 1|ForEach-Object{@{n="$($_.Name)";c=[int]$_.Count}})
ConvertTo-Json -InputObject $o -Compress -Depth 4`
	psHw = `$ErrorActionPreference='SilentlyContinue';$o=@{}
$p=@(Get-PhysicalDisk);$o.n=$p.Count
$o.disks=@($p|Where-Object{"$($_.HealthStatus)" -ne 'Healthy'}|ForEach-Object{@{n="$($_.FriendlyName)";h="$($_.HealthStatus)"}})
$a=(Get-CimInstance -Namespace root/wmi BatteryStaticData|Select-Object -First 1).DesignedCapacity
$b=(Get-CimInstance -Namespace root/wmi BatteryFullChargedCapacity|Select-Object -First 1).FullChargedCapacity
if($a -and $b){$o.bat=100*$b/$a}
$vm="$((Get-CimInstance Win32_ComputerSystem).Model)" -match 'Virtual'
$o.dev=@(Get-CimInstance Win32_PnPEntity -Filter 'ConfigManagerErrorCode<>0'|Where-Object{$_.Name -and 22,45 -notcontains $_.ConfigManagerErrorCode -and -not($vm -and $_.Name -match 'Hyper-V')}|Select-Object -First 4|ForEach-Object{"$($_.Name)"})
ConvertTo-Json -InputObject $o -Compress -Depth 4`
	// The default printer belongs to the signed-in person, not to SYSTEM, which this runs as.
	psPrn = `$ErrorActionPreference='SilentlyContinue';$o=@{}
$s=Get-Service Spooler;$o.down=[bool]($s -and "$($s.Status)" -eq 'Stopped' -and "$($s.StartType)" -like 'Automatic*')
if($s -and "$($s.Status)" -eq 'Running'){
$d="$(Get-ChildItem Registry::HKEY_USERS|Where-Object{$_.Name -match 'S-1-(5-21|12-1)-[\d-]+$'}|ForEach-Object{(Get-ItemProperty "Registry::$($_.Name)\Software\Microsoft\Windows NT\CurrentVersion\Windows").Device}|Select-Object -First 1)" -replace ',winspool.*$'
$p=Get-CimInstance Win32_Printer|Where-Object{$d -and $_.Name -eq $d}|Select-Object -First 1
if($p){$o.prn=@{n="$($p.Name)";off=[bool]$p.WorkOffline;st=[int]$p.DetectedErrorState}}
$o.jobs=@(Get-CimInstance Win32_PrintJob|Where-Object{$_.TimeSubmitted -lt (Get-Date).AddMinutes(-10)}).Count}
ConvertTo-Json -InputObject $o -Compress -Depth 4`
)

// Can the network wake it? Both what the card is told to do and whether the device may wake the PC count.
const psWake = `$ErrorActionPreference='SilentlyContinue';$o=@{}
$en=@{};Get-CimInstance -Namespace root/wmi MSPower_DeviceWakeEnable|ForEach-Object{$en[("$($_.InstanceName)" -replace '_0$').ToUpper()]=[bool]$_.Enable}
$o.nics=@(Get-NetAdapter -Physical|ForEach-Object{$p=Get-NetAdapterPowerManagement -Name $_.Name;$id="$($_.PnPDeviceID)".ToUpper()
$h=@{mac="$($_.MacAddress)";n="$($_.InterfaceDescription)";up=("$($_.Status)" -eq 'Up');wifi=("$($_.PhysicalMediaType) $($_.NdisPhysicalMedium)" -match '802\.11|Wireless|\b9\b');usb=($id -like 'USB*');magic="$($p.WakeOnMagicPacket)"}
if($en.ContainsKey($id)){$h.armed=$en[$id]};$h})
$o.fast=[bool]((Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power').HiberbootEnabled)
$c=Get-CimInstance Win32_ComputerSystem;$o.vm="$($c.Model) $($c.Manufacturer)" -match 'Virtual|VMware|KVM|QEMU|Xen'
$o.bat=[bool](Get-CimInstance Win32_Battery)
ConvertTo-Json -InputObject $o -Compress -Depth 4`

// Everything is allowed that Windows needs for it. The card's own setting counts from the next restart on: changing it
// at once would cut the connection this came in on.
const psWakeFix = `$ErrorActionPreference='Stop';$again=$false
foreach($a in @(Get-NetAdapter -Physical|Where-Object{"$($_.Status)" -eq 'Up' -and "$($_.PhysicalMediaType)" -notmatch '802\.11|Wireless'})){
$p=Get-NetAdapterPowerManagement -Name $a.Name
if("$($p.WakeOnMagicPacket)" -eq 'Disabled'){Set-NetAdapterPowerManagement -Name $a.Name -WakeOnMagicPacket Enabled -NoRestart;$again=$true}
$id="$($a.PnPDeviceID)".ToUpper()
Get-CimInstance -Namespace root/wmi MSPower_DeviceWakeEnable -ErrorAction SilentlyContinue|Where-Object{"$($_.InstanceName)".ToUpper().StartsWith($id) -and -not $_.Enable}|ForEach-Object{Set-CimInstance -InputObject $_ -Property @{Enable=$true}}}
$k='HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power'
if((Get-ItemProperty $k).HiberbootEnabled){Set-ItemProperty $k HiberbootEnabled 0 -Type DWord}
if($again){'AGAIN'}else{'DONE'}`

var checkupBusy sync.Mutex

func checkup(cfg *Config) []finding {
	checkupBusy.Lock() // twice at once would only make both slower
	defer checkupBusy.Unlock()
	t0 := time.Now()
	var f facts
	var wg sync.WaitGroup
	do := func(what string, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(); err != nil {
				log.Printf("checkup: %s: %v", what, err)
			}
		}()
	}
	ps := func(script string, into any) func() error {
		return func() error {
			out, err := runPS(50*time.Second, script)
			if err != nil {
				return fmt.Errorf("%w (%.200s)", err, out)
			}
			i := strings.IndexByte(out, '{')
			if i < 0 {
				return fmt.Errorf("no answer (%.200s)", out)
			}
			return json.Unmarshal([]byte(out[i:]), into)
		}
	}
	do("windows", ps(psWin, &f.Win))
	do("hardware", ps(psHw, &f.Hw))
	do("printer", ps(psPrn, &f.Prn))
	var wk wakeFact
	do("waking", ps(psWake, &wk))
	do("network", func() error { return netFacts(cfg, &f) })
	do("programs", func() error {
		st := systemStats(true)
		used, _ := st["memUsedGB"].(float64)
		total, _ := st["memTotalGB"].(float64)
		up, _ := st["uptimeH"].(float64)
		f.UptimeD = up / 24
		if total > 0 {
			f.MemPct = used / total * 100
		}
		ps, err := listPrograms()
		slices.SortFunc(ps, func(a, b program) int { return int(b.Mem) - int(a.Mem) })
		for _, p := range ps[:min(3, len(ps))] {
			f.MemTop = append(f.MemTop, p.Name)
		}
		return err
	})
	f.Drives = driveFacts()
	wg.Wait()
	out := judge(f)
	i, more := judgeWake(&wk)
	out = append(out, more...)
	saveWake(i)
	log.Printf("checkup: %d findings in %.1f s", len(out), time.Since(t0).Seconds())
	return out
}

func checkupJSON(cfg *Config) (string, error) {
	fs := checkup(cfg)
	setProblems(fs)
	b, err := json.Marshal(map[string]any{"at": time.Now().UnixMilli(), "items": fs})
	return string(b), err
}

func driveFacts() (out []driveFact) {
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		l := string(rune('A' + i))
		root := windows.StringToUTF16Ptr(l + `:\`)
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		var free, total, all uint64
		if windows.GetDiskFreeSpaceEx(root, &free, &total, &all) == nil && total > 0 {
			out = append(out, driveFact{l, float64(all) / (1 << 30), float64(total) / (1 << 30)})
		}
	}
	return
}

var pctRe = regexp.MustCompile(`:\s*(\d{1,3})%`)

func netFacts(cfg *Config, f *facts) error {
	u, err := url.Parse(cfg.Server)
	if err != nil {
		return err
	}
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(u.Hostname(), map[string]string{"http": "80", "https": "443"}[u.Scheme])
	}
	if c, err := net.DialTimeout("tcp", addr, 5*time.Second); err == nil { // the first one also looks the name up
		c.Close()
	}
	var ms []float64
	for i := 0; i < 8; i++ {
		t := time.Now()
		c, err := net.DialTimeout("tcp", addr, 3*time.Second)
		f.NetTry++
		if err != nil {
			f.NetFail++
		} else {
			ms = append(ms, float64(time.Since(t).Microseconds())/1000)
			c.Close()
		}
		time.Sleep(150 * time.Millisecond)
	}
	if len(ms) > 0 {
		slices.Sort(ms)
		f.NetMs = ms[len(ms)/2]
	}
	if out, err := runCapture(10*time.Second, "netsh.exe", "wlan", "show", "interfaces"); err == nil {
		if m := pctRe.FindStringSubmatch(out); m != nil && onWiFi() { // the only percentage in there, in every language
			f.WiFi, _ = strconv.Atoi(m[1])
		}
	}
	f.Skew, err = clockSkew(cfg.Server)
	return err
}

// onWiFi: a laptop on its cable still reports how strong the Wi-Fi is, which then doesn't matter.
func onWiFi() bool {
	mac := primaryMAC()
	ifs, err := windowsAdapters()
	return err == nil && ifs[mac] == windows.IF_TYPE_IEEE80211
}

func windowsAdapters() (map[string]uint32, error) {
	n := uint32(32 << 10)
	for range 3 {
		b := make([]byte, n)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST|windows.GAA_FLAG_SKIP_DNS_SERVER, 0, first, &n)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil, err
		}
		out := map[string]uint32{}
		for a := first; a != nil; a = a.Next {
			out[net.HardwareAddr(a.PhysicalAddress[:a.PhysicalAddressLength]).String()] = a.IfType
		}
		return out, nil
	}
	return nil, errors.New("the list of network cards keeps growing")
}

// clockSkew compares this PC's clock with the server's, in seconds. Positive: it runs ahead.
func clockSkew(server string) (s *float64, err error) {
	for i := 0; i < 3; i++ { // one lost request says nothing about the clock
		if s, err = askClock(server); err == nil {
			return s, nil
		}
		time.Sleep(time.Second)
	}
	return nil, err
}

func askClock(server string) (*float64, error) {
	req, err := http.NewRequest("HEAD", server, nil)
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	took := time.Since(t0)
	there, err := http.ParseTime(resp.Header.Get("Date"))
	if err != nil {
		return nil, err
	}
	s := t0.Add(took / 2).Sub(there).Seconds()
	return &s, nil
}

// ---------------------------------------------------------------- fixes

// runFix does it, and takes the problem off the dashboard tile when that worked.
func runFix(k string, cfg *Config) (string, error) {
	log.Printf("fix: %s", k)
	out, err := doFix(k, cfg)
	if err == nil && !(k == "cleanup" && stillFull()) {
		clearProblem(map[string]string{"cleanup": "disk-C", "avupdate": "virus", "avon": "virus", "firewall": "firewall", "spooler": "printer", "clock": "clock", "wake": "wake"}[k])
	}
	return out, err
}

// stillFull goes by the same limit as the checkup: a cleanup that freed nothing solved nothing.
func stillFull() bool {
	for _, d := range driveFacts() {
		if d.Letter == "C" {
			return d.Free < 20 || d.Free < 60 && d.Free/d.Total < .08
		}
	}
	return false
}

func doFix(k string, cfg *Config) (string, error) {
	switch k {
	case "cleanup":
		return cleanup()
	case "wuscan":
		_, err := runPS(60*time.Second, `(New-Object -ComObject Microsoft.Update.AutoUpdate).DetectNow()`)
		if err == nil {
			runCapture(20*time.Second, "UsoClient.exe", "StartInteractiveScan")
		}
		return said(err, "Windows is looking for updates now. It downloads and installs them on its own, which can take a while.", "Windows Update wouldn't start")
	case "avupdate":
		out, err := runPS(170*time.Second, `$ErrorActionPreference='Stop';Update-MpSignature`)
		return said(err, "Virus protection is up to date.", "The update didn't work. "+firstLine(out))
	case "avon":
		out, err := runPS(60*time.Second, `$ErrorActionPreference='Stop';Set-MpPreference -DisableRealtimeMonitoring $false;Start-Sleep 3;if(-not (Get-MpComputerStatus).RealTimeProtectionEnabled){throw 'still off'}`)
		if err != nil {
			log.Printf("fix: avon: %s", out)
		}
		return said(err, "Virus protection is on.", "Windows doesn't allow this from here. Turn it on in Windows Security on their screen")
	case "avscan":
		_, err := runPS(60*time.Second, `$ErrorActionPreference='Stop';Start-MpScan -ScanType FullScan -AsJob|Out-Null;Start-Sleep 5`)
		return said(err, "A full scan is running. It takes an hour or more and Windows tells them what it finds.", "The scan didn't start")
	case "firewall":
		_, err := runPS(60*time.Second, `$ErrorActionPreference='Stop';Set-NetFirewallProfile -All -Enabled True`)
		return said(err, "The firewall is on.", "Windows wouldn't turn it on")
	case "spooler":
		out, err := runPS(80*time.Second, `$ErrorActionPreference='Stop';try{Stop-Service Spooler -Force;Get-ChildItem "$env:windir\System32\spool\PRINTERS" -File -Force|Remove-Item -Force -ErrorAction SilentlyContinue}finally{Start-Service Spooler}`)
		return said(err, "Stuck print jobs are gone and printing was restarted. Print it again.", "Printing couldn't be restarted. "+firstLine(out))
	case "wake":
		out, err := runPS(60*time.Second, psWakeFix)
		if err != nil {
			log.Printf("fix: wake: %.300s", out)
		} else {
			saveWake(wakeInfo{Macs: wakeState().Macs})
		}
		tail := "Windows now listens for it."
		if strings.Contains(out, "AGAIN") {
			tail = "Windows listens for it after the next restart."
		}
		return said(err, tail+" It starts from cold each time from now on, which takes a few seconds longer. If it still doesn't wake from fully off, look for Wake on LAN in its BIOS.", "Windows didn't allow the change")
	case "clock":
		runPS(80*time.Second, `Set-Service w32time -StartupType Automatic;Start-Service w32time;Start-Sleep 1;w32tm /resync /force;if($LASTEXITCODE){w32tm /config /syncfromflags:manual /manualpeerlist:"time.windows.com,0x8 time.cloudflare.com,0x8" /update;Restart-Service w32time;Start-Sleep 2;w32tm /resync /force}`)
		s, err := clockSkew(cfg.Server)
		if err == nil && (*s > 90 || *s < -90) {
			err = setClock(cfg.Server) // no time server answers here, but ours does
		}
		return said(err, "The clock is right again.", "The clock couldn't be set")
	}
	return "", fmt.Errorf("don't know how to fix %q", k)
}

func said(err error, good, bad string) (string, error) {
	if err != nil {
		return "", errors.New(strings.TrimSpace(bad))
	}
	return good, nil
}

func enablePrivilege(name string) {
	var tok windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok) != nil {
		return
	}
	defer tok.Close()
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	tp.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &tp.Privileges[0].Luid) == nil {
		windows.AdjustTokenPrivileges(tok, false, &tp, 0, nil, nil)
	}
}

func setClock(server string) error {
	s, err := clockSkew(server)
	if err != nil {
		return err
	}
	t := time.Now().Add(-time.Duration(*s * float64(time.Second))).UTC()
	enablePrivilege("SeSystemtimePrivilege")
	st := windows.Systemtime{Year: uint16(t.Year()), Month: uint16(t.Month()), Day: uint16(t.Day()), Hour: uint16(t.Hour()), Minute: uint16(t.Minute()), Second: uint16(t.Second())}
	if r, _, e := kernel32x.NewProc("SetSystemTime").Call(uintptr(unsafe.Pointer(&st))); r == 0 {
		return e
	}
	return nil
}

// cleanup deletes leftovers nobody misses: old temporary files and finished update downloads.
// It leaves the Recycle Bin and Downloads alone, those are people's own things.
func cleanup() (string, error) {
	before := freeOnC()
	old := time.Now().Add(-48 * time.Hour)
	// The person's own temporary files, with their rights: a planted link in there can't lead
	// anywhere they couldn't delete from themselves.
	if d := userTemp(); d != "" { // asked first: acting as somebody else, we may not ask
		asUser(func() {
			if notMyself() {
				sweep(d, old, true)
			}
		})
	}
	sweep(filepath.Join(windowsDir(), "Temp"), old, false) // anyone may put things there, so nothing is followed
	if _, err := os.Stat(filepath.Join(windowsDir(), "SoftwareDistribution", "Download")); err == nil {
		if out, err := runPS(80*time.Second, `$ErrorActionPreference='Stop'
if((Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired')){return}
$s=Get-Service wuauserv,bits|Where-Object Status -eq 'Running'
try{Stop-Service wuauserv,bits -Force;Get-ChildItem "$env:windir\SoftwareDistribution\Download" -Force|Remove-Item -Recurse -Force -ErrorAction SilentlyContinue}finally{if($s){$s|Start-Service}}
try{Delete-DeliveryOptimizationCache -Force|Out-Null}catch{}`); err != nil {
			log.Printf("cleanup: update downloads: %v (%.200s)", err, out)
		}
	}
	freed := freeOnC() - before
	switch {
	case freed >= .1:
		return "Freed " + gb(freed) + ". Drive C: now has " + gb(freeOnC()) + " free.", nil
	default:
		return "There was hardly anything to clear out. What fills the drive is probably in their own folders.", nil
	}
}

func freeOnC() float64 {
	for _, d := range driveFacts() {
		if d.Letter == "C" {
			return d.Free
		}
	}
	return 0
}

// notMyself: this thread is acting as somebody else right now, or never had special rights.
func notMyself() bool {
	var t windows.Token
	if windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &t) == nil {
		t.Close()
		return true
	}
	return !windows.GetCurrentProcessToken().IsElevated()
}

func userTemp() string {
	tok, err := consoleUserToken()
	if err != nil {
		return ""
	}
	defer tok.Close()
	d, err := tok.GetUserProfileDirectory()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "AppData", "Local", "Temp")
}

// sweep deletes files last written before old. It never follows links; deep also goes into folders.
func sweep(dir string, old time.Time, deep bool) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, d := range des {
		fi, err := d.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(dir, d.Name())
		switch {
		case fi.Mode().IsRegular():
			if fi.ModTime().Before(old) {
				os.Remove(p)
			}
		case fi.IsDir() && deep: // a link or junction isn't a plain folder here
			sweep(p, old, true)
			if fi.ModTime().Before(old) {
				os.Remove(p) // only goes if it's empty
			}
		}
	}
}

// ---------------------------------------------------------------- the daily look

type problem struct {
	Key   string `json:"k"`
	Level string `json:"s"`
	Title string `json:"t"`
}

var problems atomic.Pointer[[]problem] // what the last checkup didn't like, for the dashboard tile

func setProblems(fs []finding) {
	ps := []problem{}
	for _, f := range fs {
		if f.Level != "ok" && f.Key != "missed" && len(ps) < 6 {
			ps = append(ps, problem{f.Key, f.Level, f.Title})
		}
	}
	saveProblems(ps)
}

func saveProblems(ps []problem) {
	problems.Store(&ps)
	if b, err := json.Marshal(ps); err == nil {
		os.WriteFile(filepath.Join(dataDir, "problems.json"), b, 0o600)
	}
}

func clearProblem(key string) {
	if ps := problems.Load(); key != "" && ps != nil {
		if left := slices.DeleteFunc(slices.Clone(*ps), func(p problem) bool { return p.Key == key }); len(left) < len(*ps) {
			saveProblems(left)
		}
	}
}

// idleFor is how long nobody has touched the mouse or keyboard here.
func idleFor() time.Duration {
	li := struct{ size, at uint32 }{size: 8}
	if r, _, _ := user32.NewProc("GetLastInputInfo").Call(uintptr(unsafe.Pointer(&li))); r == 0 {
		return 0
	}
	now, _, _ := procGetTickCount64.Call()
	return time.Duration(uint32(now)-li.at) * time.Millisecond
}

// watchHealth does a checkup once a day while the PC is on, when nobody is using it if that
// can be had, and tells the helper about anything serious, each thing at most once a week.
func watchHealth(cfg *Config, sig *Signal) {
	mark := filepath.Join(dataDir, "problems.json")
	last := time.Time{}
	if st, err := os.Stat(mark); err == nil {
		last = st.ModTime()
		var ps []problem
		if b, err := os.ReadFile(mark); err == nil && json.Unmarshal(b, &ps) == nil {
			problems.Store(&ps)
			if up, _ := systemStats(false)["uptimeH"].(float64); time.Since(last).Hours() > up {
				clearProblem("restart") // it has restarted since
			}
		}
	}
	time.Sleep(5 * time.Minute) // signing in is slow enough without us
	for ; ; time.Sleep(10 * time.Minute) {
		if age := time.Since(last); age >= 0 && (age < 24*time.Hour || age < 48*time.Hour && idleFor() < 5*time.Minute) {
			continue
		}
		last = time.Now()
		fs := checkup(cfg)
		setProblems(fs)
		tellProblems(fs, cfg, sig)
	}
}

var wakeKnown atomic.Pointer[wakeInfo]

func wakeFile() string { return filepath.Join(dataDir, "wake.json") }

func saveWake(i wakeInfo) {
	if len(i.Macs) == 0 && i.Why == "" { // couldn't be found out this time
		return
	}
	wakeKnown.Store(&i)
	if b, err := json.Marshal(i); err == nil {
		os.WriteFile(wakeFile(), b, 0o600)
	}
}

func wakeState() wakeInfo {
	if i := wakeKnown.Load(); i != nil {
		return *i
	}
	var i wakeInfo
	if b, err := os.ReadFile(wakeFile()); err == nil {
		json.Unmarshal(b, &i)
	}
	wakeKnown.Store(&i)
	return i
}

func tellProblems(fs []finding, cfg *Config, sig *Signal) {
	p := filepath.Join(dataDir, "told.json")
	told := map[string]int64{}
	if b, err := os.ReadFile(p); err == nil {
		json.Unmarshal(b, &told)
	}
	if told == nil {
		told = map[string]int64{}
	}
	now := time.Now()
	for _, f := range fs {
		if f.Level != "bad" {
			continue
		}
		if ago := now.Sub(time.Unix(told[f.Key], 0)); ago >= 0 && ago < 7*24*time.Hour {
			continue
		}
		if err := sig.post("/api/host/alert", map[string]any{"id": cfg.ID, "key": f.Key, "title": f.Title, "text": f.More}, nil); err != nil {
			log.Printf("alert %s: %v", f.Key, err)
			continue
		}
		told[f.Key] = now.Unix()
	}
	if b, err := json.Marshal(told); err == nil {
		os.WriteFile(p, b, 0o600)
	}
}
