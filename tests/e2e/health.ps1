# The checkup and its fixes, the program list, the 24-hour history and the call for help, on real Windows.
"--- program list"
function Json($r) { try { $r.out | ConvertFrom-Json } catch { $null } }
$busy = Start-Process powershell.exe '-NoProfile -Command "$t=Get-Date; while(((Get-Date)-$t).TotalSeconds -lt 40){}"' -WindowStyle Hidden -PassThru
$np = Start-Process C:\Windows\System32\charmap.exe -PassThru; Start-Sleep 3
$t0 = Get-Date; $j = Json (Cmd 'programs' '' 40); $took = ((Get-Date) - $t0).TotalSeconds
$j.programs | Select-Object -First 8 | Format-Table | Out-String -Width 160
$by = @{}; foreach ($x in $j.programs) { $by["$($x.exe)".ToLower()] = $x }
Check ($j.programs.Count -gt 20 -and $took -lt 8) "lists what runs: $($j.programs.Count) programs in $([int]$took) s"
Check ($by['powershell.exe'].cpu -gt 100 / [Environment]::ProcessorCount * .5) "sees the busy one: $($by['powershell.exe'].cpu)%"
Check (($j.programs | Measure-Object cpu -Sum).Sum -le 103) 'and all together stay under 100%'
Check ($by['charmap.exe'].name -eq 'Character Map' -and -not $by['charmap.exe'].sys) "uses the program's own name: $($by['charmap.exe'].name)"
Check ($by['svchost.exe'].sys -and $by['svchost.exe'].n -gt 5 -and $by['neiner-remote.exe'].sys -and $by['lsass.exe'].sys) 'Windows itself, and the app, are marked as not to be ended'
$ws = (Get-Process charmap).WorkingSet64 / 1MB; Check ($by['charmap.exe'].mem -ge 0 -and $by['charmap.exe'].mem -le $ws + 5) "memory is believable: $($by['charmap.exe'].mem) MB of $([int]$ws)"
$r = Cmd 'end' 'CharMap.exe' 30; Check ($r.ok -and $np.HasExited) "ends a program: $($r.out)"
$r = Cmd 'end' 'charmap.exe' 30; Check ($r.ok -and $r.out -match "wasn't running") 'one that is gone already is no error'
foreach ($x in 'svchost.exe', 'LSASS.EXE', 'neiner-remote.exe', '') { $r = Cmd 'end' $x 30; if ($r.ok) { Check $false "refuses to end '$x'" } }; Check ([bool](Get-Process lsass)) 'refuses to end what Windows needs'
Stop-Process $busy -Force -ErrorAction SilentlyContinue

"--- checkup"
$t0 = Get-Date; $r = Cmd 'checkup' '' 100; $took = [int]((Get-Date) - $t0).TotalSeconds; $c = Json $r
function Show($c) { foreach ($i in $c.items) { "  [{0,-4}] {1,-10} {2}{3}{4}" -f $i.s, $i.k, $i.t, $(if ($i.d) { ' | ' + $i.d }), $(if ($i.fix) { " -> $($i.fix)" }) } }
function Item($c, $k) { @($c.items | Where-Object k -eq $k)[0] }
Show $c
Check ($r.ok -and $c.items.Count -ge 7) "a checkup finds things out in $took s"
foreach ($k in 'disk-C', 'restart', 'memory', 'firewall', 'crash', 'clock', 'internet') { if (-not (Item $c $k)) { Check $false "says something about $k" } }
$free = (Get-PSDrive C).Free / 1GB; Check ((Item $c 'disk-C').d -match '^([\d.]+) (GB|TB)' -and [math]::Abs([double]$Matches[1] * $(if ($Matches[2] -eq 'TB') { 1024 } else { 1 }) - $free) -lt 3) "free space is right: $((Item $c 'disk-C').d), really $([math]::Round($free, 1))"
Check ((Item $c 'clock').s -eq 'ok') 'the clock is right'
$lines = Get-Content "$pd\agent.log" | Where-Object { $_ -match 'checkup: ' }; $lines; Check (-not ($lines -match 'checkup: (windows|hardware|printer|programs):')) 'every part of it ran'
Check (WaitFor 40 { $null -ne (State).polls[0].info.problems -or -not ($c.items | Where-Object s -ne 'ok') }) 'what it found is on the dashboard tile'

