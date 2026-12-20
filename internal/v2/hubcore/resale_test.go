package hubcore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResaleWalletBillsAndLock(t *testing.T) {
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
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}, CanDelete: true}, {ID: "half", GB: 500, Price: 1_300_000}}, WholesaleTB: 1_300_000}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.AdjustCredit(ctx, "o", "ali", 100<<30, 0, "")
	_ = s.PutCardFor(ctx, "ali", CardInfo{Number: "6037000033334444"})
	if s.ResaleOn(ctx, "ali") {
		t.Fatal("resale is off until the owner allows it")
	}
	if err := s.PutResaleOwner(ctx, "ali", true, false, 0); err != nil {
		t.Fatal(err)
	}
	if !s.ResaleOn(ctx, "ali") {
		t.Fatal("allowed, priced and with a card: on")
	}
	tb := s.RepSale(ctx).Packages[0]
	if c := s.Wholesale(ctx, "ali", tb); c != 1_300_000 {
		t.Fatal("wholesale of 1 TB", c)
	}
	if c := s.Wholesale(ctx, "ali", s.RepSale(ctx).Packages[1]); c != 635_000 {
		t.Fatal("wholesale of 500 GB is per TB, rounded up to 1000", c)
	}
	if r := s.Retail(ctx, "ali", tb); r != 2_500_000 {
		t.Fatal("no own price: the owner's", r)
	}
	if err := s.PutResaleRep(ctx, "ali", true, map[string]int64{"tb": 1_000_000}); err == nil {
		t.Fatal("a price below wholesale is refused")
	}
	if err := s.PutResaleRep(ctx, "ali", true, map[string]int64{"tb": 2_200_000}); err != nil || s.Retail(ctx, "ali", tb) != 2_200_000 {
		t.Fatal("own price", err)
	}
	// A per-reseller wholesale price wins over the general one.
	_ = s.PutResaleOwner(ctx, "ali", true, false, 1_200_000)
	if c := s.Wholesale(ctx, "ali", tb); c != 1_200_000 {
		t.Fatal("own wholesale", c)
	}
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)

	order := func(chat int64, name string) RepOrder {
		o, err := s.CreateRepOrder(ctx, "ali", chat, "C", "", name, "tb")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AttachRepReceipt(ctx, o.ID, chat, "f"); err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := order(900, "cust-one")
	if o.Price != 2_200_000 || o.Cost != 1_300_000 || o.Seller != "ali" {
		t.Fatalf("order: %+v", o)
	}
	if _, err := s.ApproveRepOrder(ctx, "t", "", o.ID); err == nil {
		t.Fatal("the main bot cannot approve a reseller's order")
	}
	if _, err := s.ApproveRepOrder(ctx, "t", "ali", o.ID); !errors.Is(err, ErrFunds) {
		t.Fatal("empty wallet, no credit", err)
	}
	// Credit allowed: one bill, the panel under ali with the owner's credit.
	_ = s.PutResaleOwner(ctx, "ali", true, true, 0)
	res, err := s.ApproveRepOrder(ctx, "t", "ali", o.ID)
	if err != nil || res.Bill == 0 {
		t.Fatal("billed", res, err)
	}
	if s.IsSubSeller(ctx, "cust-one") || s.SellerOfPanel(ctx, "cust-one") != "ali" || !s.SoldPanelOf(ctx, "ali", "cust-one") ||
		s.RepCredit(ctx, "cust-one") != 1024<<30 || s.RepCredit(ctx, "ali") != 100<<30 {
		t.Fatal("the sold panel is free-standing, topped up from ali, with the package credit; ali's own credit is untouched")
	}
	// A second sale while a bill is open needs the wallet.
	o2 := order(902, "cust-two")
	if _, err := s.ApproveRepOrder(ctx, "t", "ali", o2.ID); !errors.Is(err, ErrFunds) {
		t.Fatal("one open bill at most", err)
	}
	// Overdue: ali cannot spend credit; its clients and sub-sellers are left alone.
	mk := func(email string) error {
		return s.RepPutClient(ctx, "ali", "ali", Client{Email: email, Enabled: true, VolumeBytes: 1 << 30, DurationSeconds: 86400, Inbounds: []string{"in1"}}, "volume")
	}
	if err := mk("c1"); err != nil {
		t.Fatal(err)
	}
	if len(s.BillNotices(ctx)) != 0 {
		t.Fatal("no reminder a day before")
	}
	now = now.Add(13 * time.Hour)
	if n := s.BillNotices(ctx); len(n) != 1 || n[0].Stage != 1 || !s.ClaimBillNotice(ctx, n[0].Bill.ID, 1) || s.ClaimBillNotice(ctx, n[0].Bill.ID, 1) {
		t.Fatal("12 hours left: one reminder, claimed once", n)
	}
	now = now.Add(12 * time.Hour)
	if !s.RepLocked(ctx, "ali") {
		t.Fatal("overdue")
	}
	if err := mk("c2"); !errors.Is(err, ErrPolicy) {
		t.Fatal("locked reseller made a client", err)
	}
	if l := s.OverdueToTell(ctx); len(l) != 1 || len(s.OverdueToTell(ctx)) != 0 {
		t.Fatal("the owner is told once")
	}
	if _, err := s.ApproveRepOrder(ctx, "t", "ali", o2.ID); err == nil {
		t.Fatal("locked reseller sold a panel")
	}
	// A top-up pays the bill and unlocks.
	w, err := s.CreateRepWalletOrder(ctx, 901, "Ali", "ali", 1_500_000)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.AttachRepReceipt(ctx, w.ID, 901, "f")
	wr, err := s.ApproveRepOrder(ctx, "owner", "", w.ID)
	if err != nil || wr.Wallet != 200_000 || len(wr.Settled) != 1 {
		t.Fatal("top-up settles the bill", wr, err)
	}
	if s.RepLocked(ctx, "ali") || mk("c3") != nil {
		t.Fatal("paid: unlocked")
	}
	// The owner can close a bill by hand.
	_, _, _ = s.RepWalletAdjust(ctx, "owner", "ali", -200_000, "")
	_, _ = s.ApproveRepOrder(ctx, "t", "ali", o2.ID)
	open, _ := s.RepBills(ctx, "ali", true, 5)
	if len(open) != 1 || s.CloseRepBill(ctx, "owner", open[0].ID, false) != nil || s.RepLocked(ctx, "ali") {
		t.Fatal("forgiven bill", open)
	}
}

