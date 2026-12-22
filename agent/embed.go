package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
)

// A self-configuring download carries its settings in a trailer appended to the
// end of the exe by the Worker, so a parent downloads one file and runs it with
// nothing to edit. Trailing bytes after a PE image are ignored by Windows, so
// this does not affect how the exe runs.
//
// Layout at the very end of the file:
//
//	... PE image ... | configJSON | uint32(len(configJSON)) BE | magic(8)
//
// The magic lets us tell a configured download from a plain build.
var embedMagic = []byte("NRCFG1\n\x00")

const embedFooter = 4 + 8 // length word + magic

// embeddedConfig returns the config baked into this exe's trailer, or nil if
// there is none (a plain build) or the trailer is malformed.
func embeddedConfig() *Config {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	f, err := os.Open(exe)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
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
	if err := json.Unmarshal(buf, &c); err != nil {
		return nil
	}
	c.ID = "" // never trust an id from the trailer; derived from the machine
	c.normalize()
	return &c
}

// hasEmbeddedConfig reports whether this exe carries a config trailer, used to
// decide whether a bare double-click should self-install.
func hasEmbeddedConfig() bool { return embeddedConfig() != nil }

// trailerLen is the size of the settings trailer at the end of f, 0 if there is none.
func trailerLen(f *os.File, size int64) int64 {
	foot := make([]byte, embedFooter)
	if size < int64(embedFooter) {
		return 0
	}
	if _, err := f.ReadAt(foot, size-int64(embedFooter)); err != nil || string(foot[4:]) != string(embedMagic) {
		return 0
	}
	n := int64(binary.BigEndian.Uint32(foot[:4])) + int64(embedFooter)
	if n > size || n > 1<<20 {
		return 0
	}
	return n
}
