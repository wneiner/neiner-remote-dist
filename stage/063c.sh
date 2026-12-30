set -euo pipefail
H=0721843cf4d1c9266b12280d29069bb74a54ae40; D=/srv/neinersync/vps-projects/neiner-remote; T=$(mktemp -d); cd "$D"
cat > "$T/list" <<'L'
.github/workflows/linux.yml 0d45a79cf9f5ae02f439ce0aae5b40b8a8e3a43bf49373b1e50beed40bc31bfa 9ed2ba8955a3d864fcc2bde1c6953146be068268444d131597e5bb2048a51d24
agent/agent.go a4caa309d817cab7e5da85d664524e17113492320fb3bb3e1e953103f222c5f9 d42d76f92978e609cace6825634535d761ed95891913ae4cf3454a7f156cc301
agent/beam_windows_test.go 9ca86895cca3ff433304f4ec8952905dd2205a5585a1736f8c3adff6b091566a -
agent/e2eviewer/attack.go 67ab7e47d1edae0d7a23f697d61f73d27fedf36572b70ff2166454c77cb038fc d1b40bb65d24726934d6ed1f409f9e96850c8d0264ad44072b1b800447bca771
agent/e2eviewer/main.go 95c24d11385f91e01017caebd3cd934d692d7784608d46de3633299b668e85ec bcbd6ebf8ec23e7bfdb4cddc5808de85f9757693c11d32fbeb2e99f575629024
agent/input.go 2bdda75b100c6d03445505a705fbdf6c1654f99ae1efc69dddbf8a91553052c5 9096e022ad3fb156cf1608991eba5fde91bf5b2a7989868b64ae826f48873975
agent/mute_windows_test.go 97e1fe9abacbbc7a682f0be6aa5c91f65cecb726b164af5455f59e5703bc2f1e 5f2b2cf0ce3c812fd379e051bd92308be4229f92646755bca84091f1400e6009
agent/native/capture.cpp 5ea9c7df4b6894632fb73a9009f4f3f8c7711f16994a1e370bee74fc40bc87aa d8447d71de9dd041e7a8862c201aed368378f0f91156d34552002707d2f33f04
agent/rate.go 8a7e4c28957e1da68ac1661e553f8742913db46cc11e153529062c647871dee2 08738bacf17be8e8295d6d6c42509be5101cb2cf98e6c5901c50c21ebecaf6a9
agent/rate_test.go c7db306b853236a6b829abf6fbee23b1f87936e3f7c8d7268ee28ed54d1b3a1b 56fad5bff47d23d6874189d03e425f9494befac891e5e5386ad22337ebd29684
agent/spare_test.go a57c48fb0b16da5ffe578f1b5b106f1b8e546ea2a4cdee899f318977340f6d51 5dcab2b60388290642c090eb3ed72b11b195002d1d9612ac58a1bfe18e876a5b
agent/twice.go c3b8ef1b90f203e3134da657bf553146bcb6c9f7dafedf6ccba22e0159d29cfa -
agent/zdesktops_windows_test.go 948863469e3f038c2b57ec38681eae071f0d663fac84b516bcd4fe987b4757fa -
linux/go.mod 25815cacfd6feedb0708d9c4fde44d853c96ffe15da146c442a2180b1e44d363 764577266cc337da83c91f791970e74e5ed806f3c770a48257675832afd29f5a
linux/peer.go 09d63a61b04dc1ff54741e0da8bec3dd5521603830a51331efe1327c938cd033 f3e724d7848094a2ab09c5c196b065efe1ced38b34c903afc6ca268285014a2d
linux/rate.go 8a7e4c28957e1da68ac1661e553f8742913db46cc11e153529062c647871dee2 08738bacf17be8e8295d6d6c42509be5101cb2cf98e6c5901c50c21ebecaf6a9
linux/rate_line_test.go 6e7612b845216bf45c04e250a0c04ae765bf91541e019a02f69c35c2151a7783 6dd7c1d1b06004de721eef7b29c947eb31bad317cbe99efbf8981b94a784016c
linux/rate_test.go c7db306b853236a6b829abf6fbee23b1f87936e3f7c8d7268ee28ed54d1b3a1b 56fad5bff47d23d6874189d03e425f9494befac891e5e5386ad22337ebd29684
linux/run.go 9f5096bd8c1b8cdbab5a07ddfe17840f2de5f2399b9328851e189521343d9443 abe00217bd3979abf6e2b0b9e7ad38af869af6ac4afc145ee49c3bfa816c1ccb
linux/spare_test.go a57c48fb0b16da5ffe578f1b5b106f1b8e546ea2a4cdee899f318977340f6d51 5dcab2b60388290642c090eb3ed72b11b195002d1d9612ac58a1bfe18e876a5b
linux/stream.go f5e58181c16f6b7a2b527b16ef3ee9bfe7ec99f5590f29068a7c12c35a7859cc a25b6114953f6704b1d1e3a77c7357db8030a021688f9606db05afacff031521
linux/twice.go c3b8ef1b90f203e3134da657bf553146bcb6c9f7dafedf6ccba22e0159d29cfa -
tests/lab/build.sh ab10c5be1ee70000c3432487847f87d070ee87c213368fc455501b27c0af2000 -
tests/lab/lab.go 0e43f608552550f93b12f089873f321958a2de74463ae4df8b175339123c45b6 -
tests/lab/lines.py 5e2d4d9cc0e3db2236603cf0637ba52da695f565a71bb023a43b49f6cf7c0d79 -
tests/lab/screen.c d32f97d6d0039c25e7efa80f4d423faef6f090c6c8d32ed0bbbe3384511eb18b -
tests/linux/console.py 11255139d826c095be140365784de5834b1671fbc57c4bd03b227b925e9c814b 5255aa917b207f4999404f172c1357ca56438df14b751005026f29272f36534b
tests/linux/desktop.py fca68593bf02b4cfb4d9a4ebcb0bdb218f36f0da552d2b15accc7735614d9965 a5a5280d478721fe00b37927cf15c33e8c675f44f695188b6f9afc99e48adb7f
tests/web/more.py 87c5a04b09277034ad33a7c10c9e5ed5d36a79898c3790bcfacc35233dec7741 f67a75264b01e3a07815bb1d761b877e83fcb76efdff100213f00a6cc6f8ecb1
tests/web/picture.py 3a379b35bf10ba5f159a16f73e8bfc17eb75a4e677bf46ed17c9c0bab9f69a7b eeb1f32574233843bae363e460b05bc36ff64d6c09293173b4b1c670d181cb95
tests/web/session.py 9479a1fd3361beb5fc94004896f888adbcaa9230cd65792641faf8d2e1eda628 a9a1e69a372d4868771b42b7d2e6382fc4fc197fbc6606251b0ceb7b82f38295
worker/client.html 9d8d16eff1db1ae31b9a37de23635370564079414c70440acdff85f7435d1345 8b8c75026d2b9f7f47f8aa53116d3b7201b8b7c9cc8c06e3126898910302e503
L
curl -fsSL "https://codeload.github.com/wneiner/neiner-remote-dist/tar.gz/$H" -o "$T/s.tgz"; mkdir "$T/s"; tar xzf "$T/s.tgz" -C "$T/s" --strip-components=1
sha() { [ -f "$1" ] && sha256sum "$1" | cut -d' ' -f1 || echo -; }
bad=0
while read -r f n o; do
  [ "$(sha "$T/s/$f")" = "$n" ] || { echo "download differs: $f"; bad=1; }
  h=$(sha "$f"); case ",$o,$n," in *",$h,"*) ;; *) echo "changed here by somebody else: $f"; bad=1;; esac
