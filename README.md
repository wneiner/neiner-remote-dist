# neiner//remote

Browser-based remote desktop (self-hosted Chrome Remote Desktop alternative).

Releases are automatic: bump `version` in `agent/main.go` and push to `main`.
GitHub Actions builds the Windows agent, signs the update manifest, publishes a
release, and the worker serves `releases/latest/download/` so every installed PC
updates itself.

## Tests

Push to a `test/...` branch before `main`. Two workflows run there:

- `web-tests`: `tests/web/run.sh`, the server and the page under attack in a real Chrome
- `windows-e2e`: `tests/e2e/run.ps1`, the real app on a real Windows machine: install, lock screen,
  UAC, updates, rollback, and a hostile viewer (`agent/e2eviewer/attack.go`)
