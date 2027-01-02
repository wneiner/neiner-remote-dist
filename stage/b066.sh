set -euo pipefail
H=0f40f86d5a6a1c283c6037cd8c9dded318beff49; D=/srv/neinersync/vps-projects/neiner-remote; T=$(mktemp -d); cd "$D"
cat > "$T/list" <<'L'
.github/workflows/e2e.yml e8e8c4b3c0c4fd7e0891693343cd6cb973e325ea2a4658a0d6183e0348033797 d1d552eccacb199b36906f5ed52fcbeae14db0760561ea3290d692eb816148ab
agent/main.go 57895a6e0df9fe5d230837a4cf17a466cb3966915717a52304efce61c47203e9 34be6f4add4e652d50f9d0fe0333639973e6de3e27557c1021600ae33641c441
agent/native/capture.cpp f634e414907d1183699c21ca0e655c73f9233e00d85290cb4a0ed2abb535b934 224ef2c71ac02e85f575d82863185f21773352afa67e80e13344dbb5ae21c59e
agent/native/capture.h 2b8bcf2970afb0ac727c908e2745d62b727d132c632a1797a044352e72fde38e b347024fdc037e4c80c065a7c98aa17fcc04a650b12355466189708bdfd82cdc
agent/native/native.go 5eeb36ee36606af790e8e63a4eeffbd1e96539df04e7b2aff3acfce30ea393e3 7771acd97201cb200004bb0f521e20516a8473a1c126fb5dd1b2c6bca2ebc0cb
agent/rsrc_windows_amd64.syso d6f0d11f9b4ed3d359f61b09457fc86fb012b106f179122392e0bd4f06747d96 18b2267e4b332a2a544bd200f222ede5e93555d6b0f2001cf9c8b67d94666207
agent/tear_windows_test.go e2c82ef41bd72a636317b4299ba121d71441c3e4f833263930acb017c462cce1 -
linux/main.go 7c20438cd83ef57d9cc291c20d020bead9f6d3eceb7feb8cfb34a61a4e261b44 2e7a67fa2025ece78412fc860a1b6bd45f3a6ccd4673be5fa010c767dba23dea
worker/client.html 78f5bfdd5aad378b0d536b365b2c3a9da2d446ca63e804dc650e152420026164 b3062d1af743c7f2b3c5004d56609de9c2b3cf9e9828d3a80db4164301a6d3b8
L
curl -fsSL "https://codeload.github.com/wneiner/neiner-remote-dist/tar.gz/$H" -o "$T/s.tgz"; mkdir "$T/s"; tar xzf "$T/s.tgz" -C "$T/s" --strip-components=1
sha() { [ -f "$1" ] && sha256sum "$1" | cut -d' ' -f1 || echo -; }
bad=0
while read -r f n o; do
  [ "$(sha "$T/s/$f")" = "$n" ] || { echo "download differs: $f"; bad=1; }
  h=$(sha "$f"); case ",$o,$n," in *",$h,"*) ;; *) echo "changed here by somebody else: $f"; bad=1;; esac
done < "$T/list"
[ $bad = 0 ] || { echo "nothing was copied"; exit 1; }
B=/root/nr-066-src; mkdir -p "$B"
while read -r f n o; do
  if [ -f "$f" ]; then mkdir -p "$B/$(dirname "$f")"; cp -p "$f" "$B/$f"; fi
  mkdir -p "$(dirname "$f")"; cat "$T/s/$f" > "$f"; case "$f" in *.sh) chmod +x "$f";; esac
done < "$T/list"
cat >> HANDOFF.md <<'M'

## 0.6.6 (2027-01-01): nothing behind a window shows through it. NOT live until he says push it
- has all of 0.6.5 in it, which never went out on its own
- he saw gray strips over Claude on wtbdev. Without a graphics card Windows now and then hands out an unfinished picture: title bars of windows behind show through for one picture. capture.cpp steady_copy: there (S.cpu) a wide change (3 spots of 64x8 side by side) in a window that stands still only counts when the next picture still has it. Plain bars have to be there twice more, or for 400 ms when nobody did anything; 25 ms after input, 40 ms otherwise. What was changing anyway within 0.3 s and windows that moved go through at once (look_at_panes)
- looking twice at the same picture does not help, it is handed out that way
- test: agent/tear_windows_test.go, job strips ([strips] in a commit), Windows 11. Last round: 14 of 4433 pictures without, 3 of 4619 with
- open: once in many line drops Firefox needed over 25 s to come back (lines.py, dead for 3 s), same in 0.6.4
Tests: branch test/steady, commit 0f40f86d5a6a1c283c6037cd8c9dded318beff49.
M
bash tools/release.sh build 2>&1 | tail -15; ls -la /var/lib/neiner-remote-release/0.6.6; sha256sum /var/lib/neiner-remote-release/0.6.6/neiner-remote*
