package hubcore

import (
	"context"
	"errors"
	"testing"
)

// The resellers page: each reseller with its group, the one it sits under
// and its own traffic; debts the owner writes by hand go on the same credit
// account as the panels sold on credit, and only those can be removed.
func TestRepGroupsWebAndWrittenDebt(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"spec", "plain", "sold"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id, Enabled: true}); err != nil {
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
	day := noonDay(now.Unix() - (now.Unix()+tehranOffset)%86400)
	exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES('spec','de-1',?,?),('kid','de-1',?,?),('sold','de-1',?,?),('spec','de-1','2001-01-01',?)`,
		day, int64(3)<<30, day, int64(2)<<30, day, int64(1)<<30, int64(50)<<30)

	v, err := s.RepGroups(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]RepGroupRow{}
	for _, r := range v.Reps {
		rows[r.ID] = r
	}
	if r := rows["spec"]; r.Group != RepGroupSpecial || !r.Special || r.MonthBytes != 3<<30 || r.TodayBytes != 3<<30 || len(r.Subs) != 1 || len(r.Panels) != 1 {
		t.Fatalf("spec %+v", r)
	}
	if r := rows["kid"]; r.Under != "spec" || r.Kind != "sub" || r.MonthBytes != 2<<30 {
		t.Fatalf("kid %+v", r)
	}
	if r := rows["sold"]; r.Under != "spec" || r.Kind != "sold" || r.MonthBytes != 1<<30 {
		t.Fatalf("sold %+v", r)
	}
	if r := rows["plain"]; r.Group != RepGroupNormal || r.Under != "" || r.Subs == nil || r.Panels == nil {
		t.Fatalf("plain %+v", r)
	}

	// A cash reseller goes on credit only when asked.
	if _, err := s.AddRepDebt(ctx, "boss", "spec", 2_000_000, 0, "two panels", false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cash reseller: %v", err)
	}
	if _, err := s.AddRepDebt(ctx, "boss", "kid", 2_000_000, 0, "", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a sub-seller has no account: %v", err)
	}
	if _, err := s.AddRepDebt(ctx, "boss", "spec", 10, 0, "", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("too small: %v", err)
	}
	if _, err := s.CreateDebtPay(ctx, "spec", 9, 10000); !errors.Is(err, ErrNotCredit) {
		t.Fatalf("nothing owed yet: %v", err)
	}
	id, err := s.AddRepDebt(ctx, "boss", "spec", 2_000_000, 0, "two panels", true)
	if err != nil {
		t.Fatal(err)
	}
	if s.RepFinMode(ctx, "spec") != "credit" {
		t.Fatal("not on credit")
	}
	// A panel sold on credit, and a payment.
	exec(`INSERT INTO rep_charges(unix,rep_id,amount,order_id,note,actor) VALUES(?,?,?,?,?,?)`, now.Unix(), "spec", 1_500_000, 7, "panel order #7", "system")
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Kind: "rep", Party: "spec", Amount: 500_000, Unix: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	d, err := s.RepDebtOf(ctx, "spec", 10)
	if err != nil {
		t.Fatal(err)
	}
	if d.Mode != "credit" || d.Written != 2_000_000 || d.Panels != 1_500_000 || d.Paid != 500_000 || d.Balance != 3_000_000 || d.Traffic != 0 || len(d.Lines) != 3 {
		t.Fatalf("account %+v", d)
	}
	a, _ := s.RepAccountOf(ctx, "spec")
	if a.WrittenCharged != 2_000_000 || a.MonthWrittenCharged != 2_000_000 || a.PanelCharged != 1_500_000 || a.Balance != 3_000_000 {
		t.Fatalf("books %+v", a)
	}
	if v, _ := s.RepGroups(ctx, true); v.Owed != 3_000_000 {
		t.Fatalf("owed %d", v.Owed)
	}
	if v, _ := s.RepGroups(ctx, false); v.Owed != 0 {
		t.Fatal("money for staff")
	} else {
		for _, r := range v.Reps {
			if r.Balance != 0 || r.Credit {
				t.Fatalf("money for staff: %+v", r)
			}
		}
	}
	if _, err := s.CreateDebtPay(ctx, "spec", 9, 10000); err != nil {
		t.Fatalf("a written debt can be paid from the bot: %v", err)
	}
	var panel int64
	for _, l := range d.Lines {
		if l.Type == "debt" && !l.Manual {
			panel = l.ID
		}
	}
	if err := s.DeleteRepDebt(ctx, "boss", "spec", panel); !errors.Is(err, ErrPolicy) {
		t.Fatalf("a panel sold on credit removed: %v", err)
	}
	if err := s.DeleteRepDebt(ctx, "boss", "plain", id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another reseller's line: %v", err)
	}
	if err := s.DeleteRepDebt(ctx, "boss", "spec", id); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.RepAccountOf(ctx, "spec"); a.Balance != 1_000_000 || a.WrittenCharged != 0 {
		t.Fatalf("after removing %+v", a)
	}
}
