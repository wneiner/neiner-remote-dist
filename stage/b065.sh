set -euo pipefail
H=9ca4b1f30a198be4d7595d314354d09c2da9b4af; D=/srv/neinersync/vps-projects/neiner-remote; T=$(mktemp -d); cd "$D"
cat > "$T/list" <<'L'
.github/workflows/lean.yml be0abf4c4adb1f66803edafc7336d0eefdc9352b6ea49c445640cf8179d046b5 -
agent/agent.go 993cad621bbc5c251a32a6159df91d59b693fbaf56c6e353727c9ec6348bfd8e ad331a94e8fbfe5cd578b07930ad08d821a437bb2a629a6096ab044e3b0fd776
agent/banner.go 7e377683efef8ce32f0b69e2a1f5326873861e1fa70129ab0a200d407ac90cf4 356576ac0e61ca55fafc7effc283ea1904cd9c8eff4f479d2e7f9a5cb414ef33
agent/clipboard.go 1d1c0781f9e9f706b4804fb54b41da080a0eff34ab028d460a71c0417ebff4b1 77d1d8612cc5fa4259da7ab98e99a9ff9ab87c10b7ffff13123fb1b125a59739
agent/clipboard_windows_test.go 0940cd984a50a37d002f590c867bc46ecea7795d205f38ae664adcb92246a278 06d8c3fb070ef5439ce00def416241042f6f40d309e0523a22dde6368a031454
agent/ink.go 3228fd50e92f95e9073262b2f0ade7d2bb0fe8308b4a2520757a9d6f949345cf fd6774ee50e46c0db61e4da7dd604e61851c9b5c309c990b1f083039f8f5427c
agent/input.go 6aa92230eb8918605aa5227eb856cbbf9806807c38dbdae4384bafd2ce66c42b 2bdda75b100c6d03445505a705fbdf6c1654f99ae1efc69dddbf8a91553052c5
agent/keepalive.go 9d85d004d101b7ba63703cfc19910f00cc760174c387f9d1632d08310fcf9194 c46b716b9edb0f626e74fcdbc6e8a027ac88f3413aeba54d66988371034b8385
agent/line.go d434558e7c901a06d59c5449e2bf2bbc28e2541bf16915eb479382b5970e7d5a 12e3f622856f6fecddf35f38e66390c2f891242a9febcaf917df330153a81571
agent/main.go 34be6f4add4e652d50f9d0fe0333639973e6de3e27557c1021600ae33641c441 41f1784aac206294f4e1839def7e4ad91b221fda7b0506ec7d86f7095a309450
agent/native/audio.cpp 1f95eae1ec47b94d1b73f5d972c2509780a0392cfc6c39be2cd3822529260cb2 8d5150275b002417496aa1608631a0d7d0e85ee0d320e252c34e65c0a66eb1a9
agent/native/capture.cpp 224ef2c71ac02e85f575d82863185f21773352afa67e80e13344dbb5ae21c59e 5ea9c7df4b6894632fb73a9009f4f3f8c7711f16994a1e370bee74fc40bc87aa
agent/native/capture.h b347024fdc037e4c80c065a7c98aa17fcc04a650b12355466189708bdfd82cdc b5c4bf32418c4297d1b37ac084000c0a1f318ff6d712135640feaf6abf7bff7a
agent/native/native.go 7771acd97201cb200004bb0f521e20516a8473a1c126fb5dd1b2c6bca2ebc0cb 6732b11675d3a22e7054022ea3b8d637815a965465badb65a5eae793d90bfd36
agent/rsrc_windows_amd64.syso 18b2267e4b332a2a544bd200f222ede5e93555d6b0f2001cf9c8b67d94666207 217bd713708d7cd5225b0ec750d7f93044c0292e67c835f850a3eb3a1ab62eb7
agent/service.go acaf6e268281d3f24bdd9d3cf930456bca4f841a09ff923deccee7a448e8d5e5 11d019214f0e2afeb5ab6f7570234942999c3360f2f248592f4700d5c8ae40f6
agent/sharp.go 28a93c21eb251c2d48b1642f7e056d1542d4b433bc9ed1ea5e655388863a2ad0 99fc4901780062911154a91a842fbec5dec53385a33f637ddc7ec0b3dd9b27e7
linux/main.go 2e7a67fa2025ece78412fc860a1b6bd45f3a6ccd4673be5fa010c767dba23dea 70f67c8a6f6469791d4a5839c3251717af3eda408076a0f4f0783aab78c1ea80
linux/peer.go 2834a57b7cc1cb60dafd69ab093fc68a9b2cd8499433b531f544796a445312e5 ee7b08d8bd9645bf007bac780245c90e6fb365653c9f8f071b9a86ea0be63bcf
linux/stream.go f637f44668a963063898dd738f24dc515d2950f71ef2d6614f7d5d3bffb3e47f f5e58181c16f6b7a2b527b16ef3ee9bfe7ec99f5590f29068a7c12c35a7859cc
tests/deep/lean.ps1 6d6cb4c953eb1f68e77a10cc8095c15650d9478ac78ff093ba4aa1fad429c505 -
tests/deep/lean.py d555b663b04d5154f7fea94fca41e24b0b3756110f4cd3ada1acdaad76f157ab -
tests/web/layout.py bd2002d5552e6c46a24f2295a5da21e19e725e2ec8916800e58c1e8e4f9d0050 5c344081325a4f14d35aed310d23de04449eaccce47c1ca2cc5b11cd1fadf469
tests/web/server4.mjs d66189d61f2b466c8c99ef6318e7dfbb5a477b0472c81b3fc6911da92c85c452 7f4621c288f7f86b8c5b6e3b8658ea67c286e53911231e916ac03b39b4c550e4
tests/web/server5.mjs a540516119d3cbfee50fa298534ccc6de4653e84740b44750b5c6f67085dcf0d 64d6ef1be78095bc087975154636dbe9fcc5e56075e914a5c4127d271f1227bd
worker/client.html b3062d1af743c7f2b3c5004d56609de9c2b3cf9e9828d3a80db4164301a6d3b8 65052f83106c0ef5c907b66c26c1d843cd7cfaae15d73f605e46c5ef83687aef
worker/worker.src.js 0c0412957abe8fa6e08b87bc57ff6d68fd409aa90797d2691094f0f43a1c6623 2b748caef65059db5e9e4896df3b64d2a1f46a6db4c7b0db9a395358254defaf
L
curl -fsSL "https://codeload.github.com/wneiner/neiner-remote-dist/tar.gz/$H" -o "$T/s.tgz"; mkdir "$T/s"; tar xzf "$T/s.tgz" -C "$T/s" --strip-components=1
sha() { [ -f "$1" ] && sha256sum "$1" | cut -d' ' -f1 || echo -; }
bad=0
while read -r f n o; do
  [ "$(sha "$T/s/$f")" = "$n" ] || { echo "download differs: $f"; bad=1; }
  h=$(sha "$f"); case ",$o,$n," in *",$h,"*) ;; *) echo "changed here by somebody else: $f"; bad=1;; esac
