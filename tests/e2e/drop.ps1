# The network goes away and comes back, in the ways it does: how long until the PC is reachable again?
# DROP_EXE=released runs the same against the version people have now, to compare.
$ErrorActionPreference = 'Continue'; $fail = 0; $pd = "$env:ProgramData\NeinerRemote"; $env:LINE = '1'
function Check($ok, $what) { if ($ok) { "PASS  $what" } else { "FAIL  $what"; $script:fail++ } }
function State { Invoke-RestMethod http://127.0.0.1:8099/t/state }
function Wire($m) { Invoke-RestMethod "http://127.0.0.1:8097/$m" | Out-Null }
function Agent { (Get-CimInstance Win32_Process -Filter "Name='neiner-remote.exe'" | Where-Object CommandLine -like '*agent*').ProcessId }
function Back($secs, $n) { $t = Get-Date; while (((Get-Date) - $t).TotalSeconds -lt $secs) { if ((State).lines -gt $n) { return [int]((Get-Date) - $t).TotalSeconds }; Start-Sleep 1 }; return -1 }
Start-Process python -ArgumentList 'tests/e2e/server.py' -WindowStyle Hidden; Start-Process python -ArgumentList 'tests/e2e/wire.py' -WindowStyle Hidden; Start-Sleep 3
$exe = '.\b\good\neiner-remote.exe'; if ($env:DROP_EXE) { gh release download v0.4.2 -R wneiner/neiner-remote-dist -p neiner-remote.exe -D rel; $exe = '.\rel\neiner-remote.exe' }
'' | & $exe install -quiet -server http://127.0.0.1:8098 -key testkey-e2e -name 'Drop PC' -helper Wade
Check ((Back 60 0) -ge 0) 'online'
Start-Sleep 70; $a = Agent
foreach ($c in @(@('stall', 30, 'a 30 second hiccup'), @('stall', 240, 'four minutes of dead Wi-Fi'), @('refuse', 420, 'the internet gone for seven minutes'))) {
  $n = (State).lines; Wire $c[0]; Start-Sleep $c[1]; Wire 'pass'; $s = Back 400 $n
  Check ($s -ge 0 -and $s -le 60) "$($c[2]): fully back after $s s"; Start-Sleep 65
}
Check ($a -and (Agent) -eq $a) 'all that with the same program running: nothing was taken for a hang'
# Windows reports a network change while the outage is over: no waiting
$n = (State).lines; Wire 'stall'; Start-Sleep 200; Wire 'pass'; netsh interface ipv4 add address "Loopback Pseudo-Interface 1" 10.99.0.1 255.255.255.255 | Out-Null
$s = Back 400 $n; Check ($s -ge 0 -and $s -le 45) "network change reported by Windows: back after $s s"; Start-Sleep 60
# the address changes under a line that still works: it stays
$n = (State).lines; netsh interface ipv4 add address "Loopback Pseudo-Interface 1" 10.99.0.2 255.255.255.255 | Out-Null; Start-Sleep 20; Check ((State).lines -eq $n) 'a good line survives a network change'
# the whole program frozen, which Windows calls running
$a = Agent; Add-Type -Namespace N -Name T -MemberDefinition '[DllImport("ntdll.dll")] public static extern int NtSuspendProcess(IntPtr h); [DllImport("kernel32.dll")] public static extern IntPtr OpenProcess(int a, bool i, int p);'
$n = (State).lines; "suspend: $([N.T]::NtSuspendProcess([N.T]::OpenProcess(0x1F0FFF, $false, $a)))"; $s = Back 480 $n
Check ($s -ge 0 -and (Agent) -ne $a) "a frozen program is replaced by itself after $s s"
Get-Content "$pd\service.log" -Tail 12; Get-Content "$pd\agent.log" -Tail 90 | Select-String 'line|check-in|back online|sign of life|network'
"`n$fail failed"; exit $fail
