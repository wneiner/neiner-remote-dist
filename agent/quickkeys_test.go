package main

import (
	"encoding/binary"
	"math/rand"
	"testing"
)

func TestQuickKeys(t *testing.T) {
	pack := func(from, to int, msgs [][]byte) []byte {
		b := []byte{9}
		for i := from; i < to; i++ {
			if len(msgs[i]) > quickKeyMax {
				continue
			}
			b = binary.LittleEndian.AppendUint32(b, uint32(i))
			b = append(append(b, byte(len(msgs[i]))), msgs[i]...)
		}
		return b
	}
	for run := 0; run < 400; run++ {
		var got [][]byte
		q := &quickKeys{do: func(b []byte) { got = append(got, append([]byte{}, b...)) }}
		n := 60
		msgs := make([][]byte, n)
		for i := range msgs {
			msgs[i] = make([]byte, 3+rand.Intn(5))
			if rand.Intn(20) == 0 {
				msgs[i] = make([]byte, 500)
			}
			binary.LittleEndian.PutUint16(msgs[i], uint16(i))
		}
		sure, sent := 0, 0
		for sure < n {
			if sent < n && rand.Intn(2) == 0 {
				sent++
			}
			for k := rand.Intn(3); k > 0 && sent > 0; k-- { // some of them, some twice, some late
				to := 1 + rand.Intn(sent)
				q.fromQuick(pack(max(0, to-4), to, msgs))
			}
			for sure < sent && rand.Intn(3) == 0 {
				q.fromSure(msgs[sure])
				sure++
			}
		}
		if len(got) != n {
			t.Fatalf("%d of %d", len(got), n)
		}
		for i, b := range got {
			if int(binary.LittleEndian.Uint16(b)) != i || len(b) != len(msgs[i]) {
				t.Fatalf("number %d is wrong", i)
			}
		}
	}
	// the sure way stands still, the quick one brings it
	var c int
	q := &quickKeys{do: func([]byte) { c++ }}
	m := [][]byte{{5, 1}, {5, 0}, {5, 1}}
	q.fromQuick(pack(0, 1, m))
	q.fromQuick(pack(0, 3, m))
	if c != 3 {
		t.Fatal(c)
	}
	for _, b := range m {
		q.fromSure(b)
	}
	for _, bad := range [][]byte{{9}, {9, 1}, {9, 3, 0, 0, 0, 0}, {9, 3, 0, 0, 0, 200, 1}, {9, 3, 0, 0, 0, 4, 1, 2}} {
		q.fromQuick(bad)
	}
	if c != 3 {
		t.Fatal("again", c)
	}
}
