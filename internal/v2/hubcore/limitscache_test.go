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
