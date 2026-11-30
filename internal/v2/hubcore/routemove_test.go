package hubcore

import (
	"context"
	"testing"
)

func TestMoveRoute(t *testing.T) {
	s, _ := newStore(t)
	seed(t, s)
	ctx := context.Background()
	if _, err := s.CreateNode(ctx, "fi-1", "Finland"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutInbound(ctx, "tls", "fi-1", []byte(`{"protocol":"vless","port":8443,"settings":{}}`), true); err != nil {
		t.Fatal(err)
	}
	// A second node on de-vless, so it is not left empty.
	src, err := s.Routes(ctx, "de-vless")
	if err != nil || len(src) == 0 {
		t.Fatal(src, err)
	}
	src = append(src, Route{NodeID: "fi-1", DirectPort: 2443, TunnelPort: 443, Hosts: []Host{{Path: "tunnel", Enabled: true, Address: "203.0.113.9", Port: 443}}})
	if err := s.PutRoutes(ctx, "de-vless", src); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoutes(ctx, "tls", []Route{{NodeID: "de-1", DirectPort: 9443, Hosts: []Host{{Path: "direct", Enabled: true, Address: "198.51.100.1", Port: 9443}}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveRoute(ctx, "de-vless", "tls", "fi-1"); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Routes(ctx, "de-vless")
	for _, r := range after {
		if r.NodeID == "fi-1" {
			t.Fatal("fi-1 left de-vless")
		}
	}
	got, _ := s.Routes(ctx, "tls")
	found := false
	for _, r := range got {
		if r.NodeID == "fi-1" && r.TunnelPort == 443 && r.DirectPort == 2443 && len(r.Hosts) == 1 && r.Hosts[0].Address == "203.0.113.9" {
			found = true
		}
	}
	if !found {
		t.Fatalf("fi-1 joins tls with its ports and hosts: %+v", got)
	}
	if err := s.MoveRoute(ctx, "de-vless", "tls", "fi-1"); err == nil {
		t.Fatal("not on de-vless any more")
	}
	if err := s.MoveRoute(ctx, "tls", "tls", "fi-1"); err == nil {
		t.Fatal("same inbound")
	}
	if err := s.MoveRoute(ctx, "de-vless", "tls", "nowhere"); err == nil {
		t.Fatal("unknown node")
	}
}
