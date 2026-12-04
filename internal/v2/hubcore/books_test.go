package hubcore

import (
	"context"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

func TestJalaliMonths(t *testing.T) {
	for _, m := range []string{"1404-12", "1405-01", "1405-06", "1405-07", "1405-09", "1406-12"} {
		from, to, err := jMonthRange(m)
		if err != nil || to <= from {
			t.Fatalf("%s: %d %d %v", m, from, to, err)
		}
		if got := jMonthOf(from); got != m {
			t.Fatalf("%s starts in %s", m, got)
		}
		if got := jMonthOf(to - 1); got != m {
			t.Fatalf("%s ends in %s", m, got)
		}
		if got := jMonthOf(to); got != jMonthShift(m, 1) {
			t.Fatalf("after %s comes %s, not %s", m, got, jMonthShift(m, 1))
		}
		if days := (to - from) / 86400; days < 29 || days > 31 {
			t.Fatalf("%s has %d days", m, days)
		}
	}
	if jMonthShift("1405-01", -1) != "1404-12" || jMonthShift("1404-12", 1) != "1405-01" {
		t.Fatal("months roll over the year")
	}
}

// TestBooks: the owner's money in a month comes from the main store's card
// orders, wallet top-ups and panel sales, plus what is entered by hand;
// a reseller's sales and wallet-paid orders are not the owner's new money;
// a monthly cost repeats; a row set aside stops counting; a connected
// shop's bought traffic is set against what its users used.
func TestBooks(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	at := now.Unix()
	month := jMonthOf(at)
	exec := func(q string, args ...any) int64 {
		t.Helper()
		r, err := s.db.Exec(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		return id
	}
	card := exec(`INSERT INTO pay_cards(seller,number,holder,bank) VALUES('','6037991234567890','Owner','Melli')`)
	order := exec(`INSERT INTO orders(product_id,seller,buyer,amount,status,created_unix,done_unix,method) VALUES('p','', 'sara',100000,'fulfilled',?,?,'manual')`, at, at)
	exec(`INSERT INTO pay_card_use(ref,seller,card_id,amount,state,unix,last4) VALUES(?, '', ?, 100000, 'paid', ?, '1111')`, OrderRef(order), card, at)
	exec(`INSERT INTO orders(product_id,seller,amount,status,created_unix,done_unix,method) VALUES('p','',50000,'fulfilled',?,?,'wallet')`, at, at)
	exec(`INSERT INTO orders(product_id,seller,amount,status,created_unix,done_unix,method) VALUES('p','ali',70000,'fulfilled',?,?,'manual')`, at, at)
	exec(`INSERT INTO orders(product_id,seller,amount,status,created_unix,done_unix,method) VALUES('p','',80000,'cancelled',?,?,'manual')`, at, at)
	topup := exec(`INSERT INTO toman_topups(seller,chat_id,amount,status,created_unix,done_unix) VALUES('',7,200000,'approved',?,?)`, at, at)
	exec(`INSERT INTO toman_topups(seller,chat_id,amount,status,created_unix,done_unix) VALUES('ali',7,90000,'approved',?,?)`, at, at)
	exec(`INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,receipt,decided_unix,seller) VALUES(?,9,'new','bob','p',10,300000,'approved','r.jpg',?,'')`, at, at)
	exec(`INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,receipt,decided_unix,seller) VALUES(?,9,'topup','bob','p',10,40000,'approved','',?,'')`, at, at)

	if err := s.SetUSDRate(ctx, 100000); err != nil {
		t.Fatal(err)
	}
	server, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: at, Kind: "cost", Category: "server", NodeID: "de-1", Currency: "usd", Foreign: 10, Monthly: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: at, Kind: "cost", Category: "domain", Amount: 500000}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Kind: "cost", Category: "server", NodeID: "nowhere", Amount: 1}); err == nil {
		t.Fatal("a cost for an unknown server")
	}

	// A connected shop paid 4,000,000 this month.
	exec(`INSERT INTO tenants(id,name,created_unix) VALUES('shop','Shop',?)`, at)
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: at, Kind: "tenant", Party: "nobody", Amount: 1}); err == nil {
		t.Fatal("a payment from an unknown shop")
	}
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: at, Kind: "tenant", Party: "shop"}); err == nil {
		t.Fatal("a payment of nothing")
	}
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: at, Kind: "tenant", Party: "shop", Amount: 4_000_000}); err != nil {
		t.Fatal(err)
	}

	b, err := s.BooksMonth(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Month != month || b.Current != month {
		t.Fatalf("month %s current %s want %s", b.Month, b.Current, month)
	}
	want := map[string]int64{"shop": 100000, "wallet": 200000, "panel": 300000, "tenant": 4_000_000}
	for k, v := range want {
		if b.BySource[k] != v {
			t.Fatalf("%s: %d want %d (%v)", k, b.BySource[k], v, b.BySource)
		}
	}
	if b.Income != 4_600_000 || b.Costs != 1_500_000 || b.Profit != 3_100_000 {
		t.Fatalf("income %d costs %d profit %d", b.Income, b.Costs, b.Profit)
	}
	if b.ByCat["server"] != 1_000_000 || b.ByCat["domain"] != 500_000 {
		t.Fatalf("costs by kind %v", b.ByCat)
	}
	if len(b.ByCard) != 1 || b.ByCard[0].Card != "7890" || b.ByCard[0].Amount != 100000 || b.ByCard[0].Holder != "Owner" {
		t.Fatalf("by card %+v", b.ByCard)
	}
	if len(b.Tenants) != 1 || b.Tenants[0].Paid != 4_000_000 || b.Tenants[0].MonthPaid != 4_000_000 || b.Tenants[0].Balance != -4_000_000 || b.Owed != 0 {
		t.Fatalf("tenant %+v owed %d", b.Tenants, b.Owed)
	}
	if len(b.Months) != 12 || b.Months[11].Month != month || b.Months[11].Income != b.Income || b.Months[11].Costs != b.Costs || b.Months[11].Traffic != b.Traffic {
		t.Fatalf("months %+v", b.Months)
	}

	// A receipt sent twice: set aside, it stops counting; back, it counts.
	if err := s.SetFinVoid(ctx, "boss", TopupRef(topup), "same receipt as #3", true); err != nil {
		t.Fatal(err)
	}
	if b, _ = s.BooksMonth(ctx, ""); b.Income != 4_400_000 || b.BySource["wallet"] != 0 {
		t.Fatalf("set aside: %d %v", b.Income, b.BySource)
	}
	if err := s.SetFinVoid(ctx, "boss", TopupRef(topup), "", false); err != nil {
		t.Fatal(err)
	}
	if b, _ = s.BooksMonth(ctx, ""); b.Income != 4_600_000 {
		t.Fatalf("counted again: %d", b.Income)
	}
	if err := s.SetFinVoid(ctx, "boss", "x:1", "", true); err == nil {
		t.Fatal("only automatic rows are set aside")
	}

	// Next month: only the monthly server cost, at the dollar rate of the day.
	next := jMonthShift(month, 1)
	if b, err = s.BooksMonth(ctx, next); err != nil || b.Income != 0 || b.Costs != 1_000_000 {
		t.Fatalf("next month: %d %d %v", b.Income, b.Costs, err)
	}
	_ = s.SetUSDRate(ctx, 120000)
	if b, _ = s.BooksMonth(ctx, next); b.Costs != 1_200_000 {
		t.Fatalf("new dollar rate: %d", b.Costs)
	}
	// A rate set in a later month leaves the closed month alone.
	saved := *now
	*now = now.AddDate(0, 0, 40)
	_ = s.SetUSDRate(ctx, 150000)
	if b, _ = s.BooksMonth(ctx, month); b.Costs != 1_700_000 || b.USDRate != 120000 {
		t.Fatalf("closed month changed: %d at %d", b.Costs, b.USDRate)
	}
	*now = saved
	// Stopped before the next month: it no longer counts there.
	e := FinEntry{ID: server, Unix: at, Kind: "cost", Category: "server", NodeID: "de-1", Currency: "usd", Foreign: 10, Monthly: true, Until: at + 1}
	if _, err := s.PutFinEntry(ctx, "boss", e); err != nil {
		t.Fatal(err)
	}
	if b, _ = s.BooksMonth(ctx, next); b.Costs != 0 {
		t.Fatalf("stopped cost still counts: %d", b.Costs)
	}
	if b, _ = s.BooksMonth(ctx, ""); b.Costs != 1_700_000 {
		t.Fatalf("this month at the new rate: %d", b.Costs)
	}
	if err := s.DeleteFinEntry(ctx, server); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFinEntry(ctx, server); err == nil {
		t.Fatal("deleted twice")
	}
}

