package main

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
	"time"
)

func TestSpareParts(t *testing.T) {
	got := spareParts([][]byte{[]byte("abc"), []byte("de"), []byte("f")}, 2)
	if len(got) != 2 || !bytes.Equal(got[0], []byte{2, 0, 'a' ^ 'f', 'b', 'c'}) || !bytes.Equal(got[1], []byte{2, 0, 'd', 'e'}) {
		t.Fatalf("%v (the page's test in picture.py has the same)", got)
	}
	for r := 0; r < 300; r++ {
		b := make([]byte, rand.Intn(40000))
		rand.Read(b)
		parts := cut(b, sparePart)
		if !bytes.Equal(bytes.Join(parts, nil), b) {
			t.Fatal("cut")
		}
		m := spareCount(len(parts), float64(rand.Intn(60)))
		sp := spareParts(parts, m)
		lost := rand.Intn(len(parts))
		j := lost % m
		size := int(binary.LittleEndian.Uint16(sp[j]))
		x := append([]byte{}, sp[j][2:]...)
		for i := j; i < len(parts); i += m {
			if i != lost {
				size ^= len(parts[i])
				for k, v := range parts[i] {
					x[k] ^= v
				}
			}
		}
		if !bytes.Equal(x[:size], parts[lost]) {
			t.Fatalf("part %d of %d, %d spare", lost, len(parts), m)
		}
	}
	for _, c := range [][3]int{{1, 0, 1}, {8, 0, 1}, {40, 5, 4}, {40, 20, 8}, {40, 300, 14}} {
		if n := spareCount(c[0], float64(c[1])); n != c[2] {
			t.Errorf("%d parts, %d of 1000 lost: %d spare, not %d", c[0], c[1], n, c[2])
		}
	}
}

// Big pictures are no jam: a line without a queue keeps its speed, one with a queue doesn't.
func TestLineMeter(t *testing.T) {
	play := func(mbps float64, size int) float64 {
		r, start := &rateControl{}, time.Unix(1000, 0)
		type sent struct {
			n  int
			at float64
		}
		var way []sent
		free, buf, since, last := 0.0, 0, 0, 0.0
		for ms := 0.0; ms < 20000; ms += 4 {
			now := start.Add(time.Duration(ms*1000) * time.Microsecond)
			for len(way) > 0 && way[0].at <= ms {
				buf -= way[0].n
				way = way[1:]
			}
			r.line.look(now, buf)
			if ms-last >= 250 {
				r.update(now, time.Duration(ms-last)*time.Millisecond, since, buf, 144, 20000)
				since, last = 0, ms
			}
			if int(ms)%16 == 0 && r.line.waiting(now, 144) < rateHoldMs {
				n := max(size, int(r.kbps*1000/8/60))
				free = max(free, ms) + float64(n)*8/(mbps*1000)
				way = append(way, sent{n, free + 144})
				buf += n
				since += n
				r.line.put(now, n)
			}
		}
		return r.kbps
	}
	if k := play(50, 35000); k < 15000 {
		t.Errorf("a busy 4K screen on a good line ends at %.0f kbps", k)
	}
	if k := play(5, 4000); k > 7000 || k < 2500 {
		t.Errorf("5 Mbps line: %.0f kbps", k)
	}
}