func TestResellerSellsFromItsPanel(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutRepSale(ctx, RepSale{Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}}}, WholesaleTB: 1_300_000})
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	if _, err := s.SellPanel(ctx, "ali", "ali", "", "shop-x", "Shop X", "tb"); err == nil {
		t.Fatal("not allowed")
	}
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0) // no card and no bot needed from the panel
	if _, err := s.SellPanel(ctx, "ali", "ali", "", "shop-x", "Shop X", "tb"); !errors.Is(err, ErrFunds) {
		t.Fatal("no wallet", err)
	}
	_, _, _ = s.RepWalletAdjust(ctx, "owner", "ali", 3_000_000, "")
	res, err := s.SellPanel(ctx, "ali", "ali", "", "shop-x", "Shop X", "tb")
	if err != nil || res.Password == "" || s.IsSubSeller(ctx, "shop-x") || s.SellerOfPanel(ctx, "shop-x") != "ali" || s.RepCredit(ctx, "shop-x") != 1024<<30 {
		t.Fatal("sold", res, err)
	}
	if _, err := s.SellPanel(ctx, "ali", "ali", "shop-x", "", "", "tb"); err != nil || s.RepCredit(ctx, "shop-x") != 2048<<30 || s.RepWallet(ctx, "ali") != 400_000 {
		t.Fatal("top-up", err, s.RepWallet(ctx, "ali"))
	}
	// An ordinary sub-seller is not a sold panel.
	_ = s.PutSeller(ctx, "ali", Rep{ID: "sub-y", Name: "Y", Enabled: true}, "", "")
	list, st, err := s.SoldPanels(ctx, "ali")
	if err != nil || len(list) != 1 || list[0].ID != "shop-x" || list[0].TopUps != 1 || list[0].Paid != 5_000_000 || st.MonthSales != 2 || st.MonthCost != 2_600_000 {
		t.Fatalf("sold panels %+v %+v %v", list, st, err)
	}
	if err := s.SetSoldPanelEnabled(ctx, "ali", "shop-x", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSoldPanelEnabled(ctx, "bob", "shop-x", false); err == nil {
		t.Fatal("another reseller's panel")
	}
	if l, _ := s.ResaleOverview(ctx); len(l) != 1 || l[0].Stats.Panels != 1 || l[0].Stats.Active != 0 {
		t.Fatalf("overview %+v", l)
	}
}

