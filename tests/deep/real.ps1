# What was really released, on a real Windows with its virus protection on: the version before updates itself to the newest.
param($from, $to)
New-Item -ItemType Directory -Force b/good, old | Out-Null
gh release download "v$to" -R wneiner/neiner-remote-dist -D b/good --clobber; gh release download "v$from" -R wneiner/neiner-remote-dist -p neiner-remote.exe -D old --clobber
$env:REL_MAN = (Resolve-Path b/good/manifest.json).Path
. $PSScriptRoot/common.ps1
"--- virus protection"
Set-Service WinDefend -StartupType Automatic -ErrorAction SilentlyContinue; Start-Service WinDefend -ErrorAction SilentlyContinue
Set-MpPreference -DisableRealtimeMonitoring $false -DisableBehaviorMonitoring $false -DisableIOAVProtection $false -MAPSReporting 2 -CloudBlockLevel 4 -CloudExtendedTimeout 50 -ErrorAction Continue
Get-MpPreference | Select-Object -ExpandProperty ExclusionPath -ErrorAction SilentlyContinue | ForEach-Object { Remove-MpPreference -ExclusionPath $_ }
Update-MpSignature -ErrorAction Continue; Start-Sleep 5
Get-MpComputerStatus | Select-Object AMServiceEnabled, RealTimeProtectionEnabled, BehaviorMonitorEnabled, AntivirusSignatureVersion, AntivirusSignatureLastUpdated | Format-List | Out-String
$mp = Get-ChildItem "$env:ProgramData\Microsoft\Windows Defender\Platform\*\MpCmdRun.exe", "$env:ProgramFiles\Windows Defender\MpCmdRun.exe" -ErrorAction SilentlyContinue | Select-Object -First 1
& $mp.FullName -ValidateMapsConnection | Select-Object -Last 3
foreach ($f in 'old\neiner-remote.exe', 'b\good\neiner-remote.exe') { $o = & $mp.FullName -Scan -ScanType 3 -File (Resolve-Path $f).Path -DisableRemediation; $o | Select-Object -Last 8; Check ($LASTEXITCODE -eq 0 -and ($o -join ' ') -match 'no threats') "nothing found in $f" }
"--- $from installs, and updates itself to $to"
'' | & .\old\neiner-remote.exe install -server http://127.0.0.1:8791 -key hk -name 'Real PC' -helper Wade
Check (WaitFor 60 { @(Hosts).Count -and @(Hosts)[0].info.version -eq $from }) "$from is installed and online"
$t = Get-Date; $ok = WaitFor 1500 { $h = @(Hosts)[0]; $h.info.version -eq $to -and $h.online }
Check $ok "it updated itself to $to after $([int]((Get-Date) - $t).TotalSeconds) s"
Start-Sleep 150; Check (@(Hosts)[0].info.version -eq $to -and @(Hosts)[0].online -and (Test-Path "$pd\nr-update-pending") -eq $false) 'and it stays'
"--- what Windows says"; Get-MpThreatDetection -ErrorAction SilentlyContinue | Format-List | Out-String; Get-WinEvent -FilterHashtable @{LogName = 'Microsoft-Windows-Windows Defender/Operational'; Id = 1116, 1117, 1121, 1006, 1015 } -MaxEvents 10 -ErrorAction SilentlyContinue | Format-List TimeCreated, Id, Message | Out-String
Get-WinEvent -FilterHashtable @{LogName = 'System'; ProviderName = 'Service Control Manager' } -MaxEvents 60 -ErrorAction SilentlyContinue | Where-Object Message -match 'neiner' | Format-Table TimeCreated, Id, Message -Wrap | Out-String -Width 200
Get-WinEvent -FilterHashtable @{LogName = 'Application'; Id = 1000, 1001 } -MaxEvents 5 -ErrorAction SilentlyContinue | Where-Object Message -match 'neiner' | Format-List TimeCreated, Message | Out-String
"--- logs"; Get-Content "$pd\service.log", "$pd\watchdog.log", "$pd\agent.log" -ErrorAction SilentlyContinue | Select-String -NotMatch 'heartbeat' | Select-Object -Last 120 | ForEach-Object Line
"`n$fail failed"; exit $fail
