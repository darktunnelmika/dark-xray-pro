package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Every theme has a skin for the bot: the buttons keep their actions, the
// bar and the title change, and each skin's banner is there.
func TestBotSkins(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "moon", Name: "Moon", Enabled: true})
	_ = s.PutRepBrand(ctx, "moon", hubcore.RepBrand{Title: "Moon Vpn"})
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{}, SubBase: "https://sub.example", Logf: t.Logf, Seller: "moon"}
	for name, k := range skins {
		if k.banner != "" && len(k.bannerJPG()) < 1000 {
			t.Fatalf("skin %q: banner %q missing", name, k.banner)
		}
		_ = s.SetSetting(ctx, "theme:moon", name)
		for _, r := range b.customerKeys(ctx, buyerID) {
			for _, key := range r {
				if keyboardAction(key.Text) == "" {
					t.Fatalf("skin %q: bottom key %q lost its action", name, key.Text)
				}
			}
		}
	}
	_ = s.SetSetting(ctx, "theme:moon", "cyber")
	b.Handle(ctx, msg(buyerID, "/start"))
	m := find(t, api.take(), buyerID, "🟣 <b>Moon Vpn</b> 🟣")
	if !hasButton(m.kb, "🚀 خرید اشتراک") {
		t.Fatalf("cyber buttons: %+v", m.kb)
	}
	if bar := b.leftBarFor(ctx, 0.5); !strings.Contains(bar, "🟪") || !strings.Contains(bar, "⬛") {
		t.Fatalf("cyber bar %q", bar)
	}
	// Any screen's divider is the skin's.
	b.send(ctx, buyerID, "👛 <b>کیف پول</b>\n"+line+"\nموجودی", nil)
	if m := find(t, api.take(), buyerID, "کیف پول"); !strings.Contains(m.text, "━━━━") || strings.Contains(m.text, line) {
		t.Fatalf("cyber divider: %q", m.text)
	}
	_ = s.SetSetting(ctx, "theme:moon", "minimal")
	b.Handle(ctx, msg(buyerID, "/start"))
	m = find(t, api.take(), buyerID, "<b>Moon Vpn</b>")
	if !hasButton(m.kb, "خرید اشتراک") || hasButton(m.kb, "🛍") {
		t.Fatalf("minimal buttons: %+v", m.kb)
	}
	// The layout of the menu is the store's choice; an unknown one is refused.
	if _, err := s.PutAppLook(ctx, "moon", hubcore.AppLook{BotLayout: "compact"}); err != nil {
		t.Fatal(err)
	}
	if s.AppLookFor(ctx, "moon").BotLayout != "compact" {
		t.Fatal("layout not kept")
	}
	if _, err := s.PutAppLook(ctx, "moon", hubcore.AppLook{BotLayout: "zigzag"}); err == nil {
		t.Fatal("unknown layout saved")
	}
}
