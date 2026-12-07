# neiner//remote

Browser-based remote desktop (self-hosted Chrome Remote Desktop alternative).

Releases are automatic: bump `version` in `agent/main.go` and push to `main`.
GitHub Actions builds the Windows agent, signs the update manifest, publishes a
release, and the worker serves `releases/latest/download/` so every installed PC
updates itself.
