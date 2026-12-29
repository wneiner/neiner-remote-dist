//go:build windows

package main

// Self-update: the host checks a signed manifest on the Worker, downloads a new
// build, verifies an Ed25519 signature AND the SHA-256, then swaps itself while
// no one is connected. The signature is the trust anchor: a compromised Worker or
// download site cannot push an unsigned binary to a SYSTEM service.
//
// Releases are made on neiner's server with tools/release.sh, which signs and publishes them; "keygen" and "release" below do the same by hand.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type manifest struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Sig     string `json:"sig"`
}

// updateMsg is the exact bytes the signature covers.
func updateMsg(ver, sha string) []byte {
	return []byte("neiner-remote-update\n" + ver + "\n" + strings.ToLower(strings.TrimSpace(sha)))
}

// versionGreater reports whether dotted-int version a is newer than b.
func versionGreater(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(strings.TrimSpace(pa[i]))
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(strings.TrimSpace(pb[i]))
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// updStagedVersion is written only by the single update-manager goroutine.
var updStagedVersion string

func autoUpdateEnabled(cfg *Config) bool {
	return cfg != nil && cfg.UpdatePubKey != "" && cfg.Server != "" && cfg.key() != ""
}

func httpGetAuth(url, key string, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Agent-Version", version) // lets the worker offer updates only to self-healing agents
	return (&http.Client{Timeout: timeout}).Do(req)
}

// updateKey is the key an update has to be signed with.
func updateKey(cfg *Config) string {
	if k := strings.TrimSpace(cfg.UpdatePubKey); k != oldUpdateKey {
		return k
	}
	return defaultUpdateKey
}

// publishedNow is what is offered right now, with its signature checked. nil: nothing is.
func publishedNow(cfg *Config) (*manifest, error) {
	pub, err := base64.StdEncoding.DecodeString(updateKey(cfg))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("bad update_pubkey")
	}
	resp, err := httpGetAuth(strings.TrimRight(cfg.Server, "/")+"/api/agent/manifest", cfg.key(), 20*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil // no release published
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest http %d", resp.StatusCode)
	}
	var m manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&m); err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.Sig))
	if err != nil {
		return nil, fmt.Errorf("bad signature encoding")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), updateMsg(m.Version, m.SHA256), sig) {
		return nil, fmt.Errorf("update signature INVALID for %s - refusing", m.Version)
	}
	return &m, nil
}

func updatePending() bool {
	_, err := os.Stat(updatePendingPath())
	return err == nil
}

var (
	errWithdrawn = errors.New("it isn't offered any more")
	updStagedSHA string // what was staged, to look at once more before it takes over
)

// stillGood looks again right before the switch: a session may have held it up for hours, and what was offered
// then may have been taken back, or the file may not be what it was.
func stillGood(cfg *Config) error {
	m, err := publishedNow(cfg)
	if err != nil {
		return err
	}
	if m == nil || m.Version != updStagedVersion || !strings.EqualFold(strings.TrimSpace(m.SHA256), updStagedSHA) {
		return errWithdrawn
	}
	f, err := os.Open(stagePath())
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), updStagedSHA) {
		return errors.New("the file changed since it was checked")
	}
	return nil
}

// checkAndStage fetches the manifest and, if it names a newer validly-signed
// version, downloads the binary next to the installed one, verifies its hash and starts it once.
// It never touches the installed exe. Returns the staged version, or "" if none.
func checkAndStage(cfg *Config, forced bool) (string, error) {
	if updatePending() {
		return "", nil // this version hasn't proven itself yet. Until then the one before it stays the one to go back to
	}
	m, err := publishedNow(cfg)
	if err != nil || m == nil {
		return "", err
	}
	base := strings.TrimRight(cfg.Server, "/")
	if !versionGreater(m.Version, version) {
		return "", nil // not newer
	}
	if strings.Contains(rolledBackInfo(), "-> "+m.Version+" ") {
		return "", nil // this exact version was rolled back here; wait for a newer one
	}
	if b := getUpdBlock(); b != nil && b.V == m.Version && !forced && time.Now().Before(b.Again) {
		return "", nil // it didn't run here
	}
	binResp, err := httpGetAuth(base+"/api/agent/bin", cfg.key(), 30*time.Minute)
	if err != nil {
		return "", err
	}
	defer binResp.Body.Close()
	if binResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bin http %d", binResp.StatusCode)
	}
	stage := stagePath()
	_ = os.Remove(stage)
	f, err := os.OpenFile(stage, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(binResp.Body, 300<<20)); err != nil {
		f.Close()
		os.Remove(stage)
		return "", err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		os.Remove(stage)
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, strings.TrimSpace(m.SHA256)) {
		os.Remove(stage)
		return "", fmt.Errorf("downloaded hash mismatch - refusing (%s)", m.Version)
	}
	log.Printf("update: staged %s (signature + hash verified)", m.Version)
	if why, soon := tryStaged(stage, m.Version); why != "" {
		setUpdBlock(m.Version, why, soon)
		os.Remove(stage)
		return "", nil
	}
	_ = os.Remove(updBlockPath())
	updStagedSHA = strings.TrimSpace(m.SHA256)
	return m.Version, nil
}