"--- fixes"
Set-NetFirewallProfile -Name Public -Enabled False; Set-Service Spooler -StartupType Automatic; Stop-Service Spooler -Force
$c = Json (Cmd 'checkup' '' 100); Show $c
Check ((Item $c 'firewall').s -eq 'warn' -and (Item $c 'firewall').d -match 'Public') 'notices the firewall is off'; Check ((Item $c 'printer').fix -eq 'spooler') 'notices printing has stopped'
$r = Cmd 'fix' 'firewall' 60; Check ($r.ok -and "$((Get-NetFirewallProfile -Name Public).Enabled)" -eq 'True') "firewall: $($r.out)"
Set-Content "$env:windir\System32\spool\PRINTERS\00099.SPL" 'stuck'
$r = Cmd 'fix' 'spooler' 90; Check ($r.ok -and (Get-Service Spooler).Status -eq 'Running' -and -not (Test-Path "$env:windir\System32\spool\PRINTERS\00099.SPL")) "printing: $($r.out)"
# old and new leftovers, and links planted to lead the clean-up astray
$ut = "$env:USERPROFILE\AppData\Local\Temp"; New-Item -ItemType Directory C:\precious, "$ut\nr-old\deep", "$env:windir\Temp\nr-dir" -Force | Out-Null
$old = (Get-Date).AddDays(-9); $files = 'C:\precious\keep.txt', "$ut\nr-old\deep\a.tmp", "$ut\nr-old.tmp", "$env:windir\Temp\nr-old.tmp", "$env:windir\Temp\nr-dir\b.tmp"
foreach ($f in $files) { Set-Content $f 'x'; (Get-Item $f).LastWriteTime = $old }; Set-Content "$ut\nr-new.tmp" 'x'; Set-Content "$env:windir\Temp\nr-new.tmp" 'x'
New-Item -ItemType Junction "$ut\nr-link" -Target C:\precious | Out-Null; New-Item -ItemType Junction "$env:windir\Temp\nr-link" -Target C:\precious | Out-Null
$r = Cmd 'fix' 'cleanup' 170; Check $r.ok "clean-up: $($r.out)"
Check (-not (Test-Path "$ut\nr-old.tmp") -and -not (Test-Path "$ut\nr-old\deep\a.tmp") -and -not (Test-Path "$env:windir\Temp\nr-old.tmp")) 'old temporary files are gone'
Check ((Test-Path "$ut\nr-new.tmp") -and (Test-Path "$env:windir\Temp\nr-new.tmp")) 'new ones stay'
Check (Test-Path C:\precious\keep.txt) 'and a planted link leads nowhere'
foreach ($k in 'avupdate', 'wuscan', 'avon') { $r = Cmd 'fix' $k 185; "  $k ok=$($r.ok): $($r.out)"; Check ($r.out -and $r.out -notmatch 'CategoryInfo|HRESULT|At line') "$k answers in plain words" }
$r = Cmd 'fix' 'format-c' 30; Check (-not $r.ok) 'a made-up fix is refused'
# the clock: the stand-in server pretends it is two hours later, so this PC looks wrong
Stop-Service vmictimesync, w32time -Force -ErrorAction SilentlyContinue; Post '/t/skew' @{s = 7200} | Out-Null; $real = Get-Date; $sw = [Diagnostics.Stopwatch]::StartNew()
$r = Cmd 'checkup' '' 110; $c = Json $r; "took $([int]$sw.Elapsed.TotalSeconds) s"; if (-not $c) { "answer: $($r | ConvertTo-Json -Compress)" }; Show $c; Get-Content "$pd\agent.log" | Where-Object { $_ -match 'checkup|fix:|tile cmd|cleanup' } | Select-Object -Last 25; Check ((Item $c 'clock').s -eq 'warn' -and (Item $c 'clock').d -match '2 hours behind') "notices a wrong clock: $((Item $c 'clock').d)"
$r = Cmd 'fix' 'clock' 100; $ahead = ((Get-Date) - $real - $sw.Elapsed).TotalMinutes; Check ($r.ok -and [math]::Abs($ahead - 120) -lt 3) "sets it by the server when no time server helps: $([int]$ahead) min on, $($r.out)"
Post '/t/skew' @{s = 0} | Out-Null; Set-Date ($real + $sw.Elapsed) | Out-Null; Start-Service w32time, vmictimesync -ErrorAction SilentlyContinue; Check (WaitFor 60 { (Cmd 'stats' '' 20).ok }) 'and the PC is still reachable after all that'

"--- the last 24 hours"
$j = Json (Cmd 'history' '' 30); $cpu = [Convert]::FromBase64String($j.cpu); $mem = [Convert]::FromBase64String($j.mem); $n = @($cpu | Where-Object { $_ -le 100 }).Count
Check ($cpu.Length -eq 1440 -and $mem.Length -eq 1440 -and $n -ge 1 -and $n -lt 60 -and @($mem | Where-Object { $_ -gt 0 -and $_ -le 100 }).Count -ge 1) "one sample a minute, $n so far"

"--- asking for help"
$r = Cmd 'helpicon' 'on' 60; $r.out; $lnk = @(Get-ChildItem "$env:PUBLIC\Desktop\Get help*.lnk")
Check ($r.ok -and $lnk.Count -eq 1 -and $lnk[0].BaseName -eq 'Get help from Support') "an icon on the desktop: $($lnk.Name)"
$s = (New-Object -ComObject WScript.Shell).CreateShortcut($lnk[0].FullName); Check ($s.TargetPath -eq "$pf\neiner-remote.exe" -and $s.Arguments -eq 'help') 'that runs the right thing'
Check (WaitFor 40 { (State).polls[0].info.helpIcon }) 'the dashboard knows about it'
$n0 = (State).help
Set-Content C:\help.ps1 "Start-Process '$pf\neiner-remote.exe' help -WindowStyle Hidden"
Start-Process $s.TargetPath $s.Arguments -Credential (New-Object PSCredential 'planter', (ConvertTo-SecureString $evil -AsPlainText -Force)) -WorkingDirectory C:\
Check (WaitFor 20 { (State).help -eq $n0 + 1 }) 'a standard user, with no special rights, can ask for help'
$r = Cmd 'run' $read 60; Check ($r.out -match 'I need some help' -and $r.out -match 'Support has been told') "the window says it got through: $(($r.out -split "`n" | Select-Object -Last 2) -join ' / ')"
Peek 'help'
Start-Process $s.TargetPath $s.Arguments; Start-Sleep 6; Check ((State).help -eq $n0 + 1) 'clicking again right away does not ask twice'
$r = Cmd 'helpicon' 'off' 60; Check ($r.ok -and -not (Test-Path "$env:PUBLIC\Desktop\Get help*.lnk")) 'the icon can be taken away'; $null = Cmd 'helpicon' 'on' 60
