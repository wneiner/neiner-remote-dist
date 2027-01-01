set -euo pipefail
H=064915ffeb077072a3e43681294cf0da4362198e; D=/srv/neinersync/vps-projects/neiner-remote; T=$(mktemp -d); cd "$D"
cat > "$T/list" <<'L'
.github/workflows/e2e.yml d1d552eccacb199b36906f5ed52fcbeae14db0760561ea3290d692eb816148ab b59537bd4c78503ac66dc877d6739fc4d43bb05dbbacc063175c80f7d49b519a
.github/workflows/linux.yml 90a684107f7a74532e5fcd0d8f4fa1451ded242e879c38516ca9fd8ae9bbf76c 0d45a79cf9f5ae02f439ce0aae5b40b8a8e3a43bf49373b1e50beed40bc31bfa
agent/agent.go ad331a94e8fbfe5cd578b07930ad08d821a437bb2a629a6096ab044e3b0fd776 a4caa309d817cab7e5da85d664524e17113492320fb3bb3e1e953103f222c5f9
agent/follow.go fb2ccc096d65fcadf667e803c06f93fe4e4945bad0dfc6f2723c73878ed73460 -
agent/fs.go f6143497fee4c95f90507c2e993dea8301a0f3c1a6ef552734b8a4e49bfc400b 36c100cfe77b92bb33de65117caaccd91df4415af9e0fd98e46f2946a1a36519
agent/fs_windows.go 87024e2c73e8cbc1583606207f63b9c66c7af6b143b80ab911c300495e39757d 37d530d58cd2e1771b11712074933cdd20c22f94c014286d342a5ace22e143be
agent/fsmore.go 6a936f1692c383b94c6b5e7ac6d7f41cd0759db979c925e0dacc6217725f8941 -
agent/fsmore_windows_test.go b69ec51404e5e38bbc2b597d0a8bf204576e03c966681fe93ae42804e38eeed0 -
agent/go.mod 66e767cf398678a7e928342175eeb1bc8b9dcda85e1fa596d60678e12c2553ea 30fd27006cc3bbc66aa17108b1c52231aaaeec3432a6d8d74e03138c5aa67973
agent/main.go 41f1784aac206294f4e1839def7e4ad91b221fda7b0506ec7d86f7095a309450 0ac69cb2a4cc4f304d62261bdc6406c69ba1205f4225aa6014a9a5eb0308b88a
agent/rsrc_windows_amd64.syso 217bd713708d7cd5225b0ec750d7f93044c0292e67c835f850a3eb3a1ab62eb7 82972a856ee90df900665c7ced308d2becbae65cd0b61c941e1dd415027992a9
linux/follow.go fb2ccc096d65fcadf667e803c06f93fe4e4945bad0dfc6f2723c73878ed73460 -
linux/fs.go f6143497fee4c95f90507c2e993dea8301a0f3c1a6ef552734b8a4e49bfc400b 36c100cfe77b92bb33de65117caaccd91df4415af9e0fd98e46f2946a1a36519
linux/fs_linux.go d8fb7f19d7cf460a86a65f40dffb1f31f29236ca72fd50d45d376681b54722ef e2c24055b413c5bd0242a8d1fe2cf20b1a29b96d13b31f3aa966f12de1e4d401
linux/fsmore.go 6a936f1692c383b94c6b5e7ac6d7f41cd0759db979c925e0dacc6217725f8941 -
linux/go.mod 1548b2c4ceea8e8ecae11430c1c2dd96ff294310cfc2289c87f5344e230d80f7 25815cacfd6feedb0708d9c4fde44d853c96ffe15da146c442a2180b1e44d363
linux/main.go 70f67c8a6f6469791d4a5839c3251717af3eda408076a0f4f0783aab78c1ea80 d379d799b880731603081f87e42f1a50b0954d405f54a1cc0901f994a87c8389
linux/peer.go ee7b08d8bd9645bf007bac780245c90e6fb365653c9f8f071b9a86ea0be63bcf 09d63a61b04dc1ff54741e0da8bec3dd5521603830a51331efe1327c938cd033
tests/deep/files.py b08b193b81015b95df9399a07ccc3f17cf94b23f0392c14c72580de8b2476e7e 5599377c082eae66004f0ce1ea218e9be69fbf78d9cf8366eec956cde4498557
tests/lab/lab.go 75ec260f49dda68c224706945477ad47da7c9e67fbfec71a0f915c6ea6a79f93 0e43f608552550f93b12f089873f321958a2de74463ae4df8b175339123c45b6
tests/lab/lines.py 1221c0b856c01542f62db8de5725638872cec7464c28a57746ef946d2f7e1d7e 5e2d4d9cc0e3db2236603cf0637ba52da695f565a71bb023a43b49f6cf7c0d79
tests/linux/console.py 1d87517b3110d3b09bbfbcba22dbb31e4090de41a5f392793b194e66cf666b70 11255139d826c095be140365784de5834b1671fbc57c4bd03b227b925e9c814b
tests/linux/fileops.py 1bda79d90c6f0f7115551d0198f255d0b9137ae9122d6d317b6a8f2fd3b6dabf -
tests/linux/files.py 99d920473891063c67fd6613a2207ff0a2c6b9c93791b17c07e36f9a70f463b4 5ccc8fd50710a88e49a0ef4da0a514c4ae697c0fe0d66a384ea9f7b75f47d6aa
worker/client.html 2faf533c1141ca23a67741d655321169c950684ee2e7339c2c834121ec20ecc4 9d8d16eff1db1ae31b9a37de23635370564079414c70440acdff85f7435d1345
L
curl -fsSL "https://codeload.github.com/wneiner/neiner-remote-dist/tar.gz/$H" -o "$T/s.tgz"; mkdir "$T/s"; tar xzf "$T/s.tgz" -C "$T/s" --strip-components=1
sha() { [ -f "$1" ] && sha256sum "$1" | cut -d' ' -f1 || echo -; }
bad=0
while read -r f n o; do
  [ "$(sha "$T/s/$f")" = "$n" ] || { echo "download differs: $f"; bad=1; }
  h=$(sha "$f"); case ",$o,$n," in *",$h,"*) ;; *) echo "changed here by somebody else: $f"; bad=1;; esac
