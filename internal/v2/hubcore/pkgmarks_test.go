package hubcore

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A package the owner alone sells is in the owner's shop and in no
// reseller's: not in its list, not in its prices, and not to be ordered by
// its id. One that only charges opens no new panel. Both marks survive the
// package list being saved again.
func TestPackageMarks(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutCard(ctx, CardInfo{Number: "6037000011112222"})
	// Marked before it exists, so it is never on sale in a reseller's shop.
	if err := s.SetPackageOwnerOnly(ctx, "small", true); err != nil {
		t.Fatal(err)
	}
	sale := RepSale{Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, CanDelete: true}, {ID: "small", GB: 100, Price: 250_000, CanDelete: true}}, WholesaleTB: 1_300_000, Enabled: true}
	if err := s.PutRepSale(ctx, sale); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.AdjustCredit(ctx, "o", "ali", 100<<30, 0, "")
	_ = s.PutCardFor(ctx, "ali", CardInfo{Number: "6037000033334444"})
	if err := s.PutResaleOwner(ctx, "ali", true, false, 0); err != nil {
		t.Fatal(err)
	}
	ids := func(list []RepPackage) string {
		out := ""
		for _, p := range list {
			out += p.ID + " "
		}
		return out
	}
	if got := ids(s.PackagesFor(ctx, "")); got != "tb small " {
		t.Fatalf("the owner sells all: %q", got)
	}
	if got := ids(s.PackagesFor(ctx, "ali")); got != "tb " {
		t.Fatalf("a reseller's packages: %q", got)
	}
	if got := ids(s.ResalePackages(ctx, "ali")); got != "tb " {
		t.Fatalf("a reseller's shop: %q", got)
	}
	if v := s.ResaleViewOf(ctx, "ali"); len(v.Packages) != 1 || v.Packages[0].ID != "tb" {
		t.Fatalf("a reseller's prices: %+v", v.Packages)
	}
	// Ordered by its id in the reseller's shop: there is no such package.
	if _, err := s.CreateRepOrder(ctx, "ali", 900, "C", "", "cust-one", "small"); err == nil {
		t.Fatal("a reseller's customer ordered the owner's own package")
	}
	if _, err := s.CreateRepOrder(ctx, "ali", 900, "C", "", "cust-one", "tb"); err != nil {
		t.Fatalf("the reseller's own package: %v", err)
	}
	// In the owner's shop it is a package like any other.
	if o, err := s.CreateRepOrder(ctx, "", 901, "C", "", "cust-two", "small"); err != nil || o.GB != 100 || o.Price != 250_000 {
		t.Fatalf("the owner's shop: %v %+v", err, o)
	}
	// For charging only: no new panel is opened with it, in the owner's shop
	// either; a panel that exists is charged with it.
	if err := s.SetPackageTopupOnly(ctx, "small", true); err != nil {
		t.Fatal(err)
	}
	if got := ids(s.ForNewPanel(ctx, s.PackagesFor(ctx, ""))); got != "tb " {
		t.Fatalf("packages for a new panel: %q", got)
	}
	if _, err := s.CreateRepOrder(ctx, "", 902, "C", "", "cust-three", "small"); err == nil {
		t.Fatal("a new panel was ordered with a package that only charges")
	}
	if o, err := s.CreateRepOrder(ctx, "", 902, "C", "ali", "", "small"); err != nil || o.Kind != "topup" || o.GB != 100 {
		t.Fatalf("charging a panel with it: %v %+v", err, o)
	}
	if o, err := s.CreateRepOrder(ctx, "", 902, "C", "", "cust-three", "tb"); err != nil || o.Kind != "new" {
		t.Fatalf("a new panel with a package for that: %v %+v", err, o)
	}
	// The list saved again (as the panel, the Mini App and the bot each do):
	// the mark stays.
	if err := s.PutRepSale(ctx, s.RepSale(ctx)); err != nil {
		t.Fatal(err)
	}
	if !s.OwnerOnlyPackages(ctx)["small"] || !s.TopupOnlyPackages(ctx)["small"] || len(s.PackagesFor(ctx, "ali")) != 1 {
		t.Fatal("the marks were lost with a save")
	}
	// A partner key with no packages named sells all but the owner's own; a
	// key the owner names it for sells it.
	open, err := s.CreatePartnerKey(ctx, PartnerKeyIn{Name: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(s.partnerPackages(ctx, open)); got != "tb " {
		t.Fatalf("a key with no packages named: %q", got)
	}
	named, err := s.CreatePartnerKey(ctx, PartnerKeyIn{Name: "named", Packages: &[]string{"small"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(s.partnerPackages(ctx, named)); got != "small " {
		t.Fatalf("a key the package is named for: %q", got)
	}
	// Lifted: the reseller sells it too.
	if err := s.SetPackageOwnerOnly(ctx, "small", false); err != nil {
		t.Fatal(err)
	}
	if got := ids(s.PackagesFor(ctx, "ali")); got != "tb small " {
		t.Fatalf("after lifting the mark: %q", got)
	}
	// A reseller with only the owner's own packages to sell has none.
	_ = s.SetPackageOwnerOnly(ctx, "small", true)
	_ = s.SetPackageOwnerOnly(ctx, "tb", true)
	if why := s.ResaleWhyOff(ctx, "ali"); why != "no_packages" {
		t.Fatalf("nothing a reseller may sell: %q", why)
	}
	// A deleted package's marks go with it; marks set for packages that are
	// still to be added (several at once) wait for them.
	_ = s.SetPackageTopupOnly(ctx, "small", true)
	for _, id := range []string{"new-a", "new-b"} {
		if err := s.SetPackageOwnerOnly(ctx, id, true); err != nil {
			t.Fatal(err)
		}
	}
	tb := RepPackage{ID: "tb", GB: 1024, Price: 2_500_000, CanDelete: true}
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{tb}, WholesaleTB: 1_300_000, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if m := s.OwnerOnlyPackages(ctx); m["small"] || !m["tb"] || !m["new-a"] || !m["new-b"] {
		t.Fatalf("marks after deleting a package: %v", m)
	}
	if s.TopupOnlyPackages(ctx)["small"] {
		t.Fatal("the deleted package's other mark stayed")
	}
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{tb, {ID: "new-a", GB: 100, Price: 250_000}, {ID: "new-b", GB: 200, Price: 500_000}},
		WholesaleTB: 1_300_000, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_ = s.SetPackageOwnerOnly(ctx, "tb", false)
	if got := ids(s.PackagesFor(ctx, "ali")); got != "tb " {
		t.Fatalf("packages marked before they were added: %q", got)
	}
	if s.SetPackageOwnerOnly(ctx, "", true) == nil {
		t.Fatal("a mark needs a package id")
	}
}
