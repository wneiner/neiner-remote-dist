set -euo pipefail
H=9e1fda56e416122f37cc5888564b5dd3ec8f7bde; D=/srv/neinersync/vps-projects/neiner-remote; T=$(mktemp -d); cd "$D"
cat > "$T/list" <<'L'
.github/workflows/drops.yml 36c4f41b018bf60c94fc8803cd9068121e52eadcdaf35fd064c8fd9beeebccfb -
agent/agent.go 7b4997c726e8e0f9872f60070261903ec11ee47e3cad21d9f56bdc07d8e1d1b1 993cad621bbc5c251a32a6159df91d59b693fbaf56c6e353727c9ec6348bfd8e
agent/e2eviewer/attack.go c37aa6405adb39a2323b2b8fbd2e3a09f7fb4ec62bb08d62600c7ff9f0154073 67ab7e47d1edae0d7a23f697d61f73d27fedf36572b70ff2166454c77cb038fc
agent/main.go a627649cad3c68bccb5c7d2f4911108a598586ed96d2cf05dea78bf5f3666889 57895a6e0df9fe5d230837a4cf17a466cb3966915717a52304efce61c47203e9
agent/native/capture.cpp a8472bb740e3a4703624c4ea43face90c9c00fdeed88229ca40594a3a46b7cea f634e414907d1183699c21ca0e655c73f9233e00d85290cb4a0ed2abb535b934
agent/rsrc_windows_amd64.syso abbce824c1b228e9c37d1227c18b2c81cb600739688175078a4449e4694e4f97 d6f0d11f9b4ed3d359f61b09457fc86fb012b106f179122392e0bd4f06747d96
agent/tear_windows_test.go 59052c66b826df45509f6fbffc4f526f155cb2c43ac89ef5e996e7b1e85f9f81 e2c82ef41bd72a636317b4299ba121d71441c3e4f833263930acb017c462cce1
linux/main.go 0218a951773dc306c3606a92d67e96aeffc22af488d640bab3567e8860d22caf 7c20438cd83ef57d9cc291c20d020bead9f6d3eceb7feb8cfb34a61a4e261b44
linux/peer.go 26ccabd0f4c3365c9eb458868b0215ca537f82b8eb2feb34039183e6fa423710 2834a57b7cc1cb60dafd69ab093fc68a9b2cd8499433b531f544796a445312e5
tests/lab/build.sh f1729db208a477df3a606c4153bde547017a7bc216e02807908119e15d3e6ef0 ab10c5be1ee70000c3432487847f87d070ee87c213368fc455501b27c0af2000
tests/lab/lab.go 4d37049b55829310465e40a0e017f1a251ad60672319217c432173a4df4625c3 75ec260f49dda68c224706945477ad47da7c9e67fbfec71a0f915c6ea6a79f93
tests/lab/lines.py 6e9f665d032956f5ac284d083a979216375295501bbb9d84cc089c228176c3ed 1221c0b856c01542f62db8de5725638872cec7464c28a57746ef946d2f7e1d7e
tests/web/server2.mjs 63428c4206566cc8cb41ad5f02c3f0156c3df0a6fa09999763a450000819aa12 42450863d0a786c20c6490f138401e62def349a7381e7e703c21f8c52223ce14
worker/client.html 654cfbce3aff044252db61a2edb8fa37470899d0a3aaa0bd1ffb923ef4516829 78f5bfdd5aad378b0d536b365b2c3a9da2d446ca63e804dc650e152420026164
worker/worker.src.js 35aa9c14c4e60922ec57a6e6e56711c5e7c7184cca72142a031d05c56c14439b 0c0412957abe8fa6e08b87bc57ff6d68fd409aa90797d2691094f0f43a1c6623
L
curl -fsSL "https://codeload.github.com/wneiner/neiner-remote-dist/tar.gz/$H" -o "$T/s.tgz"; mkdir "$T/s"; tar xzf "$T/s.tgz" -C "$T/s" --strip-components=1
sha() { [ -f "$1" ] && sha256sum "$1" | cut -d' ' -f1 || echo -; }
bad=0
while read -r f n o; do
  [ "$(sha "$T/s/$f")" = "$n" ] || { echo "download differs: $f"; bad=1; }
  h=$(sha "$f"); case ",$o,$n," in *",$h,"*) ;; *) echo "changed here by somebody else: $f"; bad=1;; esac
done < "$T/list"
[ $bad = 0 ] || { echo "nothing was copied"; exit 1; }
B=/root/nr-067-src; mkdir -p "$B"
while read -r f n o; do
  if [ -f "$f" ]; then mkdir -p "$B/$(dirname "$f")"; cp -p "$f" "$B/$f"; fi
  mkdir -p "$(dirname "$f")"; cat "$T/s/$f" > "$f"; case "$f" in *.sh) chmod +x "$f";; esac
done < "$T/list"
cat >> HANDOFF.md <<'M'

## 0.6.7 (2027-01-01): a dropped line keeps its session. NOT live until he says push it
- a request the page had given up could still wait on the server for 8 s and take the PC's offer for a new way with it. So a drop soon after connecting, or soon after another drop, ended in a new session. /api/client/poll now gets after (the last number the page has) and answers at; reading takes nothing away, the sweep does (look() in worker.src.js, hear() in client.html). Pages without after work as before
- put() only counts the last 2 minutes, and connecting runs the sweep now and then, so a long session can't fill its box
- the files window ends its request once it is up
- capture.cpp look_at_panes: the window that came forward counts as moved, not the others. Plain changes wait 250 ms at most (400 before), and not for a second picture right after input
- an answer or offer the server lost is said again: insist() in the page, "asking again" in restartICE (agent.go, linux/peer.go), pc.said in takeOffer
- SetICEMaxBindingRequests(60): the search for a new way goes on for 12 s, it used to give up after 1.4 s, while the line was still dead
- the page counts silence from the last pong, Firefox says disconnected after one lost check
- result: 288 of 288 short drops kept their session on busy rented machines (0.6.6: 222 of 240)
- lab.go: no way around the bad line any more (build.sh takes the ICE servers out)
- tests: workflow drops ([drops]), lines.py with CHAOS, VIDEO, DEADS and files; lab.go had one reader per connection on the same socket, which made every second connection slow. TestStripsShowSoon measures how late things show up
Tests: branch test/audit7, commit 9e1fda56e416122f37cc5888564b5dd3ec8f7bde.
M
bash tools/release.sh build 2>&1 | tail -15; ls -la /var/lib/neiner-remote-release/0.6.7; sha256sum /var/lib/neiner-remote-release/0.6.7/neiner-remote*
