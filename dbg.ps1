function Pic($n) { Add-Type -AssemblyName System.Windows.Forms, System.Drawing; $b = [Windows.Forms.SystemInformation]::VirtualScreen; $i = New-Object Drawing.Bitmap $b.Width, $b.Height; $g = [Drawing.Graphics]::FromImage($i); try { $g.CopyFromScreen(0, 0, 0, 0, $i.Size) } catch { "no pic $_"; return }; $s = New-Object Drawing.Bitmap $i, 640, 480; $m = New-Object IO.MemoryStream; $s.Save($m, 'Jpeg'); "===JPG $n"; [Convert]::ToBase64String($m.ToArray()); "===END" }
Get-CimInstance Win32_OperatingSystem | % { $_.Caption + ' ' + $_.BuildNumber }
$k = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'; Get-ItemProperty $k | Out-String
Set-ItemProperty $k ConsentPromptBehaviorAdmin 5; Set-ItemProperty $k PromptOnSecureDesktop 1; Set-ItemProperty $k FilterAdministratorToken 1 -Type DWord
Set-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon' AutoRestartShell 0 -Type DWord
whoami /user; Get-CimInstance Win32_Process -Filter "name='explorer.exe' or name='sihost.exe' or name='userinit.exe'" | ft ProcessId, ParentProcessId, SessionId, CommandLine
$pw = 'Aa1' + [guid]::NewGuid().ToString('N').Substring(0, 14); net user $env:USERNAME $pw
$null = Register-ScheduledTask person -Force -User SYSTEM -RunLevel Highest -Action (New-ScheduledTaskAction -Execute "$PWD\person.exe" -Argument "shell $env:USERNAME $pw"); Start-ScheduledTask person
for ($i = 0; $i -lt 45; $i += 3) { Start-Sleep 3; "$i s: $((Get-Process explorer, consent, rundll32, sihost -ErrorAction SilentlyContinue | % { "$($_.Name) $($_.Id)" }) -join ', ')" }
Get-Content C:\person.log; Pic after
Get-WinEvent -FilterHashtable @{LogName = 'Application'; StartTime = (Get-Date).AddMinutes(-3) } -ErrorAction SilentlyContinue | ? { $_.Message -match 'explorer' } | select -First 5 | fl TimeCreated, Message
Get-Content C:\Users\Public\person.*.txt -ErrorAction SilentlyContinue
