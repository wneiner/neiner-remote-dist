//go:build windows

package main

// Self-update: the host checks a signed manifest on the Worker, downloads a new
// build, verifies an Ed25519 signature AND the SHA-256, then swaps itself while
// no one is connected. The signature is the trust anchor: a compromised Worker or
// R2 bucket cannot push an unsigned binary to a SYSTEM service.
//
// Release flow (run the NEW build's exe):
//   neiner-remote.exe keygen                 -> prints a keypair (once)
//   neiner-remote.exe release <exe> <priv>   -> writes manifest.json
// then upload the exe (as "neiner-remote.exe") and manifest.json to the R2 bucket.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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
	return cfg != nil && cfg.UpdatePubKey != "" && cfg.Server != "" && cfg.Key != ""
}

func httpGetAuth(url, key string, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	return (&http.Client{Timeout: timeout}).Do(req)
}

// checkAndStage fetches the manifest and, if it names a newer validly-signed
// version, downloads the binary into neiner-remote.exe.new and verifies its hash.
// It never touches the installed exe. Returns the staged version, or "" if none.
func checkAndStage(cfg *Config) (string, error) {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.UpdatePubKey))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("bad update_pubkey")
	}
	base := strings.TrimRight(cfg.Server, "/")
	resp, err := httpGetAuth(base+"/api/agent/manifest", cfg.Key, 20*time.Second)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", nil // no release published
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("manifest http %d", resp.StatusCode)
	}
	var m manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&m); err != nil {
		return "", err
	}
	if !versionGreater(m.Version, version) {
		return "", nil // not newer
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.Sig))
	if err != nil {
		return "", fmt.Errorf("bad signature encoding")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), updateMsg(m.Version, m.SHA256), sig) {
		return "", fmt.Errorf("update signature INVALID for %s - refusing", m.Version)
	}
	binResp, err := httpGetAuth(base+"/api/agent/bin", cfg.Key, 5*time.Minute)
	if err != nil {
		return "", err
	}
	defer binResp.Body.Close()
	if binResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bin http %d", binResp.StatusCode)
	}
	exe, _ := os.Executable()
	stage := filepath.Join(filepath.Dir(exe), "neiner-remote.exe.new")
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
	f.Close()
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, strings.TrimSpace(m.SHA256)) {
		os.Remove(stage)
		return "", fmt.Errorf("downloaded hash mismatch - refusing (%s)", m.Version)
	}
	log.Printf("update: staged %s (signature + hash verified)", m.Version)
	return m.Version, nil
}

// applyStaged swaps in the staged binary via a detached helper that stops the
// service (unlocking the exe), replaces it, and starts it again. The current
// exe is kept as .old for rollback.
func applyStaged() error {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	target := filepath.Join(dir, "neiner-remote.exe")
	stage := filepath.Join(dir, "neiner-remote.exe.new")
	if _, err := os.Stat(stage); err != nil {
		return fmt.Errorf("no staged binary: %w", err)
	}
	cmdPath := filepath.Join(dataDir, "nr-apply.cmd")
	script := "@echo off\r\n" +
		"sc stop " + serviceName + " >nul 2>&1\r\n" +
		":wait\r\n" +
		"sc query " + serviceName + " | find \"STOPPED\" >nul\r\n" +
		"if errorlevel 1 ( timeout /t 1 /nobreak >nul & goto wait )\r\n" +
		"timeout /t 1 /nobreak >nul\r\n" +
		"del /f /q \"" + target + ".old\" >nul 2>&1\r\n" +
		// Copy (not move) the live exe aside so neiner-remote.exe is never
		// absent: a power loss mid-swap must still leave a bootable binary.
		"copy /y \"" + target + "\" \"" + target + ".old\" >nul\r\n" +
		"move /y \"" + stage + "\" \"" + target + "\" >nul\r\n" +
		// Belt-and-suspenders: if the replace somehow left no exe, roll back.
		"if not exist \"" + target + "\" ( copy /y \"" + target + ".old\" \"" + target + "\" >nul )\r\n" +
		"sc start " + serviceName + " >nul 2>&1\r\n" +
		"del /f /q \"%~f0\" >nul 2>&1\r\n"
	if err := os.WriteFile(cmdPath, []byte(script), 0o644); err != nil {
		return err
	}
	c := exec.Command("cmd", "/c", cmdPath)
	// DETACHED_PROCESS | CREATE_NO_WINDOW: survives the service stop that kills us.
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x08000000}
	if err := c.Start(); err != nil {
		return err
	}
	log.Printf("update: applying; the service is restarting into the new build")
	return nil
}

// cleanupUpdate clears leftovers from a prior update at startup.
func cleanupUpdate() {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	os.Remove(filepath.Join(dir, "neiner-remote.exe.old"))
	stage := filepath.Join(dir, "neiner-remote.exe.new")
	if st, err := os.Stat(stage); err == nil && time.Since(st.ModTime()) > time.Hour {
		os.Remove(stage) // a stale staged file that never applied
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
		if updStagedVersion != "" && st.viewers.Load() == 0 {
			theTray.SetStatus("Updating…")
			theTray.Balloon("neiner//remote", "Installing the latest update. This takes a few seconds and needs nothing from you.")
			writeUpdatedMarker(updStagedVersion) // the next startup announces success
			time.Sleep(4 * time.Second)          // let the balloon show before the restart
			if st.viewers.Load() != 0 {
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
		if updStagedVersion == "" && time.Since(lastCheck) > 15*time.Minute {
			lastCheck = time.Now()
			if v, err := checkAndStage(cfg); err != nil {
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
	fmt.Printf("Signed release %s\n  sha256: %s\n  manifest: %s\n\nUpload BOTH to your R2 bucket (exact names):\n  - %s  ->  neiner-remote.exe\n  - %s  ->  manifest.json\n",
		version, hexsum, out, exePath, out)
}