// stagePath is where a new version waits. It ends in .exe, so that Windows treats it like the one it becomes.
func stagePath() string {
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "neiner-remote-next.exe")
}

// applyStaged swaps the staged binary in and restarts the service. The current exe is
// kept as .old for rollback.
func applyStaged() error {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	target := filepath.Join(dir, "neiner-remote.exe")
	stage := stagePath()
	old := target + ".old"
	if _, err := os.Stat(stage); err != nil {
		return fmt.Errorf("no staged binary: %w", err)
	}
	// Something has to be there to undo it, and it has to know what is going on before anything moves.
	if _, err := os.Stat(watchdogScriptPath()); err != nil {
		if err := installWatchdog(); err != nil {
			return fmt.Errorf("no watchdog to undo it: %w", err)
		}
	}
	_ = os.Remove(filepath.Join(dataDir, "nr-update-ticks"))
	if err := os.WriteFile(updatePendingPath(), []byte(version+" -> "+updStagedVersion), 0o644); err != nil {
		return fmt.Errorf("note the update: %w", err)
	}
	// Windows lets a running exe be renamed, so swap in place: the running build
	// becomes .old, the staged one becomes neiner-remote.exe. No stop/start script.
	_ = os.Remove(old)
	if err := rename(target, old); err != nil {
		_ = os.Remove(updatePendingPath())
		return fmt.Errorf("move running exe aside: %w", err)
	}
	if err := rename(stage, target); err != nil {
		_ = rename(old, target)
		_ = os.Remove(updatePendingPath())
		return fmt.Errorf("move new exe in: %w", err)
	}
	// Ask the service to exit as a failure; Windows' recovery policy restarts it
	// within seconds on the new exe. The watchdog task is the backstop.
	if err := signalServiceRestart(); err != nil {
		log.Printf("update: restart signal failed (%v); watchdog will restart the service", err)
	}
	log.Printf("update: swapped to %s, service restarting", updStagedVersion)
	return nil
}

func updatePendingPath() string    { return filepath.Join(dataDir, "nr-update-pending") }
func updateRolledBackPath() string { return filepath.Join(dataDir, "nr-rolledback") }

// confirmUpdate is called after the agent's first successful check-in: the new
// build works, so clear the pending marker and the watchdog leaves it alone.
func confirmUpdate() {
	if b, err := os.ReadFile(updatePendingPath()); err == nil {
		_ = os.Remove(updatePendingPath())
		if !strings.HasSuffix(strings.TrimSpace(string(b)), "-> "+version) {
			log.Printf("update didn't take (%s), still %s", strings.TrimSpace(string(b)), version)
			return
		}
		_ = os.Remove(updateRolledBackPath())
		log.Printf("update confirmed (%s)", strings.TrimSpace(string(b)))
	}
}