done < "$T/list"
[ $bad = 0 ] || { echo "nothing was copied"; exit 1; }
B=/root/nr-065-src; mkdir -p "$B"
while read -r f n o; do
  if [ -f "$f" ]; then mkdir -p "$B/$(dirname "$f")"; cp -p "$f" "$B/$f"; fi
  mkdir -p "$(dirname "$f")"; cat "$T/s/$f" > "$f"; case "$f" in *.sh) chmod +x "$f";; esac
done < "$T/list"
cat >> HANDOFF.md <<'M'

## 0.6.5 (2027-01-01): rests when nothing happens. NOT live until he says push it
- picture (capture.cpp): after a change it is encoded again after 0.1, 0.2, 0.4 s and so on, not ten times a second for 2 s (unsettle/settled). Something tiny (a blinking cursor, under 4% of the screen) doesn't start that over. Without the fast capture it looks ten times a second while nothing moves, and nr_kick (what a viewer does) brings it back at once. Windows' clock only runs fast while something moves (quick_clock)
- sound: silence that lasts goes out as one packet in forty, like Opus DTX
- nobody here: clipboard, input, banner and drawing timers stop (Streamer.busy), memory goes back (restMemory)
- server: how busy a PC is stays in the Hub with its line (attachment), D1 hears of changes only, and of everything every 10 minutes
- page: the list asks every 10 s, after 2 min without a touch every 30 s, after 15 min every 2 min. The terminal's cursor doesn't blink (it kept the page busy 60 times a second)
- measure: tests/deep/lean.py, workflow lean ([lean] in a commit). Before/after on rented Windows: nobody there 106 -> 4 wakeups a second, still screen 31 % -> 2 % of a core
Tests: branch test/lean, commit 9ca4b1f30a198be4d7595d314354d09c2da9b4af.
M
bash tools/release.sh build 2>&1 | tail -15; ls -la /var/lib/neiner-remote-release/0.6.5; sha256sum /var/lib/neiner-remote-release/0.6.5/neiner-remote*
