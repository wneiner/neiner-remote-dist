# Real page + real server code + real app + real browsers, all on this Windows machine. Starts with the
# old 0.3.10 app, because that is what a PC that can't update itself has when the new setup is run on it.
$ErrorActionPreference = 'Continue'; $fail = 0; function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
$exe = (Resolve-Path b/good/neiner-remote.exe).Path; $env:REL_EXE = $exe; $env:NR_URL = 'http://127.0.0.1:8791/'; $pd = "$env:ProgramData\NeinerRemote"
Push-Location tests/web; npm install --no-audit --no-fund 2>&1 | Select-Object -Last 1; Pop-Location
$ip = @(Find-NetRoute -RemoteIPAddress 1.1.1.1 -ErrorAction SilentlyContinue)[0].IPAddress; if (!$ip) { $ip = @(Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -notmatch '^(127|169)\.' })[0].IPAddress }; "relay at $ip"; $env:TURN_ADDR = "${ip}:3478"
# A new Windows 11 covers the screen with its welcome questions, opens a terminal that takes the keyboard, and asks about every server started here.
if ((Get-CimInstance Win32_OperatingSystem).ProductType -eq 1) { Get-Process WWAHost, UserOOBEBroker, wsl, WindowsTerminal -ErrorAction SilentlyContinue | Stop-Process -Force } # on Server the terminal is the test runner's own
Set-NetFirewallProfile -All -NotifyOnListen False
(New-Object -ComObject WScript.Shell).SendKeys('{ESC}') # an open Start menu
Start-Process ./b/turn.exe "-public-ip $ip -users u=p" -RedirectStandardError turn.err -RedirectStandardOutput turn.log -WindowStyle Hidden
Start-Process node 'tests/web/srv.mjs' -RedirectStandardOutput srv.log -RedirectStandardError srv.err -WindowStyle Hidden
for ($i = 0; $i -lt 60; $i++) { try { $null = Invoke-WebRequest http://127.0.0.1:8790/ -UseBasicParsing; break } catch { Start-Sleep 1 } }
$tok = (Invoke-RestMethod -Method Post http://127.0.0.1:8791/api/login -Body '{"password":"pw"}' -ContentType application/json).token; $hd = @{authorization = "Bearer $tok" }
function Hosts { (Invoke-RestMethod http://127.0.0.1:8791/api/hosts -Headers $hd).hosts }
function WaitFor($secs, [scriptblock]$t) { for ($i = 0; $i -lt $secs; $i += 2) { if (& $t) { return $true }; Start-Sleep 2 }; return $false }
"--- setup over an old version"
gh release download v0.3.10 -R wneiner/neiner-remote-dist -p neiner-remote.exe -D old
'' | & .\old\neiner-remote.exe install -server http://127.0.0.1:8791 -key hk -name 'Old PC' -helper Wade
Check (WaitFor 40 { (Hosts)[0].info.version -eq '0.3.10' }) "0.3.10 is installed and online: $((Hosts | ConvertTo-Json -Depth 5 -Compress))"
$l = Invoke-RestMethod -Method Post http://127.0.0.1:8791/api/installer/link -Headers $hd -Body '{"name":"Real PC"}' -ContentType application/json
Invoke-WebRequest "http://127.0.0.1:8791/get/$($l.code)/setup" -OutFile "neiner-remote-setup-$($l.code).exe" -UserAgent 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)'
$t0 = Get-Date; '' | & ".\neiner-remote-setup-$($l.code).exe" install -server http://127.0.0.1:8791
Check (WaitFor 60 { $h = @(Hosts); $h.Count -eq 1 -and $h[0].name -eq 'Real PC' -and $h[0].info.version -ne '0.3.10' -and $h[0].online }) "the new one takes over in $([int]((Get-Date) - $t0).TotalSeconds) s, same PC, one entry: $((Hosts | ConvertTo-Json -Depth 5 -Compress))"
Check (@(Get-Process neiner-remote).Count -le 3 -and (Get-Service NeinerRemote).Status -eq 'Running') "nothing of the old one is left running: $((Get-Process neiner-remote | ForEach-Object Path) -join ', ')"
"--- browsers"
pip install -q playwright pillow numpy 2>&1 | Select-Object -Last 1; python -m playwright install firefox 2>&1 | Select-Object -Last 1
"--- how fast does Windows hand over pictures"
$c = Start-Process python 'tests/deep/chart.py rate.log move' -PassThru -NoNewWindow; Start-Sleep 5; ./b/dxrate.exe; Stop-Process $c -Force; Start-Sleep 1
foreach ($b in $env:BROWSERS -split ',') { "== $b"; $env:BROWSER = $b; $env:PYTHONIOENCODING = 'utf-8'; python tests/deep/full.py 2>&1 | ForEach-Object { "$_" }; if ($LASTEXITCODE) { $script:fail++ }; Get-Process python -ErrorAction SilentlyContinue | Stop-Process -Force; Start-Sleep 2 }
"--- logs"; Get-Content "$pd\agent.log" | Select-String -NotMatch heartbeat | Select-Object -Last 160 | ForEach-Object Line; Get-Content srv.err, turn.err -Tail 10
"`n$fail failed"; exit $fail
