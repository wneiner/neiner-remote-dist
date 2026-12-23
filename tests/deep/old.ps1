# A PC with a version that is too old to update itself, brought up to date from the dashboard with one click:
# real 0.3.10, real Windows permission question, real browser on the page.
. $PSScriptRoot/common.ps1
gh release download v0.3.10 -R wneiner/neiner-remote-dist -p neiner-remote.exe -D old
'' | & .\old\neiner-remote.exe install -server http://127.0.0.1:8791 -key hk -name 'Old PC' -helper Wade
Check (WaitFor 40 { @(Hosts).Count -and @(Hosts)[0].info.version -eq '0.3.10' }) "0.3.10 is installed and online"
$id = @(Hosts)[0].id
# ask before anything gets admin rights, on the separate dark screen, as every Windows does out of the box
$k = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'; "UAC was: $((Get-ItemProperty $k | Select-Object EnableLUA, ConsentPromptBehaviorAdmin, PromptOnSecureDesktop | ConvertTo-Json -Compress))"
Set-ItemProperty $k ConsentPromptBehaviorAdmin 5; Set-ItemProperty $k PromptOnSecureDesktop 1; Set-ItemProperty $k FilterAdministratorToken 1 -Type DWord; Set-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon' AutoRestartShell 0 -Type DWord
# The desktop of a test machine runs as administrator and never asks. Start it again the way a normal sign-in does.
function AsPerson($user, $pw) {
  Remove-Item C:\person.log -ErrorAction SilentlyContinue
  $null = Register-ScheduledTask person -Force -User SYSTEM -RunLevel Highest -Action (New-ScheduledTaskAction -Execute "$PWD\b\person.exe" -Argument "shell $user $pw"); Start-ScheduledTask person; $null = WaitFor 70 { (Get-Content C:\person.log -ErrorAction SilentlyContinue) -match 'sign-in: [12]|failed|desktop' }; Start-Sleep 1
  $l = Get-Content C:\person.log -ErrorAction SilentlyContinue; Write-Host ($l -join '; '); ($l -match 'administrator 0') -and !($l -match 'administrator 1')
}
$pw = 'Aa1' + [guid]::NewGuid().ToString('N').Substring(0, 14)
net user $env:USERNAME $pw | Out-Null; $asked = AsPerson $env:USERNAME $pw
if (!$asked) { # the built-in administrator is never asked on some versions: a second administrator is
  net user Mom $pw /add | Out-Null; net localgroup Administrators Mom /add | Out-Null; icacls $env:USERPROFILE /grant 'Mom:(OI)(CI)RX' /q | Out-Null
  $asked = AsPerson Mom $pw
}
Check $asked 'the desktop runs without administrator rights, like at home'
Start-Sleep 5
pip install -q playwright pillow numpy 2>&1 | Select-Object -Last 1
$env:BROWSER = 'msedge'; $env:PYTHONIOENCODING = 'utf-8'; python tests/deep/old.py 2>&1 | ForEach-Object { "$_" }; if ($LASTEXITCODE) { $script:fail++ }
Check (WaitFor 60 { $h = @(Hosts); $h.Count -eq 1 -and $h[0].id -eq $id -and $h[0].info.version -notmatch '^0\.3' -and $h[0].online }) "same PC, one entry, new version: $((Hosts | ConvertTo-Json -Depth 5 -Compress))"
Check ((Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager' -ErrorAction SilentlyContinue).PendingFileRenameOperations -match 'neiner-remote-setup') 'the installer is deleted at the next restart'
Check (-not (Get-Process neiner-remote-setup* -ErrorAction SilentlyContinue)) 'no installer window is left open'
"--- logs"; Get-Content "$pd\install.log", "$pd\agent.log" -ErrorAction SilentlyContinue | Select-String -NotMatch 'heartbeat|capture open|audio open' | Select-Object -Last 90 | ForEach-Object Line
"`n$fail failed"; exit $fail
