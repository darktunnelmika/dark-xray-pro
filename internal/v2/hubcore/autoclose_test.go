package hubcore

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Tickets untouched for a day close by themselves, the unanswered ones
// marked so; never sooner than a day after the rule started on this panel.
func TestAutoCloseTickets(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	base := time.Now()
	at := func(d time.Duration) { s.SetClock(func() time.Time { return base.Add(d) }) }
	at(0)
	open, _, err := s.CustomerTicket(ctx, "", 7, "A", "no answer yet")
	if err != nil {
		t.Fatal(err)
	}
	answered, _, err := s.CustomerTicket(ctx, "", 8, "B", "answered")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tg_tickets SET status='answered', answered=1 WHERE id=?`, answered); err != nil {
		t.Fatal(err)
	}
	// Old tickets on a panel that only now starts: a day from now.
	at(30 * time.Hour)
	if got := s.AutoCloseTickets(ctx, ""); len(got) != 0 {
		t.Fatalf("closed at the first look: %+v", got)
	}
	if r, tk := s.Backlog(ctx, "", 3600); r != 0 || tk != 1 {
		t.Fatalf("backlog: %d receipts, %d tickets", r, tk)
	}
	at(53 * time.Hour)
	if got := s.AutoCloseTickets(ctx, ""); len(got) != 0 {
		t.Fatalf("closed before its day: %+v", got)
	}
	at(55 * time.Hour)
	if got := s.AutoCloseTickets(ctx, "someone-else"); len(got) != 0 {
		t.Fatalf("another seller's tickets: %+v", got)
	}
	got := s.AutoCloseTickets(ctx, "")
	if len(got) != 2 {
		t.Fatalf("closed: %+v", got)
	}
	for _, c := range got {
		if c.Unanswered != (c.ID == open) {
			t.Fatalf("which one was unanswered: %+v", got)
		}
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM tg_tickets WHERE status='closed'`).Scan(&n)
	if n != 2 {
		t.Fatalf("%d closed", n)
	}
	if got := s.AutoCloseTickets(ctx, ""); len(got) != 0 {
		t.Fatalf("once: %+v", got)
	}
	// A ticket opened after the rule started: its own day.
	fresh, _, err := s.CustomerTicket(ctx, "", 9, "C", "new")
	if err != nil {
		t.Fatal(err)
	}
	at(78 * time.Hour)
	if got := s.AutoCloseTickets(ctx, ""); len(got) != 0 {
		t.Fatalf("a day is a day: %+v", got)
	}
	at(80 * time.Hour)
	if got := s.AutoCloseTickets(ctx, ""); len(got) != 1 || got[0].ID != fresh || !got[0].Unanswered {
		t.Fatalf("the fresh one: %+v", got)
	}
}

// A payment nobody decided is closed once; a reseller's stays listed as
// gone until the owner is told.
func TestExpireReceipt(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	owner := Principal{User: "o", Role: "owner"}
	_ = s.PutCard(ctx, CardInfo{Number: "6037000011112222", Holder: "Owner"})
	if err := s.PutProduct(ctx, owner, Product{ID: "p30", Name: "30GB", Plan: "volume", GB: 30, Days: 30, Price: 60000, Status: "published"}); err != nil {
		t.Fatal(err)
	}
	mine, err := s.CreateOrder(ctx, owner, "p30", TgBuyer(7), "", "")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := s.CreateOrder(ctx, owner, "p30", TgBuyer(8), "", "")
	if err != nil {
		t.Fatal(err)
	}
	for id, buyer := range map[int64]int64{mine: 7, theirs: 8} {
		if _, err := s.AttachReceipt(ctx, id, TgBuyer(buyer), "file"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE orders SET seller='ali' WHERE id=?`, theirs); err != nil {
		t.Fatal(err)
	}
	w := s.ReceiptsWaiting(ctx, "*")
	if len(w) != 2 {
		t.Fatalf("waiting: %+v", w)
	}
	for _, x := range w {
		if !s.ExpireReceipt(ctx, x) || s.ExpireReceipt(ctx, x) {
			t.Fatalf("closed once: %+v", x)
		}
	}
	for _, id := range []int64{mine, theirs} {
		var st, by string
		_ = s.db.QueryRow(`SELECT status, done_by FROM orders WHERE id=?`, id).Scan(&st, &by)
		if st != "cancelled" || by != "auto" {
			t.Fatalf("order %d: %s by %s", id, st, by)
		}
	}
	// The owner's own is done; the reseller's waits to be told of.
	gone := s.ReceiptsWaiting(ctx, "*")
	if len(gone) != 1 || !gone[0].Gone || gone[0].ID != theirs || gone[0].Seller != "ali" {
		t.Fatalf("gone: %+v", gone)
	}
	if !s.ReceiptTold(ctx, "order", theirs, 2) || s.ReceiptTold(ctx, "order", theirs, 2) {
		t.Fatal("the owner is told once")
	}
	if left := s.ReceiptsWaiting(ctx, "*"); len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM receipt_waits`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows kept", n)
	}
	// A decided payment is not closed again.
	if s.ExpireReceipt(ctx, WaitingReceipt{Kind: "order", ID: mine}) {
		t.Fatal("closed twice")
	}
}
