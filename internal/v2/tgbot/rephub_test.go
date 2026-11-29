package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// In the main bot a panel shows only its volume, buying more and its own
// bot; with no bot of its own yet, the way to make one and the Mini App.
func TestMainBotShowsOnlyThePanelCard(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "hubrep", Name: "Hub Rep", Enabled: true})
	_ = s.AdjustCredit(ctx, "o", "hubrep", 120<<30, 0, "")
	const chat = int64(4100)
	_ = s.SetTgRepOwners(ctx, "hubrep", []int64{chat})
	_ = s.PutCard(ctx, hubcore.CardInfo{Number: "6037000011112222", Holder: "Owner"})
	if err := s.PutRepSale(ctx, hubcore.RepSale{Enabled: true, WholesaleTB: 1_024_000, Packages: []hubcore.RepPackage{{ID: "p1", Name: "100", GB: 100, Price: 300000}}}); err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{}, SubBase: "https://sub.example", Logf: t.Logf}
	defer hubcore.SetRepBotStatus("hubrep", false, "", "")

	// No bot of its own yet.
	b.Handle(ctx, cb(chat, "R:home"))
	m := find(t, api.take(), chat, "حجم باقی‌مانده")
	if !hasButton(m.kb, "ساخت ربات من") || !hasButton(m.kb, "پنل مدیریت") || !hasButton(m.kb, "خرید حجم") || hasButton(m.kb, "ساخت کاربر") || hasButton(m.kb, "محصولات") {
		t.Fatalf("card without a bot: %+v", m.kb)
	}
	// Its bot runs: the card links there and nothing else is run here.
	hubcore.SetRepBotStatus("hubrep", true, "hubrep_bot", "")
	b.Handle(ctx, cb(chat, "R:home"))
	m = find(t, api.take(), chat, "@hubrep_bot")
	link := false
	for _, r := range m.kb.Rows {
		for _, x := range r {
			link = link || x.URL == "https://t.me/hubrep_bot"
		}
	}
	if !link || !hasButton(m.kb, "خرید حجم") || hasButton(m.kb, "ساخت ربات من") || hasButton(m.kb, "پنل مدیریت") {
		t.Fatalf("card with a bot: %+v", m.kb)
	}
	b.Handle(ctx, cb(chat, "R:cl"))
	if m := find(t, api.take(), chat, "حجم باقی‌مانده"); m.text == "" {
		t.Fatal("users list in the main bot")
	}
	b.Handle(ctx, cb(chat, "S:h"))
	for _, x := range api.take() {
		if strings.Contains(x.text, "محصولات فروشگاه") {
			t.Fatal("products in the main bot")
		}
	}
	// Buying volume works from the card.
	b.Handle(ctx, cb(chat, "P:tp:hubrep"))
	find(t, api.take(), chat, "شارژ پنل نمایندگی")

	// Its own bot still runs everything.
	rapi := &fakeAPI{}
	rb := &Bot{Store: s, API: rapi, Owners: map[int64]bool{}, SubBase: "https://sub.example", Logf: t.Logf, Seller: "hubrep"}
	rb.Handle(ctx, cb(chat, "R:home"))
	if m := find(t, rapi.take(), chat, "Hub Rep"); !hasButton(m.kb, "ساخت کاربر") {
		t.Fatalf("own bot dashboard: %+v", m.kb)
	}
}
