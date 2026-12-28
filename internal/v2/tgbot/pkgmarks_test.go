package tgbot

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// The owner's small packages: marked in its bot as its own and as for
// charging only. The main bot then opens new panels with the large ones and
// charges with all; a special reseller's bot has neither the small ones to
// open a panel nor to charge one.
func TestSmallPackagesForCharging(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutCard(ctx, hubcore.CardInfo{Number: "6037000011112222", Holder: "Owner"})
	if err := s.PutRepSale(ctx, hubcore.RepSale{Packages: []hubcore.RepPackage{
		{ID: "tb", GB: 1024, Price: 1_600_000, CanDelete: true, RefundUnused: true},
		{ID: "small", GB: 100, Price: 156_000, CanDelete: true, RefundUnused: true},
	}, WholesaleTB: 1_300_000, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	const aliChat, cust, aliCust = int64(7001), int64(7100), int64(7200)
	_ = s.SetTgRepOwners(ctx, "ali", []int64{aliChat})
	_ = s.PutCardFor(ctx, "ali", hubcore.CardInfo{Number: "6037000033334444", Holder: "Ali"})
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	api, aliAPI := &fakeAPI{}, &fakeAPI{}
	mb := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://panel.example", Logf: t.Logf}
	rb := &Bot{Store: s, API: aliAPI, Owners: map[int64]bool{}, Seller: "ali", SubBase: "https://panel.example", Logf: t.Logf}

	// Unmarked, both bots sell both.
	rb.Handle(ctx, cb(aliCust, "P:buy"))
	if m := find(t, aliAPI.take(), aliCust, "خرید پنل نمایندگی"); !hasButton(m.kb, "۱۰۰ گیگ") {
		t.Fatal("an unmarked package is in the reseller's shop")
	}

	// The owner marks the small one in its bot.
	mb.Handle(ctx, cb(ownerID, "P:cfg:e:small"))
	if m := find(t, api.take(), ownerID, "بستهٔ ۱۰۰ گیگ"); !hasButton(m.kb, "ربات خودم و نماینده‌های ویژه") || !hasButton(m.kb, "خرید پنل تازه و شارژ") {
		t.Fatalf("a package starts unmarked: %+v", m.kb)
	}
	mb.Handle(ctx, cb(ownerID, "P:cfg:oo:small"))
	if m := find(t, api.take(), ownerID, "بستهٔ ۱۰۰ گیگ"); !hasButton(m.kb, "فروش: فقط ربات خودم") {
		t.Fatal("marked as the owner's own")
	}
	mb.Handle(ctx, cb(ownerID, "P:cfg:to:small"))
	if m := find(t, api.take(), ownerID, "بستهٔ ۱۰۰ گیگ"); !hasButton(m.kb, "کاربرد: فقط شارژ پنل") {
		t.Fatal("marked as for charging only")
	}
	if !s.OwnerOnlyPackages(ctx)["small"] || !s.TopupOnlyPackages(ctx)["small"] {
		t.Fatal("the marks are kept")
	}
	if got := s.RepSale(ctx).Packages; len(got) != 2 || got[1].Price != 156_000 {
		t.Fatalf("a mark changes nothing of the packages: %+v", got)
	}
	mb.Handle(ctx, cb(ownerID, "P:cfg"))
	find(t, api.take(), ownerID, "فقط ربات خودم، فقط شارژ")
	// A customer cannot set a mark.
	mb.Handle(ctx, cb(cust, "P:cfg:oo:small"))
	api.take()
	if !s.OwnerOnlyPackages(ctx)["small"] {
		t.Fatal("a customer must not change a package")
	}

	// The main bot: a new panel with the large one only, and it says that
	// charging later takes less.
	mb.Handle(ctx, cb(cust, "P:buy"))
	m := find(t, api.take(), cust, "خرید پنل نمایندگی")
	if !hasButton(m.kb, "۱ ترابایت") || hasButton(m.kb, "۱۰۰ گیگ") {
		t.Fatalf("packages for a new panel: %+v", m.kb)
	}
	find(t, []sent{m}, cust, "بسته‌های کوچک‌تر")
	// An old button for it does not get as far as a username.
	mb.Handle(ctx, cb(cust, "P:pk:small"))
	find(t, api.take(), cust, "فقط برای شارژ پنل")
	mb.Handle(ctx, cb(cust, "P:pk:tb"))
	api.take()
	mb.Handle(ctx, msg(cust, "shop-one"))
	find(t, api.take(), cust, "6037")
	mb.Handle(ctx, photoMsg(cust))
	api.take()
	mb.Handle(ctx, cb(ownerID, "P:ok:1"))
	api.take()
	if s.RepCredit(ctx, "shop-one") != 1024<<30 {
		t.Fatal("the panel was not made")
	}
	// Charging it: every package, the small one too.
	mb.Handle(ctx, cb(cust, "P:tp:shop-one"))
	if m := find(t, api.take(), cust, "اعتبار فعلی"); !hasButton(m.kb, "۱ ترابایت") || !hasButton(m.kb, "۱۰۰ گیگ") {
		t.Fatalf("packages to charge with: %+v", m.kb)
	}
	mb.Handle(ctx, cb(cust, "P:tk:shop-one:small"))
	find(t, api.take(), cust, "شارژ پنل نمایندگی #۲")
	mb.Handle(ctx, photoMsg(cust))
	api.take()
	mb.Handle(ctx, cb(ownerID, "P:ok:2"))
	api.take()
	if s.RepCredit(ctx, "shop-one") != (1024+100)<<30 {
		t.Fatal("the small package did not charge the panel")
	}

	// The reseller's bot: not to open a panel with, not to charge one with.
	rb.Handle(ctx, cb(aliCust, "P:buy"))
	m = find(t, aliAPI.take(), aliCust, "خرید پنل نمایندگی")
	if !hasButton(m.kb, "۱ ترابایت") || hasButton(m.kb, "۱۰۰ گیگ") {
		t.Fatalf("the reseller's packages: %+v", m.kb)
	}
	rb.Handle(ctx, cb(aliCust, "P:pk:tb"))
	aliAPI.take()
	rb.Handle(ctx, msg(aliCust, "ali-shop"))
	find(t, aliAPI.take(), aliCust, "6037")
	rb.Handle(ctx, photoMsg(aliCust))
	aliAPI.take()
	_, _, _ = s.RepWalletAdjust(ctx, "o", "ali", 5_000_000, "test")
	rb.Handle(ctx, cb(aliChat, "P:ok:3"))
	aliAPI.take()
	if s.RepCredit(ctx, "ali-shop") != 1024<<30 {
		t.Fatal("the reseller's panel was not made")
	}
	rb.Handle(ctx, cb(aliCust, "P:tp:ali-shop"))
	if m := find(t, aliAPI.take(), aliCust, "اعتبار فعلی"); !hasButton(m.kb, "۱ ترابایت") || hasButton(m.kb, "۱۰۰ گیگ") {
		t.Fatalf("the reseller's packages to charge with: %+v", m.kb)
	}
	rb.Handle(ctx, cb(aliCust, "P:tk:ali-shop:small"))
	aliAPI.take()
	if o, err := s.RepOrderByID(ctx, 4); err == nil {
		t.Fatalf("the owner's own package was ordered in a reseller's bot: %+v", o)
	}
}
