package tgbot

import (
	"bytes"
	"image/jpeg"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// The hub's own card: a customer's services summed into its numbers, and
// drawn as a picture Telegram takes.
func TestHubCard(t *testing.T) {
	const now, G = int64(1_800_000_000), int64(1 << 30)
	live := hubcore.ClientView{Enabled: true, Remaining: 1, Online: true, EffectiveUntil: now + 18*86400 - 100}
	live.VolumeBytes = 50 * G
	live.Usage.Down = 50*G - 38*G - 4*G/10
	d := cardOf([]hubcore.ClientView{live}, now)
	if d.Num != "۳۸٫۴" || d.Unit != "ugig" || d.Days != "۱۸" || d.DayWord != "wday" || d.Pill != "pon" || d.Share < 0.76 || d.Share > 0.78 {
		t.Fatalf("one live service: %+v", d)
	}
	done := hubcore.ClientView{Enabled: true, Remaining: 0}
	done.VolumeBytes = 10 * G
	if d := cardOf([]hubcore.ClientView{done}, now); d.Pill != "pend" || d.Unit != "uend" || d.Share != 0 {
		t.Fatalf("ended: %+v", d)
	}
	if d := cardOf([]hubcore.ClientView{{Enabled: false}}, now); d.Pill != "poff" {
		t.Fatalf("off: %+v", d)
	}
	unl := hubcore.ClientView{Enabled: true, Remaining: -1, DurationSeconds: 30 * 86400}
	unl.VolumeBytes = -1
	if d := cardOf([]hubcore.ClientView{unl, done}, now); d.Num != "∞" || d.Unit != "uunl" || d.Days != "۳۰" || d.Pill != "pnew" {
		t.Fatalf("unlimited, not connected yet: %+v", d)
	}
	small := live
	small.Usage.Down = 50*G - 812<<20
	small.Online = false
	if d := cardOf([]hubcore.ClientView{small}, now); d.Num != "۸۱۲" || d.Unit != "umeg" || d.Pill != "pact" {
		t.Fatalf("megabytes: %+v", d)
	}
	if a, b := cardOf([]hubcore.ClientView{live}, now).key(), cardOf([]hubcore.ClientView{small}, now).key(); a == b {
		t.Fatal("two different cards share a key")
	}
	for _, d := range []cardData{d, {Share: 1, Num: "∞", Unit: "uunl", DayWord: "wnoend", DayShare: 1, Pill: "pnew"}, {Num: "۰", Unit: "uend", DayWord: "wdone", Pill: "pend"},
		{Share: 0.9, Num: "۱۰۲۴", Unit: "ugig", Days: "۳۶۵", DayWord: "wday", DayShare: 1, Pill: "pact"}} {
		img, err := jpeg.Decode(bytes.NewReader(drawCard(d)))
		if err != nil {
			t.Fatalf("card %+v: %v", d, err)
		}
		if b := img.Bounds(); b.Dx() != 1000 || b.Dy() != 520 {
			t.Fatalf("card size %v", b)
		}
	}
	for _, name := range []string{"b0", "b9", "bdot", "binf", "m5", "s7", "ugig", "umeg", "ukb", "uunl", "uend", "wday", "wnoend", "wdone", "pon", "pact", "pnew", "pend", "poff"} {
		if cardSp[name] == nil {
			t.Fatalf("picture %q is missing", name)
		}
	}
}
