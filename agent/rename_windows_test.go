//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file someone is reading can't be replaced on Windows until they let go.
func TestRealRenameWaitsForReader(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	os.WriteFile(a, []byte("new"), 0o600)
	os.WriteFile(b, []byte("old"), 0o600)
	f, err := os.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	if os.Rename(a, b) == nil {
		t.Skip("this Windows doesn't mind")
	}
	go func() { time.Sleep(700 * time.Millisecond); f.Close() }()
	if err := rename(a, b); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(b); string(got) != "new" {
		t.Fatalf("got %q", got)
	}
}
