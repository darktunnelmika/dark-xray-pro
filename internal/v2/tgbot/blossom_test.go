package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// The "blossom" theme: hearts and flowers in the menu, the same actions.
func TestBlossomTheme(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "milo", Name: "Milo", Enabled: true})
	_ = s.PutRepBrand(ctx, "milo", hubcore.RepBrand{Title: "Milo VPN"})
	_ = s.SetSetting(ctx, "theme:milo", "blossom")
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{}, SubBase: "https://sub.example", Logf: t.Logf, Seller: "milo"}
	b.Handle(ctx, msg(buyerID, "/start"))
	m := find(t, api.take(), buyerID, "🌸 <b>Milo VPN</b> 🌸")
	if !hasButton(m.kb, "💖 خرید اشتراک") || hasButton(m.kb, "🛍 خرید اشتراک") {
		t.Fatalf("menu buttons: %+v", m.kb)
	}
	for _, r := range b.customerKeys(ctx, buyerID) {
		for _, k := range r {
			if strings.HasPrefix(k.Text, "🛍") || keyboardAction(k.Text) == "" {
				t.Fatalf("bottom key %q", k.Text)
			}
		}
	}
	if keyboardAction("💖 خرید اشتراک") != "shop" || keyboardAction("🌸 سرویس‌های من") != "mine" {
		t.Fatal("the themed keys still act")
	}
	if bar := b.leftBarFor(ctx, 0.5); !strings.Contains(bar, "🩷") || strings.Contains(bar, "🟩") {
		t.Fatalf("bar %q", bar)
	}
	// Another theme keeps the usual look.
	_ = s.SetSetting(ctx, "theme:milo", "rose")
	b.Handle(ctx, msg(buyerID, "/start"))
	if m := find(t, api.take(), buyerID, "Milo VPN"); !hasButton(m.kb, "🛍 خرید اشتراک") {
		t.Fatalf("plain menu: %+v", m.kb)
	}
}
