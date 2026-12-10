package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

func TestResellerSellsPanelsInItsBot(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutCard(ctx, hubcore.CardInfo{Number: "6037000011112222", Holder: "Owner"})
	_ = s.PutRepSale(ctx, hubcore.RepSale{Packages: []hubcore.RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}}}, WholesaleTB: 1_300_000})
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	const aliChat, cust = int64(7001), int64(7100)
	_ = s.SetTgRepOwners(ctx, "ali", []int64{aliChat})
	_ = s.PutCardFor(ctx, "ali", hubcore.CardInfo{Number: "6037000033334444", Holder: "Ali"})
	api, mainAPI := &fakeAPI{}, &fakeAPI{}
	rb := &Bot{Store: s, API: api, Owners: map[int64]bool{}, Seller: "ali", SubBase: "https://panel.example", Logf: t.Logf}
	mb := &Bot{Store: s, API: mainAPI, Owners: map[int64]bool{ownerID: true}, SubBase: "https://panel.example", Logf: t.Logf}

	rb.Handle(ctx, msg(cust, "/start"))
	for _, m := range api.take() {
		if hasButton(m.kb, "پنل نمایندگی") {
			t.Fatal("not before the owner allows it")
		}
	}
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	rb.Handle(ctx, cb(cust, "P:buy"))
	if m := find(t, api.take(), cust, "خرید پنل نمایندگی"); !hasButton(m.kb, "۲٬۵۰۰٬۰۰۰") {
		t.Fatal("the package at the reseller's price")
	}
	rb.Handle(ctx, cb(cust, "P:pk:tb"))
	api.take()
	rb.Handle(ctx, msg(cust, "shop-one"))
	find(t, api.take(), cust, "6037")
	rb.Handle(ctx, photoMsg(cust))
	out := api.take()
	find(t, out, cust, "دریافت شد")
	rc := find(t, out, aliChat, "سود")
	if !rc.photo || !hasButton(rc.kb, "تأیید") {
		t.Fatal("the reseller approves its own receipt")
	}
	// The main bot does not approve a reseller's panel order.
	mb.Handle(ctx, cb(ownerID, "P:ok:1"))
	mainAPI.take()
	rb.Handle(ctx, cb(aliChat, "P:ok:1"))
	if m := find(t, api.take(), aliChat, "کافی نیست"); !hasButton(m.kb, "کیف پول") {
		t.Fatal("no funds: points to the wallet")
	}
	// The reseller charges its wallet in the main bot; the owner approves.
	mb.Handle(ctx, cb(aliChat, "P:wt"))
	mainAPI.take()
	mb.Handle(ctx, msg(aliChat, "1,500,000"))
	find(t, mainAPI.take(), aliChat, "6037-0000-1111-2222")
	mb.Handle(ctx, photoMsg(aliChat))
	find(t, mainAPI.take(), ownerID, "کیف پول نماینده")
	mb.Handle(ctx, cb(ownerID, "P:ok:2"))
	find(t, mainAPI.take(), aliChat, "۱٬۵۰۰٬۰۰۰")
	rb.Handle(ctx, cb(aliChat, "P:ok:1"))
	out = api.take()
	find(t, out, aliChat, "از کیف پول شما کم شد")
	find(t, out, cust, "shop-one")
	if s.RepWallet(ctx, "ali") != 200_000 || s.SellerOfPanel(ctx, "shop-one") != "ali" || s.IsSubSeller(ctx, "shop-one") {
		t.Fatal("paid from the wallet, the panel is ali's")
	}
	// The wallet card in the reseller's bot links to the main bot.
	rb.Handle(ctx, cb(aliChat, "P:w"))
	find(t, api.take(), aliChat, "۲۰۰٬۰۰۰")
}

func TestResellerCanAlwaysSwitchBack(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	const aliChat = int64(7001)
	_ = s.SetTgRepOwners(ctx, "ali", []int64{aliChat})
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{}, Seller: "ali", Logf: t.Logf}
	b.Handle(ctx, cb(aliChat, "R:cust"))
	api.take()
	// In customer mode the menu itself offers the way back.
	b.Handle(ctx, msg(aliChat, "/start"))
	if m := find(t, api.take(), aliChat, "سلام"); !hasButton(m.kb, "حالت نماینده") {
		t.Fatal("customer mode needs a way back to reseller mode")
	}
	b.Handle(ctx, cb(aliChat, "R:mode"))
	find(t, api.take(), aliChat, "Ali")
}

// One account that owns the main bot and also a reseller panel: the main
// bot is the owner's console, the panel lives in its own bot.
func TestOwnerWhoAlsoRunsAPanel(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "milo", Name: "Milo Shop", Enabled: true})
	const both = int64(7002)
	_ = s.SetTgRepOwners(ctx, "milo", []int64{both})
	api, rapi := &fakeAPI{}, &fakeAPI{}
	mb := &Bot{Store: s, API: api, Owners: map[int64]bool{both: true}, Logf: t.Logf}
	rb := &Bot{Store: s, API: rapi, Owners: map[int64]bool{}, Seller: "milo", Logf: t.Logf}
	for _, text := range []string{"/start", "📊 پنل مدیریت", "📊 داشبورد", "/admin"} {
		mb.Handle(ctx, msg(both, text))
		for _, m := range api.take() {
			if strings.Contains(m.text, "Milo Shop") || hasButton(m.kb, "ساخت کاربر") {
				t.Fatalf("%q in the main bot opened the reseller screen: %q", text, m.text)
			}
		}
	}
	mb.Handle(ctx, msg(both, "👁 نمای مشتری"))
	for _, m := range api.take() {
		if hasButton(m.kb, "حالت نماینده") {
			t.Fatal("the owner's customer view offers no reseller mode in the main bot")
		}
	}
	// In the panel's own bot the same account is the reseller.
	rb.Handle(ctx, msg(both, "/start"))
	find(t, rapi.take(), both, "Milo Shop")
}
