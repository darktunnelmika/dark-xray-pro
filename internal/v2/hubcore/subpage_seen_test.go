package hubcore

import (
	"strings"
	"testing"
)

func TestSubPageSeenAndExpiry(t *testing.T) {
	fa, en := pageText["fa"], pageText["en"]
	now := int64(1798567200)
	for _, c := range []struct {
		last   int64
		online bool
		want   string
	}{
		{now - 10, true, "آنلاین"},
		{0, false, "هنوز وصل نشده"},
		{now - 30, false, "همین الان"},
		{now - 300, false, "5 دقیقه پیش"},
		{now - 3*3600, false, "3 ساعت پیش"},
		{now - 2*86400, false, "2 روز پیش"},
	} {
		if got, _ := seenText(fa, now, c.last, c.online); !strings.Contains(got, c.want) {
			t.Fatalf("seen %d %v: %q, want %q", now-c.last, c.online, got, c.want)
		}
	}
	if got, _ := seenText(en, now, now-7200, false); got != "2 hours ago" {
		t.Fatalf("en seen %q", got)
	}
	// 2026-12-29 22:16 Tehran is 1405/10/08.
	exp := int64(1798569960)
	if got := expiryText("fa", exp); got != "1405/10/08 ساعت 22:16" {
		t.Fatalf("fa expiry %q", got)
	}
	if got := expiryText("en", exp); got != "2026-12-29 22:16" {
		t.Fatalf("en expiry %q", got)
	}
}