// A debt limit lets several bills stay open while their total fits it.
func TestResaleDebtLimit(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutCard(ctx, CardInfo{Number: "6037000011112222"})
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}}}, WholesaleTB: 1_300_000}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutCardFor(ctx, "ali", CardInfo{Number: "6037000033334444"})
	if err := s.PutResaleOwner(ctx, "ali", true, true, 0); err != nil {
		t.Fatal(err)
	}
	order := func(chat int64, name string) RepOrder {
		o, err := s.CreateRepOrder(ctx, "ali", chat, "C", "", name, "tb")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AttachRepReceipt(ctx, o.ID, chat, "f"); err != nil {
			t.Fatal(err)
		}
		return o
	}
	if _, err := s.ApproveRepOrder(ctx, "t", "ali", order(901, "shop-a").ID); err != nil {
		t.Fatal("first sale on credit", err)
	}
	o2 := order(902, "shop-b")
	if _, err := s.ApproveRepOrder(ctx, "t", "ali", o2.ID); !errors.Is(err, ErrFunds) {
		t.Fatal("no limit set: one open bill at a time", err)
	}
	if err := s.SetResaleDebtCap(ctx, "ali", 2_599_999); err != nil || s.ResaleOf(ctx, "ali").DebtCap != 2_599_999 {
		t.Fatal("debt limit", err)
	}
	if _, err := s.ApproveRepOrder(ctx, "t", "ali", o2.ID); !errors.Is(err, ErrFunds) || !strings.Contains(err.Error(), "debt limit") {
		t.Fatal("two bills would pass the limit", err)
	}
	_ = s.SetResaleDebtCap(ctx, "ali", 2_600_000)
	if res, err := s.ApproveRepOrder(ctx, "t", "ali", o2.ID); err != nil || res.Bill == 0 {
		t.Fatal("a second bill fits the limit", res, err)
	}
	if s.SetResaleDebtCap(ctx, "ali", -1) == nil || s.SetResaleDebtCap(ctx, "nobody", 1) == nil {
		t.Fatal("no negative limit, no unknown reseller")
	}
}

