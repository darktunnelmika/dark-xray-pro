package hubcore

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Client growth: new clients by the day they were made (deleted ones too,
// once deletions are recorded), deletions whichever path takes them,
// renewals, the clients day by day, and the weekly drop alert.
func TestGroupGrowth(t *testing.T) {
	s, _ := newStore(t)
	// The deletion trigger stamps the real time: run on it.
	real := time.Now()
	s.SetClock(func() time.Time { return real })
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"ali", "reza"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id + " name", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	today := s.tehranToday()
	mk := func(name, rep string, created int64) {
		t.Helper()
		if err := s.PutClient(ctx, Client{Email: name, Enabled: true, VolumeBytes: 1 << 30}); err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE clients SET rep_id=?, created_unix=? WHERE email=?`, rep, created, name)
	}
	// ali: 3 made today, 2 yesterday, 25 eight to thirteen days ago (the week
	// before last), 1 forty days ago; reza: 2 today.
	for i := 0; i < 3; i++ {
		mk(fmt.Sprintf("a-today-%d", i), "ali", today+60)
	}
	for i := 0; i < 2; i++ {
		mk(fmt.Sprintf("a-yday-%d", i), "ali", today-86400+60)
	}
	for i := 0; i < 25; i++ {
		mk(fmt.Sprintf("a-old-%d", i), "ali", today-int64(8+i%6)*86400+60)
	}
	mk("a-forty", "ali", today-40*86400)
	mk("r-1", "reza", today+60)
	mk("r-2", "reza", today+60)
	// One of yesterday's is deleted now; one made today and deleted too.
	if err := s.DeleteClient(ctx, "a-yday-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteClient(ctx, "a-today-2"); err != nil {
		t.Fatal(err)
	}
	// A renewal.
	exec(`INSERT INTO usage_resets(email,unix,up,down,reason) VALUES('a-forty',?,0,0,'renew')`, real.Unix())
	// A client of a connected shop is never counted.
	exec(`INSERT INTO rep_client_events(rep,kind,unix,created) VALUES('~shop','del',?,?)`, real.Unix(), today)

	v, err := s.GroupStatsOf(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	g := v.Growth
	if g.Since == 0 || len(g.Days) != 30 || len(g.Weeks) != 12 || len(g.Months) != 12 {
		t.Fatalf("growth shape %+v", g)
	}
	// Made today: ali 3 (one since deleted) + reza 2.
	if g.Today != 5 || g.Days[29].New != 5 || g.Yesterday != 2 || g.Days[28].New != 2 {
		t.Fatalf("new today=%d yesterday=%d days=%+v", g.Today, g.Yesterday, g.Days[27:])
	}
	if g.Days[29].Del != 2 || g.Del30 != 2 || g.Days[29].Renew != 1 || g.Renew30 != 1 {
		t.Fatalf("deleted/renewed %+v del30=%d renew30=%d", g.Days[29], g.Del30, g.Renew30)
	}
	// Now 31 clients (33 made, 2 deleted); at yesterday's end 28: all but today's four still there, plus
	// the one deleted today that was made yesterday.
	if g.Total != 31 || g.Days[29].Total != 31 || g.Days[28].Total != 28 {
		t.Fatalf("totals now=%d today=%d yesterday=%d", g.Total, g.Days[29].Total, g.Days[28].Total)
	}
	// 30 days ago only the one made forty days ago was there.
	if g.Total30 != 1 || g.New30 != 32 {
		t.Fatalf("total30=%d new30=%d", g.Total30, g.New30)
	}
	var ali, reza RepGrowth
	for _, r := range v.Reps {
		switch r.ID {
		case "ali":
			ali = r.Growth
		case "reza":
			reza = r.Growth
		}
	}
	if ali.New[29] != 3 || ali.Del30 != 2 || ali.Renew30 != 1 || ali.Total30 != 1 || ali.Prev7 < 20 || ali.Last7 != 2 || reza.New[29] != 2 || reza.Total30 != 0 {
		t.Fatalf("ali %+v reza %+v", ali, reza)
	}

	// The alert: ali fell from 25 to 2 in a week; once a day, once a week each.
	l := real.In(tehranLoc)
	at := time.Date(l.Year(), l.Month(), l.Day(), 12, 0, 0, 0, tehranLoc)
	s.SetClock(func() time.Time { return at })
	drops := s.DueGrowthDrops(ctx)
	if len(drops) != 1 || drops[0].Rep != "ali" || drops[0].Prev7 != 25 || drops[0].Last7 != 2 {
		t.Fatalf("drops %+v", drops)
	}
	if again := s.DueGrowthDrops(ctx); len(again) != 0 {
		t.Fatal("once a day", again)
	}
	next := at.Add(24 * time.Hour)
	s.SetClock(func() time.Time { return next })
	if again := s.DueGrowthDrops(ctx); len(again) != 0 {
		t.Fatal("once a week for a reseller", again)
	}
}
