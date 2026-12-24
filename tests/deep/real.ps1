# What was really released, on a real Windows: the version before updates itself to the newest. One step of the
# workflow at a time, so that it shows where it is when a machine goes silent.
param($step, $from, $to)
$ErrorActionPreference = 'Continue'; $fail = 0; $pd = "$env:ProgramData\NeinerRemote"
function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
function WaitFor($secs, [scriptblock]$t) { $end = (Get-Date).AddSeconds($secs); while ((Get-Date) -lt $end) { if (& $t) { return $true }; Start-Sleep 2 }; return $false }
function Pc { $ErrorActionPreference = 'Stop'; try { if (!$script:hd) { $script:hd = @{authorization = "Bearer $((Invoke-RestMethod -TimeoutSec 10 -Method Post http://127.0.0.1:8791/api/login -Body '{"password":"pw"}' -ContentType application/json).token)" } }; @((Invoke-RestMethod -TimeoutSec 10 http://127.0.0.1:8791/api/hosts -Headers $script:hd).hosts)[0] } catch { } }
switch ($step) {
  'files' {
    New-Item -ItemType Directory -Force rel, old | Out-Null
    gh release download "v$to" -R wneiner/neiner-remote-dist -D rel --clobber; gh release download "v$from" -R wneiner/neiner-remote-dist -p neiner-remote.exe -D old --clobber
    Get-FileHash rel\*, old\* | Format-Table -AutoSize | Out-String -Width 200
    Push-Location tests/web; npm install --no-audit --no-fund 2>&1 | Select-Object -Last 1; Pop-Location
  }
  'protect' {
    Set-MpPreference -DisableRealtimeMonitoring $false -DisableBehaviorMonitoring $false -DisableIOAVProtection $false -MAPSReporting 2 -SubmitSamplesConsent 1
    Get-MpPreference | Select-Object -ExpandProperty ExclusionPath -ErrorAction SilentlyContinue | ForEach-Object { Remove-MpPreference -ExclusionPath $_ }
    $mp = "$env:ProgramFiles\Windows Defender\MpCmdRun.exe"; & $mp -SignatureUpdate | Select-Object -Last 2; Start-Sleep 5
    Get-MpComputerStatus | Select-Object AMServiceEnabled, RealTimeProtectionEnabled, BehaviorMonitorEnabled, AntivirusSignatureVersion | Format-List | Out-String
    foreach ($f in 'old\neiner-remote.exe', 'rel\neiner-remote.exe') { $o = & $mp -Scan -ScanType 3 -File (Resolve-Path $f).Path -DisableRemediation; $o | Select-Object -Last 6; Check ($LASTEXITCODE -eq 0 -and ($o -join ' ') -match 'no threats') "nothing found in $f" }
  }
  'server' {
    # not a child of this step, or it ends with it
    Set-Content srv.cmd "cd /d `"$PWD`"`r`nset REL_EXE=$((Resolve-Path rel/neiner-remote.exe).Path)`r`nset REL_MAN=$((Resolve-Path rel/manifest.json).Path)`r`nset PATH=$env:PATH`r`n`"$((Get-Command node).Source)`" tests/web/srv.mjs >srv.log 2>srv.err"
    Invoke-CimMethod Win32_Process -MethodName Create -Arguments @{CommandLine = "cmd.exe /c `"$PWD\srv.cmd`"" } | Out-Null
    Check (WaitFor 60 { try { (Invoke-WebRequest http://127.0.0.1:8790/ -UseBasicParsing -TimeoutSec 5).StatusCode -eq 200 } catch { $false } }) 'the server is up'
    $null = Pc; $q = "INSERT OR REPLACE INTO release (id, version, manifest_url, bin_url) VALUES (1, '$to', 'http://127.0.0.1:8790/_rel/manifest.json', 'http://127.0.0.1:8790/_rel/neiner-remote.exe')"
    Invoke-RestMethod -Method Post http://127.0.0.1:8790/_sql -Body $q; "release: $(Invoke-RestMethod -Method Post http://127.0.0.1:8790/_sql -Body 'SELECT * FROM release' | ConvertTo-Json -Compress)"
  }
  'install' {
    '' | & .\old\neiner-remote.exe install -server http://127.0.0.1:8791 -key hk -name 'Real PC' -helper Wade
    Check (WaitFor 60 { (Pc).info.version -eq $from }) "$from is installed and online"
  }
  'update' {
    $t = Get-Date; $seen = ''; $ok = WaitFor 270 { $h = Pc; $s = "$($h.info.version) online=$($h.online)"; if ($s -ne $script:seen) { $script:seen = $s; Write-Host "$((Get-Date).ToString('HH:mm:ss')) $s" }; $h.info.version -eq $to -and $h.online }
    Check $ok "it updated itself to $to after $([int]((Get-Date) - $t).TotalSeconds) s"
  }
  'after' { Start-Sleep 60; $h = Pc; Check ($h.info.version -eq $to -and $h.online -and !(Test-Path "$pd\nr-update-pending")) 'and it stays' }
  'logs' {
    Get-Content srv.err -Tail 10
    "--- processes"; Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Format-Table ProcessId, SessionId, CommandLine -Wrap | Out-String -Width 200; Get-Service NeinerRemote | Out-String; Get-ChildItem "$env:ProgramFiles\Neiner*", $pd -ErrorAction SilentlyContinue | Out-String
    "--- what Windows says"; Get-MpThreatDetection -ErrorAction SilentlyContinue | Format-List | Out-String
    Get-WinEvent -FilterHashtable @{LogName = 'Microsoft-Windows-Windows Defender/Operational'; Id = 1116, 1117, 1121, 1006, 1015 } -MaxEvents 10 -ErrorAction SilentlyContinue | Format-List TimeCreated, Id, Message | Out-String
    Get-WinEvent -FilterHashtable @{LogName = 'System'; ProviderName = 'Service Control Manager' } -MaxEvents 80 -ErrorAction SilentlyContinue | Where-Object Message -match 'neiner' | Format-Table TimeCreated, Id, Message -Wrap | Out-String -Width 200
    Get-WinEvent -FilterHashtable @{LogName = 'Application'; Id = 1000, 1001 } -MaxEvents 9 -ErrorAction SilentlyContinue | Where-Object Message -match 'neiner' | Format-List TimeCreated, Message | Out-String
    "--- logs"; foreach ($l in 'service.log', 'watchdog.log', 'agent.log') { "== $l"; Get-Content "$pd\$l" -Tail 70 -ErrorAction SilentlyContinue }
  }
}
exit $fail