// TestResaleOnCreditAccount: a special reseller on credit in the books
// sells without bills: the wholesale price goes on its account (no lock),
// up to a debt limit when one is set (0 = none); an open bill it had
// becomes a charge when it is put on credit; a refund takes the charge back.
func TestResaleOnCreditAccount(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutCard(ctx, CardInfo{Number: "6037000011112222"})
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}}}, WholesaleTB: 1_500_000}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutCardFor(ctx, "ali", CardInfo{Number: "6037000033334444"})
	if err := s.PutResaleOwner(ctx, "ali", true, true, 0); err != nil {
		t.Fatal(err)
	}
	order := func(chat int64, name string) RepOrder {
		o, err := s.CreateRepOrder(ctx, "ali", chat, "C", "", name, "tb")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AttachRepReceipt(ctx, o.ID, chat, "f"); err != nil {
			t.Fatal(err)
		}
		return o
	}
	// Still cash: the first sale is a bill.
	res, err := s.ApproveRepOrder(ctx, "t", "ali", order(901, "shop-a").ID)
	if err != nil || res.Bill == 0 || res.Debt != 0 {
		t.Fatal("a bill while cash", res, err)
	}
	// On credit: the open bill moves to the account; no bill is open.
	if err := s.SetRepFinMode(ctx, "ali", "credit"); err != nil {
		t.Fatal(err)
	}
	if bills, _ := s.RepBills(ctx, "ali", true, 5); len(bills) != 0 {
		t.Fatalf("bills left open: %+v", bills)
	}
	a, _ := s.RepAccountOf(ctx, "ali")
	if a.Balance != 1_500_000 || a.PanelCharged != 1_500_000 {
		t.Fatalf("the bill as debt: %+v", a)
	}
	// Two more sales without any limit: the account goes on.
	for i, name := range []string{"shop-b", "shop-c"} {
		res, err := s.ApproveRepOrder(ctx, "t", "ali", order(int64(902+i), name).ID)
		if err != nil || res.Debt == 0 || res.Bill != 0 {
			t.Fatal("a sale on credit", name, res, err)
		}
	}
	if a, _ = s.RepAccountOf(ctx, "ali"); a.Balance != 4_500_000 || len(s.RepCharges(ctx, "ali", 10)) != 3 {
		t.Fatalf("three panels on the account: %+v", a)
	}
	if err := repStopQ(ctx, s.ro, "ali", s.now().Unix()+10*86400); err != nil {
		t.Fatal("a credit account never locks the sale", err)
	}
	// A limit: one more would pass it.
	_ = s.SetResaleDebtCap(ctx, "ali", 5_000_000)
	o := order(910, "shop-d")
	if _, err := s.ApproveRepOrder(ctx, "t", "ali", o.ID); !errors.Is(err, ErrFunds) || !strings.Contains(err.Error(), "the account would pass the debt limit") {
		t.Fatal("past the limit", err)
	}
	_ = s.SetResaleDebtCap(ctx, "ali", 0)
	if res, err = s.ApproveRepOrder(ctx, "t", "ali", o.ID); err != nil || res.Debt == 0 {
		t.Fatal("0 is no limit", res, err)
	}
	// A refund takes the charge off again.
	s.refundResale(ctx, "ali", o.ID, 1_500_000, -res.Debt)
	if a, _ = s.RepAccountOf(ctx, "ali"); a.Balance != 4_500_000 {
		t.Fatalf("refund: %+v", a)
	}
	// The report has the panels and the debt.
	r, err := s.RepSalesReport(ctx, 30)
	if err != nil || r.Owed != 4_500_000 {
		t.Fatalf("report: %+v %v", r, err)
	}
	for _, x := range r.Rows {
		if x.ID == "ali" && (x.Panels != 4 || !x.Credit || !x.Special || x.Balance != 4_500_000 || x.Tab != RepGroupSpecial) {
			t.Fatalf("ali in the report: %+v", x)
		}
	}
}

