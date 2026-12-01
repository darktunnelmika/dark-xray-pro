package hubcore

import (
	"context"
	"testing"
)

// The owner's resellers sort into groups (special, under, bought in the
// bot, normal; credit listed too), and the owner moves them between groups;
// a sub-seller becomes a panel of its own under the same special reseller.
func TestRepGroups(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"spec", "plain", "bought", "sold"} {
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
	exec(`INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,decided_unix,seller) VALUES(?,9,'new','bought','p',100,1,'approved',?,'')`, now.Unix(), now.Unix())
	if err := s.SetRepFinMode(ctx, "spec", "credit"); err != nil {
		t.Fatal(err)
	}
	group := func() map[string]RepCard {
		t.Helper()
		cards, err := s.RepCards(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]RepCard{}
		for _, c := range cards {
			out[c.ID] = c
		}
		return out
	}
	g := group()
	for id, want := range map[string]string{"spec": RepGroupSpecial, "plain": RepGroupNormal, "bought": RepGroupBot, "sold": RepGroupUnder, "kid": RepGroupUnder} {
		if g[id].Group != want {
			t.Fatalf("%s is in %q, want %q", id, g[id].Group, want)
		}
	}
	if !g["spec"].Credit || g["plain"].Credit || len(g["spec"].Panels) != 1 || len(g["spec"].Subs) != 1 {
		t.Fatalf("spec %+v", g["spec"])
	}

	// A special reseller with panels it sold keeps its rights until they move.
	if err := s.MoveRep(ctx, "boss", "spec", RepGroupNormal, ""); err == nil {
		t.Fatal("a special reseller lost its rights with a panel still under it")
	}
	if err := s.MoveRep(ctx, "boss", "kid", RepGroupNormal, ""); err == nil {
		t.Fatal("a sub-seller moved without becoming a panel of its own")
	}
	if err := s.MoveRep(ctx, "boss", "bought", RepGroupNormal, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveRep(ctx, "boss", "plain", RepGroupBot, ""); err != nil {
		t.Fatal(err)
	}
	if g = group(); g["bought"].Group != RepGroupNormal || g["plain"].Group != RepGroupBot {
		t.Fatalf("bot and normal by hand: %q %q", g["bought"].Group, g["plain"].Group)
	}
	if err := s.MoveRep(ctx, "boss", "plain", RepGroupSpecial, ""); err != nil {
		t.Fatal(err)
	}
	if g = group(); !g["plain"].Special || g["plain"].Group != RepGroupSpecial {
		t.Fatalf("to special %+v", g["plain"])
	}
	// The sold panel moves under the other special reseller, then out.
	if err := s.MoveRep(ctx, "boss", "sold", RepGroupUnder, "nobody"); err == nil {
		t.Fatal("put under a reseller that is not special")
	}
	if err := s.MoveRep(ctx, "boss", "sold", RepGroupUnder, "plain"); err != nil {
		t.Fatal(err)
	}
	if g = group(); g["sold"].SoldBy != "plain" || len(g["spec"].Panels) != 0 {
		t.Fatalf("under plain %+v", g["sold"])
	}
	if err := s.MoveRep(ctx, "boss", "sold", RepGroupNormal, ""); err != nil {
		t.Fatal(err)
	}
	if g = group(); g["sold"].SoldBy != "" || g["sold"].Group != RepGroupNormal {
		t.Fatalf("out from under %+v", g["sold"])
	}
	// A special reseller with no panel under it can go under another one.
	if err := s.MoveRep(ctx, "boss", "plain", RepGroupUnder, "spec"); err != nil {
		t.Fatal(err)
	}
	if g = group(); g["plain"].Special || g["plain"].SoldBy != "spec" {
		t.Fatalf("special under special %+v", g["plain"])
	}

	// The sub-seller becomes a panel of its own, still under spec.
	if _, err := s.DetachSub(ctx, "boss", "plain"); err == nil {
		t.Fatal("detached a panel that is no sub-seller")
	}
	seller, err := s.DetachSub(ctx, "boss", "kid")
	if err != nil || seller != "spec" {
		t.Fatal(seller, err)
	}
	if g = group(); g["kid"].ParentID != "" || g["kid"].SoldBy != "spec" || g["kid"].Group != RepGroupUnder || !g["kid"].ManageProducts || len(g["spec"].Subs) != 0 {
		t.Fatalf("detached %+v", g["kid"])
	}
}
