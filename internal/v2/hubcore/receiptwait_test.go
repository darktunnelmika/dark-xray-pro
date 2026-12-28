package hubcore

import (
	"context"
	"path/filepath"
	"testing"
)

// A payment waits from when its receipt is seen until it is decided; a
// reminder is recorded once; the usual wait is the median of the receipts
// confirmed lately.
func TestReceiptWaits(t *testing.T) {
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
	id, err := s.CreateOrder(ctx, owner, "p30", TgBuyer(7), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if w := s.ReceiptsWaiting(ctx, "*"); len(w) != 0 {
		t.Fatalf("no receipt yet: %+v", w)
	}
	if _, err := s.AttachReceipt(ctx, id, TgBuyer(7), "file"); err != nil {
		t.Fatal(err)
	}
	w := s.ReceiptsWaiting(ctx, "")
	if len(w) != 1 || w[0].Kind != "order" || w[0].ID != id || w[0].Level != 0 || w[0].Since == 0 {
		t.Fatalf("waiting: %+v", w)
	}
	if w := s.ReceiptsWaiting(ctx, "someone-else"); len(w) != 0 {
		t.Fatalf("another seller's list: %+v", w)
	}
	if !s.ReceiptNudged(ctx, "order", id, 1) || s.ReceiptNudged(ctx, "order", id, 1) {
		t.Fatal("a reminder is recorded once")
	}
	if !s.ReceiptNudged(ctx, "order", id, 3) || s.ReceiptNudged(ctx, "order", id, 2) {
		t.Fatal("a later reminder closes the earlier ones")
	}
	again := s.ReceiptsWaiting(ctx, "*")
	if len(again) != 1 || again[0].Level != 3 || again[0].Since != w[0].Since {
		t.Fatalf("kept: %+v", again)
	}
	// Decided: the row goes with the next full pass.
	if _, err := s.db.Exec(`UPDATE orders SET status='cancelled' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if w := s.ReceiptsWaiting(ctx, "*"); len(w) != 0 {
		t.Fatalf("decided: %+v", w)
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM receipt_waits`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows kept", n)
	}

	// The usual wait: too few to tell, then the median.
	if got := s.TypicalApproval(ctx, ""); got != 0 {
		t.Fatalf("no history: %d", got)
	}
	now := s.now().Unix()
	for i, wait := range []int64{60, 120, 180, 240, 3000} {
		oid, err := s.CreateOrder(ctx, owner, "p30", TgBuyer(int64(100+i)), "", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE orders SET status='fulfilled', receipt='f', receipt_unix=?, done_unix=? WHERE id=?`, now-5000, now-5000+wait, oid); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.TypicalApproval(ctx, ""); got != 180 {
		t.Fatalf("median: %d", got)
	}
}
