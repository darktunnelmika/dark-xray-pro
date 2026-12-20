package hubcore

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A panel top-up paid through DarkPay has no receipt photo: it must still be
// deliverable (it once failed with "already decided").
func TestRepOrderPaidOnline(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetClock(func() time.Time { return time.Unix(1_800_000_000, 0) })
	ctx := context.Background()
	_ = s.PutCard(ctx, CardInfo{Number: "6037000011112222"})
	if err := s.PutRepSale(ctx, RepSale{Enabled: true, Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 1_600_000}}}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	o, err := s.CreateRepOrder(ctx, "", 900, "C", "ali", "", "tb")
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != "await_receipt" {
		t.Fatal("a new order waits for its payment", o.Status)
	}
	if _, err := s.ApproveRepOrder(ctx, "darkpay", "", o.ID); err == nil {
		t.Fatal("an unpaid order is not delivered")
	}
	if err := s.RepOrderPaidOnline(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApproveRepOrder(ctx, "darkpay", "", o.ID); err != nil {
		t.Fatal("paid online: delivered", err)
	}
	if err := s.RepOrderPaidOnline(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.RepOrderByID(ctx, o.ID); got.Status != "approved" {
		t.Fatal("a delivered order stays delivered", got.Status)
	}
}
