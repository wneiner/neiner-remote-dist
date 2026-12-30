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
	// a nearly still screen: a small picture now and then, confirmed late as browsers do
	r, start, buf := &rateControl{}, time.Unix(2000, 0), 0
	for ms := 0; ms < 60000; ms += 5 {
		now := start.Add(time.Duration(ms) * time.Millisecond)
		if ms < 2000 && ms%50 == 0 { // busy at first, so that it knows the road
			r.line.put(now, 20000)
			buf += 20000
		}
		if ms < 2000 && ms%50 == 5 {
			buf = 0
		}
		if ms >= 2000 && ms%240 == 0 {
			r.line.put(now, 900)
			buf = 900
		}
		if ms >= 2000 && ms%240 == 200 {
			buf = 0
		}
		r.line.look(now, buf)
		if ms%250 == 0 {
			r.update(now, 250*time.Millisecond, 900, buf, 1, 20000)
		}
	}
	if r.kbps < 19000 {
		t.Errorf("a nearly still screen slows down to %.0f kbps", r.kbps)
	}
	// a calm desktop: ten pictures a second of five packets, and the odd last one is confirmed 200 ms late
	r, buf = &rateControl{}, 0
	for ms := 0; ms < 60000; ms += 5 {
		now := start.Add(time.Duration(ms) * time.Millisecond)
		switch ms % 300 {
		case 0:
			r.line.put(now, 6000)
			buf += 6000
		case 5:
			buf = 1200
			if ms%2100 < 300 { // now and then an even number of packets
				buf = 0
			}
		case 205:
			buf = 0
		}
		r.line.look(now, buf)
		if ms%250 == 0 {
			r.update(now, 250*time.Millisecond, 6000, buf, 1, 20000)
		}
	}
	if r.kbps < 19000 {
		t.Errorf("a calm desktop slows down to %.0f kbps", r.kbps)
	}
	if k := play(5, 4000); k > 7000 || k < 2500 {
		t.Errorf("5 Mbps line: %.0f kbps", k)
	}
}

// Parts that were given up on free their bytes too, and then a picture that has only just left seems to have arrived. Nothing
// is quicker than the road: taken for real, every picture after it looked late and the rate ended at its minimum.
func TestLineMeterNothingBeatsTheRoad(t *testing.T) {
	now := time.Now()
	m := lineMeter{least: -1, road: 80}
	m.put(now, 9000)
	m.look(now.Add(9*time.Millisecond), 0)
	if m.base < 70 {
		t.Errorf("a way of 80 ms done in %.0f", m.base)
	}
	// 3% lost: two parts are on their way once more, all the rest of this picture is there
	m = lineMeter{least: -1, road: 80, lost: 0.03}
	m.put(now, 9000)
	m.look(now.Add(82*time.Millisecond), 2400)
	if len(m.marks) != 0 {
		t.Error("two parts that are sent again hold up the measuring")
	}
	m = lineMeter{least: -1, road: 80, lost: 0.03} // but a queue is a queue
	m.put(now, 90000)
	m.look(now.Add(82*time.Millisecond), 60000)
	if len(m.marks) != 1 {
		t.Error("a full line isn't noticed")
	}
}
