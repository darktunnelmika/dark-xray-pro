package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A button's data over Telegram's 64 bytes is sent as a short stand-in and
// read back when it is pressed.
func TestLongButtonData(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	b := &Bot{Store: s, API: &fakeAPI{}, Owners: map[int64]bool{}, SubBase: "https://sub.example", Logf: t.Logf}
	long := "renew:old-mehdizfz-v_784464c4e97de1a07c9d6190:mehdizfz_customer_with_a_long_name"
	short := b.longData(long)
	if !strings.HasPrefix(short, "Z:") || len(short) > 64 || b.longData(long) != short {
		t.Fatalf("stand-in %q", short)
	}
	h := &HTTPAPI{}
	h.SetLongData(b.longData)
	kb := h.fit(&Keyboard{Rows: [][]Button{{{Text: "a", Data: long}, {Text: "b", Data: "home"}}}})
	if kb.Rows[0][0].Data != short || kb.Rows[0][1].Data != "home" {
		t.Fatalf("fit %+v", kb.Rows)
	}
	// Pressing an unknown stand-in says so instead of doing nothing.
	api := b.API.(*fakeAPI)
	b.Handle(ctx, cb(buyerID, "Z:0000000000000000"))
	find(t, api.take(), buyerID, "قدیمی")
	// Pressing a known one runs the long data: here the main menu.
	b.Handle(ctx, cb(buyerID, b.longData("home"+strings.Repeat(" ", 0))))
	find(t, api.take(), buyerID, "سلام")
}

// A one-day trial is reminded near its end, not right after it is taken.
func TestShortTrialReminder(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutTrialPolicy(ctx, hubcore.TrialPolicy{Enabled: true, GB: 1, Hours: 24, MaxIPs: 1})
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{}, SubBase: "https://sub.example", Logf: t.Logf}
	b.Handle(ctx, msg(buyerID, "/start trial"))
	api.take()
	if !s.TrialUsed(ctx, "", buyerID) {
		t.Fatal("trial not taken")
	}
	b.remindTrials(ctx)
	for _, m := range api.take() {
		if strings.Contains(m.text, "رو به پایان") {
			t.Fatal("reminded right after taking it")
		}
	}
	later := func() time.Time { return time.Now().Add(21*time.Hour + 30*time.Minute) }
	b.Now = later
	s.SetClock(later)
	b.remindTrials(ctx)
	find(t, api.take(), buyerID, "رو به پایان")
}
