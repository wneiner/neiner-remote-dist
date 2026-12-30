//go:build windows

package main

import "testing"

func TestStalePackets(t *testing.T) {
	idx := make([]int, 1100)
	for i := range idx {
		idx[i] = i
	}
	p := stalePackets(7, idx)
	if len(p) != 3 || len(p[0]) != 1005 || len(p[2]) != 205 || p[1][0] != 0x82 || p[1][1] != 7 || int(p[1][5])|int(p[1][6])<<8 != 500 {
		t.Fatal(len(p))
	}
	if stalePackets(1, nil) != nil {
		t.Fatal("nothing changed")
	}
}
