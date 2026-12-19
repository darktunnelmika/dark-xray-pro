package hubcore

import (
	"context"
	"errors"
	"testing"
)

// A group's statistics: its resellers with everything under them, by day,
// week and month; one reseller alone; online clients sampled per hour.
func TestGroupStats(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"spec", "plain", "sold"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id + " name", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutResaleOwner(ctx, "spec", true, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPanelSeller(ctx, "sold", "spec"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSeller(ctx, "spec", Rep{ID: "kid", Name: "Kid", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	today := s.tehranToday()
	day, ago40 := noonDay(today), noonDay(today-40*86400)
	exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES('spec','de-1',?,?),('kid','de-2',?,?),('sold','de-1',?,?),('plain','de-1',?,?),('spec','de-1',?,?),('plain','de-1',?,?)`,
		day, int64(3)<<30, day, int64(2)<<30, day, int64(1)<<30, day, int64(7)<<30, ago40, int64(5)<<30, noonDay(today-86400), int64(1)<<30)

	v, err := s.GroupStatsOf(ctx, "special")
	if err != nil {
		t.Fatal(err)
	}
	if v.Totals.Reps != 3 || v.Totals.Under != 2 || v.Totals.Today != 6<<30 || v.Totals.Week != 6<<30 || v.Totals.Month != 6<<30 {
		t.Fatalf("totals %+v", v.Totals)
	}
	if len(v.Days) != 30 || v.Days[29].Bytes != 6<<30 || v.Days[29].Key != day || len(v.Weeks) != 12 || v.Weeks[11].Bytes != 6<<30 || len(v.Months) != 12 {
		t.Fatalf("series days=%d weeks=%d months=%d", len(v.Days), len(v.Weeks), len(v.Months))
	}
	var all int64
	for _, m := range v.Months {
		all += m.Bytes
	}
	if all != 11<<30 || v.Months[11].Bytes != 6<<30 {
		t.Fatalf("months %+v", v.Months)
	}
	if len(v.Nodes) != 2 || v.Nodes[0].ID != "de-1" || v.Nodes[0].Bytes != 4<<30 {
		t.Fatalf("nodes %+v", v.Nodes)
	}
	if len(v.Reps) != 3 || v.Reps[0].ID != "spec" || v.Reps[0].Name != "spec name" || v.Reps[0].Today != 3<<30 || len(v.Reps[0].Days) != 30 || v.Reps[0].Days[29] != 3<<30 ||
		len(v.Reps[0].Weeks) != 12 || len(v.Reps[0].Months) != 12 || v.Reps[0].Months[11] != 3<<30 {
		t.Fatalf("reps %+v", v.Reps)
	}
	for _, r := range v.Reps {
		if r.ID != "spec" && r.Under != "spec" {
			t.Fatalf("%s should sit under spec: %+v", r.ID, r)
		}
	}

	one, err := s.GroupStatsOf(ctx, "rep:kid")
	if err != nil || one.Totals.Reps != 1 || one.Totals.Under != 0 || one.Reps[0].Under != "" || one.Totals.Today != 2<<30 || one.Name != "Kid" {
		t.Fatalf("one %+v %v", one.Totals, err)
	}
	other, err := s.GroupStatsOf(ctx, "other")
	if err != nil || other.Totals.Reps != 1 || other.Reps[0].ID != "plain" || other.Totals.Today != 7<<30 || other.Totals.Yesterday != 1<<30 || other.Totals.WeekDone > 1<<30 || other.Totals.MonthDone > 1<<30 || other.Reps[0].Days[28] != 1<<30 {
		t.Fatalf("other %+v %v", other.Totals, err)
	}
	if _, err := s.GroupStatsOf(ctx, "cat:nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown category: %v", err)
	}
	if _, err := s.GroupStatsOf(ctx, "rep:nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown reseller: %v", err)
	}

	// Online: two samples in the hour, one with kid's client online.
	if err := s.PutClient(ctx, Client{Email: "kc", UUID: "11111111-1111-1111-1111-111111111111", Enabled: true, SubToken: "tok-kc"}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE clients SET rep_id='kid' WHERE email='kc'`)
	if err := s.SampleRepOnline(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO online(email,node_id,ips,seen_unix) VALUES('kc','de-1','[]',?)`, now.Unix())
	if err := s.SampleRepOnline(ctx); err != nil {
		t.Fatal(err)
	}
	v, err = s.groupStats(ctx, "special")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Online) != 1 || v.Online[0].Avg != 0.5 || v.Online[0].Peak != 1 || v.Totals.Online != 1 || v.Totals.Clients != 1 || v.Totals.NewMonth != 1 {
		t.Fatalf("online %+v totals %+v", v.Online, v.Totals)
	}
}
