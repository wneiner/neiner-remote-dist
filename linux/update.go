//go:build linux

package main

// Self-update, as in agent/update.go: a signed manifest, the file checked against it, tried once, and swapped in while nobody
// is connected. guard.sh undoes a version that never reaches the server.

import (
	"context"
	"crypto/ed25519"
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
	"os/exec"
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

var updStagedVersion, updStagedSHA string

func httpGetAuth(url, key string, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Agent-Version", version)
	req.Header.Set("X-Agent-OS", "linux")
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
	resp, err := httpGetAuth(strings.TrimRight(cfg.Server, "/")+"/api/agent/manifest?os=linux", cfg.key(), 20*time.Second)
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
	v, ok := strings.CutPrefix(m.Version, "linux/")
	if !ok { // the signature covers this, so the Windows build can never pass for ours
		return nil, fmt.Errorf("the update offered (%s) isn't for Linux", m.Version)
	}
	m.Version = v
	return &m, nil
}

func updatePending() bool {
	_, err := os.Stat(updatePendingPath())
	return err == nil
}

var errWithdrawn = errors.New("it isn't offered any more")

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
	binResp, err := httpGetAuth(base+"/api/agent/bin?os=linux", cfg.key(), 30*time.Minute)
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
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	if out, err := exec.CommandContext(ctx, stage, "trial").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "runs "+m.Version {
		os.Remove(stage)
		return "", fmt.Errorf("%s doesn't run here: %v %.200s", m.Version, err, out)
	}
	updStagedSHA = strings.TrimSpace(m.SHA256)
	return m.Version, nil
}

func stagePath() string { return exePath + ".next" }

func applyStaged() error {
	os.Remove(filepath.Join(dataDir, "nr-update-tries"))
	old := exePath + ".old"
	os.Remove(old)
	if err := os.Link(exePath, old); err != nil { // the one to go back to, there before anything changes
		return err
	}
	if err := os.WriteFile(updatePendingPath(), []byte(version+" -> "+updStagedVersion), 0o600); err != nil {
		return err
	}
	if err := os.Rename(stagePath(), exePath); err != nil {
		os.Remove(updatePendingPath())
		return err
	}
	log.Printf("update: swapped to %s, restarting", updStagedVersion)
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

// updateManager checks every 15 minutes and installs only while nobody is connected.
func updateManager(cfg *Config, st *Streamer, restart func(string)) {
	if cfg.UpdatePubKey == "" {
		return
	}
	if st, err := os.Stat(stagePath()); err == nil && time.Since(st.ModTime()) > time.Hour {
		os.Remove(stagePath())
	}
	time.Sleep(30 * time.Second)
	var lastCheck time.Time
	for {
		if updStagedVersion != "" && st.viewers.Load() == 0 && fsBusy.Load() == 0 && !termsOpen() {
			if err := stillGood(cfg); err != nil {
				log.Printf("update: %s is not installed: %v", updStagedVersion, err)
				os.Remove(stagePath())
				updStagedVersion = ""
			} else if err := applyStaged(); err != nil {
				log.Printf("update apply: %v", err)
				updStagedVersion = ""
			} else {
				restart("neiner//remote on that machine is updating")
				return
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
				continue
			}
		}
		time.Sleep(10 * time.Second)
	}
}

var settleTime = 5 * time.Minute

// watchUpdate gives up on a new version that runs but never gets through to the server, although the server is there.
// The guard then puts the one before it back.
func watchUpdate(cfg *Config) {
	if !updatePending() {
		return
	}
	time.Sleep(settleTime)
	for there := 0; updatePending(); time.Sleep(settleTime / 5) {
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Get(cfg.Server + "/app.webmanifest")
		if err != nil {
			there = 0 // no network: not this version's fault
			continue
		}
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			there = 0
			continue
		}
		if there++; there >= 3 {
			log.Printf("update: %s can't get through to the server, going back to the version before", version)
			os.WriteFile(filepath.Join(dataDir, "nr-update-tries"), []byte("9"), 0o600)
			os.Exit(1)
		}
	}
}

func termsOpen() bool { termsMu.Lock(); defer termsMu.Unlock(); return len(terms) > 0 }
