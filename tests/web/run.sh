#!/bin/bash
# Everything that can be tested without Windows. Needs node, python3 with playwright, Google Chrome, ffmpeg.
# BROWSER=firefox (or webkit) ./run.sh does the page tests in that browser instead.
cd "$(dirname "$0")"; [ -d node_modules ] || npm install --no-audit --no-fund >/dev/null
[ -f /tmp/nr-test.h264 ] || [ "${BROWSER:-chrome}" != chrome ] || ffmpeg -v error -f lavfi -i testsrc2=size=1024x768:rate=30 -t 10 -c:v libx264 -profile:v baseline -pix_fmt yuv420p -bf 0 -g 150 -b:v 3M -f h264 /tmp/nr-test.h264
bad=0
fresh() { # a new, empty server; waits until the old one has let go of its ports
  pkill -f "^node srv.mjs"; for i in $(seq 40); do (echo >/dev/tcp/127.0.0.1/8790) 2>/dev/null || (echo >/dev/tcp/127.0.0.1/8791) 2>/dev/null || break; sleep .2; done
  node srv.mjs >/tmp/nr-srv.log 2>&1 & for i in $(seq 60); do curl -s -o /dev/null http://127.0.0.1:8790/ && break; sleep .3; done; }
all=("node server1.mjs" "node server2.mjs" "node server3.mjs" "node server4.mjs" "node server5.mjs" "node bodies.mjs" "python3 dashboard.py" "python3 manage.py" "python3 update.py" "python3 session.py" "python3 layout.py fit" "python3 layout.py axe keys leak" "python3 layout.py monkey" "python3 layout.py monkey phone" "python3 mixups.py" "python3 more.py" "python3 clip.py" "python3 picture.py" "python3 touch.py" "python3 phone.py" "python3 shrink.py" "python3 feel.py" "python3 slow.py" "python3 gone.py" "python3 chaos.py")
[ "${BROWSER:-chrome}" = chrome ] || all=("python3 dashboard.py" "python3 manage.py" "python3 update.py" "python3 session.py" "python3 layout.py fit" "python3 layout.py keys" "python3 layout.py monkey" "python3 layout.py monkey phone" "python3 mixups.py" "python3 more.py" "python3 clip.py" "python3 shrink.py")
for t in "${all[@]}"; do
  fresh; echo "== $t"; $t 2>/tmp/nr-err.log || { bad=$((bad+1)); grep -a Error /tmp/nr-err.log | tail -3; }
done
pkill -f "^node srv.mjs"; echo; echo "$bad of ${#all[@]} parts with a failure"; exit $bad
