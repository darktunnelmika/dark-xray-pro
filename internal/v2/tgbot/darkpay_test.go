package tgbot

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

func groupRial(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func bluDeposit(rial, balance int64) string {
	return "بلو\nواریز پول\nعلی عزیز،" + groupRial(rial) + " ریال به حساب\nشما نشست.\nموجودی: " + groupRial(balance) + " ریال\n۲۲:۴۰\n۱۴۰۵.۰۹.۱۷"
}

// darkpayStore is a store with a product, a card and DarkPay on with a
// phone that reported, starting at a balance of 10,000,000 rial.
func darkpayStore(t *testing.T) (*hubcore.Store, string) {
	t.Helper()
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	if _, err := s.CreateNode(ctx, "n1", "N"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true); err != nil {
		t.Fatal(err)
	}
	owner := hubcore.Principal{User: "o", Role: "owner"}
	if err := s.PutProduct(ctx, owner, hubcore.Product{ID: "p30", Name: "30GB", Plan: "volume", GB: 30, Days: 30, Inbounds: []string{"in1"}, Price: 120000, Status: "published", FirstUse: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutCard(ctx, hubcore.CardInfo{Number: "6037-9911-2233-4455", Holder: "Ali", Bank: "Melli"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutDarkPayConfig(ctx, hubcore.DarkPaySettings{On: true, Card: "6219861011112222", Holder: "Ali", Bank: "بلو"}); err != nil {
		t.Fatal(err)
	}
	dev, _, err := s.NewDarkPayDevice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DarkPayHeard(ctx, dev, "Blu"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DarkPayIngest(ctx, dev, []hubcore.DarkPaySMSIn{{Sender: "Blu", Body: bluDeposit(1000, 10_000_000), Date: time.Now().Add(-time.Hour).UnixMilli()}}, true); err != nil {
		t.Fatal(err)
	}
	return s, dev
}

func TestDarkPayBotOrderDelivered(t *testing.T) {
	s, dev := darkpayStore(t)
	ctx := context.Background()
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	b.Handle(ctx, msg(buyerID, "/start"))
	api.take()

	b.Handle(ctx, cb(buyerID, "buy:p30"))
	out := api.take()
	inv := find(t, out, buyerID, "پرداخت خودکار")
	i, err := s.DarkPayLatest(ctx, "o:1")
	if err != nil || i.State != "open" || i.Amount >= 120000 {
		t.Fatalf("invoice %+v %v", i, err)
	}
	if !strings.Contains(inv.text, faMoney(i.Amount)) || !strings.Contains(inv.text, strconv.FormatInt(i.Rial(), 10)) || !strings.Contains(inv.text, "6219-8610-1111-2222") {
		t.Fatalf("invoice text: %s", inv.text)
	}
	copied := false
	for _, r := range inv.kb.Rows {
		for _, x := range r {
			copied = copied || (x.Copy != nil && x.Copy.Text == strconv.FormatInt(i.Rial(), 10))
		}
	}
	if !copied {
		t.Fatalf("no copy button: %+v", inv.kb)
	}
	for _, m := range out {
		if m.chat == ownerID {
			t.Fatalf("the owner heard about an unpaid DarkPay order: %s", m.text)
		}
	}

	// The deposit's SMS arrives: delivered with no receipt and no button.
	if _, err := s.DarkPayIngest(ctx, dev, []hubcore.DarkPaySMSIn{{Sender: "Blu", Body: bluDeposit(i.Rial(), 10_000_000+i.Rial()), Date: time.Now().UnixMilli()}}, false); err != nil {
		t.Fatal(err)
	}
	b.Tick(ctx)
	out = api.take()
	find(t, out, buyerID, "آماده شد")
	find(t, out, buyerID, "https://sub.example/sub/")
	o, _ := s.OrderByID(ctx, 1)
	if o.Status != "fulfilled" || o.DoneBy != "darkpay" {
		t.Fatalf("order %+v", o)
	}
	if got, _ := s.DarkPayInvoiceByID(ctx, i.ID); got.State != "done" {
		t.Fatalf("invoice state %s", got.State)
	}

}

func TestDarkPayBotTopupAndHeldDeposit(t *testing.T) {
	s, dev := darkpayStore(t)
	ctx := context.Background()
	c := s.DarkPayConfig(ctx)
	c.Strict = true // the balance check holds a deposit off the chain
	if err := s.PutDarkPayConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	b.Handle(ctx, msg(buyerID, "/start"))
	api.take()

	b.Handle(ctx, cb(buyerID, "tamt:200000"))
	find(t, api.take(), buyerID, "پرداخت خودکار")
	i, err := s.DarkPayLatest(ctx, "t:1")
	if err != nil {
		t.Fatal(err)
	}
	// A deposit whose balance does not follow the last one waits for the owner.
	if _, err := s.DarkPayIngest(ctx, dev, []hubcore.DarkPaySMSIn{{Sender: "Blu", Body: bluDeposit(i.Rial(), 50_000_000), Date: time.Now().UnixMilli()}}, false); err != nil {
		t.Fatal(err)
	}
	b.Tick(ctx)
	out := api.take()
	held := find(t, out, ownerID, "واریز منتظر شما")
	if held.kb == nil || !strings.HasPrefix(held.kb.Rows[0][0].Data, "dpa:") {
		t.Fatalf("held buttons: %+v", held.kb)
	}
	if s.TomanBalance(ctx, "", buyerID) != 0 {
		t.Fatal("a deposit off the chain was credited")
	}
	// A customer cannot press it.
	b.Handle(ctx, cb(buyerID, held.kb.Rows[0][0].Data))
	if s.TomanBalance(ctx, "", buyerID) != 0 {
		t.Fatal("a customer approved a deposit")
	}
	b.Handle(ctx, cb(ownerID, held.kb.Rows[0][0].Data))
	b.Tick(ctx)
	out = api.take()
	find(t, out, buyerID, "شارژ شد")
	if bal := s.TomanBalance(ctx, "", buyerID); bal != 200000 {
		t.Fatalf("wallet %d (the full top-up, not the slightly lower transfer)", bal)
	}
}

func TestDarkPayBotOffFallsBackToReceipt(t *testing.T) {
	s, _ := darkpayStore(t)
	ctx := context.Background()
	cfg := s.DarkPayConfig(ctx)
	cfg.On = false
	if err := s.PutDarkPayConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	b.Handle(ctx, cb(buyerID, "buy:p30"))
	m := find(t, api.take(), buyerID, "عکس رسید")
	if strings.Contains(m.text, "پرداخت خودکار") || !strings.Contains(m.text, "6037-9911-2233-4455") {
		t.Fatalf("invoice with DarkPay off: %s", m.text)
	}
}

// A buyer pays the round price: the owner links the deposit with one button.
func TestDarkPayBotStrayDepositLinked(t *testing.T) {
	s, dev := darkpayStore(t)
	ctx := context.Background()
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	b.Handle(ctx, msg(buyerID, "/start"))
	b.Handle(ctx, cb(buyerID, "buy:p30"))
	api.take()
	i, _ := s.DarkPayLatest(ctx, "o:1")
	if _, err := s.DarkPayIngest(ctx, dev, []hubcore.DarkPaySMSIn{{Sender: "Blu", Body: bluDeposit(1_200_000, 11_200_000), Date: time.Now().UnixMilli()}}, false); err != nil {
		t.Fatal(err)
	}
	b.Tick(ctx)
	n := find(t, api.take(), ownerID, "واریز بی‌صاحب")
	link := ""
	for _, r := range n.kb.Rows {
		for _, x := range r {
			if strings.HasPrefix(x.Data, "dpl:") && strings.HasSuffix(x.Data, ":"+strconv.FormatInt(i.ID, 10)) {
				link = x.Data
			}
		}
	}
	if link == "" {
		t.Fatalf("no link to the invoice: %+v", n.kb)
	}
	// The buyer also sends a receipt: it carries the same link.
	b.Handle(ctx, photoMsg(buyerID))
	rc := api.take()
	var receipt sent
	for _, m := range rc {
		if m.chat == ownerID && m.photo {
			receipt = m
		}
	}
	if receipt.kb == nil || receipt.kb.Rows[0][0].Data != link || !strings.Contains(receipt.text, "وصل به همین واریز") {
		t.Fatalf("receipt without the deposit link: %+v", receipt)
	}
	b.Handle(ctx, cb(ownerID, link))
	b.Tick(ctx)
	out := api.take()
	find(t, out, buyerID, "آماده شد")
	o, _ := s.OrderByID(ctx, 1)
	if o.Status != "fulfilled" || o.DoneBy != "darkpay-manual" {
		t.Fatalf("order %+v", o)
	}
	if st := s.DarkPayTodayStats(ctx); st.Manual != 1 || st.Toman != 120_000 {
		t.Fatalf("today %+v", st)
	}
}

// The owner settles an invoice by hand from the panel; the bot delivers it.
func TestDarkPayBotSettledByHand(t *testing.T) {
	s, _ := darkpayStore(t)
	ctx := context.Background()
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	b.Handle(ctx, msg(buyerID, "/start"))
	b.Handle(ctx, cb(buyerID, "tamt:300000"))
	api.take()
	i, _ := s.DarkPayLatest(ctx, "t:1")
	if _, err := s.DarkPayMarkPaid(ctx, i.ID); err != nil {
		t.Fatal(err)
	}
	b.Tick(ctx)
	find(t, api.take(), buyerID, "شارژ شد")
	if bal := s.TomanBalance(ctx, "", buyerID); bal != 300000 {
		t.Fatalf("wallet %d", bal)
	}
}

// /darkpay: the owner sees the phone and today, then settles one open
// invoice and cancels another from Telegram; a customer can do neither.
func TestDarkPayCommand(t *testing.T) {
	s, _ := darkpayStore(t)
	ctx := context.Background()
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	const other = int64(2100)
	for _, c := range []int64{buyerID, other} {
		b.Handle(ctx, msg(c, "/start"))
		b.Handle(ctx, cb(c, "buy:p30"))
	}
	api.take()
	b.Handle(ctx, msg(ownerID, "/darkpay"))
	card := find(t, api.take(), ownerID, "⚡️ DarkPay")
	if !strings.Contains(card.text, "فاکتور باز: ۲") || card.kb == nil {
		t.Fatalf("card %q", card.text)
	}
	b.Handle(ctx, cb(ownerID, "dpk:open"))
	out := api.take()
	first, _ := s.DarkPayLatest(ctx, "o:1")
	second, _ := s.DarkPayLatest(ctx, "o:2")
	c1 := find(t, out, ownerID, "فاکتور #"+faInt(first.ID))
	if c1.kb.Rows[0][0].Data != "dpk:paid:"+strconv.FormatInt(first.ID, 10) {
		t.Fatalf("buttons %+v", c1.kb)
	}
	// A customer pressing the owner's buttons changes nothing.
	b.Handle(ctx, cb(other, "dpk:paidok:"+strconv.FormatInt(second.ID, 10)))
	if i, _ := s.DarkPayInvoiceByID(ctx, second.ID); i.State != "open" {
		t.Fatalf("a customer settled an invoice: %+v", i)
	}
	b.Handle(ctx, cb(ownerID, "dpk:paid:"+strconv.FormatInt(first.ID, 10)))
	q := find(t, api.take(), ownerID, "مطمئنید")
	b.Handle(ctx, cb(ownerID, q.kb.Rows[0][0].Data))
	b.Tick(ctx)
	find(t, api.take(), buyerID, "آماده شد")
	if o, _ := s.OrderByID(ctx, 1); o.Status != "fulfilled" || o.DoneBy != "darkpay-manual" {
		t.Fatalf("order 1 %+v", o)
	}
	b.Handle(ctx, cb(ownerID, "dpk:cancel:"+strconv.FormatInt(second.ID, 10)))
	q = find(t, api.take(), ownerID, "لغو شود")
	b.Handle(ctx, cb(ownerID, q.kb.Rows[0][0].Data))
	find(t, api.take(), ownerID, "لغو شد")
	if o, _ := s.OrderByID(ctx, 2); o.Status != "cancelled" {
		t.Fatalf("order 2 %+v", o)
	}
	b.Handle(ctx, msg(ownerID, "/darkpay"))
	card = find(t, api.take(), ownerID, "⚡️ DarkPay")
	if !strings.Contains(card.text, "فاکتور باز: ۰") || !strings.Contains(card.text, "امروز: ۱ پرداخت") {
		t.Fatalf("card after %q", card.text)
	}
}

// By default a deposit whose balance does not follow (an in-app payment sent
// no SMS) still pays at once.
func TestDarkPayBotDepositOffChainPays(t *testing.T) {
	s, dev := darkpayStore(t)
	ctx := context.Background()
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	b.Handle(ctx, msg(buyerID, "/start"))
	b.Handle(ctx, cb(buyerID, "tamt:200000"))
	api.take()
	i, _ := s.DarkPayLatest(ctx, "t:1")
	if _, err := s.DarkPayIngest(ctx, dev, []hubcore.DarkPaySMSIn{{Sender: "Blu", Body: bluDeposit(i.Rial(), 50_000_000), Date: time.Now().UnixMilli()}}, false); err != nil {
		t.Fatal(err)
	}
	b.Tick(ctx)
	out := api.take()
	find(t, out, buyerID, "شارژ شد")
	for _, m := range out {
		if m.chat == ownerID && strings.Contains(m.text, "منتظر شما") {
			t.Fatalf("the owner was asked: %q", m.text)
		}
	}
}
