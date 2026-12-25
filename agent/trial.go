//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"neinerremote/native"
)

// A new version is started once before it takes over. On some PCs Windows or the security software there won't
// run a file it doesn't know, or won't let it on the network. Found out this way, the PC simply stays on the
// version it has, stays online, and says why.

const trialOK = "neiner-remote runs: "

// doTrial is the new version's side: can it load everything, read its settings and reach the server?
func doTrial() {
	native.Monitors()
	cfg, err := loadConfig()
	if err != nil {
		fmt.Println("settings: " + err.Error())
		os.Exit(1)
	}
	resp, err := httpGetAuth(strings.TrimRight(cfg.Server, "/")+"/api/agent/manifest", cfg.key(), 15*time.Second)
	if err != nil {
		fmt.Println(trialNet + err.Error())
		os.Exit(1)
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound { // 404: nothing published
		fmt.Println(trialNet + resp.Status)
		os.Exit(1)
	}
	fmt.Println(trialOK + version)
}

const trialNet = "network: "

// tryStaged runs the staged version. why is empty when it works; soon says that trying again soon makes sense.
func tryStaged(stage, v string) (why string, soon bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, stage, "trial")
	cmd.Dir = filepath.Dir(stage)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 /*CREATE_NO_WINDOW*/}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	said := strings.TrimSpace(strings.ToValidUTF8(string(out), "?"))
	if len(said) > 300 {
		said = said[len(said)-300:]
	}
	if err == nil && strings.Contains(said, trialOK+v) {
		return "", false
	}
	log.Printf("update: %s doesn't run here: %v %q", v, err, said)
	return trialWhy(err, ctx.Err() != nil, said)
}

// trialWhy says in plain words what kept a new version from running.
func trialWhy(err error, late bool, said string) (why string, soon bool) {
	var no syscall.Errno
	if i := strings.Index(said, trialNet); i >= 0 {
		return "it started but couldn't reach the server (" + strings.TrimSpace(said[i+len(trialNet):]) + ")", true
	}
	if errors.As(err, &no) {
		switch no {
		case 1260, 4551, 577: // by policy, by application control, by a bad signature
			return "Windows' app control on that PC blocked it", false
		case 225, 226:
			return "the virus protection on that PC blocked it", false
		case syscall.ERROR_ACCESS_DENIED:
			return "something on that PC, most likely its security software, wouldn't let it start", false
		case syscall.ERROR_FILE_NOT_FOUND:
			return "something on that PC, most likely its virus protection, took it away", false
		}
		return "Windows wouldn't start it: " + no.Error(), no == 32 || no == 33 // a virus scanner may still be reading it
	}
	if late {
		return "it didn't answer within 45 seconds", true
	}
	if said == "" && err != nil {
		said = err.Error()
	}
	return "it ended right after it started (" + said + ")", false
}

// updBlock is a version that didn't run here. It is tried again later: what a PC doesn't trust today it may next week.
type updBlock struct {
	V     string    `json:"v"`
	Why   string    `json:"why"`
	Again time.Time `json:"again"`
}

func updBlockPath() string { return filepath.Join(dataDir, "nr-update-blocked.json") }

func setUpdBlock(v, why string, soon bool) {
	wait := 12 * time.Hour
	if soon {
		wait = 45 * time.Minute
	}
	b, _ := json.Marshal(updBlock{v, why, time.Now().Add(wait)})
	_ = os.WriteFile(updBlockPath(), b, 0o644)
}

// getUpdBlock is nil when nothing newer than this version is held back.
func getUpdBlock() *updBlock {
	b, err := os.ReadFile(updBlockPath())
	if err != nil {
		return nil
	}
	var u updBlock
	if json.Unmarshal(b, &u) != nil || !versionGreater(u.V, version) {
		_ = os.Remove(updBlockPath())
		return nil
	}
	return &u
}