// TestBooksTrafficMonthEdges: a UTC day of usage belongs to the Persian
// month its noon falls in, the same in the month view and the year chart.
func TestBooksTrafficMonthEdges(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	from, to, err := jMonthRange("1405-09")
	if err != nil {
		t.Fatal(err)
	}
	first, last := noonDay(from), noonDay(to-86400)
	before, after := noonDay(from-86400), noonDay(to)
	for _, d := range []string{before, first, last, after} {
		if _, err := s.db.Exec(`INSERT INTO usage_daily(email,node_id,day,up,down) VALUES('a','n',?,0,1000)`, d); err != nil {
			t.Fatal(err)
		}
	}
	b, err := s.BooksMonth(ctx, "1405-09")
	if err != nil {
		t.Fatal(err)
	}
	if b.Traffic != 2000 || b.Months[11].Traffic != 2000 {
		t.Fatalf("month %d, chart %d (days %s %s %s %s)", b.Traffic, b.Months[11].Traffic, before, first, last, after)
	}
}

// TestTenantBill: a connected shop's bill grows by each day's traffic at
// that day's price per GB from its first price on; payments come off it.
// Its traffic is counted when it arrives, so deleting a client later does
// not take it off the bill.
func TestTenantBill(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	if _, err := s.db.Exec(`INSERT INTO tenants(id,name,created_unix) VALUES('shop','Shop',?)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	day := func(back int) string { return now.UTC().AddDate(0, 0, -back).Format("2006-01-02") }
	const g = int64(1 << 30)
	for _, r := range []struct {
		node, day string
		bytes     int64
	}{{"de-1", day(3), g}, {"de-1", day(2), 2 * g}, {"de-1", day(1), g}, {"de-1", day(0), 2 * g}, {"fi-1", day(0), g}, {"de-1", day(0), 0}} {
		if _, err := s.db.Exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES('~shop',?,?,?) ON CONFLICT(seller,node_id,day) DO UPDATE SET bytes=bytes+excluded.bytes`, r.node, r.day, r.bytes); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutTenantPrice(ctx, "nobody", day(2), 100*1000); err == nil {
		t.Fatal("a price for an unknown shop")
	}
	if err := s.PutTenantPrice(ctx, "shop", "1405/09/05", 100*1000); err == nil {
		t.Fatal("a day that is not a date")
	}
	bill := func() TenantBill {
		t.Helper()
		b, err := s.BooksMonth(ctx, "")
		if err != nil || len(b.Tenants) != 1 {
			t.Fatalf("%+v %v", b.Tenants, err)
		}
		return b.Tenants[0]
	}
	if x := bill(); x.Charged != 0 || x.PerTB != 0 || len(x.Daily) != 4 {
		t.Fatalf("no price yet: %+v", x)
	}
	if err := s.PutTenantPrice(ctx, "shop", day(2), 100*1000); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTenantPrice(ctx, "shop", day(0), 200*1000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: now.Unix(), Kind: "tenant", Party: "shop", Amount: 500}); err != nil {
		t.Fatal(err)
	}
	x := bill()
	// day(3) is before the first price; 2 GB + 1 GB at 100, 3 GB at 200.
	if x.Charged != 900 || x.Bytes != 6*g || x.PerTB != 200*1000 || x.Prices[1].PerGB != 200 || x.Paid != 500 || x.Balance != 400 || x.TodayBytes != 3*g || x.TodayCharged != 600 {
		t.Fatalf("bill %+v", x)
	}
	if b, _ := s.BooksMonth(ctx, ""); b.Owed != 400 {
		t.Fatalf("owed %d", b.Owed)
	}
	if err := s.PutTenantPrice(ctx, "shop", day(0), -1); err != nil {
		t.Fatal(err)
	}
	if x = bill(); x.Charged != 600 || x.PerTB != 100*1000 {
		t.Fatalf("price taken back: %+v", x)
	}

	// Traffic arriving from a node is counted for the client's seller, and
	// stays there after the client is deleted.
	if err := s.PutClient(ctx, Client{Email: "t1", Enabled: true, VolumeBytes: -1, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE clients SET rep_id='~shop' WHERE email='t1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyUsage(ctx, "de-1", wire.UsageBatch{NodeID: "de-1", Seq: 1, ToUnix: now.Unix(), Traffic: []wire.UserTraffic{{Email: "t1", Up: g / 2, Down: g / 2}, {Email: "alice", Up: 10, Down: 5}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteClient(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if x = bill(); x.TodayBytes != 4*g || x.Charged != 700 {
		t.Fatalf("after the client left: %+v", x)
	}
	var main int64
	_ = s.db.QueryRow(`SELECT COALESCE(SUM(bytes),0) FROM seller_usage_daily WHERE seller=''`).Scan(&main)
	if main != 15 {
		t.Fatalf("the main store's day: %d", main)
	}
}

