package hubcore

import (
	"context"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// Two nodes carry the same inbound: one node's poll reads the limits and the
// other's shares them, with a usage sequence that never lets a node count
// less than a fresh read would, and never goes back.
func TestNodesShareLimitsSafely(t *testing.T) {
	s, now := newStore(t)
	seed(t, s)
	ctx := context.Background()
	if _, err := s.CreateNode(ctx, "de-2", "Germany 2"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoutes(ctx, "de-vless", []Route{{NodeID: "de-1", DirectPort: 18580}, {NodeID: "de-2", DirectPort: 18580}}); err != nil {
		t.Fatal(err)
	}
	poll := func(node string) wire.SyncResponse {
		t.Helper()
		r, err := s.Sync(ctx, node, wire.SyncRequest{NodeID: node, XrayRunning: true})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	remaining := func(r wire.SyncResponse, email string) int64 {
		for _, u := range r.Users {
			if u.Email == email {
				return u.RemainingBytes
			}
		}
		t.Fatalf("%s is missing from the limits", email)
		return 0
	}
	stats := func(what string, read, shared int64) {
		t.Helper()
		r, u := s.TakeLimitsStats()
		if r != read || u != shared {
			t.Fatalf("%s: %d read, %d shared; want %d, %d", what, r, u, read, shared)
		}
	}
	batch := func(node string, seq uint64, bytes int64) {
		t.Helper()
		if _, err := s.ApplyUsage(ctx, node, wire.UsageBatch{Seq: seq, ToUnix: now.Unix(), Traffic: []wire.UserTraffic{{Email: "alice", Down: bytes}}}); err != nil {
			t.Fatal(err)
		}
	}

	// The first poll of each node reads (nothing to compare with yet).
	poll("de-1")
	poll("de-2")
	stats("first polls", 2, 0)
	*now = now.Add(limitsMaxAge)

	// de-2 delivers a batch and polls; de-1 polls a moment later and shares
	// de-2's list, which includes that batch.
	batch("de-2", 1, 100)
	r2 := poll("de-2")
	if r2.UsageSeq != 1 || remaining(r2, "alice") != 1000-100 {
		t.Fatalf("fresh read: seq %d, alice %d", r2.UsageSeq, remaining(r2, "alice"))
	}
	*now = now.Add(time.Second)
	r1 := poll("de-1")
	stats("one read, one shared", 1, 1)
	if r1.UsageSeq != 0 || remaining(r1, "alice") != 900 {
		t.Fatalf("shared list: seq %d, alice %d", r1.UsageSeq, remaining(r1, "alice"))
	}

	// de-1 delivers a batch after de-2's list was read: a shared list would
	// not include it, so de-1 is told the older number and keeps counting
	// its batch itself.
	batch("de-1", 1, 50)
	*now = now.Add(time.Second)
	r1 = poll("de-1") // de-1 never shares its own list... but the newest is de-2's
	if r1.UsageSeq == 1 && remaining(r1, "alice") != 1000-150 {
		t.Fatalf("de-1 was told seq 1 with a list that lacks its batch: alice %d", remaining(r1, "alice"))
	}
	if r1.UsageSeq == 0 && remaining(r1, "alice") != 900 {
		t.Fatalf("de-1 kept seq 0 but alice is %d", remaining(r1, "alice"))
	}
	s.TakeLimitsStats()

	// A number never goes back: make the shared list older than what de-1
	// was last given, and its poll must read afresh.
	sent := r1.UsageSeq
	s.limitsC.mu.Lock()
	s.limitsC.by = "de-2"
	s.limitsC.applied = map[string]int64{"de-1": int64(sent) - 1, "de-2": 1}
	s.limitsC.mu.Unlock()
	*now = now.Add(time.Second)
	if r := poll("de-1"); r.UsageSeq < sent {
		t.Fatalf("seq went back from %d to %d", sent, r.UsageSeq)
	}
	stats("older list", 1, 0)

	// A new client reaches every node on its next poll.
	if err := s.PutClient(ctx, Client{Email: "carol", Enabled: true, VolumeBytes: 7, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	if remaining(poll("de-2"), "carol") != 7 {
		t.Fatal("carol's limit")
	}

	// The node that read a list shares it too, until it is limitsMaxAge old.
	s.TakeLimitsStats()
	*now = now.Add(limitsMaxAge)
	poll("de-2")
	for i := 0; i < 2; i++ {
		*now = now.Add(time.Second)
		poll("de-2")
	}
	stats("one node polling alone", 1, 2)
	*now = now.Add(limitsMaxAge)
	poll("de-2")
	stats("an old list", 1, 0)
}

// When the shared list has aged, the polls that arrive while one is reading
// it wait for that read and share it: one read, not one each.
func TestLimitsReadOnceAtATime(t *testing.T) {
	s, now := newStore(t)
	seed(t, s)
	ctx := context.Background()
	nodes := []string{"de-1", "de-2", "de-3", "de-4"}
	routes := []Route{{NodeID: "de-1", DirectPort: 18580}}
	for _, n := range nodes[1:] {
		if _, err := s.CreateNode(ctx, n, n); err != nil {
			t.Fatal(err)
		}
		routes = append(routes, Route{NodeID: n, DirectPort: 18580})
	}
	if err := s.PutRoutes(ctx, "de-vless", routes); err != nil {
		t.Fatal(err)
	}
	poll := func(node string) (wire.SyncResponse, error) {
		return s.Sync(ctx, node, wire.SyncRequest{NodeID: node, XrayRunning: true})
	}
	// Every node has polled once (a node's first poll reads for itself).
	for _, n := range nodes {
		if _, err := poll(n); err != nil {
			t.Fatal(err)
		}
	}
	s.TakeLimitsStats()
	*now = now.Add(limitsMaxAge)

	// The list is old. Hold the first read open until the other three polls
	// are waiting for it.
	release := make(chan struct{})
	s.limitsC.hook = func() { <-release }
	errs := make(chan error, len(nodes))
	got := make(chan int, len(nodes))
	for _, n := range nodes {
		go func(n string) {
			r, err := poll(n)
			got <- len(r.Users)
			errs <- err
		}(n)
	}
	deadline := time.Now().Add(20 * time.Second)
	for s.limitsC.waiting.Load() < int64(len(nodes)-1) {
		if time.Now().After(deadline) {
			close(release)
			t.Fatalf("%d polls wait for the read in progress, want %d", s.limitsC.waiting.Load(), len(nodes)-1)
		}
		time.Sleep(2 * time.Millisecond)
	}
	close(release)
	for range nodes {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if n := <-got; n == 0 {
			t.Fatal("a poll that waited got no limits")
		}
	}
	if read, shared := s.TakeLimitsStats(); read != 1 || shared != int64(len(nodes)-1) {
		t.Fatalf("%d read, %d shared; want 1 and %d", read, shared, len(nodes)-1)
	}
	if s.limitsC.waiting.Load() != 0 {
		t.Fatalf("%d polls still counted as waiting", s.limitsC.waiting.Load())
	}

	// A read that fails wakes the waiting polls, and one of them reads.
	*now = now.Add(limitsMaxAge)
	release = make(chan struct{})
	entered := make(chan struct{}, 8)
	s.limitsC.hook = func() {
		entered <- struct{}{}
		<-release
	}
	dead, cancel := context.WithCancel(ctx)
	first := make(chan error, 1)
	go func() {
		_, err := s.Sync(dead, "de-1", wire.SyncRequest{NodeID: "de-1", XrayRunning: true})
		first <- err
	}()
	<-entered // de-1's poll is the one reading
	second := make(chan error, 1)
	go func() {
		_, err := poll("de-2")
		second <- err
	}()
	deadline = time.Now().Add(20 * time.Second)
	for s.limitsC.waiting.Load() < 1 {
		if time.Now().After(deadline) {
			cancel()
			close(release)
			t.Fatal("the second poll never waited")
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel() // de-1's request ends before its read does
	close(release)
	if err := <-first; err == nil {
		t.Fatal("a poll whose request ended still answered")
	}
	if err := <-second; err != nil {
		t.Fatalf("the waiting poll did not read for itself: %v", err)
	}
}