// TestPanelBillingChoice: the buyer picks the new panel's type before it is
// decided; approving makes it so; the panel switches later; a top-up and a
// decided order cannot change it.
func TestPanelBillingChoice(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutCard(ctx, CardInfo{Number: "6037000011112222"})
	if err := s.PutRepSale(ctx, RepSale{Enabled: true, Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 1_600_000, Inbounds: []string{"in1"}}}}); err != nil {
		t.Fatal(err)
	}
	buy := func(chat int64, name string, usage bool) RepOrder {
		o, err := s.CreateRepOrder(ctx, "", chat, "C", "", name, "tb")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetRepOrderBilling(ctx, o.ID, chat, usage); err != nil {
			t.Fatal(err)
		}
		if s.SetRepOrderBilling(ctx, o.ID, chat+1, usage) == nil {
			t.Fatal("another chat changed the order")
		}
		if _, err := s.AttachRepReceipt(ctx, o.ID, chat, "f"); err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := buy(801, "use-shop", true)
	if _, err := s.ApproveRepOrder(ctx, "owner", "", o.ID); err != nil {
		t.Fatal(err)
	}
	if !s.RepUsageBilling(ctx, "use-shop") || s.RepCredit(ctx, "use-shop") != 1024<<30 {
		t.Fatalf("usage panel: %v %d", s.RepUsageBilling(ctx, "use-shop"), s.RepCredit(ctx, "use-shop"))
	}
	if s.SetRepOrderBilling(ctx, o.ID, 801, false) == nil {
		t.Fatal("a decided order changed")
	}
	o2 := buy(802, "vol-shop", false)
	if _, err := s.ApproveRepOrder(ctx, "owner", "", o2.ID); err != nil {
		t.Fatal(err)
	}
	if s.RepUsageBilling(ctx, "vol-shop") {
		t.Fatal("a volume panel on usage")
	}
	// The panel switches itself later.
	if out, err := s.SetRepUsageBilling(ctx, "tg:802", "vol-shop", true); err != nil || !out.Changed || !s.RepUsageBilling(ctx, "vol-shop") {
		t.Fatal("switch", out, err)
	}
	// A top-up keeps the type and cannot pick one.
	tp, err := s.CreateRepOrder(ctx, "", 801, "C", "use-shop", "", "tb")
	if err != nil {
		t.Fatal(err)
	}
	if s.SetRepOrderBilling(ctx, tp.ID, 801, false) == nil {
		t.Fatal("a top-up picked a type")
	}
}

// The reseller's panel says why its bot does not sell panels.
func TestResaleWhyOff(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	want := func(w, msg string) {
		t.Helper()
		if g := s.ResaleWhyOff(ctx, "ali"); g != w || s.ResaleOn(ctx, "ali") != (w == "") || s.ResaleViewOf(ctx, "ali").Why != w {
			t.Fatalf("%s: got %q, want %q", msg, g, w)
		}
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	want("not_allowed", "nothing set")
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	want("no_packages", "allowed, the owner has no package")
	// Packages without a general wholesale price, and none of its own: the
	// case of a reseller made special with the price left empty.
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000}}}); err != nil {
		t.Fatal(err)
	}
	want("no_price", "no wholesale price")
	_ = s.PutResaleOwner(ctx, "ali", true, false, 500_000)
	want("no_card", "priced, no card")
	_ = s.PutCardFor(ctx, "ali", CardInfo{Number: "6037000033334444"})
	want("", "all set")
	_ = s.PutResaleRep(ctx, "ali", false, nil)
	want("self_off", "the reseller turned it off")
	_ = s.PutResaleRep(ctx, "ali", true, nil)
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: false})
	want("panel_off", "its panel is off")
	if s.ResaleWhyOff(ctx, "") != "not_allowed" {
		t.Fatal("the main panel is not a reseller")
	}
}

