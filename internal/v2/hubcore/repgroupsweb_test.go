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

// The owner's categories: made, renamed, ordered and removed as a list; a
// reseller listed in one keeps its rights, a move to a built-in group takes
// it out, and a removed category lets its resellers go back.
func TestRepCats(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	for _, id := range []string{"spec", "plain"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutResaleOwner(ctx, "spec", true, false, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutRepCats(ctx, []RepCat{{Name: "VIP"}, {Name: " vip "}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("two with one name: %v", err)
	}
	if _, err := s.PutRepCats(ctx, []RepCat{{Name: "  "}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no name: %v", err)
	}
	cats, err := s.PutRepCats(ctx, []RepCat{{Name: "🔥  VIP"}, {Name: "Slow payers", ID: "made-up"}})
	if err != nil || len(cats) != 2 || cats[0].Name != "🔥 VIP" || cats[0].ID == "" || cats[1].ID == "made-up" {
		t.Fatalf("cats %+v %v", cats, err)
	}
	vip, slow := cats[0].ID, cats[1].ID
	if err := s.SetRepCat(ctx, "boss", "spec", "nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown category: %v", err)
	}
	if err := s.SetRepCat(ctx, "boss", "ghost", vip); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown reseller: %v", err)
	}
	if err := s.SetRepCat(ctx, "boss", "spec", vip); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepCat(ctx, "boss", "plain", slow); err != nil {
		t.Fatal(err)
	}
	cat := func() map[string]RepGroupRow {
		t.Helper()
		v, err := s.RepGroups(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]RepGroupRow{}
		for _, r := range v.Reps {
			out[r.ID] = r
		}
		if len(v.Cats) != len(s.RepCats(ctx)) {
			t.Fatalf("cats in the view %+v", v.Cats)
		}
		return out
	}
	g := cat()
	if g["spec"].Cat != vip || !g["spec"].Special || g["spec"].Group != RepGroupSpecial || g["plain"].Cat != slow {
		t.Fatalf("listed %+v %+v", g["spec"], g["plain"])
	}
	// Renamed and reordered: ids stay, members stay.
	if cats, err = s.PutRepCats(ctx, []RepCat{{ID: slow, Name: "Late"}, {ID: vip, Name: "VIP"}}); err != nil || cats[0].ID != slow || cats[1].Name != "VIP" {
		t.Fatalf("renamed %+v %v", cats, err)
	}
	if g = cat(); g["spec"].Cat != vip || g["plain"].Cat != slow {
		t.Fatal("members lost on rename")
	}
	// A move to a built-in group takes it out of its category.
	if err := s.MoveRep(ctx, "boss", "plain", RepGroupBot, ""); err != nil {
		t.Fatal(err)
	}
	if g = cat(); g["plain"].Cat != "" || g["plain"].Group != RepGroupBot {
		t.Fatalf("after the move %+v", g["plain"])
	}
	// A removed category lets its resellers go back.
	if _, err := s.PutRepCats(ctx, []RepCat{{ID: slow, Name: "Late"}}); err != nil {
		t.Fatal(err)
	}
	if g = cat(); g["spec"].Cat != "" || g["spec"].Group != RepGroupSpecial || s.Setting(ctx, repCatKey("spec")) != "" {
		t.Fatalf("after removing %+v", g["spec"])
	}
}
