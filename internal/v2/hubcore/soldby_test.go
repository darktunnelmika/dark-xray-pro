package hubcore

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// A panel bought from the main bot is handed to a special reseller: from
// then on its volume comes only from that reseller's bot, and the panel
// keeps being a free-standing reseller.
func TestPanelSellerNamedByOwner(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutCard(ctx, CardInfo{Number: "6037000011112222"})
	if err := s.PutRepSale(ctx, RepSale{Enabled: true, Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}}}, WholesaleTB: 1_300_000}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"ali", "free"} {
		_ = s.PutRep(ctx, Rep{ID: id, Name: id, Enabled: true})
	}
	_ = s.PutCardFor(ctx, "ali", CardInfo{Number: "6037000033334444"})
	if err := s.SetPanelSeller(ctx, "free", "ali"); !errors.Is(err, ErrPolicy) {
		t.Fatal("only a reseller allowed to sell panels can be named", err)
	}
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	if err := s.SetPanelSeller(ctx, "free", "ali"); err != nil || s.SellerOfPanel(ctx, "free") != "ali" {
		t.Fatal("named", err)
	}
	if s.IsSubSeller(ctx, "free") {
		t.Fatal("the panel stays free-standing, with all its features")
	}
	if _, err := s.CreateRepOrder(ctx, "", 501, "B", "free", "", "tb"); !errors.Is(err, ErrPolicy) {
		t.Fatal("the main bot no longer tops it up", err)
	}
	if _, err := s.CreateRepOrder(ctx, "ali", 501, "B", "free", "", "tb"); err != nil {
		t.Fatal("ali's bot tops it up", err)
	}
	list, _, err := s.SoldPanels(ctx, "ali")
	if err != nil || len(list) != 1 || list[0].ID != "free" {
		t.Fatalf("it shows among ali's sold panels: %v %v", list, err)
	}
	if err := s.SetSoldPanelEnabled(ctx, "ali", "free", false); err != nil {
		t.Fatal("ali may turn it off", err)
	}
	if err := s.SetSoldPanelEnabled(ctx, "", "free", true); err == nil {
		t.Fatal("nobody else")
	}
	// The seller loses the panel sale: the panel buys from the main store again.
	_ = s.PutResaleOwner(ctx, "ali", false, false, 0)
	if s.SellerOfPanel(ctx, "free") != "" {
		t.Fatal("back to the main store")
	}
	// A sub-seller already has its seller.
	_ = s.PutSeller(ctx, "free", Rep{ID: "kid", Name: "Kid", Enabled: true}, "", "")
	if err := s.SetPanelSeller(ctx, "kid", "ali"); err == nil {
		t.Fatal("a sub-seller keeps its reseller")
	}
	if err := s.SetPanelSeller(ctx, "free", ""); err != nil {
		t.Fatal("cleared", err)
	}
}