done < "$T/list"
[ $bad = 0 ] || { echo "nothing was copied"; exit 1; }
B=/root/nr-064-src; mkdir -p "$B"
while read -r f n o; do
  if [ -f "$f" ]; then mkdir -p "$B/$(dirname "$f")"; cp -p "$f" "$B/$f"; fi
  mkdir -p "$(dirname "$f")"; cat "$T/s/$f" > "$f"; case "$f" in *.sh) chmod +x "$f";; esac
done < "$T/list"
cat >> HANDOFF.md <<'M'

## 0.6.4 (2027-01-01): file manager, copying from the terminal, hang-ups on the phone. NOT live until he says push it
- files: fsmore.go (the same in agent/ and linux/): info, du, copy, move, pack, unzip, open, and put with over/was (saves a changed text only if nobody else changed it). Nothing is overwritten: what gives way goes to the Recycle Bin. Windows copies with CopyFileExW, as the signed-in person
- page: details view with columns, sort by type and both ways, folder sizes, pinned folders, clipboard bar, menu on right click, text editor, Drive.can() = the PC has 0.6.4 or newer
- terminal: the copy button takes the last answer, or all of it
- follow.go: Firefox on the phone may use another path than the one the PC picked. The PC used to hang up after about 25 s; now it follows (lab: LABTWO=1, lines.py ONLY=two). A new offer also goes over the open connection
- tests: tests/linux/fileops.py, agent/fsmore_windows_test.go, tests/deep/files.py
Tests: branch test/0.6.4, commit 064915ffeb077072a3e43681294cf0da4362198e.
M
bash tools/release.sh build 2>&1 | tail -15; ls -la /var/lib/neiner-remote-release/0.6.4; sha256sum /var/lib/neiner-remote-release/0.6.4/neiner-remote*
