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
	exePath, version, privB64 := os.Args[1], os.Args[2], os.Args[3]
	priv, err := base64.StdEncoding.DecodeString(strings.TrimSpace(privB64))
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		fmt.Println("bad private key"); os.Exit(1)
	}
	data, err := os.ReadFile(exePath)
	if err != nil { fmt.Println("read exe:", err); os.Exit(1) }
	sum := sha256.Sum256(data)
	hexsum := hex.EncodeToString(sum[:])
	sig := ed25519.Sign(ed25519.PrivateKey(priv), updateMsg(version, hexsum))
	m := map[string]string{"version": version, "sha256": hexsum, "sig": base64.StdEncoding.EncodeToString(sig)}
	b, _ := json.Marshal(m)
	fmt.Println(string(b))
	// sanity: verify with the matching public key passed as arg 4 if present
	if len(os.Args) > 4 {
		pub, _ := base64.StdEncoding.DecodeString(os.Args[4])
		ok := ed25519.Verify(ed25519.PublicKey(pub), updateMsg(version, hexsum), sig)
		fmt.Fprintln(os.Stderr, "self-verify:", ok)
	}
}
