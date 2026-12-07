// sign produces a signed update manifest for the neiner//remote agent.
// Usage: UPDATE_PRIVKEY=<base64 ed25519 private key> go run . <exe-path> <version>
// Prints manifest JSON {version, sha256, sig} to stdout.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func updateMsg(ver, sha string) []byte {
	return []byte("neiner-remote-update\n" + ver + "\n" + strings.ToLower(strings.TrimSpace(sha)))
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: sign <exe-path> <version>  (UPDATE_PRIVKEY in env)")
		os.Exit(2)
	}
	exePath, version := os.Args[1], os.Args[2]
	priv, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("UPDATE_PRIVKEY")))
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		fmt.Fprintln(os.Stderr, "UPDATE_PRIVKEY missing or not a base64 ed25519 private key")
		os.Exit(1)
	}
	data, err := os.ReadFile(exePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read exe:", err)
		os.Exit(1)
	}
	sum := sha256.Sum256(data)
	hexsum := hex.EncodeToString(sum[:])
	sig := ed25519.Sign(ed25519.PrivateKey(priv), updateMsg(version, hexsum))
	b, _ := json.Marshal(map[string]string{
		"version": version,
		"sha256":  hexsum,
		"sig":     base64.StdEncoding.EncodeToString(sig),
	})
	fmt.Println(string(b))
}