// A special reseller changes the limits of a panel it sold, inside the
// package's own limits, and keeps a note on it.
func TestSoldPanelLimitsAndNote(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{{ID: "tb", GB: 1024, Price: 2_500_000, Inbounds: []string{"in1"}, MaxClients: 50, CanDelete: true}}, WholesaleTB: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutRep(ctx, Rep{ID: "sara", Name: "Sara", Enabled: true})
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	_ = s.PutResaleOwner(ctx, "sara", true, false, 0)
	_, _, _ = s.RepWalletAdjust(ctx, "owner", "ali", 3_000_000, "")
	if _, err := s.SellPanel(ctx, "ali", "ali", "", "shop-x", "Shop X", "tb"); err != nil {
		t.Fatal(err)
	}
	find := func() SoldPanel {
		t.Helper()
		list, _, err := s.SoldPanels(ctx, "ali")
		if err != nil || len(list) != 1 {
			t.Fatal("sold panels", list, err)
		}
		return list[0]
	}
	if p := find(); p.MaxClients != 50 || p.CeilClients != 50 || p.CeilDays != 0 || p.Fixed || p.Buyer != "Shop X" {
		t.Fatalf("the package's limits are the panel's and its ceiling: %+v", p)
	}
	// Tighter is fine; a free limit where the package has none is fine.
	if err := s.SetSoldPanelLimits(ctx, "ali", "shop-x", 20, 90, 100); err != nil {
		t.Fatal(err)
	}
	pol, _ := s.RepPolicyOf(ctx, "shop-x")
	if pol.MaxClients != 20 || pol.MaxDays != 90 || pol.MaxClientGB != 100 || !pol.CanDelete || len(pol.Inbounds) != 1 {
		t.Fatalf("only the three limits change: %+v", pol)
	}
	// Past the package, or no limit where the package has one: refused.
	for _, n := range []int64{51, 0} {
		if err := s.SetSoldPanelLimits(ctx, "ali", "shop-x", n, 0, 0); !errors.Is(err, ErrPolicy) {
			t.Fatal("above the package", n, err)
		}
	}
	if err := s.SetSoldPanelLimits(ctx, "ali", "shop-x", 50, 0, 0); err != nil {
		t.Fatal("back to the package's own", err)
	}
	if err := s.SetSoldPanelLimits(ctx, "ali", "shop-x", -1, 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatal("negative", err)
	}
	// Someone else's panel, and its own panel, are not its to change.
	if err := s.SetSoldPanelLimits(ctx, "sara", "shop-x", 10, 0, 0); !errors.Is(err, ErrNotFound) {
		t.Fatal("another seller", err)
	}
	if err := s.SetSoldPanelNote(ctx, "sara", "shop-x", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatal("another seller's note", err)
	}
	if err := s.SetSoldPanelNote(ctx, "ali", "shop-x", "  پسرعمهٔ رضا، ماهانه تسویه  "); err != nil || find().Note != "پسرعمهٔ رضا، ماهانه تسویه" {
		t.Fatal("note", err, find().Note)
	}
	if err := s.SetSoldPanelNote(ctx, "ali", "shop-x", strings.Repeat("ن", 201)); !errors.Is(err, ErrInvalid) {
		t.Fatal("a long note", err)
	}
	// A panel the owner made by hand and named ali the seller of: its
	// limits are the owner's.
	_ = s.PutRep(ctx, Rep{ID: "hand", Name: "Hand", Enabled: true})
	if _, err := s.db.ExecContext(ctx, `UPDATE reps SET sold_by='ali' WHERE id='hand'`); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SoldPanelCeil(ctx, "hand"); ok {
		t.Fatal("no package behind it")
	}
	if err := s.SetSoldPanelLimits(ctx, "ali", "hand", 5, 0, 0); !errors.Is(err, ErrPolicy) {
		t.Fatal("the owner's limits", err)
	}
	if err := s.SetSoldPanelNote(ctx, "ali", "hand", "ok"); err != nil {
		t.Fatal("a note is still its own", err)
	}
}