// rolledBackInfo reports a rollback the watchdog performed, for the heartbeat.
func rolledBackInfo() string {
	b, err := os.ReadFile(updateRolledBackPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// cleanupUpdate clears leftovers from a prior update at startup.
func cleanupUpdate() {
	// neiner-remote.exe.old is kept on purpose: it is what a rollback restores, and this
	// runs before the new build has proven itself. The next update replaces it.
	for _, stage := range []string{stagePath(), filepath.Join(filepath.Dir(stagePath()), "neiner-remote.exe.new")} { // the second is where 0.4.1 and older put it
		if st, err := os.Stat(stage); err == nil && time.Since(st.ModTime()) > time.Hour {
			os.Remove(stage) // a stale staged file that never applied
		}
	}
}

// updateManager runs in the agent process. It checks periodically, stages a
// verified update, and applies it only while no one is watching, so a live
// session is never interrupted.
func updateManager(cfg *Config, st *Streamer) {
	if !autoUpdateEnabled(cfg) {
		return
	}
	time.Sleep(30 * time.Second) // let the agent settle after start
	var lastCheck time.Time
	for {
		if updStagedVersion != "" && st.viewers.Load() == 0 && fsBusy.Load() == 0 {
			if err := stillGood(cfg); err != nil {
				log.Printf("update: %s is not installed: %v", updStagedVersion, err)
				os.Remove(stagePath())
				updStagedVersion = ""
				theTray.SetStatus("Ready")
				time.Sleep(20 * time.Second)
				continue
			}
			theTray.SetStatus("Updating…")
			theTray.Balloon("neiner//remote", "Installing the latest update. This takes a few seconds and needs nothing from you.")
			writeUpdatedMarker(updStagedVersion) // the next startup announces success
			time.Sleep(4 * time.Second)          // let the balloon show before the restart
			if st.viewers.Load() != 0 || fsBusy.Load() != 0 {
				// Someone connected during the countdown; never interrupt a live
				// session. Keep the update staged and try again when idle.
				removeUpdatedMarker()
				theTray.Connected(int(st.viewers.Load()))
			} else if err := applyStaged(); err != nil {
				log.Printf("update apply: %v", err)
				removeUpdatedMarker()
				theTray.SetStatus("Ready")
				updStagedVersion = "" // re-stage on the next check
			} else {
				return // service restarting; this process will be killed
			}
		}
		forced := updStagedVersion == "" && forceUpdateCheck.Swap(false)
		if updStagedVersion == "" && (forced || time.Since(lastCheck) > 15*time.Minute) {
			lastCheck = time.Now()
			if v, err := checkAndStage(cfg, forced); err != nil {
				log.Printf("update check: %v", err)
			} else if v != "" {
				updStagedVersion = v
				log.Printf("update: %s ready, will apply when idle", v)
				theTray.SetStatus("Update ready")
				theTray.Balloon("neiner//remote", "An update is ready. It will install on its own when no one is connected.")
			}
		}
		time.Sleep(20 * time.Second)
	}
}

// updatedMarker records a version across the self-update restart so the fresh
// agent can tell the user the update finished.
func updatedMarkerPath() string { return filepath.Join(dataDir, "nr-updated.txt") }
func writeUpdatedMarker(v string) {
	_ = os.WriteFile(updatedMarkerPath(), []byte(v), 0o644)
}
func removeUpdatedMarker() { _ = os.Remove(updatedMarkerPath()) }

// takeUpdatedMarker returns the running version if a self-update just completed
// (the staged version now matches what we're running), and clears the marker.
func takeUpdatedMarker() string {
	b, err := os.ReadFile(updatedMarkerPath())
	if err != nil {
		return ""
	}
	removeUpdatedMarker()
	if strings.TrimSpace(string(b)) == version {
		return version // the swap took: we are the new build
	}
	return "" // swap didn't take effect; stay quiet
}

// ---- release tooling (run on the machine that builds releases) ----

func doKeygen() {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Println("keygen failed:", err)
		os.Exit(1)
	}
	fmt.Println("Update signing keypair generated.")
	fmt.Println()
	fmt.Println(`PUBLIC key -> put in neiner-remote.json as "update_pubkey" on every host:`)
	fmt.Println("  " + base64.StdEncoding.EncodeToString(pub))
	fmt.Println()
	fmt.Println("PRIVATE key -> keep secret; needed to sign each release:")
	fmt.Println("  " + base64.StdEncoding.EncodeToString(priv))
}

func doRelease(exePath, privB64 string) {
	priv, err := base64.StdEncoding.DecodeString(strings.TrimSpace(privB64))
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		fmt.Println("bad private key (expected base64 Ed25519 private key from keygen)")
		os.Exit(1)
	}
	data, err := os.ReadFile(exePath)
	if err != nil {
		fmt.Println("read exe:", err)
		os.Exit(1)
	}
	sum := sha256.Sum256(data)
	hexsum := hex.EncodeToString(sum[:])
	sig := ed25519.Sign(ed25519.PrivateKey(priv), updateMsg(version, hexsum))
	m := manifest{Version: version, SHA256: hexsum, Sig: base64.StdEncoding.EncodeToString(sig)}
	b, _ := json.MarshalIndent(m, "", "  ")
	out := filepath.Join(filepath.Dir(exePath), "manifest.json")
	if err := os.WriteFile(out, b, 0o644); err != nil {
		fmt.Println("write manifest:", err)
		os.Exit(1)
	}
	fmt.Printf("Signed release %s\n  sha256: %s\n  manifest: %s\n\nPublish BOTH together under these names:\n  - %s  ->  neiner-remote.exe\n  - %s  ->  manifest.json\n",
		version, hexsum, out, exePath, out)
}
