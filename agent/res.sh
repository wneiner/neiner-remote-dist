#!/bin/sh
# Puts the icon, the Windows manifest and the current version into rsrc_windows_amd64.syso.
# Run before every build: UAC and the file's Properties show what is in here.
set -e
cd "$(dirname "$0")"
v=$(sed -n 's/^\s*version\s*=\s*"\([0-9.]*\)".*/\1/p' main.go | head -1)
sed "s/@V@/$v/g; s/@V4@/$(echo "$v" | tr . ,),0/g" app.rc.in > app.rc
x86_64-w64-mingw32-windres app.rc -O coff -o rsrc_windows_amd64.syso
