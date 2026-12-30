package hubcore

import (
	"context"
	"strings"
	"testing"
)

func TestDeletedInboundLeavesLists(t *testing.T) {
	s, _ := newStore(t)
	seed(t, s)
	ctx := context.Background()
	if _, err := s.CreateNode(ctx, "fi-1", "Finland"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutInbound(ctx, "fi-vless", "fi-1", []byte(strings.Replace(vlessTemplate, "18580", "9100", 1)), true); err != nil {
		t.Fatal(err)
	}
	for _, tn := range []Tenant{
		{ID: "shop", Name: "Shop", Enabled: true, Inbounds: []string{"fi-vless", "de-vless"}},
		{ID: "only", Name: "Only", Enabled: true, Inbounds: []string{"fi-vless"}},
	} {
		if err := s.PutTenant(ctx, tn); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSetting(ctx, "trial_policy:x", `{"enabled":true,"gb":1,"inbounds":["fi-vless","de-vless"],"big":2684354560000}`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode(ctx, "fi-1"); err != nil {
		t.Fatal(err)
	}
	shop, _ := s.TenantByID(ctx, "shop")
	if len(shop.Inbounds) != 1 || shop.Inbounds[0] != "de-vless" {
		t.Fatalf("shop kept the gone inbound: %v", shop.Inbounds)
	}
	// Emptying a list would widen it to every inbound: it stays as it was.
	if only, _ := s.TenantByID(ctx, "only"); len(only.Inbounds) != 1 {
		t.Fatalf("emptied list: %v", only.Inbounds)
	}
	tp := s.Setting(ctx, "trial_policy:x")
	if strings.Contains(tp, "fi-vless") || !strings.Contains(tp, `"big":2684354560000`) || !strings.Contains(tp, "de-vless") {
		t.Fatalf("trial policy: %s", tp)
	}
	// A shop can create clients again with its defaults.
	if err := s.PutClient(ctx, Client{Email: "c1", Enabled: true, VolumeBytes: 1, Inbounds: shop.Inbounds}); err != nil {
		t.Fatal(err)
	}
}
