set -euo pipefail
H=4390d69fed3a492fbf62f6f944f2b08e8efc33c8; D=/srv/neinersync/vps-projects/neiner-remote; T=$(mktemp -d); cd "$D"
cat > "$T/list" <<'L'
agent/agent.go d42d76f92978e609cace6825634535d761ed95891913ae4cf3454a7f156cc301 5219860891b5b6c643616c6df24e99319cdcc27991791d048a1f1085c4a3dfe4
agent/e2eviewer/attack.go d1b40bb65d24726934d6ed1f409f9e96850c8d0264ad44072b1b800447bca771 aff94945f00f93818f828931da2616253bc3d3430474c7f9c91c153684d40daf
agent/fs.go 36c100cfe77b92bb33de65117caaccd91df4415af9e0fd98e46f2946a1a36519 72e1a2ef80bd167e996dfb096fde30309d09514dbbad44f7f486767e2bb33ca9
agent/quickkeys.go 5fa20270ca990ac2944fca64cedf164bc8c20f59608db5cb42f95d11c2de1660 -
agent/quickkeys_test.go c379a4452339c526c3ff8d1247cc800d293ac55ecae3660f9e4e232dc19f1be1 -
agent/rate.go 08738bacf17be8e8295d6d6c42509be5101cb2cf98e6c5901c50c21ebecaf6a9 8f60b5a53bdb44e6b2623e377a75859f877857533372e599bcbfc9b543a1b9b2
agent/sharp.go 99fc4901780062911154a91a842fbec5dec53385a33f637ddc7ec0b3dd9b27e7 72f6c77903c4951be47432063a604090540db54e06249a1d7140ff31004e2ff8
agent/sharp_test.go ba5c2e8dd2f9dc3050ac4f5e5674a1214fe4d5a9484afc6fcf2a33ef23202da1 -
agent/spare.go 67000e1832ab36f9900b8c994e9225ac78455e73a98593d78b509d3b4e5a6e00 -
agent/spare_test.go 5dcab2b60388290642c090eb3ed72b11b195002d1d9612ac58a1bfe18e876a5b -
linux/fs.go 36c100cfe77b92bb33de65117caaccd91df4415af9e0fd98e46f2946a1a36519 72e1a2ef80bd167e996dfb096fde30309d09514dbbad44f7f486767e2bb33ca9
linux/fs_line_test.go fccc094bedafa577163dcbdce52cf4f581aba0892827d773d2d8aa5239ac851c a35d30f823abe17a4642b6a2e20c99c1602de170763f0210c936d650c494f0f3
linux/peer.go f3e724d7848094a2ab09c5c196b065efe1ced38b34c903afc6ca268285014a2d 5e4ec8ca84fada11db270e0b8a14de91e1f6773d016559b0617c679400211cd4
linux/quickkeys.go 5fa20270ca990ac2944fca64cedf164bc8c20f59608db5cb42f95d11c2de1660 -
linux/quickkeys_test.go c379a4452339c526c3ff8d1247cc800d293ac55ecae3660f9e4e232dc19f1be1 -
linux/rate.go 08738bacf17be8e8295d6d6c42509be5101cb2cf98e6c5901c50c21ebecaf6a9 8f60b5a53bdb44e6b2623e377a75859f877857533372e599bcbfc9b543a1b9b2
linux/run.go abe00217bd3979abf6e2b0b9e7ad38af869af6ac4afc145ee49c3bfa816c1ccb 46cf0a712110eab9b9c15766b42e6d39eb407cdd5db380b76867f91133ceec22
linux/spare.go 67000e1832ab36f9900b8c994e9225ac78455e73a98593d78b509d3b4e5a6e00 -
linux/spare_test.go 5dcab2b60388290642c090eb3ed72b11b195002d1d9612ac58a1bfe18e876a5b -
linux/stream.go a25b6114953f6704b1d1e3a77c7357db8030a021688f9606db05afacff031521 f0e162f91045f85c8c4febb66458cd4c516db95f448de26dca9ac7e0040df696
tests/deep/full.py 1f9d9d98fae8a6cf243c5e63cf68c8db9f97d2fc2a6faaf8e0979c620f52c7ff 23ed5d229e9579b1329d9f31e273e1ba15d1f58f264c4995364d4826d6006878
tests/web/picture.py eeb1f32574233843bae363e460b05bc36ff64d6c09293173b4b1c670d181cb95 4a34a31d565ea03e46ad323c75e3c8ac73639d226391a94b4f19fa25e7d27b84
tests/web/touch.py fff6e401bb342139ef64e3de88d973b17eff1138e65e5df0780d7e43e4f00761 3cab6f685c805988e0ce241c5e3bbedb32b8b97c9a01006112a19111063f8d5b
worker/client.html 8b8c75026d2b9f7f47f8aa53116d3b7201b8b7c9cc8c06e3126898910302e503 a270da3b1b57c00c2741db1b16622976a3ff2437792352a1f33740850544d3d0
L
curl -fsSL "https://codeload.github.com/wneiner/neiner-remote-dist/tar.gz/$H" -o "$T/s.tgz"; mkdir "$T/s"; tar xzf "$T/s.tgz" -C "$T/s" --strip-components=1
sha() { [ -f "$1" ] && sha256sum "$1" | cut -d' ' -f1 || echo -; }
bad=0
while read -r f n o; do
  [ "$(sha "$T/s/$f")" = "$n" ] || { echo "download differs: $f"; bad=1; }
  h=$(sha "$f"); case ",$o,$n," in *",$h,"*) ;; *) echo "changed here by somebody else: $f"; bad=1;; esac
done < "$T/list"
[ $bad = 0 ] || { echo "nothing was copied"; exit 1; }
B=/root/nr-063a-src; mkdir -p "$B"
while read -r f n o; do
  if [ -f "$f" ]; then mkdir -p "$B/$(dirname "$f")"; cp -p "$f" "$B/$f"; fi
  mkdir -p "$(dirname "$f")"; cat "$T/s/$f" > "$f"; case "$f" in *.sh) chmod +x "$f";; esac
done < "$T/list"
cat >> HANDOFF.md <<'M'

0.6.3, second part (2026-12-30, built again): why it was slow and jerky over a relay (144 ms):
- rate.go lineMeter: the queue is measured by the clock. Before, one big 4K picture looked like a jam and the rate fell to its floor
- the page keeps a bunch of late pictures instead of asking for a new one; spare parts (spare.go) replace lost ones once the page reports losses
- own window (rateControl.window) before each part; SCTP minimum 320 KB, step 8 KB. All numbers measured with a simulator, see agent/ratesim and the tests
- Max resolution "Auto": what the window can show; 1080p when the line is thin
- quickkeys.go: keys and clicks also go the lossy way, numbered, each used once
- tiles: "stale" also three times on the lossy channel; tiles no longer queue up
- session log: sent and seen pictures, jerky seconds
Tests: branch test/0.6.3, commit 4390d69fed3a492fbf62f6f944f2b08e8efc33c8, all jobs.
M
bash tools/release.sh build 2>&1 | tail -15; ls -la /var/lib/neiner-remote-release/0.6.3; sha256sum /var/lib/neiner-remote-release/0.6.3/neiner-remote*
