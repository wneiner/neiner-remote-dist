# neiner//remote

Browser-based remote desktop (self-hosted Chrome Remote Desktop alternative).

Releases are automatic: bump `version` in `agent/main.go` and push to `main`.
GitHub Actions builds the Windows agent, signs the update manifest, publishes a
release, and the worker serves `releases/latest/download/` so every installed PC
updates itself.

Before a new version takes over it is started once (`agent/trial.go`). If it doesn't run on a PC, that PC keeps the
version it has and the dashboard says why. If it runs but never checks in, the watchdog (`agent/selfheal.go`) puts the
old version back. `[real]` in a commit message on a `test/**` branch replays the last released update on real Windows.

## What's where

- `worker/`: the server (Cloudflare Worker, D1, one Durable Object that holds a line to each PC) and the page
- `agent/`: the Windows app. `checkup.go` collects facts, `judge.go` puts them in words, `help.go` is
  "Ask for help", `programs.go` the program list, `history.go` the last 24 hours
- `agent/term.go` is the terminal (a Windows pseudo console), `clipboard.go` and `clippic.go` carry text, pictures and
  files. Windows keeps part of the clipboard from a SYSTEM program, so `clipuser.go` runs a second copy as the
  person signed in while someone is watching. `worker/term.js` is xterm.js made into one file; the page loads it when a terminal is first opened
- Alerts on phones are Web Push, encrypted for each device. Nothing to set up: the server makes its own key

## Tests

Push to a `test/...` branch before `main`. Two workflows run there:

- `web-tests`: `tests/web/run.sh`, the server and the page under attack in a real Chrome, with a pretend
  PC (`fakepc.py`) and a pretend phone
- `windows-e2e`: `tests/e2e/run.ps1`, the real app on a real Windows machine: install, lock screen,
  UAC, updates, rollback, the checkup and its fixes (`health.ps1`), and a hostile viewer
  (`agent/e2eviewer/attack.go`). Put `[quick]` in the commit message to skip the slow update phases
- `cd agent && go test judge.go judge_test.go`: what a checkup says, runs anywhere
