package hubcore

import (
	"context"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// A node moved to a new server (a new install command) starts its usage
// batches from 1 again; the hub must count them, not take them for repeats of
// the old server's batches. What the old server already sent still counts.
func TestReinstallRestartsUsageSeq(t *testing.T) {
	s, _ := newStore(t)
	seed(t, s)
	ctx := context.Background()
	ts := time.Now().Unix()
	batch := func(seq uint64, down int64) wire.UsageBatch {
		return wire.UsageBatch{NodeID: "de-1", Seq: seq, FromUnix: ts - 5, ToUnix: ts,
			Traffic: []wire.UserTraffic{{Email: "alice", Down: down}}}
	}
	used := func() int64 {
		t.Helper()
		u, err := s.ClientUsage(ctx, "alice")
		if err != nil {
			t.Fatal(err)
		}
		return u.Up + u.Down
	}
	seqs := func() (usage, applied uint64) {
		t.Helper()
		_ = s.db.QueryRow(`SELECT usage_seq, applied_seq FROM nodes WHERE id='de-1'`).Scan(&usage, &applied)
		return
	}

	// The old server, far along.
	for seq := uint64(500); seq <= 502; seq++ {
		if _, err := s.ApplyUsage(ctx, "de-1", batch(seq, 10)); err != nil {
			t.Fatal(err)
		}
	}
	// One more batch accepted but not applied yet when the owner makes the
	// new install command.
	if _, err := s.acceptUsage(ctx, "de-1", batch(503, 10)); err != nil {
		t.Fatal(err)
	}
	if used() != 30 {
		t.Fatalf("before: %d", used())
	}

	if _, err := s.NewInstallToken(ctx, "de-1"); err != nil {
		t.Fatal(err)
	}
	if used() != 40 {
		t.Fatalf("the old server's last batch was not counted: %d", used())
	}
	if u, a := seqs(); u != 0 || a != 0 {
		t.Fatalf("numbering not restarted: %d %d", u, a)
	}
	var left int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM usage_inbox WHERE node_id='de-1'`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d batches left in the inbox", left)
	}

	// The new server counts from 1: every batch counts, a real repeat still does not.
	for seq := uint64(1); seq <= 3; seq++ {
		ack, err := s.ApplyUsage(ctx, "de-1", batch(seq, 100))
		if err != nil || ack.Seq != seq {
			t.Fatalf("new batch %d: %+v %v", seq, ack, err)
		}
	}
	if _, err := s.ApplyUsage(ctx, "de-1", batch(3, 100)); err != nil {
		t.Fatal(err)
	}
	if used() != 340 {
		t.Fatalf("new server's usage: %d, want 340", used())
	}
	resp, err := s.Sync(ctx, "de-1", wire.SyncRequest{NodeID: "de-1"})
	if err != nil || resp.UsageSeq != 3 {
		t.Fatalf("applied seq told to the node: %d %v", resp.UsageSeq, err)
	}
}
