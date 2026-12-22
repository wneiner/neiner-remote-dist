#!/bin/sh
# Rebuild everything (Linux or WSL with Go 1.24+ and mingw-w64 installed).
set -e
cd "$(dirname "$0")"
python3 - <<'PY'
import json
html=open('worker/client.html').read()
src=open('worker/worker.src.js').read()
open('worker/neiner-remote-worker.js','w').write(src.replace('__CLIENT_HTML__', json.dumps(html)))
PY
cd agent
./res.sh
GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++ \
  go build -trimpath -ldflags '-s -w -extldflags "-static"' -o ../neiner-remote.exe .
echo "built neiner-remote.exe and worker/neiner-remote-worker.js"
