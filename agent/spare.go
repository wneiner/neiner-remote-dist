package main

// Spare parts. On a line that loses packets every loss holds the picture up for a whole round trip, until the missing piece
// was sent again: over a relay that is a stutter several times a second. So once a viewer reports losses, its
// pictures go out in packet-sized parts together with a few spare ones, from which it works out a missing part itself.
//
// Spare part j is all parts i with i%m == j on top of each other (XOR), each with its length in front.

import (
	"encoding/binary"
	"time"
)

const sparePart = 1100 // fits one packet, headers included

// spareCount says how many spare parts go with n parts when that many of 1000 packets get lost: enough that a picture
// rarely misses two in the same group.
func spareCount(n int, lost float64) int {
	if n <= 1 {
		return 1
	}
	group := 10.0 // one in ten, up to about 1% lost
	if lost > 10 {
		group = max(3, 100/lost)
	}
	return max(1, int(float64(n)/group+0.999))
}

func spareParts(parts [][]byte, m int) [][]byte {
	out := make([][]byte, m)
	for j := range out {
		size := 0
		for i := j; i < len(parts); i += m {
			size = max(size, len(parts[i]))
		}
		b := make([]byte, 2+size)
		for i := j; i < len(parts); i += m {
			binary.LittleEndian.PutUint16(b, binary.LittleEndian.Uint16(b)^uint16(len(parts[i])))
			for k, v := range parts[i] {
				b[2+k] ^= v
			}
		}
		out[j] = b
	}
	return out
}

// cut makes parts of at most n bytes, at least one.
func cut(b []byte, n int) [][]byte {
	out := make([][]byte, 0, len(b)/n+1)
	for len(b) > n {
		out = append(out, b[:n])
		b = b[n:]
	}
	return append(out, b)
}

// lossSeen: the page says how many of 1000 parts it missed lately.
func (p *Peer) lossSeen(pm float64) {
	if pm != pm || pm < 0 {
		return
	}
	p.lostPm.Store(int64(min(pm, 300)))
	p.lostAt.Store(time.Now().UnixNano())
}

// losing: does this viewer's line lose packets, and how many of 1000. Two quiet minutes and it's over.
func (p *Peer) losing(now time.Time) (float64, bool) {
	at := p.lostAt.Load()
	return float64(p.lostPm.Load()), at != 0 && now.Sub(time.Unix(0, at)) < 2*time.Minute
}
