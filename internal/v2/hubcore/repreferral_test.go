package hubcore

import (
	"context"
	"testing"
)

func TestRepReferralIsTheResellersOwn(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	const inviter, friend = int64(100), int64(200)
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.AdjustCredit(ctx, "owner", "ali", 100<<30, 0, "")
	rep := Principal{User: "ali", Role: "rep", RepID: "ali"}
	if err := s.PutProduct(ctx, rep, Product{ID: "r20", Name: "20", Plan: "volume", GB: 20, Days: 30, Price: 90000, Status: "published"}); err != nil {
		t.Fatal(err)
	}
	buy := func(chat int64) (int64, string) {
		t.Helper()
		id, err := s.CreateOrder(ctx, rep, "r20", TgBuyer(chat), "", "")
		if err != nil {
			t.Fatal(err)
		}
		email, err := s.FulfillOrder(ctx, rep, id)
		if err != nil {
			t.Fatal(err)
		}
		return id, email
	}
	// The inviter is already a customer of the reseller's bot.
	_, inviterSvc := buy(inviter)

	if s.ReferralOn(ctx, "ali") {
		t.Fatal("off until the reseller turns it on")
	}
	if err := s.PutRepReferralPolicy(ctx, "ali", RepReferralPolicy{Enabled: true, Percent: 10, InviteePercent: 20, BonusGB: 5}); err != nil {
		t.Fatal(err)
	}
	if !s.ReferralOn(ctx, "ali") || s.ReferralOn(ctx, "") {
		t.Fatal("the reseller's switch is its own")
	}
	code, err := s.RefCode(ctx, inviter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttributeReferralFor(ctx, "ali", inviter, code); err == nil {
		t.Fatal("nobody invites themselves")
	}
	if r, err := s.AttributeReferralFor(ctx, "ali", friend, code); err != nil || r != inviter {
		t.Fatalf("attribute %d %v", r, err)
	}
	if s.invited(ctx, friend) != 0 {
		t.Fatal("an invitation in a reseller's bot is not one in the owner's")
	}
	if g := s.InviteGiftFor(ctx, "ali", friend); g != 20 {
		t.Fatalf("gift %d", g)
	}
	var reward [3]int64
	var bonus struct {
		chat, bytes int64
		email       string
	}
	SetReferralNotices("ali", func(r, stars, toman int64) { reward = [3]int64{r, stars, toman} }, func(c, b int64, e string) { bonus.chat, bonus.bytes, bonus.email = c, b, e })
	defer SetReferralNotices("ali", nil, nil)
	credit := s.RepCredit(ctx, "ali")

	id, _ := buy(friend)
	var amount, discount int64
	_ = s.db.QueryRow(`SELECT amount, discount FROM orders WHERE id=?`, id).Scan(&amount, &discount)
	if amount != 72000 || discount != 18000 {
		t.Fatalf("the friend's discount: paid %d, off %d", amount, discount)
	}
	if reward != [3]int64{inviter, 0, 7200} || s.TomanBalance(ctx, "ali", inviter) != 7200 || s.TomanBalance(ctx, "", inviter) != 0 {
		t.Fatalf("reward %v, wallet %d", reward, s.TomanBalance(ctx, "ali", inviter))
	}
	if bonus.chat != inviter || bonus.bytes != 5<<30 || bonus.email != inviterSvc {
		t.Fatalf("bonus %+v", bonus)
	}
	if c, _ := s.ClientByEmail(ctx, inviterSvc); c.VolumeBytes != 25<<30 {
		t.Fatalf("inviter's service %d", c.VolumeBytes)
	}
	// The bonus is charged to the reseller like any volume it adds (the
	// friend's 20 GB and the 5 GB bonus).
	if got := credit - s.RepCredit(ctx, "ali"); got != 25<<30 {
		t.Fatalf("charged %d GB", got>>30)
	}
	// Every purchase pays the share; the bonus and the discount were once.
	buy(friend)
	if s.TomanBalance(ctx, "ali", inviter) != 7200+9000 {
		t.Fatalf("second purchase: wallet %d", s.TomanBalance(ctx, "ali", inviter))
	}
	if sum, _ := s.ReferralSummaryFor(ctx, "ali", inviter); sum.Invited != 1 || sum.EarnedToman != 16200 {
		t.Fatalf("summary %+v", sum)
	}
	if st, _ := s.RepReferralStats(ctx, "ali", 5); st.Invited != 1 || st.Bought != 1 || st.Toman != 16200 || st.Bytes != 5<<30 || st.Discounts != 18000 || len(st.Top) != 1 {
		t.Fatalf("stats %+v", st)
	}
	if st, _ := s.ReferralStatsAll(ctx, 5); st.Invited != 0 || st.Bytes != 0 || st.Discounts != 0 {
		t.Fatalf("the owner's figures took the reseller's: %+v", st)
	}
	// The owner can stop it for one reseller, or for all.
	_ = s.SetRepReferralBlocked(ctx, "ali", true)
	if s.ReferralOn(ctx, "ali") {
		t.Fatal("stopped by the owner")
	}
	buy(friend)
	if s.TomanBalance(ctx, "ali", inviter) != 16200 {
		t.Fatal("no reward while stopped")
	}
	if err := s.PutRepReferralPolicy(ctx, "ali", RepReferralPolicy{Enabled: true, Percent: 5}); err == nil {
		t.Fatal("a stopped reseller cannot turn it on")
	}
	_ = s.SetRepReferralBlocked(ctx, "ali", false)
	_ = s.SetRepReferralsAllowed(ctx, false)
	if s.ReferralOn(ctx, "ali") || s.RepReferralAllowed(ctx, "ali") {
		t.Fatal("off for all resellers")
	}
	_ = s.SetRepReferralsAllowed(ctx, true)
	if rows, _ := s.RepReferralRows(ctx); len(rows) != 1 || rows[0].Rep != "ali" || rows[0].Invited != 1 {
		t.Fatalf("owner's list %+v", rows)
	}
	if err := s.PutRepReferralPolicy(ctx, "ali", RepReferralPolicy{Percent: 101}); err == nil {
		t.Fatal("a share over 100%")
	}
}
