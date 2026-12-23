# Shared by full.ps1 and old.ps1: a quiet machine, the real server on this PC, a relay, and a few helpers.
$ErrorActionPreference = 'Continue'; $fail = 0; function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
$exe = (Resolve-Path b/good/neiner-remote.exe).Path; $env:REL_EXE = $exe; $env:NR_URL = 'http://127.0.0.1:8791/'; $pd = "$env:ProgramData\NeinerRemote"
Push-Location tests/web; npm install --no-audit --no-fund 2>&1 | Select-Object -Last 1; Pop-Location
$ip = @(Find-NetRoute -RemoteIPAddress 1.1.1.1 -ErrorAction SilentlyContinue)[0].IPAddress; if (!$ip) { $ip = @(Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -notmatch '^(127|169)\.' })[0].IPAddress }; "relay at $ip"; $env:TURN_ADDR = "${ip}:3478"
# A new Windows 11 covers the screen with its welcome questions, opens a terminal that takes the keyboard, and asks about every server started here.
if ((Get-CimInstance Win32_OperatingSystem).ProductType -eq 1) { Get-Process WWAHost, UserOOBEBroker, wsl, WindowsTerminal -ErrorAction SilentlyContinue | Stop-Process -Force
  $w = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options\wsl.exe'; $null = New-Item $w -Force; Set-ItemProperty $w Debugger 'C:\Windows\System32\systray.exe' <# does nothing and ends #> } # on Server the terminal is the test runner's own
Set-NetFirewallProfile -All -NotifyOnListen False
(New-Object -ComObject WScript.Shell).SendKeys('{ESC}') # an open Start menu
Start-Process ./b/turn.exe "-public-ip $ip -users u=p" -RedirectStandardError turn.err -RedirectStandardOutput turn.log -WindowStyle Hidden
Start-Process node 'tests/web/srv.mjs' -RedirectStandardOutput srv.log -RedirectStandardError srv.err -WindowStyle Hidden
for ($i = 0; $i -lt 60; $i++) { try { $null = Invoke-WebRequest http://127.0.0.1:8790/ -UseBasicParsing; break } catch { Start-Sleep 1 } }
$tok = (Invoke-RestMethod -Method Post http://127.0.0.1:8791/api/login -Body '{"password":"pw"}' -ContentType application/json).token; $hd = @{authorization = "Bearer $tok" }
function Hosts { (Invoke-RestMethod http://127.0.0.1:8791/api/hosts -Headers $hd).hosts }
function WaitFor($secs, [scriptblock]$t) { for ($i = 0; $i -lt $secs; $i += 2) { if (& $t) { return $true }; Start-Sleep 2 }; return $false }
