# Installs the real product on a throwaway Windows machine and proves the parts that
# have failed on real PCs: seeing the sign-in screen, updating, and undoing a bad update.
$ErrorActionPreference = 'Continue'
$fail = 0
function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
function State { Invoke-RestMethod http://127.0.0.1:8099/t/state }
function Post($p, $o) { Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:8099$p" -Body ($o | ConvertTo-Json) -ContentType application/json }
function Cmd($c, $arg = '', $secs = 60) {
  $id = "$((Post '/t/cmd' @{cmd = $c; arg = $arg}).id)"
  for ($i = 0; $i -lt $secs; $i++) { $r = (State).results.$id; if ($r) { return $r }; Start-Sleep 1 }
}
function WaitFor($secs, [scriptblock]$t) { for ($i = 0; $i -lt $secs; $i += 2) { if (& $t) { return $true }; Start-Sleep 2 }; return $false }
function Ver { $s = State; if ($s.polls -and ($s.now - $s.polls[0].t) -lt 15) { $s.polls[0].info.version } }
$pf = "$env:ProgramFiles\NeinerRemote"; $pd = "$env:ProgramData\NeinerRemote"
"--- machine"; (Get-CimInstance Win32_OperatingSystem).Caption; query session; (Get-CimInstance Win32_VideoController).Name
Start-Process python -ArgumentList 'tests/e2e/server.py' -WindowStyle Hidden; Start-Sleep 3

"--- a user without admin rights got there first and planted a folder"
$evil = 'E2e-' + [guid]::NewGuid().ToString('N').Substring(0, 12); New-LocalUser planter -Password (ConvertTo-SecureString $evil -AsPlainText -Force) | Out-Null; Add-LocalGroupMember Users planter
New-Item -ItemType Directory $pd | Out-Null; Set-Content "$pd\nr-watchdog.ps1" 'planted'; Set-Content "$pd\extra.dll" 'planted'
icacls $pd /grant 'planter:(OI)(CI)F' /T /C | Select-Object -Last 1; icacls $pd /setowner planter /T /C | Select-Object -Last 1; "planted by $((Get-Acl $pd).Owner)"

"--- install from a self-configuring download"
$cfg = [Text.Encoding]::UTF8.GetBytes((@{server = 'http://127.0.0.1:8099'; key = 'testkey-e2e'; name = 'E2E PC'; update_pubkey = (Get-Content b/pub.txt -Raw).Trim()} | ConvertTo-Json -Compress))
$len = [BitConverter]::GetBytes([uint32]$cfg.Length); [Array]::Reverse($len)
[IO.File]::WriteAllBytes("$PWD\setup.exe", [IO.File]::ReadAllBytes("$PWD\b\a\neiner-remote.exe") + $cfg + $len + [Text.Encoding]::ASCII.GetBytes("NRCFG1`n`0"))
'' | & .\setup.exe
Check ((Get-Service NeinerRemote).Status -eq 'Running') 'service installed and running'
Check ((Get-FileHash "$pf\neiner-remote.exe").Hash -eq (Get-FileHash b/a/neiner-remote.exe).Hash) 'installed exe does not carry the host key'
Check (WaitFor 60 { (Ver) -eq '0.3.90' }) 'checks in'
"heartbeat: " + ((State).polls[0].info | ConvertTo-Json -Compress -Depth 5)
Start-Sleep 5
function Locked($p) { # SYSTEM and Administrators only, owned by one of them
  $a = Get-Acl $p; $ok = @('S-1-5-18', 'S-1-5-32-544')
  $who = @($a.Access | ForEach-Object { $_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value } | Sort-Object -Unique)
  $own = $a.GetOwner([Security.Principal.SecurityIdentifier]).Value
  $r = ($ok -contains $own) -and -not ($who | Where-Object { $ok -notcontains $_ }); if (-not $r) { "  $p owner=$own access=$who" | Out-Host }; $r
}
Check ((Locked $pd) -and (Locked "$pd\config.json") -and (Locked "$pd\agent.log")) 'data folder taken back: only SYSTEM and Administrators'
Get-ChildItem $pd | ForEach-Object { "  $($_.Name) owner=$((Get-Acl $_.FullName).Owner)" }
Check (-not (Test-Path "$pd\extra.dll") -and -not (Test-Path "$pd\nr-watchdog.ps1")) 'planted files are gone'
$wd = (Get-ScheduledTask 'NeinerRemote Watchdog').Actions[0]; Check ($wd.Execute -like '*\System32\*' -and $wd.Arguments -like "*$pf*") 'the SYSTEM task runs only from protected folders'
$v = (Get-Item "$pf\neiner-remote.exe").VersionInfo; Check ($v.FileDescription -eq 'neiner//remote' -and $v.FileVersion -eq '0.3.90') 'UAC and file properties show the app name and version'
$t = Get-ScheduledTask 'NeinerRemote Watchdog'
Check ($t -and -not $t.Settings.DisallowStartIfOnBatteries -and -not $t.Settings.StopIfGoingOnBatteries) 'watchdog exists and runs on battery'

"--- screen test on this machine's console"
$r = Cmd 'captest' '' 60; $r.out
Check ($r.ok) 'screen test ran'
Check ($r.out -match 'gdi:.*nonblack=(\d+)' -and [int]$Matches[1] -gt 0 -or $r.out -match 'visible=([1-9]\d*)') 'sees a real picture'
Check ($r.out -match 'stream: [1-9]\d* frames') 'encodes the picture'
$r = Cmd 'getlog' 'agent'; Check ($r.ok -and $r.out.Length -gt 200) 'agent log comes back'

"--- commands that used to hang, garble or crash"
$agent0 = (Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*agent*').ProcessId
$t0 = Get-Date; $r = Cmd 'run' "Start-Process ping.exe '-n 200 127.0.0.1' -NoNewWindow; 'started'" 60; Check ($r.ok -and $r.out -match 'started' -and ((Get-Date) - $t0).TotalSeconds -lt 30) "a program left running doesn't hold up the answer ($([int]((Get-Date) - $t0).TotalSeconds) s)"
Stop-Process -Name ping -Force -ErrorAction SilentlyContinue
$odd = "caf$([char]0xE9) $([char]0x2713) $([char]0x65E5)$([char]0x672C)"; $r = Cmd 'run' "'$odd'" 60; Check ($r.ok -and $r.out -eq $odd) "accents and symbols come back right: $($r.out)"
$r = Cmd 'run' "1..3 | ForEach-Object {`n  `$_ * 2`n}" 60; Check ($r.ok -and ($r.out -replace '\s+', ' ') -eq '2 4 6') "a command of several lines runs: $($r.out -replace '\s+', ' ')"
$r = Cmd 'run' 'Get-Item C:\nope-nope' 60; Check (-not $r.ok -or $r.out -match 'nope') 'an error comes back as text'
$r = Cmd 'kill' 'notepad' 30; Check (-not $r.ok -and $r.out -match "isn't a process ID") 'ending a process by name is explained'
$r = Cmd 'message' "a$([char]0)b" 30; Check ($r.ok) 'a message with a zero byte in it is shown'
$r = Cmd 'nonsense' '' 30; Check (-not $r.ok) 'an unknown command is refused'
$agent1 = (Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*agent*').ProcessId; Check ($agent0 -and $agent0 -eq $agent1) 'and the app never crashed on the way'
"--- quick look and chat"
function Peek($name) {
  $r = Cmd 'peek' '' 40; $b = $null
  if ($r.ok) { $b = [Convert]::FromBase64String(($r.out -replace '^data:image/jpeg;base64,', '')); [IO.File]::WriteAllBytes("$PWD\$name.jpg", $b) } else { $r.out }
  Check ($b -and $b.Length -gt 3000 -and $r.out.Length -lt 60000 -and $b[0] -eq 0xFF) "quick look: $name ($($b.Length) bytes)"
  if ($env:DUMP_VIDEO -and $b) { "===JPG $name"; [Convert]::ToBase64String($b) -replace '(.{3000})', "`$1`n"; '===END' }
}
$r = Cmd 'chat' 'Hi, is the printer still jamming?' 40; Check ($r.ok -and $r.out -eq 'shown') 'chat window opens'
# Types an answer into the window as the person would, from the PC's own desktop.
$answer = @'
Add-Type -Namespace W -Name U -MemberDefinition '[DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string t); [DllImport("user32.dll")] public static extern IntPtr GetDlgItem(IntPtr h, int id); [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern IntPtr SendMessage(IntPtr h, int m, IntPtr w, string l); [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, int m, IntPtr w, IntPtr l); [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);'
$h = [W.U]::FindWindow('NeinerRemoteChat', 'Chat with Support'); "visible=$([W.U]::IsWindowVisible($h))"
$null = [W.U]::SendMessage([W.U]::GetDlgItem($h, 102), 12, [IntPtr]::Zero, 'Yes, every time')
$null = [W.U]::PostMessage([W.U]::GetDlgItem($h, 102), 256, [IntPtr]13, [IntPtr]::Zero)
'@
$r = Cmd 'run' $answer 60; $r.out
Check ($r.out -match 'visible=True') 'chat window is on screen'
Check (WaitFor 20 { @((State).chat) -contains 'Yes, every time' }) 'the answer comes back'
1..8 | ForEach-Object { Post '/t/cmd' @{cmd = 'chat'; arg = "message number $_"} | Out-Null }; Start-Sleep 5
$read = @'
Add-Type -Namespace W -Name R -MemberDefinition '[DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string t); [DllImport("user32.dll")] public static extern IntPtr GetDlgItem(IntPtr h, int id); [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern IntPtr SendMessage(IntPtr h, int m, IntPtr w, System.Text.StringBuilder l);'
$b = New-Object Text.StringBuilder 60000; $null = [W.R]::SendMessage([W.R]::GetDlgItem([W.R]::FindWindow('NeinerRemoteChat', 'Chat with Support'), 101), 13, [IntPtr]60000, $b); $b.ToString()
'@
$r = Cmd 'run' $read 60; $seen = ([regex]::Matches($r.out, 'message number (\d)') | ForEach-Object { $_.Groups[1].Value }) -join ''; Check ($seen -eq '12345678') "eight quick messages appear in order: $seen"
Peek 'desktop'

. "$PSScriptRoot\health.ps1"

"--- lock screen: see it, type the password, get in"
$pw = 'E2e-' + [guid]::NewGuid().ToString('N').Substring(0, 12)
net user $env:USERNAME $pw | Out-Null
(Cmd 'lock').out; Start-Sleep 6
$r = Cmd 'captest' '' 60; $r.out
Check ($r.out -match 'screen is on Winlogon') 'PC is really locked'
Check ($r.out -match 'picture ok') 'sees the lock screen'
Check ($r.out -match 'keyboard/mouse on Winlogon') 'keyboard and mouse reach the lock screen'
Peek 'locked'
$pol = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'; "UAC: EnableLUA=$((Get-ItemProperty $pol).EnableLUA) user=$([Security.Principal.WindowsIdentity]::GetCurrent().User.Value)"
Set-ItemProperty $pol ConsentPromptBehaviorAdmin 2; Set-ItemProperty $pol PromptOnSecureDesktop 1; Set-ItemProperty $pol FilterAdministratorToken 1
# asked for by a standard user, like a parent's account: Windows wants an administrator's password
Set-Content C:\ask.ps1 "Start-Process cmd.exe '/c whoami /groups > C:\uac.txt' -Verb RunAs"
Set-Content C:\asker.ps1 "Start-Process powershell.exe '-NoProfile -ExecutionPolicy Bypass -File C:\ask.ps1' -WorkingDirectory C:\ -Credential (New-Object PSCredential 'planter', (ConvertTo-SecureString '$evil' -AsPlainText -Force))"
"create vdisk file=C:\small.vhd maximum=30`nselect vdisk file=C:\small.vhd`nattach vdisk`ncreate partition primary`nformat fs=ntfs quick`nassign letter=V" | Set-Content C:\dp.txt; (diskpart /s C:\dp.txt | Where-Object { $_ -match "DiskPart|rror" }) -join " | "; Test-Path V:\
& .\b\e2eviewer.exe http://127.0.0.1:8099 $pw session.h264
Check ($LASTEXITCODE -eq 0) 'remote session through the lock screen'
Start-Sleep 2; $l = @(Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*clipwatch*').Count; Check ($l -eq 0) "nothing watches the clipboard once nobody is connected ($l)"
Select-String clip,'lock key' "$pd\agent.log" | Select-Object -Last 40 | ForEach-Object Line
Get-Content "$pd\agent.log", "$pd\service.log" -Tail 25
"--- the app is killed"
$old = (Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*agent*').ProcessId; Stop-Process -Id $old -Force
Check (WaitFor 30 { $n = (Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*agent*').ProcessId; $n -and $n -ne $old }) 'it is running again within seconds'
Start-Sleep 5 # the stand-in server may still hand work to the check-in that died with the app
Check ((Cmd 'stats' '' 40).ok) 'and answers'
"--- waking another PC"
$mac = (State).polls[0].info.mac; Check ($mac -match '^([0-9a-f]{2}:){5}[0-9a-f]{2}$') "knows its own hardware address"
$r = Cmd 'wake' '02:00:00:aa:bb:cc' 30; $r.out; Check ($r.ok -and $r.out -match 'sent [1-9]') 'sends the wake-up packet'
if ($env:DUMP_VIDEO) { '===VIDEO'; [Convert]::ToBase64String([IO.File]::ReadAllBytes("$PWD\session.h264")) -replace '(.{3000})', "`$1`n"; '===END'
  if (Test-Path exact.png) { '===JPG exact'; [Convert]::ToBase64String([IO.File]::ReadAllBytes("$PWD\exact.png")) -replace '(.{3000})', "`$1`n"; '===END' } }
Start-Sleep 5

if (-not $env:QUICK) {
"--- good update"
Post '/t/release' @{dir = 'b/good'} | Out-Null; Start-Sleep 25; (Cmd 'check-update').out
Check (WaitFor 150 { (Ver) -eq '0.3.91' }) 'updated itself to 0.3.91'
Start-Sleep 6
Check (-not (Test-Path "$pd\nr-update-pending")) 'update confirmed'
Check (Test-Path "$pf\neiner-remote.exe.old") 'previous version kept for rollback'

"--- service stopped by something else"
Stop-Service NeinerRemote -Force
Check (WaitFor 200 { (Get-Service NeinerRemote).Status -eq 'Running' }) 'watchdog restarted it'
WaitFor 60 { (Ver) -eq '0.3.91' } | Out-Null

"--- the daily look, five minutes after the app starts"
Set-MpPreference -DisableRealtimeMonitoring $true -ErrorAction SilentlyContinue
Remove-Item "$pd\told.json" -ErrorAction SilentlyContinue; if (-not (Test-Path "$pd\problems.json")) { Set-Content "$pd\problems.json" '[]' }; (Get-Item "$pd\problems.json").LastWriteTime = (Get-Date).AddDays(-2)
$n0 = @((State).alerts).Count # the look after an earlier start may have come first
$null = Cmd 'restart-agent' '' 30
Check (WaitFor 480 { (Get-Item "$pd\problems.json").LastWriteTime -gt (Get-Date).AddMinutes(-9) }) 'checks itself once a day'; Get-Content "$pd\problems.json"
Start-Sleep 5; $al = @((State).alerts | Select-Object -Skip $n0); $al | Format-List | Out-String; $bad = @(Get-Content "$pd\problems.json" -Raw | ConvertFrom-Json | Where-Object s -eq 'bad')
Check ($al.Count -eq $bad.Count) "tells the helper about what is serious: $($bad.Count) serious, $($al.Count) told"

"--- broken update (this build crashes at startup)"
Post '/t/release' @{dir = 'b/bad'} | Out-Null; Start-Sleep 35; (Cmd 'check-update').out
Check (WaitFor 120 { (Get-FileHash "$pf\neiner-remote.exe").Hash -eq (Get-FileHash b/bad/neiner-remote.exe).Hash }) 'broken build was installed'
$t0 = Get-Date
Check (WaitFor 60 { -not (Ver) }) 'and it does break the PC (offline)'
Check (WaitFor 840 { (Ver) -eq '0.3.91' }) 'came back online on 0.3.91 by itself'
"took $([int]((Get-Date) - $t0).TotalMinutes) min"
"heartbeat: " + ((State).polls[0].info | ConvertTo-Json -Compress -Depth 5)
Check ((State).polls[0].info.rolledBack -match '0\.3\.92') 'reports the rollback'
Start-Sleep 35; (Cmd 'check-update').out; Start-Sleep 40
Check ((Ver) -eq '0.3.91') 'does not install the same broken version again'
$at = ((State).polls[0].info.rolledBack -split ' at ')[1]; $why = (Cmd 'run' ((node tests/web/why.mjs $at) -join "`n") 100).out
Check ($why -match 'never checked in; rolling back' -and $why -match 'service 0\.3\.92 starting' -and $why -match 'agent restart' -and $why -match '== Protection') 'finds out why'; $why
"--- an update that doesn't run on this PC"
$h0 = (Get-FileHash "$pf\neiner-remote.exe").Hash; $a0 = @(Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*agent*').ProcessId
Post '/t/release' @{dir = 'b/stuck'} | Out-Null; (Cmd 'check-update').out
Check (WaitFor 90 { (State).polls[0].info.updateBlocked.v -eq '0.3.93' }) "says that it doesn't run here: $((State).polls[0].info.updateBlocked | ConvertTo-Json -Compress)"
Check ((Get-FileHash "$pf\neiner-remote.exe").Hash -eq $h0 -and @(Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*agent*').ProcessId -eq $a0 -and (Ver) -eq '0.3.91' -and !(Test-Path "$pf\neiner-remote-next.exe")) 'and the PC never went offline for it'
$n0 = @(Select-String '0.3.93' "$pd\agent.log").Count; Restart-Service NeinerRemote; Check (WaitFor 60 { (Ver) -eq '0.3.91' }) 'a restart later'; Start-Sleep 60
Check (@(Select-String 'staged 0.3.93' "$pd\agent.log").Count -eq 1 -and (State).polls[0].info.updateBlocked.v -eq '0.3.93') 'it is not fetched again and again'

}
"--- the real server: setup code, own key, open line"
if ($env:REAL) {
  npm install --no-save --no-audit --no-fund miniflare@4 2>&1 | Select-Object -Last 1
  node tests/e2e/real.mjs b/good/neiner-remote.exe; $script:fail += $LASTEXITCODE
}

"--- logs"
foreach ($f in 'service', 'agent', 'watchdog') { "== $f"; Get-Content "$pd\$f.log" -Tail 60 -ErrorAction SilentlyContinue }
"--- uninstall"
'' | & "$pf\neiner-remote.exe" uninstall; Start-Sleep 5
Check (-not (Get-Service NeinerRemote -ErrorAction SilentlyContinue)) 'service removed'
Check (-not (Get-ScheduledTask 'NeinerRemote Watchdog' -ErrorAction SilentlyContinue)) 'watchdog removed'
Check (-not (Test-Path "$env:PUBLIC\Desktop\Get help*.lnk")) 'help icon removed'
"`n$fail failed"; exit $fail
