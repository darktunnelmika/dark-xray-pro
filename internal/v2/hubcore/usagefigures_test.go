package hubcore

import (
	"context"
	"testing"
	"time"
)

// A usage reseller's figures (repusage.go): "this month" is the Persian
// month everywhere, its daily traffic counts deleted clients' traffic (it
// paid for it), and the Mini App's home shows what was taken from its credit.
func TestUsageResellerFigures(t *testing.T) {
	s, _ := newStore(t) // now: 2027-01-15 (25 Dey 1405)
	ctx := context.Background()
	seed(t, s)
	if err := s.PutRep(ctx, Rep{ID: "u1", Name: "U", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRepUsageBilling(ctx, "owner", "u1", true); err != nil {
		t.Fatal(err)
	}
	at := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Unix() }
	for _, x := range []struct{ unix, gb int64 }{
		{at(2026, 12, 15), 7}, // 24 Azar: the Persian month before
		{at(2026, 12, 28), 5}, // 7 Dey: this Persian month, before January
		{at(2027, 1, 10), 3},
	} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,volume_delta,note) VALUES(?,?,?,?,?,?)`,
			x.unix, "u1", "system", "usage", -x.gb<<30, "traffic"); err != nil {
			t.Fatal(err)
		}
	}
	if from := jMonthStart(s.now().Unix()); from > at(2026, 12, 28) || from < at(2026, 12, 15) {
		t.Fatalf("Persian month starts %v", time.Unix(from, 0).UTC())
	}
	one := func() RepOverview {
		t.Helper()
		ov, err := s.RepOverviews(ctx, "u1", true)
		if err != nil || len(ov) != 1 {
			t.Fatalf("overview %v %v", ov, err)
		}
		return ov[0]
	}
	if o := one(); o.MonthUsed != 8<<30 {
		t.Fatalf("month used %d GB, want 8 (the Persian month)", o.MonthUsed>>30)
	}
	if u, err := s.RepUsageOf(ctx, "u1"); err != nil || u.MonthGB != 8 {
		t.Fatalf("usage state %+v %v", u, err)
	}
	if used, _ := s.mgrUsage(ctx, miniMgr{Seller: "u1"}, jMonthStart(s.now().Unix())); used != 8<<30 {
		t.Fatalf("mini app month %d GB", used>>30)
	}
	if used, _ := s.mgrUsage(ctx, miniMgr{Owner: true}, jMonthStart(s.now().Unix())); used != 8<<30 {
		t.Fatalf("owner's mini app month %d GB", used>>30)
	}

	// Today's traffic of a client deleted since: in the daily series, as
	// recorded when it was used (seller_usage_daily).
	today := s.now().UTC().Format("2006-01-02")
	if _, err := s.db.ExecContext(ctx, `INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES('u1','n1',?,?)`, today, int64(2)<<30); err != nil {
		t.Fatal(err)
	}
	if o := one(); len(o.Days) == 0 || o.Days[len(o.Days)-1].Day != today || o.Days[len(o.Days)-1].Traffic != 2<<30 {
		t.Fatalf("days %+v", o.Days)
	}
}
