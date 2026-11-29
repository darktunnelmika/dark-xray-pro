package tgbot

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A card order without a receipt is reminded after 2 hours, cancelled after
// 24; an unanswered ticket reminds the staff after an hour.
func TestNudges(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	owner := hubcore.Principal{User: "o", Role: "owner"}
	_ = s.PutCard(ctx, hubcore.CardInfo{Number: "6037000011112222", Holder: "Owner"})
	_ = s.PutProduct(ctx, owner, hubcore.Product{ID: "p30", Name: "30GB", Plan: "volume", GB: 30, Days: 30, Price: 60000, Status: "published"})
	api := &fakeAPI{}
	const boss = int64(1)
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{boss: true}, SubBase: "https://sub.example", Logf: t.Logf}
	id, err := s.CreateOrder(ctx, owner, "p30", hubcore.TgBuyer(buyerID), "", "")
	if err != nil {
		t.Fatal(err)
	}
	b.nudgeUnpaid(ctx)
	if len(api.take()) != 0 {
		t.Fatal("reminded too early")
	}
	at := func(d time.Duration) {
		f := func() time.Time { return time.Now().Add(d) }
		b.Now = f
		s.SetClock(f)
	}
	at(3 * time.Hour)
	b.nudgeUnpaid(ctx)
	find(t, api.take(), buyerID, "هنوز رسید ندارد")
	b.nudgeUnpaid(ctx)
	if len(api.take()) != 0 {
		t.Fatal("one reminder per order")
	}
	at(25 * time.Hour)
	b.nudgeUnpaid(ctx)
	find(t, api.take(), buyerID, "لغو شد")
	if o, _ := s.OrderByID(ctx, id); o.Status != "cancelled" {
		t.Fatalf("status %q", o.Status)
	}

	// A ticket: an hour without an answer reminds the owner, once.
	at(0)
	if _, _, err := s.CustomerTicket(ctx, "", buyerID, "Sara", "سلام، وصل نمی‌شوم"); err != nil {
		t.Fatal(err)
	}
	at(time.Hour + time.Minute)
	b.nudgeTickets(ctx)
	find(t, api.take(), boss, "بی‌جواب")
	b.nudgeTickets(ctx)
	if len(api.take()) != 0 {
		t.Fatal("one reminder per ticket message")
	}
}
