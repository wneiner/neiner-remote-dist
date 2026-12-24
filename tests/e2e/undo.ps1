# "Update now" on a PC with an old version, with a new one that doesn't work there: it has to end up online again.
$ErrorActionPreference = 'Continue'; $fail = 0; $pf = "$env:ProgramFiles\NeinerRemote"; $pd = "$env:ProgramData\NeinerRemote"
function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
function State { Invoke-RestMethod http://127.0.0.1:8099/t/state }
function Ver { $s = State; if ($s.polls -and ($s.now - $s.polls[0].t) -lt 15) { $s.polls[0].info.version } }
function WaitFor($secs, [scriptblock]$t) { $end = (Get-Date).AddSeconds($secs); while ((Get-Date) -lt $end) { if (& $t) { return $true }; Start-Sleep 2 }; return $false }
Start-Process python -ArgumentList 'tests/e2e/server.py' -WindowStyle Hidden; Start-Sleep 3
gh release download v0.3.10 -R wneiner/neiner-remote-dist -p neiner-remote.exe -D old
$to = '-server', 'http://127.0.0.1:8099', '-key', 'testkey-e2e', '-name', 'Old PC', '-helper', 'Wade'
'' | & .\old\neiner-remote.exe install @to
Check (WaitFor 60 { (Ver) -eq '0.3.10' }) '0.3.10 is installed and online'
'' | & .\b\bad\neiner-remote.exe install -quiet @to
Check ((Get-Content "$pd\nr-update-pending" -Raw) -match '0\.3\.10 -> 0\.3\.92' -and (Get-FileHash "$pf\neiner-remote.exe.old").Hash -eq (Get-FileHash old\neiner-remote.exe).Hash) 'the old version is kept'
$t = Get-Date; Check (WaitFor 60 { -not (Ver) }) 'the new one does not work here (offline)'
Check (WaitFor 780 { (Ver) -eq '0.3.10' }) "back online on 0.3.10 by itself after $([int]((Get-Date) - $t).TotalMinutes) min"
'' | & .\b\good\neiner-remote.exe install -quiet @to
Check (WaitFor 60 { (Ver) -eq '0.3.91' }) 'a version that works goes in as ever'
Start-Sleep 20; Check (!(Test-Path "$pd\nr-update-pending")) 'and stays'
Get-Content "$pd\install.log", "$pd\watchdog.log", "$pd\service.log" -Tail 30 -ErrorAction SilentlyContinue
"`n$fail failed"; exit $fail
