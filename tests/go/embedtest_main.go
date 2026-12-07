package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
)

// ---- mirror of agent/embed.go parse logic ----
var embedMagic = []byte("NRCFG1\n\x00")

const embedFooter = 4 + 8

type Config struct {
	Server string `json:"server"`
	Key string `json:"key"`
	Name string `json:"name"`
	ID string `json:"id"`
	Helper string `json:"helper,omitempty"`
	UpdatePubKey string `json:"update_pubkey,omitempty"`
}

func configFromFile(path string) *Config {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, _ := f.Stat()
	size := st.Size()
	if size < int64(embedFooter) {
		return nil
	}
	foot := make([]byte, embedFooter)
	if _, err := f.ReadAt(foot, size-int64(embedFooter)); err != nil {
		return nil
	}
	if string(foot[4:]) != string(embedMagic) {
		return nil
	}
	n := int64(binary.BigEndian.Uint32(foot[:4]))
	if n <= 0 || n > 1<<20 || n > size-int64(embedFooter) {
		return nil
	}
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, size-int64(embedFooter)-n); err != nil {
		return nil
	}
	var c Config
	if json.Unmarshal(buf, &c) != nil {
		return nil
	}
	return &c
}

// ---- mirror of the Worker's append (what the download endpoint does) ----
func appendTrailer(base []byte, jsonCfg []byte) []byte {
	out := append([]byte{}, base...)
	out = append(out, jsonCfg...)
	lw := make([]byte, 4)
	binary.BigEndian.PutUint32(lw, uint32(len(jsonCfg)))
	out = append(out, lw...)
	out = append(out, embedMagic...)
	return out
}

var pass, fail int

func T(name string, ok bool) {
	if ok {
		pass++
		fmt.Println("PASS ", name)
	} else {
		fail++
		fmt.Println("FAIL ", name)
	}
}

func writeTmp(b []byte) string {
	f, _ := os.CreateTemp("", "ex")
	f.Write(b)
	f.Close()
	return f.Name()
}

func main() {
	realExe := os.Args[1]
	base, err := os.ReadFile(realExe)
	if err != nil {
		fmt.Println("cannot read exe:", err)
		os.Exit(1)
	}

	// Plain build has no trailer.
	T("plain exe: no embedded config", configFromFile(realExe) == nil)

	cfg := map[string]string{
		"server": "https://remote.neinerbot.workers.dev",
		"key":    "s3cr3t-host-key",
		"name":   "Mom PC",
		"helper": "Wade",
		"update_pubkey": "YlZaMzbL2k7C7Gu9o4ZFKESxXKeaHJejZQG10E8SKQU=",
	}
	// Worker marshals with json tags; emulate the field names the agent expects.
	jb := []byte(`{"server":"https://remote.neinerbot.workers.dev","key":"s3cr3t-host-key","name":"Mom PC","helper":"Wade","update_pubkey":"YlZaMzbL2k7C7Gu9o4ZFKESxXKeaHJejZQG10E8SKQU="}`)
	_ = cfg

	// Append to the REAL exe and read back.
	configured := appendTrailer(base, jb)
	p := writeTmp(configured)
	defer os.Remove(p)
	got := configFromFile(p)
	T("configured exe: trailer parses", got != nil)
	if got != nil {
		T("server round-trips", got.Server == "https://remote.neinerbot.workers.dev")
		T("key round-trips", got.Key == "s3cr3t-host-key")
		T("name round-trips", got.Name == "Mom PC")
		T("update_pubkey round-trips", got.UpdatePubKey == "YlZaMzbL2k7C7Gu9o4ZFKESxXKeaHJejZQG10E8SKQU=")
	}
	// PE image untouched: configured file starts with the exact original bytes.
	T("original exe bytes preserved at head", string(configured[:len(base)]) == string(base))
	T("file grew by json+footer", len(configured) == len(base)+len(jb)+embedFooter)
	// First two bytes of a PE are 'MZ'.
	T("still an MZ/PE binary", base[0] == 'M' && base[1] == 'Z')

	// Negatives.
	T("truncated footer -> nil", configFromFile(writeTmp(base[:5])) == nil)
	bad := append(append([]byte{}, base...), jb...)
	badlw := make([]byte, 4)
	binary.BigEndian.PutUint32(badlw, uint32(len(jb)))
	bad = append(bad, badlw...)
	bad = append(bad, []byte("XXXXXX\n\x00")...) // wrong magic
	T("wrong magic -> nil", configFromFile(writeTmp(bad)) == nil)
	// Oversized length claim.
	huge := append(append([]byte{}, base...), jb...)
	hl := make([]byte, 4)
	binary.BigEndian.PutUint32(hl, 0xFFFFFFFF)
	huge = append(huge, hl...)
	huge = append(huge, embedMagic...)
	T("absurd length -> nil", configFromFile(writeTmp(huge)) == nil)
	// Corrupt json.
	cj := appendTrailer(base, []byte(`{not json`))
	T("corrupt json -> nil", configFromFile(writeTmp(cj)) == nil)

	fmt.Printf("\n%d/%d passed\n", pass, pass+fail)
	if fail > 0 {
		os.Exit(1)
	}
}
