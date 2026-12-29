#!/bin/bash
# Which ways of opening the keyboard a moment after a tap work in real browsers on Android.
cd "$(dirname "$0")"; python3 -m http.server 8790 >/tmp/web.log 2>&1 &
adb wait-for-device; adb root; sleep 3; adb reverse tcp:8790 tcp:8790; adb shell settings put secure show_ime_with_hard_keyboard 1
adb shell wm size; adb shell pm list packages | grep -iE "chrome|firefox"
adb install -r /tmp/fx.apk; 
shot(){ adb exec-out screencap -p > /tmp/s.png; python3 -c "
from PIL import Image;import io,base64
i=Image.open('/tmp/s.png').convert('RGB');i.thumbnail((360,700));b=io.BytesIO();i.save(b,'JPEG',quality=45);print('SHOT $1',base64.b64encode(b.getvalue()).decode())"; }
shown(){ adb shell dumpsys input_method | grep -oE "mInputShown=(true|false)" | head -1; }
try(){ # app component, mode, delay
 adb shell am start -n "$1" -a android.intent.action.VIEW -d "'http://localhost:8790/kb.html?m=$2&d=$3&r=$RANDOM'" >/dev/null; sleep ${4:-7}
 adb shell input tap 500 900; sleep 3; echo "RESULT $1 $2 $3 $(shown)"; shot "${1//[^a-z]/_}_$2_$3"; adb shell input keyevent 111; adb shell input keyevent 4; sleep 1; }
FX=org.mozilla.firefox/org.mozilla.fenix.IntentReceiverActivity
adb shell am start -n $FX -a android.intent.action.VIEW -d http://localhost:8790/kb.html; sleep 45; shot fx_first
CH=com.android.chrome/com.google.android.apps.chrome.Main
adb shell 'echo "chrome --disable-fre --no-default-browser-check --no-first-run" > /data/local/tmp/chrome-command-line'; adb shell am set-debug-app --persistent com.android.chrome
past(){ for i in 1 2 3 4 5 6 7; do adb shell uiautomator dump /sdcard/u.xml >/dev/null 2>&1; adb pull -q /sdcard/u.xml /tmp/u.xml >/dev/null 2>&1; P=$(python3 -c "
import re
t=open('/tmp/u.xml').read()
for w in ['Not now','Skip','No thanks','Continue','Start browsing','Allow','Dismiss','Got it','Close']:
    m=re.search(r'(?:text|content-desc)=\"'+w+r'[^\"]*\"[^>]*bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]\"',t)
    if m: a=list(map(int,m.groups())); print((a[0]+a[2])//2,(a[1]+a[3])//2,w); break
"); echo "PAST $P"; [ -z "$P" ] && break; adb shell input tap $(echo $P | cut -d' ' -f1,2); sleep 5; done; }
adb shell am start -n $FX -a android.intent.action.VIEW -d http://localhost:8790/kb.html; sleep 8; past; shot fx_past; adb shell am start -n $FX -a android.intent.action.VIEW -d http://localhost:8790/kb.html; sleep 6; past; shot fx_ready
for b in $FX; do for t in "late 0" "late 150" "late 400" "late 900" "late 2000" "flip 300" "reflip 300"; do try $b $t; done; done
grep say /tmp/web.log | tail -60
