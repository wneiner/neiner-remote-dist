#!/bin/bash
# Builds what the update test needs into $1: an older version, this one, and three that must not stay. Signed with a key made here.
set -euo pipefail; cd "$(dirname "$0")/../.."; OUT=$(realpath -m "$1"); mkdir -p "$OUT"
(cd tools/keygen && go run .) > "$OUT/key"; PUB=$(sed -n 1p "$OUT/key"); export UPDATE_PRIVKEY=$(sed -n 2p "$OUT/key"); echo "$PUB" > "$OUT/pub"
OURS=$(grep -oP 'defaultUpdateKey = "\K[^"]+' linux/main.go); W=$(mktemp -d)
make_one(){ # name version sed...
  local n=$1 v=$2; shift 2; mkdir "$W/$n"; cp -r linux/. "$W/$n/"
  sed -i "s#$OURS#$PUB#; s#version       = \"[0-9.]*\"#version       = \"$v\"#" "$W/$n/main.go"; sed -i 's/settleTime = 5 \* time.Minute/settleTime = 10 * time.Second/' "$W/$n/update.go"
  for e in "$@"; do sed -i "${e#*:}" "$W/$n/${e%%:*}"; done
  bash "$W/$n/build.sh" "$OUT/$n"; (cd tools/sign && go run . "$OUT/$n" "linux/$v") > "$OUT/$n.json"
}
make_one old 0.4.90
make_one new 0.5.90
make_one crash 0.6.0 'run.go:s/^func runAgent() {$/func runAgent() {\n\tpanic("a bad build")/'
make_one deaf 0.7.0 'link.go:s/confirm.Do(confirmUpdate)/confirm.Do(func() {})/'
make_one good 0.8.0
(cd tools/sign && go run . "$OUT/good" "0.8.0") > "$OUT/windows.json"            # signed, but as if it were for Windows
python3 - "$OUT" <<'PY'
import json,sys; d=sys.argv[1]; m=json.load(open(d+'/good.json')); m['version']='linux/9.0.0'; json.dump(m,open(d+'/forged.json','w'))
PY
