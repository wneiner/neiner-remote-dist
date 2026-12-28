# neiner//remote

Browser-based remote desktop (self-hosted Chrome Remote Desktop alternative).

Releases are automatic: bump `version` in `agent/main.go`, `linux/main.go` and `worker/client.html` and push to `main`.
GitHub Actions builds the Windows agent and the Linux app, signs the update manifests, publishes a
release, and the worker serves `releases/latest/download/` so every installed PC
updates itself.

Before a new version takes over it is started once (`agent/trial.go`). If it doesn't run on a PC, that PC keeps the
version it has and the dashboard says why. If it runs but never checks in, the watchdog (`agent/selfheal.go`) puts the
old version back. `[real]` in a commit message on a `test/**` branch replays the last released update on real Windows.

## Linux

On the dashboard: **Add a PC**, choose **Linux**, press **Get the command**, and run it on that machine. It works with a desktop, on the sign-in screen and on a server with only a text console. It needs systemd and an Intel or AMD processor (64-bit). To take it off again: `sudo neiner-remote uninstall`. To see what it is doing: `sudo neiner-remote log`.

Not there yet on Linux: sound, copying text off that screen, pictures and files through the clipboard, drawing on the screen, blocking the keyboard there.

## What's where

- `worker/`: the server (Cloudflare Worker, D1, one Durable Object that holds a line to each PC) and the page
- `linux/`: the Linux app, one file that needs nothing else. The screen comes from the kernel, keys and mouse go in through uinput
- `agent/`: the Windows app. `checkup.go` collects facts, `judge.go` puts them in words, `help.go` is
  "Ask for help", `programs.go` the program list, `history.go` the last 24 hours
- `agent/term.go` is the terminal (a Windows pseudo console), `clipboard.go` and `clippic.go` carry text, pictures and
  files. Windows keeps part of the clipboard from a SYSTEM program, so `clipuser.go` runs a second copy as the
  person signed in while someone is watching. `worker/term.js` is xterm.js made into one file; the page loads it when a terminal is first opened
- Alerts on phones are Web Push, encrypted for each device. Nothing to set up: the server makes its own key

## Tests

Push to a `test/...` branch before `main`. These run there:

- `web-tests`: `tests/web/run.sh`, the server and the page under attack in a real Chrome, with a pretend
  PC (`fakepc.py`) and a pretend phone
- `windows-e2e`: `tests/e2e/run.ps1`, the real app on a real Windows machine: install, lock screen,
  UAC, updates, rollback, the checkup and its fixes (`health.ps1`), and a hostile viewer
  (`agent/e2eviewer/attack.go`). Put `[quick]` in the commit message to skip the slow update phases
- `linux`: `tests/linux/`, the Linux app on real Ubuntu machines: setup, text console, sign-in screen, desktop, lock screen, updates
- `cd agent && go test judge.go judge_test.go`: what a checkup says, runs anywhere
