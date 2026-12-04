package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// The owner sees the resellers by group, opens a card, moves a reseller
// to another group, detaches a sub-seller, and turns a reseller off.
func TestOwnerRepGroups(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	const owner = int64(1)
	for _, id := range []string{"spec", "plain"} {
		if err := s.PutRep(ctx, hubcore.Rep{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutResaleOwner(ctx, "spec", true, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSeller(ctx, "spec", hubcore.Rep{ID: "kid", Name: "kid", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepFinMode(ctx, "spec", "credit"); err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{owner: true}, SubBase: "https://sub.example", Logf: t.Logf}
	step := func(data, want string) sent {
		t.Helper()
		b.Handle(ctx, cb(owner, data))
		return find(t, api.take(), owner, want)
	}

	m := step("a:reps", "۳ پنل")
	for _, btn := range []string{"قدیمی و اعتباری (۱)", "ویژه (۱)", "بدهکارها (۱)", "API (۰)", "ربات اصلی (۰)", "گزارش نماینده‌ها"} {
		if !hasButton(m.kb, btn) {
			t.Fatalf("summary has no %q: %s %+v", btn, m.text, m.kb)
		}
	}
	if m = step("a:rg:credit:0", "نماینده‌های اعتباری"); !strings.Contains(m.text, "spec") || strings.Contains(m.text, "plain") {
		t.Fatalf("credit list: %s", m.text)
	}
	if m = step("a:rg:under:0", "زیر spec"); !strings.Contains(m.text, "زیرفروشنده") {
		t.Fatalf("under list: %s", m.text)
	}
	if m = step("a:rmv:kid", "جابه‌جایی"); !hasButton(m.kb, "پنل مستقل شود") || hasButton(m.kb, "ویژه") {
		t.Fatalf("a sub-seller's moves: %+v", m.kb)
	}
	step("a:rdt:kid", "برنمی‌گردد")
	if m = step("a:rdtok:kid", "پنل مستقل شد"); !strings.Contains(m.text, "فروخته‌شده توسط <b>spec</b>") {
		t.Fatalf("detached: %s", m.text)
	}
	if m = step("a:rmv:plain", "جابه‌جایی"); !hasButton(m.kb, "ربات اصلی") || !hasButton(m.kb, "اعتباری شود") {
		t.Fatalf("moves: %+v", m.kb)
	}
	step("a:rto:plain:bot", "به دستهٔ 🛒 ربات اصلی رفت")
	if m = step("a:rto:plain:under", "زیر کدام نمایندهٔ ویژه"); !hasButton(m.kb, "spec") {
		t.Fatalf("specials: %+v", m.kb)
	}
	step("a:rsb:plain:0", "حالا زیر <b>spec</b>")
	step("a:rfm:plain:credit", "اعتباری شد")
	if s.RepFinMode(ctx, "plain") != "credit" {
		t.Fatal("not on credit")
	}
	step("a:rto:spec:normal", "پنل فروخته‌شده زیر آن است")
	step("a:ren:plain:0", "خاموش شود؟")
	step("a:renok:plain:0", "خاموش شد")
	reps, _ := s.Reps(ctx)
	for _, r := range reps {
		if r.ID == "plain" && r.Enabled {
			t.Fatal("still on")
		}
	}
	step("a:rc:plain:50:0", "اضافه شد")
	// The special list has the panels it sold under it; the report and the
	// debt limit of a special reseller on credit.
	if m = step("a:rg:special:0", "ویژه"); !strings.Contains(m.text, "└") || !hasButton(m.kb, "└") {
		t.Fatalf("special list: %s", m.text)
	}
	step("a:rrep:7", "گزارش نماینده‌ها")
	if m = step("a:rv:spec", "سقف بدهی: بدون سقف"); !hasButton(m.kb, "سقف بدهی") {
		t.Fatalf("debt limit button: %+v", m.kb)
	}
	step("a:rdc:spec", "یعنی بدون سقف")
	b.Handle(ctx, msg(owner, "5000000"))
	find(t, api.take(), owner, "سقف بدهی: ۵٬۰۰۰٬۰۰۰ تومان")
	if s.ResaleOf(ctx, "spec").DebtCap != 5_000_000 {
		t.Fatal("limit not saved")
	}
	step("a:rdcset:spec:0", "سقف بدهی: بدون سقف")
}
