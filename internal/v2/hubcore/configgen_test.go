package hubcore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// A node's poll reuses its last config while nothing it is made of changed,
// and every kind of change still reaches the node on its next poll.
func TestSyncReusesConfigUntilItChanges(t *testing.T) {
	s, now := newStore(t)
	seed(t, s)
	ctx := context.Background()
	host := &wire.Host{OnlineUsers: 1}
	var rev uint64
	poll := func() wire.SyncResponse {
		t.Helper()
		r, err := s.Sync(ctx, "de-1", wire.SyncRequest{NodeID: "de-1", XrayRunning: true, ConfigRevision: rev, AgentVersion: "v2.14.0", Host: host})
		if err != nil {
			t.Fatal(err)
		}
		rev = r.ConfigRevision
		return r
	}
	expect := func(what string, rendered, reused int64, mustHave string) {
		t.Helper()
		r := poll()
		gotR, gotU := s.TakeRenderStats()
		if gotR != rendered || gotU != reused {
			t.Fatalf("%s: %d rendered, %d reused; want %d, %d", what, gotR, gotU, rendered, reused)
		}
		if mustHave != "" && !strings.Contains(string(r.Config), mustHave) {
			t.Fatalf("%s: the config sent lacks %q", what, mustHave)
		}
	}
	expect("first poll", 1, 0, "alice")
	// The first poll tells the HUB the agent's version, which a render reads.
	expect("second poll", 1, 0, "")
	for i := 0; i < 3; i++ {
		expect("poll with no change", 0, 1, "")
	}
	// Usage and the node's own state change on every poll, not the config.
	if _, err := s.ApplyUsage(ctx, "de-1", wire.UsageBatch{Seq: 1, ToUnix: now.Unix(), Traffic: []wire.UserTraffic{{Email: "alice", Up: 10, Down: 20}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE clients SET volume_bytes=volume_bytes+1, note='x' WHERE email='alice'`); err != nil {
		t.Fatal(err)
	}
	expect("after usage and a limit change", 0, 1, "")
	// A renewal saves the whole client again, with the same inbounds.
	if err := s.PutClient(ctx, Client{Email: "alice", Enabled: true, VolumeBytes: 5000, DurationSeconds: 86400, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal(err)
	}
	expect("renewal", 0, 1, "")
	if err := s.PutClient(ctx, Client{Email: "bob", Enabled: true, VolumeBytes: -1, Inbounds: []string{"de-vless", "no-such-inbound"}}); err == nil || !errors.Is(err, ErrInvalid) {
		t.Fatalf("an unknown inbound must be refused, got %v", err)
	}

	if err := s.PutClient(ctx, Client{Email: "carol", Enabled: true, VolumeBytes: -1, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal(err)
	}
	expect("new client", 1, 0, "carol")
	if err := s.DeleteClient(ctx, "carol"); err != nil {
		t.Fatal(err)
	}
	r := poll()
	if strings.Contains(string(r.Config), "carol") || r.Config == nil {
		t.Fatalf("a deleted client must leave the config: %s", r.Config)
	}
	s.TakeRenderStats()

	if err := s.SetSetting(ctx, overlayKey, `{"log":{"loglevel":"debug"}}`); err != nil {
		t.Fatal(err)
	}
	expect("routing or overlay setting", 1, 0, "")
	if err := s.SetSetting(ctx, "some_other_key", "1"); err != nil {
		t.Fatal(err)
	}
	expect("an unrelated setting", 0, 1, "")
	if _, err := s.db.Exec(`UPDATE nodes SET public_ip='192.0.2.7' WHERE id='de-1'`); err != nil {
		t.Fatal(err)
	}
	expect("node address", 1, 0, "")
	if err := s.SetInboundEnabled(ctx, "de-vless", false); err != nil {
		t.Fatal(err)
	}
	r = poll()
	if strings.Contains(string(r.Config), "alice") {
		t.Fatal("a switched-off inbound must leave the config")
	}
	s.TakeRenderStats()

	// Whatever the triggers miss is rendered again within renderMaxAge.
	expect("still young", 0, 1, "")
	*now = now.Add(renderMaxAge)
	expect("old enough", 1, 0, "")
	*now = now.Add(-time.Hour)
	expect("clock went back", 1, 0, "")
}
