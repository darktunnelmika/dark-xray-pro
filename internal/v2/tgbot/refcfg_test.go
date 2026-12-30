package tgbot

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

func TestResellerReferralInItsOwnBot(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.AdjustCredit(ctx, "o", "ali", 10<<30, 0, "")
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, SubBase: "https://x", Logf: t.Logf, Seller: "ali"}
	const repChat, inviter, friend = int64(3000), int64(5151), int64(6161)
	code, _ := s.NewTgLinkCode(ctx, "ali")
	b.Handle(ctx, msg(repChat, "/start rep_"+code))
	if m := find(t, api.take(), repChat, "اعتبار"); !hasButton(m.kb, "دعوت دوستان") {
		t.Fatal("the reseller's home in its own bot must lead to its invitations")
	}
	b.Handle(ctx, cb(repChat, "R:ref:pct"))
	api.take()
	b.Handle(ctx, msg(repChat, "15"))
	find(t, api.take(), repChat, "۱۵٪")
	b.Handle(ctx, cb(repChat, "R:ref:on"))
	find(t, api.take(), repChat, "🟢 روشن")
	if s.ReferralPolicy(ctx).Enabled {
		t.Fatal("the owner's invitations stay off")
	}
	// A customer gets their link in the reseller's bot, a friend comes with it.
	b.Handle(ctx, cb(inviter, "invite"))
	m := find(t, api.take(), inviter, "۱۵٪")
	sum, _ := s.ReferralSummaryFor(ctx, "ali", inviter)
	if sum.Code == "" || !contains(m.text, "ref_"+sum.Code) {
		t.Fatalf("no invite link: %q", m.text)
	}
	b.Handle(ctx, msg(friend, "/start ref_"+sum.Code))
	find(t, api.take(), inviter, "لینک دعوت شما")
	if got, _ := s.ReferralSummaryFor(ctx, "ali", inviter); got.Invited != 1 {
		t.Fatalf("invited %d", got.Invited)
	}
}
