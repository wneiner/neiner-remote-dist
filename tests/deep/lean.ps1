# How little the app uses on real Windows: nobody there, the dashboard open, a still and a moving picture.
. $PSScriptRoot/common.ps1
$l = Invoke-RestMethod -Method Post http://127.0.0.1:8791/api/installer/link -Headers $hd -Body '{"name":"Real PC"}' -ContentType application/json
Invoke-WebRequest "http://127.0.0.1:8791/get/$($l.code)/setup" -OutFile "neiner-remote-setup-$($l.code).exe" -UserAgent 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)'
'' | & ".\neiner-remote-setup-$($l.code).exe" install -server http://127.0.0.1:8791
Check (WaitFor 60 { (Hosts)[0].online }) 'online'
pip install -q playwright pillow numpy psutil 2>&1 | Select-Object -Last 1
$env:PYTHONIOENCODING = 'utf-8'; $env:BROWSER = 'msedge'; python tests/deep/lean.py 2>&1 | ForEach-Object { "$_" }; if ($LASTEXITCODE) { $fail++ }
Get-Content "$pd\agent.log" | Select-Object -Last 40
exit $fail
