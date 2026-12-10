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
	// Each server its own name.
	_, _ = s.CreateNode(ctx, "de-1", "de-1")
	if err := s.ComposeInbound(ctx, hubcore.PresetRequest{Tag: "multi", Preset: "vless-reality-tcp", SNI: "www.speedtest.net", Remark: "Dark"},
		[]hubcore.Route{{NodeID: "de-1", DirectPort: 443, Hosts: []hubcore.Host{{Path: "direct", Enabled: true, Address: "de.example.com", Port: 443, Remark: "🇩🇪 Germany 2 - All Net"}}}}); err != nil {
		t.Fatal(err)
	}
	b.Handle(ctx, cb(repChat, "R:rmk"))
	if m := find(t, api.take(), repChat, "اسم کانفیگ‌ها"); !hasButton(m.kb, "اسم هر لوکیشن") {
		t.Fatal("a way to each server's name")
	}
	b.Handle(ctx, cb(repChat, "R:rmk:l"))
	find(t, api.take(), repChat, "Germany 2 - All Net")
	b.Handle(ctx, cb(repChat, "R:rmk:L:0"))
	find(t, api.take(), repChat, "اسم تازه")
	b.Handle(ctx, msg(repChat, "🇩🇪 آلمان پرسرعت"))
	find(t, api.take(), repChat, "← <b>🇩🇪 آلمان پرسرعت</b>")
	if br := s.RepBrand(ctx, "ali"); br.Locations["🇩🇪 Germany 2 - All Net"] != "🇩🇪 آلمان پرسرعت" || br.Telegram != "ali_support" {
		t.Fatalf("saved %+v", br)
	}
	b.Handle(ctx, cb(repChat, "R:rmk:L:0"))
	api.take()
	b.Handle(ctx, msg(repChat, "-"))
	api.take()
	if br := s.RepBrand(ctx, "ali"); len(br.Locations) != 0 {
		t.Fatalf("back to the panel's name %+v", br.Locations)
	}
}
