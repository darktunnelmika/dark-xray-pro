package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A credit reseller sees its debt in the main bot, pays by card with a
// receipt, and the owner's approval records it; a cash reseller sees none
// of it.
func TestCreditResellerPaysDebtInBot(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	const chat, owner = int64(5100), int64(1)
	_ = s.PutRep(ctx, hubcore.Rep{ID: "credy", Name: "Credy", Enabled: true})
	_ = s.SetTgRepOwners(ctx, "credy", []int64{chat})
	_ = s.PutCard(ctx, hubcore.CardInfo{Number: "6037000011112222", Holder: "Owner"})
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{owner: true}, SubBase: "https://sub.example", Logf: t.Logf}

	b.Handle(ctx, cb(chat, "R:home"))
	if m := find(t, api.take(), chat, "حجم باقی‌مانده"); hasButton(m.kb, "حساب من") || strings.Contains(m.text, "بدهی") {
		t.Fatalf("a cash reseller sees an account: %s", m.text)
	}
	if err := s.SetRepFinMode(ctx, "credy", "credit"); err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(time.FixedZone("Asia/Tehran", 12600)).Format("2006-01-02")
	if err := s.PutRepPrice(ctx, "credy", today, 700_000); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertSellerUsageForTest(ctx, "credy", today, 2000<<30); err != nil {
		t.Fatal(err)
	}
	b.Handle(ctx, cb(chat, "R:home"))
	m := find(t, api.take(), chat, "بدهی شما به دارک")
	if !hasButton(m.kb, "حساب من") || !strings.Contains(m.text, "۱٬۴۰۰٬۰۰۰") {
		t.Fatalf("card: %s %+v", m.text, m.kb)
	}
	b.Handle(ctx, cb(chat, "R:acct"))
	m = find(t, api.take(), chat, "حساب شما با دارک")
	if !hasButton(m.kb, "پرداخت کل بدهی") || !strings.Contains(m.text, "۷۰۰٬۰۰۰") {
		t.Fatalf("account: %s %+v", m.text, m.kb)
	}
	b.Handle(ctx, cb(chat, "R:dpay:ask"))
	_ = api.take()
	b.Handle(ctx, msg(chat, "1000000"))
	if m = find(t, api.take(), chat, "پرداخت بدهی"); !strings.Contains(m.text, "6037") || !strings.Contains(m.text, "۱٬۰۰۰٬۰۰۰") {
		t.Fatalf("card to pay: %s", m.text)
	}
	b.Handle(ctx, photoMsg(chat))
	out := api.take()
	find(t, out, chat, "رسید پرداخت")
	var approve string
	for _, x := range out {
		if x.chat == owner && x.photo {
			for _, r := range x.kb.Rows {
				for _, btn := range r {
					if strings.HasPrefix(btn.Data, "dok:") {
						approve = btn.Data
					}
				}
			}
		}
	}
	if approve == "" {
		t.Fatalf("the owner got no receipt to approve: %+v", out)
	}
	b.Handle(ctx, cb(chat, approve)) // not the owner: nothing
	if a, _ := s.RepAccountOf(ctx, "credy"); a.Paid != 0 {
		t.Fatal("a reseller approved its own payment")
	}
	b.Handle(ctx, cb(owner, approve))
	out = api.take()
	find(t, out, chat, "تأیید و در حساب شما ثبت شد")
	if a, _ := s.RepAccountOf(ctx, "credy"); a.Paid != 1_000_000 || a.Balance != 400_000 {
		t.Fatalf("after approval %+v", a)
	}
}
