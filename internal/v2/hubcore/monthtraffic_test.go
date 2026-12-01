package hubcore

import (
	"context"
	"testing"
	"time"
)

// A Persian month's traffic is split between Dark (the main store, its
// resellers, and clients gone when their traffic arrived) and each connected
// shop; the month before comes along for the change.
func TestMonthTraffic(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO tenants(id,name,created_unix) VALUES('tishtar','Tishtar',?)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	month := jMonthOf(now.Unix())
	from, _, _ := jMonthRange(month)
	pfrom, _, _ := jMonthRange(jMonthShift(month, -1))
	day := func(u int64, plus int) string {
		return time.Unix(u, 0).UTC().AddDate(0, 0, plus).Add(12 * time.Hour).Format("2006-01-02")
	}
	const g = int64(1 << 30)
	for _, r := range []struct {
		seller, day string
		bytes       int64
	}{
		{"", day(from, 0), 3 * g}, {"rep1", day(from, 1), 2 * g}, {"?", day(from, 1), g}, // Dark: 6 GB
		{"~tishtar", day(from, 0), 10 * g}, {"~other", day(from, 2), 4 * g}, // shops: 14 GB
		{"", day(pfrom, 1), 5 * g}, {"~tishtar", day(pfrom, 1), 7 * g}, // the month before
	} {
		if _, err := s.db.Exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES(?,'de-1',?,?)`, r.seller, r.day, r.bytes); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.MonthTraffic(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if m.Month != month || m.Partial || m.Dark != 6*g || m.Shops != 14*g || m.PrevDark != 5*g || m.PrevShops != 7*g || m.Since == "" {
		t.Fatalf("%+v", m)
	}
	if len(m.ByShop) != 2 || m.ByShop[0].Name != "Tishtar" || m.ByShop[0].Bytes != 10*g || m.ByShop[1].Name != "other" {
		t.Fatalf("by shop %+v", m.ByShop)
	}
	p, err := s.MonthTraffic(ctx, jMonthShift(month, -1))
	if err != nil || p.Dark != 5*g || p.Shops != 7*g || p.Current != month || !p.Partial {
		t.Fatalf("the month before %+v %v", p, err)
	}
	if _, err := s.MonthTraffic(ctx, "13-99"); err == nil {
		t.Fatal("a month that is not one")
	}
}