done < "$T/list"
[ $bad = 0 ] || { echo "nothing was copied"; exit 1; }
B=/root/nr-063b-src; mkdir -p "$B"
while read -r f n o; do
  if [ -f "$f" ]; then mkdir -p "$B/$(dirname "$f")"; cp -p "$f" "$B/$f"; fi
  mkdir -p "$(dirname "$f")"; cat "$T/s/$f" > "$f"; case "$f" in *.sh) chmod +x "$f";; esac
done < "$T/list"
cat >> HANDOFF.md <<'M'

0.6.3, third part (2026-12-30 afternoon, built again): connection, sign-in, UAC and pointer:
- a dead path (Wi-Fi to mobile, a router that forgot) mends in about 3 s: the page hears the silence, asks on the lossy channel (op 10, answer 0x83) and sends {type:"again"} through the server, the PC restarts ICE at once (Mend in client.html, restartICE)
- whole pictures of big screens on weak lines arrive once: vstream lifetime 2500 ms, the page doesn't ask for another while one is coming in (wcComing, wcBreak), wantsKey on the PC
- lineMeter: nothing is quicker than the road, lost parts don't look like a queue; before, the rate stuck at its floor
- "Compatible" path: packets go out twice while a line loses some (twice.go); a lost probe is no jam
- input: keys and clicks are tried again while Windows changes desktops (sendSure)
- pointer: the text beam has a white edge (edge in capture.cpp), shapes are sent once and then named, also with the position (0x81 is 14 bytes now), and it's back at once after typing
- the seven days of a sign-in run out: a running session goes on; a request that breaks off is asked again
- tests/lab: the real app with a made-up screen over any line (LAB=delay,loss,kbit/s,queue,uneven), runs in linux.yml in Chrome and Firefox
Tests: branch test/far, commit 0721843cf4d1c9266b12280d29069bb74a54ae40.
M
bash tools/release.sh build 2>&1 | tail -15; ls -la /var/lib/neiner-remote-release/0.6.3; sha256sum /var/lib/neiner-remote-release/0.6.3/neiner-remote*