// A special reseller makes and charges a panel with a volume of its own
// choice: the package gives the settings, the wallet pays per TB.
func TestSellPanelCustomVolume(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{
		{ID: "tb", GB: 1024, Price: 2_048_000, Inbounds: []string{"in1"}, MaxClients: 50, AllowUnlimited: true, Units: 5},
		{ID: "term", GB: 500, Price: 900_000, Days: 30},
	}, WholesaleTB: 1_024_000}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	_, _, _ = s.RepWalletAdjust(ctx, "owner", "ali", 1_000_000, "")
	// Below the least volume, and a package with a term below its own volume.
	if _, err := s.SellPanelCustom(ctx, "ali", "ali", "", "shop-x", "X", "tb", false, 99, 0); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "custom volume is 100 GB") {
		t.Fatal("below 100 GB", err)
	}
	if _, err := s.SellPanelCustom(ctx, "ali", "ali", "", "shop-x", "X", "term", false, 300, 0); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "custom volume is 500 GB") {
		t.Fatal("a term is not sold under its package", err)
	}
	if msg, _ := miniFa(fmt.Errorf("%w: custom volume is %d GB or more", ErrInvalid, 100)); !strings.Contains(msg, "۱۰۰ گیگ") {
		t.Fatal("the message names the least volume", msg)
	}
	// 300 GB on the tb package: 300,000 wholesale, the package's price in
	// proportion (600,000), its limits, no unlimited units.
	res, err := s.SellPanelCustom(ctx, "ali", "ali", "", "shop-x", "X", "tb", false, 300, 0)
	if err != nil || res.Order.Cost != 300_000 || res.Order.Price != 600_000 || res.Order.GB != 300 {
		t.Fatalf("custom sale: %+v %v", res.Order, err)
	}
	if s.RepWallet(ctx, "ali") != 700_000 || s.RepCredit(ctx, "shop-x") != 300<<30 {
		t.Fatal("wallet and credit", s.RepWallet(ctx, "ali"), s.RepCredit(ctx, "shop-x"))
	}
	pol, _ := s.RepPolicyOf(ctx, "shop-x")
	var units int64
	_ = s.ro.QueryRowContext(ctx, `SELECT unlimited_units FROM reps WHERE id='shop-x'`).Scan(&units)
	if pol.MaxClients != 50 || len(pol.Inbounds) != 1 || units != 0 {
		t.Fatalf("the package's settings, no units: %+v units=%d", pol, units)
	}
	if c, ok := s.SoldPanelCeil(ctx, "shop-x"); !ok || c.MaxClients != 50 {
		t.Fatal("its ceiling is the package's", c, ok)
	}
	// A top-up of 150 GB with what the buyer paid; a price under the cost is refused.
	if _, err := s.SellPanelCustom(ctx, "ali", "ali", "shop-x", "", "", "tb", false, 150, 100_000); !errors.Is(err, ErrPolicy) {
		t.Fatal("a price below the wholesale", err)
	}
	res, err = s.SellPanelCustom(ctx, "ali", "ali", "shop-x", "", "", "tb", false, 150, 400_000)
	if err != nil || res.Order.Cost != 150_000 || res.Order.Price != 400_000 || s.RepCredit(ctx, "shop-x") != 450<<30 || s.RepWallet(ctx, "ali") != 550_000 {
		t.Fatalf("custom top-up: %+v %v", res.Order, err)
	}
	// The wallet does not cover it: refused, nothing made.
	if _, err := s.SellPanelCustom(ctx, "ali", "ali", "", "shop-y", "Y", "tb", false, 2000, 0); !errors.Is(err, ErrFunds) {
		t.Fatal("no funds", err)
	}
	if !s.RepNameFree(ctx, "shop-y") {
		t.Fatal("a refused sale leaves no panel")
	}
	// A customer's own order in the bot stays by package.
	if _, err := s.createRepOrderGB(ctx, "ali", 77, "c", "", "shop-z", "tb", false, 300, 0); !errors.Is(err, ErrPolicy) && !errors.Is(err, ErrNotFound) {
		t.Fatal("only the reseller's own sale takes a custom volume", err)
	}
	if v := s.ResaleViewOf(ctx, "ali"); len(v.Packages) != 2 || v.Packages[0].CustomMin != 100 || v.Packages[1].CustomMin != 500 || v.Packages[1].Days != 30 {
		t.Fatalf("the view carries the least custom volume: %+v", v.Packages)
	}
}
