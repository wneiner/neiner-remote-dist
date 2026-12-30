# Why a PC is gone: what it says when it stops, when its service is taken away, and that a new key in the settings is picked up.
$ErrorActionPreference = 'Continue'; $fail = 0; $pd = "$env:ProgramData\NeinerRemote"; $env:LINE = '1'
function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
function State { Invoke-RestMethod http://127.0.0.1:8099/t/state }
function Until($secs, $f) { $t = Get-Date; while (((Get-Date) - $t).TotalSeconds -lt $secs) { if (& $f) { return $true }; Start-Sleep 1 }; return $false }
Start-Process python -ArgumentList 'tests/e2e/server.py' -WindowStyle Hidden; Start-Sleep 3
'' | & .\b\good\neiner-remote.exe install -quiet -server http://127.0.0.1:8099 -key testkey-e2e -name 'Gone PC' -helper Wade
Check (Until 60 { (State).lines -ge 1 }) 'online'
# setup got a new key, wrote it down and then couldn't go on: the program that runs has to find it
$c = Get-Content "$pd\config.json" -Raw | ConvertFrom-Json; $c.key = 'newkey-e2e'; [IO.File]::WriteAllText("$pd\config.json", ($c | ConvertTo-Json))
$n = (State).lines; Invoke-RestMethod http://127.0.0.1:8099/t/key -Method Post -Body '{"key":"newkey-e2e"}' | Out-Null
Check (Until 90 { (State).lines -gt $n }) 'a new key in the settings is picked up without a restart'
Check ((State).refused -ge 1) '   after the old one was refused'
$svc = (Get-Service | Where-Object Name -match 'neiner').Name; "service: $svc"
Check (-not (State).byes) 'no goodbye so far'
$t = Get-Date; Stop-Service $svc; "stopped after $([int]((Get-Date) - $t).TotalSeconds) s"
Check ((State).byes[-1].why -eq 'stopped') 'a service that is stopped says so'
$n = (State).lines; Start-Service $svc; Check (Until 40 { (State).lines -gt $n }) 'and is back after a start'
# taken away, as Windows Defender does it
$b = @((State).byes).Count; Get-Process neiner-remote | Stop-Process -Force; sc.exe delete $svc | Out-Null; Get-Process neiner-remote -ErrorAction SilentlyContinue | Stop-Process -Force
Check (Until 30 { -not (Get-Service $svc -ErrorAction SilentlyContinue) }) 'the service is gone'
Start-ScheduledTask 'NeinerRemote Watchdog'
Check (Until 90 { @((State).byes).Count -gt $b -and (State).byes[-1].why -eq 'gone' }) 'its watchdog tells the dashboard'
$b = @((State).byes).Count; Start-Sleep 5; Start-ScheduledTask 'NeinerRemote Watchdog'; Start-Sleep 20; Check (@((State).byes).Count -eq $b) '   once, not every minute'
Check (-not (Get-Service $svc -ErrorAction SilentlyContinue)) '   and puts nothing back on its own'
'' | & .\b\good\neiner-remote.exe install -quiet -server http://127.0.0.1:8099 -key newkey-e2e -name 'Gone PC' -helper Wade
$n = (State).lines; Check (Until 60 { (State).lines -ge $n -and (Get-Service $svc).Status -eq 'Running' }) 'setting it up again brings it back'
Start-ScheduledTask 'NeinerRemote Watchdog'; Check (Until 30 { -not (Test-Path "$pd\nr-gone-told") }) '   and the note about it goes away'
Get-Content "$pd\watchdog.log" -Tail 12; Get-Content "$pd\service.log" -Tail 14; Get-Content "$pd\agent.log" -Tail 60 | Select-String 'key|line|bye|check-in'
"`n$fail failed"; exit $fail
