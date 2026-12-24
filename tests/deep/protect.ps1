# Turns Windows' virus protection fully on, as at home, and lets it look at two released versions.
param($from, $to)
New-Item -ItemType Directory -Force b/good, old | Out-Null
gh release download "v$to" -R wneiner/neiner-remote-dist -D b/good --clobber; gh release download "v$from" -R wneiner/neiner-remote-dist -p neiner-remote.exe -D old --clobber
$fail = 0; function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
"--- virus protection"
Set-Service WinDefend -StartupType Automatic -ErrorAction SilentlyContinue; Start-Service WinDefend -ErrorAction SilentlyContinue
Set-MpPreference -DisableRealtimeMonitoring $false -DisableBehaviorMonitoring $false -DisableIOAVProtection $false -MAPSReporting 2 -CloudBlockLevel 4 -CloudExtendedTimeout 50 -ErrorAction Continue
Get-MpPreference | Select-Object -ExpandProperty ExclusionPath -ErrorAction SilentlyContinue | ForEach-Object { Remove-MpPreference -ExclusionPath $_ }
& "$env:ProgramFiles\Windows Defender\MpCmdRun.exe" -SignatureUpdate | Select-Object -Last 2; Start-Sleep 5
Get-MpComputerStatus | Select-Object AMServiceEnabled, RealTimeProtectionEnabled, BehaviorMonitorEnabled, AntivirusSignatureVersion, AntivirusSignatureLastUpdated | Format-List | Out-String
$mp = Get-ChildItem "$env:ProgramData\Microsoft\Windows Defender\Platform\*\MpCmdRun.exe", "$env:ProgramFiles\Windows Defender\MpCmdRun.exe" -ErrorAction SilentlyContinue | Select-Object -First 1
& $mp.FullName -ValidateMapsConnection | Select-Object -Last 3
foreach ($f in 'old\neiner-remote.exe', 'b\good\neiner-remote.exe') { $o = & $mp.FullName -Scan -ScanType 3 -File (Resolve-Path $f).Path -DisableRemediation; $o | Select-Object -Last 8; Check ($LASTEXITCODE -eq 0 -and ($o -join ' ') -match 'no threats') "nothing found in $f" }
exit $fail
