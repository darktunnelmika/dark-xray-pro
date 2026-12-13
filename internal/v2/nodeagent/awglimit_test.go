package nodeagent

import (
	"io"
	"net"
	"testing"
	"time"
)

// A bucket holds 100 ms of its rate and makes the rest wait.
func TestRateBucket(t *testing.T) {
	b := newBucket(kbpsToBytes(8000)) // 1 MB/s, holds 100 KB
	start := time.Now()
	for sent := 0; sent < 600_000; sent += 30_000 {
		b.wait(30_000)
	}
	if d := time.Since(start); d < 350*time.Millisecond || d > 1500*time.Millisecond {
		t.Fatalf("600 KB at 1 MB/s with 100 KB held took %v, want about 0.5 s", d)
	}
	var none *rateBucket
	none.wait(1 << 20) // no cap: no wait, no panic
}

// One customer's flows share a pair of buckets; the cap changes live and 0
// lifts it.
func TestPeerLimiter(t *testing.T) {
	l := newPeerLimiter()
	if up, down := l.buckets("10.67.0.2"); up != nil || down != nil {
		t.Fatal("buckets without a cap")
	}
	l.set(50_000)
	up, down := l.buckets("10.67.0.2")
	if up == nil || down == nil || up == down {
		t.Fatal("no buckets with a cap")
	}
	if u2, d2 := l.buckets("10.67.0.2"); u2 != up || d2 != down {
		t.Fatal("one customer got two pairs of buckets")
	}
	if u3, _ := l.buckets("10.67.0.3"); u3 == up {
		t.Fatal("two customers share a bucket")
	}
	l.set(10_000)
	if up.rate != kbpsToBytes(10_000) || down.rate != kbpsToBytes(10_000) {
		t.Fatalf("rate not changed live: %v %v", up.rate, down.rate)
	}
	up.used = time.Now().Add(-time.Hour)
	down.used = time.Now().Add(-time.Hour)
	l.prune(10 * time.Minute)
	if u4, _ := l.buckets("10.67.0.2"); u4 == up {
		t.Fatal("an idle customer's bucket was kept")
	}
	l.set(0)
	if up, _ := l.buckets("10.67.0.2"); up != nil {
		t.Fatal("cap not lifted")
	}
}

// pipe caps what the customer receives with the download bucket.
func TestPipeCapped(t *testing.T) {
	client, a := net.Pipe() // the customer's side of the tunnel flow
	b, node := net.Pipe()   // the node's connection out
	l := newPeerLimiter()
	l.set(8000) // 1 MB/s each way
	up, down := l.buckets("10.67.0.9")
	go pipe(a, b, up, down)
	go func() {
		chunk := make([]byte, 50_000)
		for i := 0; i < 8; i++ { // 400 KB toward the customer
			if _, err := node.Write(chunk); err != nil {
				return
			}
		}
		node.Close()
	}()
	start := time.Now()
	// net.Pipe has no half-close, so read the 400 KB rather than to EOF.
	n, err := io.ReadFull(client, make([]byte, 400_000))
	if err != nil || n != 400_000 {
		t.Fatalf("got %d bytes: %v", n, err)
	}
	if d := time.Since(start); d < 200*time.Millisecond || d > 1500*time.Millisecond {
		t.Fatalf("400 KB at 1 MB/s with 100 KB held took %v, want about 0.3 s", d)
	}
	client.Close()
}
