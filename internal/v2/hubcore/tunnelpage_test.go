package hubcore

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// The tunnels page groups the nodes' tunnels by far end, shows what each one
// carries (tunnel hosts whose address is that far end), and keeps a day of
// ups and downs.
func TestTunnelsPage(t *testing.T) {
	s, now := newStore(t)
	seed(t, s)
	ctx := context.Background()
	if _, err := s.CreateNode(ctx, "fi-1", "Finland"); err != nil {
		t.Fatal(err)
	}
	src, err := s.Routes(ctx, "de-vless")
	if err != nil {
		t.Fatal(err)
	}
	src = append(src, Route{NodeID: "fi-1", DirectPort: 2443, TunnelPort: 2083, Hosts: []Host{{Path: "tunnel", Enabled: true, Remark: "FI", Address: "203.0.113.9", Port: 443}}})
	if err := s.PutRoutes(ctx, "de-vless", src); err != nil {
		t.Fatal(err)
	}
	report := func(tunnels []wire.Tunnel) {
		t.Helper()
		hj, _ := json.Marshal(wire.Host{Tunnels: tunnels})
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`UPDATE nodes SET host_json=?, last_seen_unix=? WHERE id='fi-1'`, string(hj), now.Unix()); err != nil {
			t.Fatal(err)
		}
		if err := s.recordTunnelsTx(ctx, tx, "fi-1", tunnels, now.Unix()); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	used := wire.Tunnel{Name: "server-2053-kharej", Iface: "bp:server-2053-kharej", Peer: "203.0.113.9", Remote: "203.0.113.9", Up: true, Transport: "wssmux", PoolLive: 64, PoolTarget: 64}
	spare := wire.Tunnel{Name: "server-2098-kharej", Iface: "bp:server-2098-kharej", Peer: "203.0.113.9", Remote: "203.0.113.9", Up: true, Transport: "udp"}
	other := wire.Tunnel{Name: "old", Iface: "bp:old", Peer: "198.51.100.7", Remote: "198.51.100.7", Up: true}
	report([]wire.Tunnel{used, spare, other})
	*now = now.Add(time.Hour)
	used.Up, used.Since = false, now.Unix()
	report([]wire.Tunnel{used, spare, other})
	*now = now.Add(10 * time.Minute)
	used.Up, used.Since = true, now.Unix()
	report([]wire.Tunnel{used, spare, other})

	page, err := s.TunnelsPage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || page[0].Peer != "198.51.100.7" || page[1].Peer != "203.0.113.9" {
		t.Fatalf("groups %+v", page)
	}
	g := page[1]
	if len(g.Tunnels) != 2 || g.Tunnels[0].Name != "server-2053-kharej" {
		t.Fatalf("the tunnel in use comes first: %+v", g.Tunnels)
	}
	a := g.Tunnels[0]
	if len(a.Uses) != 1 || a.Uses[0].Inbound != "de-vless" || a.Uses[0].To != 2083 || a.Uses[0].Port != 443 {
		t.Fatalf("uses %+v", a.Uses)
	}
	if !a.Up || a.Flaps24 != 1 || len(a.Timeline) != 48 || a.Timeline[47] != 2 || a.Timeline[46] != 1 || a.PoolLive != 64 || a.Transport != "wssmux" {
		t.Fatalf("tunnel %+v", a)
	}
	if len(g.Tunnels[1].Uses) != 0 {
		t.Fatal("a UDP tunnel does not carry a TCP inbound", g.Tunnels[1].Uses)
	}
	if !a.NodeOnline || a.NodeName != "Finland" {
		t.Fatalf("node %+v", a)
	}
}
