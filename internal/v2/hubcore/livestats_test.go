package hubcore

import (
	"context"
	"testing"
	"time"
)

// The live figures: usage stored after the group's full statistics were read
// is added on top of them, by reseller, until the next full read.
func TestGroupLive(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	for _, id := range []string{"ali", "reza"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range [][2]string{{"a1", "ali"}, {"r1", "reza"}} {
		if err := s.PutClient(ctx, Client{Email: c[0], Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE clients SET rep_id=? WHERE email=?`, c[1], c[0]); err != nil {
			t.Fatal(err)
		}
	}
	day := panelDay(*now)
	v, err := s.GroupLive(ctx, "other")
	if err != nil || v.Today != 0 || len(v.Reps) != 2 {
		t.Fatalf("start %+v %v", v, err)
	}
	s.liveAddUsage(day, []liveAdd{{"a1", 1000}, {"r1", 50}, {"a1", 500}})
	// One answer serves every page for liveSnapAge.
	if v, _ := s.GroupLive(ctx, "other"); v.Today != 0 {
		t.Fatal("kept answer", v.Today)
	}
	*now = now.Add(liveSnapAge)
	v, _ = s.GroupLive(ctx, "other")
	if v.Today != 1550 || v.Week != 1550 || v.Month != 1550 || v.Reps["ali"].Today != 1500 || v.Reps["reza"].Today != 50 {
		t.Fatalf("live %+v", v)
	}
	// A late batch of yesterday does not count as today's.
	s.liveAddUsage("2000-01-01", []liveAdd{{"a1", 7}})
	*now = now.Add(liveSnapAge)
	if v, _ = s.GroupLive(ctx, "other"); v.Today != 1550 {
		t.Fatal("yesterday counted", v.Today)
	}
	// A new day starts the sums over.
	*now = now.Add(24 * time.Hour)
	if v, _ = s.GroupLive(ctx, "other"); v.Today != 0 {
		t.Fatal("a new day starts at nothing", v.Today)
	}
	s.liveAddUsage(panelDay(*now), []liveAdd{{"r1", 9}})
	*now = now.Add(liveSnapAge)
	if v, _ = s.GroupLive(ctx, "other"); v.Reps["reza"].Today != 9 || v.Reps["ali"].Today != 0 {
		t.Fatalf("new day %+v", v)
	}
}
