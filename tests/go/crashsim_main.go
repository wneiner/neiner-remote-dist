package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// Mirrors the apply-script's filesystem effects as discrete steps, so we can
// interrupt after each one (simulated power loss) and inspect what the Windows
// service would launch next boot: the file at target "neiner-remote.exe".
//
// Property under test (crash consistency): at EVERY interruption point, the
// file the service launches must exist and be a VALID binary (old or new),
// never absent or half-written. If target is absent, the service can't start
// and the agent can't self-recover (it isn't running to run cleanupUpdate).

const OLD, NEW = "OLD-BINARY-v0.3.2", "NEW-BINARY-v0.3.3"

type fsStep struct {
	name string
	run  func(dir string)
}

// OLD script: del .old; MOVE exe->.old; move .new->exe
func oldScript(target string) []fsStep {
	old, stage := target+".old", target+".new"
	return []fsStep{
		{"del .old", func(d string) { os.Remove(old) }},
		{"move exe->.old", func(d string) { os.Rename(target, old) }},
		{"move .new->exe", func(d string) { os.Rename(stage, target) }},
	}
}

// NEW script: del .old; COPY exe->.old; move/replace .new->exe; guard restore
func newScript(target string) []fsStep {
	old, stage := target+".old", target+".new"
	return []fsStep{
		{"del .old", func(d string) { os.Remove(old) }},
		{"copy exe->.old", func(d string) { b, _ := os.ReadFile(target); os.WriteFile(old, b, 0o644) }},
		{"move/replace .new->exe", func(d string) { b, _ := os.ReadFile(stage); os.WriteFile(target, b, 0o644); os.Remove(stage) }},
		{"guard: restore if exe missing", func(d string) {
			if _, err := os.Stat(target); err != nil {
				b, _ := os.ReadFile(old)
				os.WriteFile(target, b, 0o644)
			}
		}},
	}
}

// What the service launches next boot = contents of target, or "<ABSENT>".
func launched(target string) string {
	b, err := os.ReadFile(target)
	if err != nil {
		return "<ABSENT>"
	}
	return string(b)
}

var pass, fail int

func check(cond bool, msg string) {
	if cond {
		pass++
		fmt.Println("PASS ", msg)
	} else {
		fail++
		fmt.Println("FAIL ", msg)
	}
}

// Run script, interrupt AFTER step k (k steps completed), return what boots.
func interruptAfter(mk func(string) []fsStep, k int) string {
	dir, _ := os.MkdirTemp("", "cs")
	defer os.RemoveAll(dir)
	target := filepath.Join(dir, "neiner-remote.exe")
	os.WriteFile(target, []byte(OLD), 0o644)
	os.WriteFile(target+".new", []byte(NEW), 0o644)
	steps := mk(target)
	for i := 0; i < k && i < len(steps); i++ {
		steps[i].run(dir)
	}
	return launched(target)
}

func main() {
	fmt.Println("== OLD script: probing for an exe-absent window ==")
	oldHadGap := false
	n := len(oldScript(""))
	for k := 0; k <= n; k++ {
		got := launched("")
		_ = got
		boot := interruptAfter(oldScript, k)
		absent := boot == "<ABSENT>"
		if absent {
			oldHadGap = true
		}
		fmt.Printf("  interrupt after %d step(s): boot=%s%s\n", k, boot, map[bool]string{true: "  <-- DEAD SERVICE", false: ""}[absent])
	}
	check(oldHadGap, "OLD script has a crash window where neiner-remote.exe is absent (the bug)")

	fmt.Println("== NEW script: every interruption boots a valid binary ==")
	nn := len(newScript(""))
	allValid := true
	for k := 0; k <= nn; k++ {
		boot := interruptAfter(newScript, k)
		valid := boot == OLD || boot == NEW
		if !valid {
			allValid = false
		}
		fmt.Printf("  interrupt after %d step(s): boot=%s%s\n", k, boot, map[bool]string{true: "  ok", false: "  <-- BAD"}[valid])
	}
	check(allValid, "NEW script: neiner-remote.exe is a valid binary at every interruption point")

	// Completed-update correctness (no interruption).
	final := interruptAfter(newScript, len(newScript("")))
	check(final == NEW, "NEW script: a completed update lands the new binary")
	// .old rollback copy exists after completion.
	dir, _ := os.MkdirTemp("", "cs")
	defer os.RemoveAll(dir)
	target := filepath.Join(dir, "neiner-remote.exe")
	os.WriteFile(target, []byte(OLD), 0o644)
	os.WriteFile(target+".new", []byte(NEW), 0o644)
	for _, s := range newScript(target) {
		s.run(dir)
	}
	oldb, _ := os.ReadFile(target + ".old")
	check(string(oldb) == OLD, "NEW script: previous binary preserved as .old for rollback")

	fmt.Printf("\n%d/%d passed\n", pass, pass+fail)
	if fail > 0 {
		os.Exit(1)
	}
}