// TestTenantPricePerTB: a TB is 1000 of the panel's GB; 3 TB at 700,000.
func TestTenantPricePerTB(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO tenants(id,name,created_unix) VALUES('shop','Shop',?)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	today := now.UTC().Format("2006-01-02")
	if _, err := s.db.Exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES('~shop','n',?,?)`, today, int64(3000)<<30); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTenantPrice(ctx, "shop", today, 700_000); err != nil {
		t.Fatal(err)
	}
	b, err := s.BooksMonth(ctx, "")
	if err != nil || len(b.Tenants) != 1 {
		t.Fatal(err)
	}
	if x := b.Tenants[0]; x.Charged != 2_100_000 || x.PerTB != 700_000 || x.Prices[0].PerGB != 700 {
		t.Fatalf("%+v", x)
	}
}

// TestRepAccounts: a cash reseller's account is what it bought in the hub
// bot; a credit reseller's is its and its sub-sellers' traffic at its price
// from the first price on, against its payments. A reseller's wallet
// top-up is its money, not the store's; a test account's is not money.
func TestRepAccounts(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	at := now.Unix()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"cashy", "credy"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutSeller(ctx, "credy", Rep{ID: "kid", Name: "Kid", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE reps SET tg_chat=55 WHERE id='cashy'`)
	exec(`INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,receipt,decided_unix,seller) VALUES(?,55,'topup','cashy','p',1024,700000,'approved','r.jpg',?,'')`, at, at)
	exec(`INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,receipt,decided_unix,seller) VALUES(?,55,'topup','cashy','p',1024,650000,'approved','',?,'')`, at, at)
	exec(`INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,receipt,decided_unix,seller) VALUES(?,55,'topup','cashy','p',1024,999,'cancelled','r.jpg',?,'')`, at, at)
	exec(`INSERT INTO toman_topups(seller,chat_id,amount,status,created_unix,done_unix) VALUES('',55,300000,'approved',?,?)`, at, at)
	exec(`INSERT INTO toman_topups(seller,chat_id,amount,status,created_unix,done_unix) VALUES('',77,1000000000,'approved',?,?)`, at, at)
	exec(`INSERT INTO toman_wallet(seller,chat_id,unix,delta,kind) VALUES('',77,?,1000000000,'topup')`, at)
	exec(`INSERT INTO toman_wallet(seller,chat_id,unix,delta,kind) VALUES('',78,?,50000,'import')`, at)

	g := int64(1 << 30)
	day := func(back int) string { return now.UTC().AddDate(0, 0, -back).Format("2006-01-02") }
	for _, r := range []struct {
		seller, day string
		bytes       int64
	}{{"credy", day(2), 1000 * g}, {"credy", day(0), 500 * g}, {"kid", day(0), 500 * g}, {"cashy", day(0), 200 * g}} {
		exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES(?,'de-1',?,?)`, r.seller, r.day, r.bytes)
	}
	if err := s.SetRepFinMode(ctx, "kid", "credit"); err == nil {
		t.Fatal("a sub-seller is on its reseller's account")
	}
	if err := s.SetRepFinMode(ctx, "credy", "credit"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepPrice(ctx, "credy", day(1), 700_000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: at, Kind: "rep", Party: "credy", Amount: 200_000}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFinEntry(ctx, "boss", FinEntry{Unix: at, Kind: "rep", Party: "kid", Amount: 1}); err == nil {
		t.Fatal("a payment for a sub-seller")
	}
	b, err := s.BooksMonth(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	acc := map[string]RepAccount{}
	for _, r := range b.Reps {
		acc[r.ID] = r
	}
	if c := acc["cashy"]; c.Mode != "cash" || c.MonthSpent != 1_350_000 || c.MonthBought != 2048*g || len(c.Orders) != 2 || c.TodayBytes != 200*g || c.Balance != 0 {
		t.Fatalf("cash %+v", c)
	}
	// 1 TB today (its own and its sub-seller's) at 700,000; the day before the price is free.
	if c := acc["credy"]; c.Mode != "credit" || c.Charged != 700_000 || c.Paid != 200_000 || c.Balance != 500_000 || c.MonthBytes != 2000*g || len(c.Subs) != 1 {
		t.Fatalf("credit %+v", c)
	}
	if _, ok := acc["kid"]; ok {
		t.Fatal("a sub-seller listed on its own")
	}
	if b.OwedReps != 500_000 || b.Owed != 500_000 {
		t.Fatalf("owed %d %d", b.OwedReps, b.Owed)
	}
	// Money in: the card order (700,000), the reseller's top-up as its own,
	// the payment, and the big top-up until it is marked as a test.
	if b.BySource["panel"] != 700_000 || b.BySource["rep_wallet"] != 300_000 || b.BySource["rep"] != 200_000 || b.BySource["wallet"] != 1_000_000_000 {
		t.Fatalf("by source %v", b.BySource)
	}
	if b.Prepaid != 1_000_050_000 {
		t.Fatalf("prepaid %d", b.Prepaid)
	}
	if err := s.SetFinTest(ctx, "boss", 77, "my own test", true); err != nil {
		t.Fatal(err)
	}
	if b, _ = s.BooksMonth(ctx, ""); b.BySource["wallet"] != 0 || b.Prepaid != 50_000 {
		t.Fatalf("test left out: %v prepaid %d", b.BySource, b.Prepaid)
	}
	w, err := s.FinWallets(ctx)
	if err != nil || len(w.Customers) != 2 || !w.Customers[0].Test || w.Customers[0].TopUps != 1_000_000_000 || w.Tests != 1_000_000_000 || w.Total != 50_000 || w.Customers[1].Imported != 50_000 {
		t.Fatalf("wallets %+v %v", w, err)
	}
	// A panel it sold (named its seller) is charged at its wholesale price
	// when sold (creditsale.go), not by its traffic.
	exec(`INSERT INTO rep_resale(rep_id,allowed) VALUES('credy',1) ON CONFLICT(rep_id) DO UPDATE SET allowed=1`)
	if err := s.SetPanelSeller(ctx, "cashy", "credy"); err != nil {
		t.Fatal(err)
	}
	b, _ = s.BooksMonth(ctx, "")
	for _, r := range b.Reps {
		if r.ID == "credy" && (r.Charged != 700_000 || len(r.Panels) != 1) { // cashy's 200 GB is not on it
			t.Fatalf("with its sold panel %+v", r)
		}
	}
	exec(`INSERT INTO rep_charges(unix,rep_id,amount,order_id,note) VALUES(?,'credy',1500000,37,'panel order #37')`, now.Unix())
	b, _ = s.BooksMonth(ctx, "")
	for _, r := range b.Reps {
		if r.ID == "credy" && (r.Charged != 2_200_000 || r.PanelCharged != 1_500_000 || r.MonthPanelCharged != 1_500_000) {
			t.Fatalf("a panel sold on credit %+v", r)
		}
	}
	exec(`DELETE FROM rep_charges`)
	if err := s.SetRepFinMode(ctx, "cashy", "credit"); err != nil {
		t.Fatal(err)
	}
	b, _ = s.BooksMonth(ctx, "")
	for _, r := range b.Reps {
		if r.ID == "credy" && (r.Charged != 700_000 || len(r.Panels) != 0) {
			t.Fatalf("a credit panel billed twice %+v", r)
		}
	}
	if err := s.SetRepFinMode(ctx, "credy", "cash"); err != nil {
		t.Fatal(err)
	}
	if b, _ = s.BooksMonth(ctx, ""); b.OwedReps != 0 {
		t.Fatalf("back to cash still owes %d", b.OwedReps)
	}
}

// TestDebtPay: a credit reseller pays from the bot; the owner's approval
// records it on its account; a refusal does not; a cash reseller cannot.
// Reminders go to resellers over the threshold, every few days.
func TestDebtPay(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	for _, id := range []string{"credy", "cashy"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	today := now.UTC().Format("2006-01-02")
	if _, err := s.db.Exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES('credy','de-1',?,?)`, today, int64(2000)<<30); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDebtPay(ctx, "cashy", 9, 10000); err != ErrNotCredit {
		t.Fatalf("cash reseller: %v", err)
	}
	_ = s.SetRepFinMode(ctx, "credy", "credit")
	if _, err := s.CreateDebtPay(ctx, "credy", 9, 10000); err != ErrNotCredit {
		t.Fatalf("no price yet: %v", err)
	}
	_ = s.PutRepPrice(ctx, "credy", today, 700_000) // 2 TB → 1,400,000
	if _, err := s.CreateDebtPay(ctx, "credy", 9, 10); err == nil {
		t.Fatal("too small")
	}
	id, err := s.CreateDebtPay(ctx, "credy", 9, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.AwaitingDebtPay(ctx, 9); err != nil || got != id {
		t.Fatalf("awaiting %d %v", got, err)
	}
	if _, err := s.AttachDebtReceipt(ctx, id, 10, "f"); err == nil {
		t.Fatal("another chat's receipt")
	}
	if d, err := s.AttachDebtReceipt(ctx, id, 9, "f"); err != nil || d.Status != "pending" || !d.Receipt {
		t.Fatalf("receipt %+v %v", d, err)
	}
	d, err := s.DecideDebtPay(ctx, id, true, "boss")
	if err != nil || d.Status != "approved" || d.Balance != 400_000 {
		t.Fatalf("approved %+v %v", d, err)
	}
	if _, err := s.DecideDebtPay(ctx, id, true, "boss"); err == nil {
		t.Fatal("approved twice")
	}
	a, _ := s.RepAccountOf(ctx, "credy")
	if a.Paid != 1_000_000 || a.Balance != 400_000 || len(s.RepPayments(ctx, "credy", 3)) != 1 {
		t.Fatalf("account %+v", a)
	}
	id2, _ := s.CreateDebtPay(ctx, "credy", 9, 400_000)
	_, _ = s.AttachDebtReceipt(ctx, id2, 9, "g")
	if d, err := s.DecideDebtPay(ctx, id2, false, "boss"); err != nil || d.Status != "rejected" {
		t.Fatalf("rejected %+v %v", d, err)
	}
	if a, _ = s.RepAccountOf(ctx, "credy"); a.Balance != 400_000 {
		t.Fatalf("a refusal changed the balance: %d", a.Balance)
	}
	if list, _ := s.DebtPays(ctx, "", 10); len(list) != 2 {
		t.Fatalf("payments %+v", list)
	}

	if len(s.DebtsToRemind(ctx)) != 0 {
		t.Fatal("reminders while off")
	}
	_ = s.SetDebtRemindRule(ctx, DebtRemind{Over: 300_000, Days: 2})
	if r := s.DebtsToRemind(ctx); len(r) != 1 || r[0].ID != "credy" {
		t.Fatalf("remind %+v", r)
	}
	if len(s.DebtsToRemind(ctx)) != 0 {
		t.Fatal("reminded again at once")
	}
	*now = now.Add(49 * time.Hour)
	if len(s.DebtsToRemind(ctx)) != 1 {
		t.Fatal("not reminded after the interval")
	}
	_ = s.SetDebtRemindRule(ctx, DebtRemind{Over: 5_000_000, Days: 2})
	*now = now.Add(49 * time.Hour)
	if len(s.DebtsToRemind(ctx)) != 0 {
		t.Fatal("reminded under the threshold")
	}
}
