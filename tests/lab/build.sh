#!/bin/bash
# The Linux app with a made-up screen and a line as bad as wanted, to try the real thing without either: bash build.sh OUTPUT
set -e; cd "$(dirname "$0")"; OUT=$1; L=$(mktemp -d); cp -r ../../linux/. "$L"; cp lab.go "$L/"; cp screen.c "$L/native/screen.c"; cd "$L"
python3 - <<'P'
import re
s=open('peer.go').read(); a="	se.SetSCTPRTOMax(350 * time.Millisecond)"; assert a in s; s=s.replace(a,a+"\n	labMux()(&se)"); n=s.count('ICEServers: ice'); assert n; s=s.replace('ICEServers: ice','ICEServers: nil'); open('peer.go','w').write(s) # with a way found over the internet it goes around the bad line
s=open('rate.go').read(); s=s.replace('import "time"','import (\n	"fmt"\n	"os"\n	"time"\n)\n\nvar rlog, _ = os.Create("/tmp/lab_rate.log")')
a="	r.kbps = min(max(r.kbps, rateFloorKbps), ceiling)\n"; assert s.count(a)==1
s=s.replace(a,a+'	fmt.Fprintf(rlog, "%s kbps %.0f drained %.0f sent %.0f buf %d over %.0f base %.0f rtt %.0f marks %d wall %.0f lost %.3f\\n", now.Format("05.000"), r.kbps, r.drained, float64(sent)*8/ms, buffered, over, r.line.base, rttMs, len(r.line.marks), r.wall, r.line.lost)\n'); open('rate.go','w').write(s)
s=open('stream.go').read()
s=s.replace("	seq := s.vseq\n","	seq := s.vseq\n	if key {\n		fmt.Fprintf(rlog, \"%s KEY %d bytes\\n\", ts.Format(\"05.000\"), len(payload))\n	}\n",1).replace("	lastKeyReq.Store(now)\n	wantKey.Store(true)","	fmt.Fprintf(rlog, \"%s ask\\n\", time.Now().Format(\"05.000\"))\n	lastKeyReq.Store(now)\n	wantKey.Store(true)",1)
if '"fmt"' not in s: s=s.replace('import (','import (\n	"fmt"',1)
open('stream.go','w').write(s)
P
bash build.sh "$OUT"
