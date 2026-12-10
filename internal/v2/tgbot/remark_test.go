package tgbot

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A reseller names its configs from its home screen: a ready name, or its own.
func TestResellerNamesItsConfigs(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutRepBrand(ctx, "ali", hubcore.RepBrand{Title: "Ali VPN", Telegram: "ali_support"})
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, SubBase: "https://x", Logf: t.Logf, Seller: "ali"}
	const repChat = int64(3000)
	code, _ := s.NewTgLinkCode(ctx, "ali")
	b.Handle(ctx, msg(repChat, "/start rep_"+code))
	if m := find(t, api.take(), repChat, "اعتبار"); !hasButton(m.kb, "اسم کانفیگ‌ها") {
		t.Fatal("the reseller's home must lead to its config names")
	}
	b.Handle(ctx, cb(repChat, "R:rmk"))
	find(t, api.take(), repChat, "Germany - All Net")
	b.Handle(ctx, cb(repChat, "R:rmk:1")) // shop + server
	find(t, api.take(), repChat, "Ali VPN | 🇩🇪 Germany - All Net")
	if br := s.RepBrand(ctx, "ali"); br.RemarkTemplate != "{title} | {path}" || br.Telegram != "ali_support" {
		t.Fatalf("saved, the rest of the brand kept: %+v", br)
	}
	b.Handle(ctx, cb(repChat, "R:rmk:c"))
	api.take()
	b.Handle(ctx, msg(repChat, "Ali 🔥"))
	find(t, api.take(), repChat, "Ali 🔥 | 🇩🇪 Germany")
	if br := s.RepBrand(ctx, "ali"); br.RemarkTemplate != "Ali 🔥" {
		t.Fatalf("own name %q", br.RemarkTemplate)
	}
	b.Handle(ctx, cb(repChat, "R:rmk:0")) // back to the server's name alone
	api.take()
	if br := s.RepBrand(ctx, "ali"); br.RemarkTemplate != "" {
		t.Fatalf("reset %q", br.RemarkTemplate)
	}
}
