package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A special reseller makes a panel by hand in its own bot (a package, then a
// volume of its choice), sees its panels and charges one; each step that
// costs money is confirmed first.
func TestSpecialResellerMakesPanelsInItsBot(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	if err := s.PutRepSale(ctx, hubcore.RepSale{Packages: []hubcore.RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}, MaxClients: 50}}, WholesaleTB: 1_024_000}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutRep(ctx, hubcore.Rep{ID: "sara", Name: "Sara", Enabled: true})
	const aliChat, saraChat, cust = int64(7001), int64(7002), int64(7100)
	_ = s.SetTgRepOwners(ctx, "ali", []int64{aliChat})
	_ = s.SetTgRepOwners(ctx, "sara", []int64{saraChat})
	api := &fakeAPI{}
	rb := &Bot{Store: s, API: api, Owners: map[int64]bool{}, Seller: "ali", SubBase: "https://panel.example/", Logf: t.Logf}

	// Not a special reseller yet: no buttons, and the flow is closed.
	rb.Handle(ctx, msg(aliChat, "/start"))
	for _, m := range api.take() {
		if hasButton(m.kb, "ساخت نماینده") {
			t.Fatal("not before the owner allows the panel sale")
		}
	}
	rb.Handle(ctx, cb(aliChat, "P:mk"))
	find(t, api.take(), aliChat, "فقط برای نمایندهٔ ویژه")

	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	_, _, _ = s.RepWalletAdjust(ctx, "owner", "ali", 1_400_000, "")
	rb.Handle(ctx, msg(aliChat, "/start"))
	var home sent
	for _, m := range api.take() {
		if hasButton(m.kb, "ساخت نماینده") && hasButton(m.kb, "نماینده‌های من") {
			home = m
		}
	}
	if home.kb == nil {
		t.Fatal("the dashboard has the two buttons")
	}
	// A customer of the bot, and another reseller, cannot use them.
	for _, c := range []int64{cust, saraChat} {
		rb.Handle(ctx, cb(c, "P:mk"))
		for _, m := range api.take() {
			if strings.Contains(m.text, "کیف پول شما") {
				t.Fatal("only the bot's own special reseller", c)
			}
		}
	}

	// A ready package: the wholesale price on the button, a username, a
	// confirmation with the price, then the panel.
	rb.Handle(ctx, cb(aliChat, "P:mk"))
	if m := find(t, api.take(), aliChat, "ساخت نماینده"); !hasButton(m.kb, "۱٬۰۲۴٬۰۰۰") || !hasButton(m.kb, "حجم دلخواه") {
		t.Fatalf("the package at the wholesale price, and a custom volume: %+v", m.kb)
	}
	rb.Handle(ctx, cb(aliChat, "P:mp:tb"))
	find(t, api.take(), aliChat, "نام کاربری")
	rb.Handle(ctx, msg(aliChat, "Bad Name"))
	find(t, api.take(), aliChat, "دوباره بفرستید")
	rb.Handle(ctx, msg(aliChat, "shop-one"))
	c := find(t, api.take(), aliChat, "تأیید ساخت نماینده")
	if !strings.Contains(c.text, "۱٬۰۲۴٬۰۰۰") || !hasButton(c.kb, "تأیید و انجام") {
		t.Fatalf("the confirmation names the price: %s", c.text)
	}
	if !s.RepNameFree(ctx, "shop-one") || s.RepWallet(ctx, "ali") != 1_400_000 {
		t.Fatal("nothing is made before the confirmation")
	}
	rb.Handle(ctx, cb(aliChat, "P:mgo"))
	done := find(t, api.take(), aliChat, "نماینده ساخته شد")
	if !strings.Contains(done.text, "shop-one") || !strings.Contains(done.text, "https://panel.example") || !strings.Contains(done.text, "start=rep_") {
		t.Fatalf("the panel's address, username and Telegram link: %s", done.text)
	}
	if s.RepWallet(ctx, "ali") != 376_000 || s.RepCredit(ctx, "shop-one") != 1024<<30 || s.SellerOfPanel(ctx, "shop-one") != "ali" {
		t.Fatal("made, and paid from the wallet", s.RepWallet(ctx, "ali"))
	}
	// A second tap on the same confirmation does nothing.
	rb.Handle(ctx, cb(aliChat, "P:mgo"))
	find(t, api.take(), aliChat, "دیگر معتبر نیست")
	if s.RepWallet(ctx, "ali") != 376_000 {
		t.Fatal("a second tap pays nothing")
	}

	// Its panels, and a charge with a volume of its choice.
	rb.Handle(ctx, cb(aliChat, "P:ml"))
	if m := find(t, api.take(), aliChat, "نماینده‌های من"); !strings.Contains(m.text, "shop-one") || !hasButton(m.kb, "شارژ shop-one") {
		t.Fatalf("the list with a charge button: %s", m.text)
	}
	rb.Handle(ctx, cb(aliChat, "P:mtc:shop-one"))
	find(t, api.take(), aliChat, "دست‌کم")
	rb.Handle(ctx, msg(aliChat, "50"))
	find(t, api.take(), aliChat, "دوباره بفرستید")
	rb.Handle(ctx, msg(aliChat, "۲۰۰"))
	if m := find(t, api.take(), aliChat, "تأیید شارژ پنل"); !strings.Contains(m.text, "۲۰۰٬۰۰۰") {
		t.Fatalf("200 GB at the wholesale price: %s", m.text)
	}
	rb.Handle(ctx, cb(aliChat, "P:mgo"))
	find(t, api.take(), aliChat, "پنل شارژ شد")
	if s.RepWallet(ctx, "ali") != 176_000 || s.RepCredit(ctx, "shop-one") != (1024+200)<<30 {
		t.Fatal("charged", s.RepWallet(ctx, "ali"), s.RepCredit(ctx, "shop-one"))
	}

	// The wallet does not cover the next one: refused, with the way to the wallet.
	rb.Handle(ctx, cb(aliChat, "P:mp:tb"))
	api.take()
	rb.Handle(ctx, msg(aliChat, "shop-two"))
	if m := find(t, api.take(), aliChat, "تأیید ساخت نماینده"); !strings.Contains(m.text, "کافی نیست") {
		t.Fatalf("the confirmation warns about the wallet: %s", m.text)
	}
	rb.Handle(ctx, cb(aliChat, "P:mgo"))
	if m := find(t, api.take(), aliChat, "کافی نیست"); !hasButton(m.kb, "کیف پول") {
		t.Fatal("no funds: points to the wallet")
	}
	if !s.RepNameFree(ctx, "shop-two") {
		t.Fatal("a refused make leaves no panel")
	}
	// Another reseller's panel is not its to charge.
	_ = s.PutRep(ctx, hubcore.Rep{ID: "other", Name: "Other", Enabled: true})
	rb.Handle(ctx, cb(aliChat, "P:mtp:other:tb"))
	for _, m := range api.take() {
		if strings.Contains(m.text, "تأیید شارژ پنل") {
			t.Fatal("a panel it did not sell")
		}
	}
}
