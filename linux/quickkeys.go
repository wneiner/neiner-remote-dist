package main

// Keys and clicks travel on an ordered channel: nothing gets lost, but one lost packet holds up everything after it, and
// a browser waits up to a second before it sends a lonely packet again. So the page also sends each of them, together with
// the few before it, on the channel that doesn't wait. Both count from the start of the connection. Whatever comes first is
// used, each exactly once and in order.
//
//	[9] then for each: number u32, length u8, the message

import (
	"encoding/binary"
	"sync"
)

const quickKeyMax = 32 // bytes; long text only comes the sure way

type quickKeys struct {
	mu   sync.Mutex
	next uint32 // the one that is due
	sure uint32 // how many came the sure way
	do   func([]byte)
}

// fromSure takes the next message of the ordered channel.
func (q *quickKeys) fromSure(b []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := q.sure
	q.sure++
	if n == q.next {
		q.next++
		q.do(b)
	}
}

func (q *quickKeys) fromQuick(b []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for b = b[1:]; len(b) >= 5; {
		n, l := binary.LittleEndian.Uint32(b), int(b[4])
		if l == 0 || l > quickKeyMax || len(b) < 5+l {
			return
		}
		if n == q.next && n-q.sure < 64 { // not far ahead of what the sure way has seen
			q.next++
			q.do(b[5 : 5+l])
		}
		b = b[5+l:]
	}
}
