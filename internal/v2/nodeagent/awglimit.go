package nodeagent

import (
	"math"
	"sync"
	"time"
)

// Per-customer speed cap for AmneziaWG: "peerKbps" in an AmneziaWG
// inbound's settings caps each customer (each tunnel address) at that many
// kbit/s, download and upload apart; 0 = none. A flow over its share waits
// instead of losing packets, so TCP slows down smoothly, and one customer's
// flows share one bucket. It changes live, without restarting the server.

// bucketBurst is how much a bucket holds: 100 ms of its rate.
const bucketBurst = 0.1

type rateBucket struct {
	mu     sync.Mutex
	rate   float64 // bytes per second
	tokens float64
	last   time.Time
	used   time.Time
}

func newBucket(rate float64) *rateBucket {
	now := time.Now()
	return &rateBucket{rate: rate, tokens: rate * bucketBurst, last: now, used: now}
}

// wait takes n bytes from the bucket, sleeping off what it owes.
func (b *rateBucket) wait(n int) {
	if b == nil || n <= 0 {
		return
	}
	b.mu.Lock()
	if b.rate <= 0 {
		b.mu.Unlock()
		return
	}
	now := time.Now()
	b.tokens = math.Min(b.rate*bucketBurst, b.tokens+now.Sub(b.last).Seconds()*b.rate)
	b.last, b.used = now, now
	b.tokens -= float64(n)
	var d time.Duration
	if b.tokens < 0 {
		d = time.Duration(-b.tokens / b.rate * float64(time.Second))
	}
	b.mu.Unlock()
	if d > 0 {
		time.Sleep(d)
	}
}

func (b *rateBucket) setRate(rate float64) {
	b.mu.Lock()
	b.rate = rate
	b.tokens = math.Min(b.tokens, rate*bucketBurst)
	b.mu.Unlock()
}

// peerLimiter holds a server's buckets, one pair per tunnel address.
type peerLimiter struct {
	mu   sync.Mutex
	kbps int
	up   map[string]*rateBucket
	down map[string]*rateBucket
}

func newPeerLimiter() *peerLimiter {
	return &peerLimiter{up: map[string]*rateBucket{}, down: map[string]*rateBucket{}}
}

func kbpsToBytes(kbps int) float64 { return float64(kbps) * 1000 / 8 }

// set changes the cap for everyone; 0 lifts it.
func (l *peerLimiter) set(kbps int) {
	if kbps < 0 {
		kbps = 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if kbps == l.kbps {
		return
	}
	l.kbps = kbps
	if kbps == 0 {
		l.up, l.down = map[string]*rateBucket{}, map[string]*rateBucket{}
		return
	}
	for _, m := range []map[string]*rateBucket{l.up, l.down} {
		for _, b := range m {
			b.setRate(kbpsToBytes(kbps))
		}
	}
}

// buckets returns the upload and download buckets of a tunnel address, or
// nil ones when there is no cap.
func (l *peerLimiter) buckets(addr string) (up, down *rateBucket) {
	if l == nil {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kbps <= 0 {
		return nil, nil
	}
	if up = l.up[addr]; up == nil {
		up = newBucket(kbpsToBytes(l.kbps))
		l.up[addr] = up
	}
	if down = l.down[addr]; down == nil {
		down = newBucket(kbpsToBytes(l.kbps))
		l.down[addr] = down
	}
	return up, down
}

// prune forgets buckets unused for idle (a returning customer starts full).
func (l *peerLimiter) prune(idle time.Duration) {
	if l == nil {
		return
	}
	cut := time.Now().Add(-idle)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, m := range []map[string]*rateBucket{l.up, l.down} {
		for k, b := range m {
			b.mu.Lock()
			old := b.used.Before(cut)
			b.mu.Unlock()
			if old {
				delete(m, k)
			}
		}
	}
}
