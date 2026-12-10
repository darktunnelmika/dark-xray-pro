package hubcore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Bank SMS in Blu's wording (names and numbers made up).
func bluIn(rial, balance string) string {
	return "بلو\nواریز پول\nعلی عزیز،" + rial + " ریال به حساب\nشما نشست.\nموجودی: " + balance + " ریال\n۲۲:۴۰\n۱۴۰۵.۰۹.۱۷"
}

func bluOut(rial, balance string) string {
	return "بلو\nبرداشت پول\nعلی عزیز، " + rial + "ریال از حساب شما\nپرید.\nموجودی: " + balance + " ریال\n۱۴:۵۳\n۱۴۰۵.۰۹.۱۸"
}

func TestParseBankSMS(t *testing.T) {
	for _, c := range []struct {
		body      string
		kind      string
		rial, bal int64
		ok        bool
	}{
		{bluIn("90,000,000", "1,058,974,850"), "in", 90_000_000, 1_058_974_850, true},
		{bluOut("30,800,000", "936,174,850"), "out", 30_800_000, 936_174_850, true},
		{"بلو\nبرداشت پول\nعلی عزیز، 5,000,000 ریال از حساب شما\nپرید.\nموجودی: ۹۶۸,۹۷۴,۸۵۰ ریال", "out", 5_000_000, 968_974_850, true},
		{"بلو\nعلی عزیز خوش آمدید.\n14:51:14\n1405.09.18", "", 0, 0, false},
		{"رمز پویا: 123456", "", 0, 0, false},
	} {
		kind, rial, bal, ok := parseBankSMS(c.body)
		if kind != c.kind || rial != c.rial || bal != c.bal || ok != c.ok {
			t.Errorf("parse %q: got %q %d %d %v", c.body, kind, rial, bal, ok)
		}
	}
}

func darkpaySign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// darkpayReady sets DarkPay up with a paired phone that just reported.
func darkpayReady(t *testing.T, s *Store) (string, string) {
	t.Helper()
	ctx := context.Background()
	if err := s.PutDarkPayConfig(ctx, DarkPaySettings{On: true, Card: "6219-8610-0000-0000", Holder: "Ali", Bank: "بلو"}); err != nil {
		t.Fatal(err)
	}
	id, secret, err := s.NewDarkPayDevice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.DarkPayReady(ctx, "") {
		t.Fatal("ready before the phone reported")
	}
	if err := s.darkpaySeen(ctx, id, darkpayInfo{Model: "test", App: "1.0.0", Sender: "+98900", Battery: 90}); err != nil {
		t.Fatal(err)
	}
	if !s.DarkPayReady(ctx, "") || s.DarkPayReady(ctx, "rep1") {
		t.Fatal("ready: owner only")
	}
	return id, secret
}

func TestDarkPaySignature(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	id, secret := darkpayReady(t, s)
	body := []byte(`{"battery":80}`)
	ts := now.Unix()
	if err := s.darkpayVerify(ctx, id, strconv.FormatInt(ts, 10), darkpaySign(secret, ts, body), body); err != nil {
		t.Fatalf("good signature: %v", err)
	}
	if err := s.darkpayVerify(ctx, id, strconv.FormatInt(ts, 10), darkpaySign("other", ts, body), body); !errors.Is(err, ErrAuth) {
		t.Fatalf("wrong key: %v", err)
	}
	old := ts - 600
	if err := s.darkpayVerify(ctx, id, strconv.FormatInt(old, 10), darkpaySign(secret, old, body), body); !errors.Is(err, ErrAuth) {
		t.Fatalf("old time: %v", err)
	}
	// A new pairing code does not cut the phone off until a phone uses it.
	id2, _, _ := s.NewDarkPayDevice(ctx)
	if err := s.darkpayVerify(ctx, id, strconv.FormatInt(ts, 10), darkpaySign(secret, ts, body), body); err != nil {
		t.Fatalf("old phone before the new one paired: %v", err)
	}
	_ = s.darkpaySeen(ctx, id2, darkpayInfo{})
	if err := s.darkpayVerify(ctx, id, strconv.FormatInt(ts, 10), darkpaySign(secret, ts, body), body); !errors.Is(err, ErrAuth) {
		t.Fatalf("old phone after the new one paired: %v", err)
	}
}

// darkpayStrict turns the balance check on (a deposit off the chain waits).
func darkpayStrict(t *testing.T, s *Store, on bool) {
	t.Helper()
	ctx := context.Background()
	c := s.DarkPayConfig(ctx)
	c.Strict = on
	if err := s.PutDarkPayConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
}

func TestDarkPayMatchesExactAmountWithBalanceChain(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	darkpayStrict(t, s, true)

	a, err := s.DarkPayInvoiceFor(ctx, "o:1", 2000, "30GB", 200_000)
	if err != nil {
		t.Fatal(err)
	}
	if a.Amount >= 200_000 || a.Amount < 199_001 || a.Card != "6219861000000000" {
		t.Fatalf("invoice: %+v", a)
	}
	again, _ := s.DarkPayInvoiceFor(ctx, "o:1", 2000, "30GB", 200_000)
	if again.ID != a.ID {
		t.Fatal("the open invoice of a payment is reused")
	}
	b, _ := s.DarkPayInvoiceFor(ctx, "o:2", 2001, "30GB", 200_000)
	if b.Amount == a.Amount {
		t.Fatal("two open invoices share an amount")
	}

	// The phone's history gives the starting balance; it pays nothing.
	ms := now.UnixMilli()
	if _, err := s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn(strconv.FormatInt(a.Rial(), 10), "10,000,000"), Date: ms - 60000}}, true); err != nil {
		t.Fatal(err)
	}
	if i, _ := s.DarkPayInvoiceByID(ctx, a.ID); i.State != "open" {
		t.Fatalf("history paid an invoice: %s", i.State)
	}
	// A deposit of exactly a's amount whose balance follows: paid.
	bal := int64(10_000_000) + a.Rial()
	in := bluIn(groupThousands(a.Rial()), groupThousands(bal))
	if n, err := s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: in, Date: ms}}, false); err != nil || n != 1 {
		t.Fatalf("ingest: %d %v", n, err)
	}
	// The same message again (the phone retried) changes nothing.
	if n, _ := s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: in, Date: ms}}, false); n != 0 {
		t.Fatal("a repeated message was taken twice")
	}
	take := s.DarkPayTake(ctx)
	if len(take) != 1 || take[0].ID != a.ID || take[0].PaidToman != a.Amount {
		t.Fatalf("take: %+v", take)
	}
	if len(s.DarkPayTake(ctx)) != 0 {
		t.Fatal("an invoice was handed over twice")
	}
	s.DarkPayDone(ctx, a.ID, true, "delivered")

	// A message from another sender is ignored.
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98111", Body: bluIn(groupThousands(b.Rial()), groupThousands(bal+b.Rial())), Date: ms + 1000}}, false)
	if i, _ := s.DarkPayInvoiceByID(ctx, b.ID); i.State != "open" {
		t.Fatal("another sender paid an invoice")
	}

	// A forged deposit for b's amount: the balance does not follow, so it waits.
	forged := bluIn(groupThousands(b.Rial()), "999,999,999")
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: forged, Date: ms + 2000}}, false)
	if i, _ := s.DarkPayInvoiceByID(ctx, b.ID); i.State != "open" {
		t.Fatal("a deposit off the chain paid an invoice")
	}
	notes := s.DarkPayNotices(ctx)
	if len(notes) != 1 || notes[0].State != "held" || notes[0].Invoice != b.ID {
		t.Fatalf("notices: %+v", notes)
	}
	if len(s.DarkPayNotices(ctx)) != 0 {
		t.Fatal("a notice came twice")
	}
	if _, err := s.DarkPayDecide(ctx, notes[0].ID, "reject", 0, 0, "test"); err != nil {
		t.Fatal(err)
	}

	// The owner's withdrawal keeps the chain; a real deposit after it pays b.
	bal -= 5_000_000
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("5,000,000", groupThousands(bal)), Date: ms + 3000}}, false)
	bal += b.Rial()
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn(groupThousands(b.Rial()), groupThousands(bal)), Date: ms + 4000}}, false)
	if i, _ := s.DarkPayInvoiceByID(ctx, b.ID); i.State != "paid" {
		t.Fatalf("b after a real deposit: %s", i.State)
	}
}

func TestDarkPayMissedMessageAndOwnerConfirm(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	darkpayStrict(t, s, true)
	ms := now.UnixMilli()
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("1,000", "5,000,000"), Date: ms - 1000}}, true)
	a, _ := s.DarkPayInvoiceFor(ctx, "t:7", 3000, "wallet", 100_000)
	b, _ := s.DarkPayInvoiceFor(ctx, "t:8", 3001, "wallet", 100_000)
	// The phone missed a 2,000,000 rial deposit: the next deposits do not follow.
	bal := int64(7_000_000) + a.Rial()
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn(groupThousands(a.Rial()), groupThousands(bal)), Date: ms}}, false)
	bal += b.Rial()
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn(groupThousands(b.Rial()), groupThousands(bal)), Date: ms + 1000}}, false)
	held := s.DarkPayNotices(ctx)
	if len(held) != 2 || held[0].State != "held" || held[1].Chain == "ok" {
		t.Fatalf("held: %+v", held)
	}
	// The owner confirms the first in the bank app: the second follows from
	// it, so both pay.
	if _, err := s.DarkPayDecide(ctx, held[0].ID, "approve", 0, 0, "test"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{a.ID, b.ID} {
		if i, _ := s.DarkPayInvoiceByID(ctx, id); i.State != "paid" {
			t.Fatalf("invoice %d: %s", id, i.State)
		}
	}
	if an, _ := s.darkpayAnchor(ctx); an.Balance != bal {
		t.Fatalf("anchor %d, want %d", an.Balance, bal)
	}
}

func TestDarkPayUnmatchedToWalletAndLate(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	ms := now.UnixMilli()
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("1,000", "5,000,000"), Date: ms - 1000}}, true)
	a, _ := s.DarkPayInvoiceFor(ctx, "o:9", 4000, "x", 150_000)
	// A round amount matches nothing.
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn("1,500,000", "6,500,000"), Date: ms}}, false)
	n := s.DarkPayNotices(ctx)
	if len(n) != 1 || n[0].State != "unmatched" || n[0].Chain != "ok" {
		t.Fatalf("unmatched: %+v", n)
	}
	if _, err := s.DarkPayDecide(ctx, n[0].ID, "wallet", 0, 4000, "test"); err != nil {
		t.Fatal(err)
	}
	if bal := s.TomanBalance(ctx, "", 4000); bal != 150_000 {
		t.Fatalf("wallet %d", bal)
	}
	// Past its time the invoice still takes a late transfer.
	*now = now.Add(2 * time.Hour)
	if i, _ := s.DarkPayInvoiceByID(ctx, a.ID); i.State != "expired" {
		t.Fatalf("state %s", i.State)
	}
	_ = s.darkpaySeen(ctx, dev, darkpayInfo{})
	c, _ := s.DarkPayInvoiceFor(ctx, "o:9", 4000, "x", 150_000)
	if c.ID == a.ID || c.Amount == a.Amount {
		t.Fatal("an expired invoice was shown again")
	}
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn(groupThousands(a.Rial()), groupThousands(6_500_000+a.Rial())), Date: now.UnixMilli()}}, false)
	if i, _ := s.DarkPayInvoiceByID(ctx, a.ID); i.State != "paid" {
		t.Fatalf("late transfer: %s", i.State)
	}
	if i, _ := s.DarkPayInvoiceByID(ctx, c.ID); i.State != "void" {
		t.Fatalf("the newer invoice of the paid payment: %s", i.State)
	}
	// The phone going quiet turns DarkPay off for new payments.
	*now = now.Add(10 * time.Minute)
	if s.DarkPayReady(ctx, "") {
		t.Fatal("ready with a silent phone")
	}
	if _, err := s.DarkPayInvoiceFor(ctx, "o:10", 4000, "x", 150_000); !errors.Is(err, ErrDarkPayOff) {
		t.Fatalf("offline: %v", err)
	}
	if got := s.DarkPayAlert(ctx); got != "down" {
		t.Fatalf("alert %q", got)
	}
	if got := s.DarkPayAlert(ctx); got != "" {
		t.Fatalf("alert again %q", got)
	}
}

func TestDarkPayPairCode(t *testing.T) {
	c, link := darkpayPairCode("https://panel.example/", "dpabc", "key")
	if !strings.HasPrefix(c, "dpay1:") || strings.ContainsAny(c, "+/=") || link != "darkpay://pair/"+strings.TrimPrefix(c, "dpay1:") {
		t.Fatalf("code %q link %q", c, link)
	}
}

// The phone's API and the owner's page through the real handler.
func TestDarkPayHTTP(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	srv := httptest.NewServer(AdminHandlerWith(s, "admintok", "https://hub.example", nil))
	defer srv.Close()
	call := func(method, path, auth string, body []byte, hdr map[string]string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, _ := call("PUT", "/api/v2/admin/pay/darkpay", "admintok", []byte(`{"on":true,"card":"6219861011112222","holder":"Ali"}`), nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	code, body := call("POST", "/api/v2/admin/pay/darkpay/pair", "admintok", nil, nil)
	if code != 200 || !strings.Contains(body, "darkpay://pair/") || !strings.Contains(body, "data:image/png;base64,") {
		t.Fatalf("pair: %d %s", code, body)
	}
	var pr struct{ Code string }
	_ = json.Unmarshal([]byte(body), &pr)
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(pr.Code, "dpay1:"))
	var pc struct{ U, D, K string }
	if err := json.Unmarshal(raw, &pc); err != nil || pc.U != "https://hub.example" || pc.D == "" || pc.K == "" {
		t.Fatalf("pair code: %s %v", raw, err)
	}
	signed := func(path string, payload string, key string) (int, string) {
		ts := strconv.FormatInt(now.Unix(), 10)
		return call("POST", path, "", []byte(payload), map[string]string{"X-DarkPay-Device": pc.D, "X-DarkPay-Time": ts,
			"X-DarkPay-Sign": darkpaySign(key, now.Unix(), []byte(payload))})
	}
	if code, _ := signed("/api/v2/darkpay/ping", `{"model":"x","sender":"+98900"}`, "wrong"); code != 401 {
		t.Fatalf("bad signature: %d", code)
	}
	if code, body := signed("/api/v2/darkpay/ping", `{"model":"x","sender":"+98900","battery":77}`, pc.K); code != 200 || !strings.Contains(body, `"on":true`) {
		t.Fatalf("ping: %d %s", code, body)
	}
	if !s.DarkPayReady(ctx, "") {
		t.Fatal("not ready after the ping")
	}
	msg, _ := json.Marshal(map[string]any{"history": true, "messages": []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("1,000", "5,000,000"), Date: now.UnixMilli()}}})
	if code, body := signed("/api/v2/darkpay/sms", string(msg), pc.K); code != 200 || !strings.Contains(body, `"new":1`) {
		t.Fatalf("sms: %d %s", code, body)
	}
	code, body = call("GET", "/api/v2/admin/pay/darkpay", "admintok", nil, nil)
	if code != 200 || !strings.Contains(body, `"battery":77`) || strings.Contains(body, "برداشت") || strings.Contains(body, `"balance"`) {
		t.Fatalf("owner page (no withdrawals, no balance): %d %s", code, body)
	}
	// No app in a developer build: the download is a 404, not an error page.
	if DarkPayAppVersion() == "" {
		if code, _ := call("GET", "/api/v2/darkpay/app.apk", "", nil, nil); code != 404 {
			t.Fatalf("app without a build: %d", code)
		}
	}
}

// The phone's first batch can hold a deposit that came after pairing (the
// bank was picked later): that one is live and pays its invoice.
func TestDarkPayFirstBatchAfterPairing(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	a, err := s.DarkPayInvoiceFor(ctx, "o:654", 2000, "60GB", 120_000)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Minute)
	ms := now.UnixMilli()
	batch := []DarkPaySMSIn{
		{Sender: "+98900", Body: bluOut("50,000,000", "857,649,850"), Date: ms - 3_600_000},                       // before pairing
		{Sender: "+98900", Body: bluIn(groupThousands(a.Rial()), groupThousands(857_649_850+a.Rial())), Date: ms}, // after pairing
	}
	if n, err := s.DarkPayIngest(ctx, dev, batch, true); err != nil || n != 2 {
		t.Fatalf("ingest %d %v", n, err)
	}
	if i, _ := s.DarkPayInvoiceByID(ctx, a.ID); i.State != "paid" {
		t.Fatalf("a deposit after pairing in the first batch: %s", i.State)
	}
	if an, _ := s.darkpayAnchor(ctx); an.Balance != 857_649_850+a.Rial() {
		t.Fatalf("anchor %d", an.Balance)
	}
}

// The owner's withdrawals keep only the numbers the balance check needs:
// no text, never listed.
func TestDarkPayWithdrawalsHidden(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	ms := now.UnixMilli()
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("1,000", "5,000,000"), Date: ms - 1000}}, true)
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("2,000,000", "3,000,000"), Date: ms}}, false)
	var n int
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM darkpay_sms WHERE body<>''`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d withdrawals kept their text", n)
	}
	if list, _ := s.DarkPayMessages(ctx, "", 50); len(list) != 0 {
		t.Fatalf("withdrawals listed: %+v", list)
	}
	if an, _ := s.darkpayAnchor(ctx); an.Balance != 3_000_000 {
		t.Fatalf("the chain lost the withdrawal: %d", an.Balance)
	}
	// The same withdrawal under another time is still dropped.
	if k, _ := s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("2,000,000", "3,000,000"), Date: ms + 5000}}, false); k != 0 {
		t.Fatal("a repeated withdrawal was taken again")
	}
}

func TestDarkPayOwnerTools(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	ms := now.UnixMilli()
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("1,000", "5,000,000"), Date: ms - 1000}}, true)
	a, _ := s.DarkPayInvoiceFor(ctx, "o:1", 4000, "60GB", 120_000)
	b, _ := s.DarkPayInvoiceFor(ctx, "o:2", 4001, "60GB", 120_000)
	c, _ := s.DarkPayInvoiceFor(ctx, "t:3", 4002, "wallet", 500_000)

	// The buyer paid the round price: no match, but a and b are suggested.
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn("1,200,000", "6,200,000"), Date: ms}}, false)
	stray := s.DarkPayNotices(ctx)
	if len(stray) != 1 || stray[0].State != "unmatched" {
		t.Fatalf("stray: %+v", stray)
	}
	sug := s.DarkPaySuggest(ctx, stray[0], 3)
	if len(sug) != 2 || (sug[0].ID != a.ID && sug[0].ID != b.ID) {
		t.Fatalf("suggestions: %+v", sug)
	}
	if m, ok := s.DarkPayStrayFor(ctx, b); !ok || m.ID != stray[0].ID {
		t.Fatalf("stray for b: %v %+v", ok, m)
	}
	if _, ok := s.DarkPayStrayFor(ctx, c); ok {
		t.Fatal("a 120,000 deposit suggested for a 500,000 top-up")
	}
	if _, err := s.DarkPayDecide(ctx, stray[0].ID, "assign", b.ID, 0, "test"); err != nil {
		t.Fatal(err)
	}
	// a: settled by hand; c: cancelled.
	if i, err := s.DarkPayMarkPaid(ctx, a.ID); err != nil || i.State != "paid" || i.PaidToman != a.Amount || i.How != "manual" {
		t.Fatalf("by hand: %+v %v", i, err)
	}
	if _, err := s.DarkPayMarkPaid(ctx, a.ID); err == nil {
		t.Fatal("settled twice")
	}
	if i, err := s.DarkPayCancel(ctx, c.ID, Principal{User: "o", Role: "owner"}); err != nil || i.State != "void" {
		t.Fatalf("cancel: %+v %v", i, err)
	}
	// One more by the SMS alone, then the day's numbers.
	d, _ := s.DarkPayInvoiceFor(ctx, "o:4", 4003, "60GB", 120_000)
	*now = now.Add(5 * time.Second)
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn(groupThousands(d.Rial()), groupThousands(6_200_000+d.Rial())), Date: now.UnixMilli() - 3000}}, false)
	st := s.DarkPayTodayStats(ctx)
	if st.Count != 3 || st.Auto != 1 || st.Manual != 2 || st.Toman != a.Amount+120_000+d.Amount || st.AvgSecs != 3 || st.Stray != 1 {
		t.Fatalf("today: %+v", st)
	}
	week := s.DarkPayWeek(ctx)
	if len(week) != 7 || week[6].Count != 3 || week[0].Count != 0 {
		t.Fatalf("week: %+v", week)
	}
}

func TestDarkPayPowerAndSummary(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	seen := func(bat int, charging bool) string {
		_ = s.darkpaySeen(ctx, dev, darkpayInfo{Battery: bat, Charging: charging, Sender: "+98900"})
		a, _ := s.DarkPayPowerAlert(ctx)
		return a
	}
	for _, c := range []struct {
		bat      int
		charging bool
		want     string
	}{{60, true, ""}, {60, true, ""}, {58, false, "unplugged"}, {40, false, ""}, {19, false, "low"}, {15, false, ""}, {16, true, ""}, {80, false, "unplugged"}} {
		if got := seen(c.bat, c.charging); got != c.want {
			t.Fatalf("battery %d charging %v: %q, want %q", c.bat, c.charging, got, c.want)
		}
	}
	// The summary comes once, after 23:30 Tehran time, when something happened.
	day := tehranDayStart(*now)
	*now = time.Unix(day+23*3600, 0)
	_ = s.darkpaySeen(ctx, dev, darkpayInfo{})
	if _, ok := s.DarkPaySummaryDue(ctx); ok {
		t.Fatal("summary before 23:30")
	}
	i, _ := s.DarkPayInvoiceFor(ctx, "o:9", 1, "x", 50_000)
	_, _ = s.DarkPayMarkPaid(ctx, i.ID)
	*now = time.Unix(day+23*3600+40*60, 0)
	if sum, ok := s.DarkPaySummaryDue(ctx); !ok || sum.Count != 1 {
		t.Fatalf("summary: %+v %v", sum, ok)
	}
	if _, ok := s.DarkPaySummaryDue(ctx); ok {
		t.Fatal("summary twice")
	}
}

// Not strict (the default): an exact deposit pays whatever the balance says —
// in-app payments and fees send no SMS, and messages come out of order.
func TestDarkPayNotStrict(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	dev, _ := darkpayReady(t, s)
	if s.DarkPayConfig(ctx).Strict {
		t.Fatal("strict is on by default")
	}
	ms := now.UnixMilli()
	in := func(rial, bal int64, at int64) {
		t.Helper()
		if _, err := s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluIn(groupThousands(rial), groupThousands(bal)), Date: at}}, false); err != nil {
			t.Fatal(err)
		}
	}
	state := func(id int64) string {
		i, _ := s.DarkPayInvoiceByID(ctx, id)
		return i.State
	}
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut("1,000", "50,000,000"), Date: ms - 60000}}, true)
	a, _ := s.DarkPayInvoiceFor(ctx, "o:1", 1, "a", 120_000)
	b, _ := s.DarkPayInvoiceFor(ctx, "o:2", 2, "b", 120_000)
	c, _ := s.DarkPayInvoiceFor(ctx, "o:3", 3, "c", 120_000)
	d, _ := s.DarkPayInvoiceFor(ctx, "o:4", 4, "d", 120_000)

	// An in-app payment of 36,621 rial sent no SMS: the next deposit does not
	// follow the last balance, and still pays.
	bal := int64(50_000_000) - 36_621 + a.Rial()
	in(a.Rial(), bal, ms)
	if state(a.ID) != "paid" {
		t.Fatalf("a: %s", state(a.ID))
	}
	// Two deposits whose messages arrive in the wrong order: both pay, and
	// the anchor stays on the newer one.
	in(c.Rial(), bal+b.Rial()+c.Rial(), ms+20_000)
	in(b.Rial(), bal+b.Rial(), ms+10_000)
	if state(b.ID) != "paid" || state(c.ID) != "paid" {
		t.Fatalf("b %s, c %s", state(b.ID), state(c.ID))
	}
	if an, _ := s.darkpayAnchor(ctx); an.Balance != bal+b.Rial()+c.Rial() {
		t.Fatalf("anchor %+v", an)
	}
	// A withdrawal of d's amount pays nothing.
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: bluOut(groupThousands(d.Rial()), "1,000"), Date: ms + 30_000}}, false)
	if state(d.ID) != "open" {
		t.Fatalf("a withdrawal paid d: %s", state(d.ID))
	}
	// A message whose wording says neither deposit nor withdrawal, off the
	// chain, waits for the owner.
	odd := "بلو\nعلی عزیز، " + groupThousands(d.Rial()) + " ریال\nموجودی: 7,000,000 ریال"
	_, _ = s.DarkPayIngest(ctx, dev, []DarkPaySMSIn{{Sender: "+98900", Body: odd, Date: ms + 40_000}}, false)
	if n := s.DarkPayNotices(ctx); state(d.ID) != "open" || len(n) != 1 || n[0].State != "held" {
		t.Fatalf("unknown wording: d %s, notices %+v", state(d.ID), n)
	}

	// Held under strict, paid when strict is turned off.
	e, _ := s.DarkPayInvoiceFor(ctx, "o:5", 5, "e", 120_000)
	darkpayStrict(t, s, true)
	in(e.Rial(), 999_999_999, ms+50_000)
	if state(e.ID) != "open" {
		t.Fatalf("strict: e %s", state(e.ID))
	}
	darkpayStrict(t, s, false)
	if state(e.ID) != "paid" {
		t.Fatalf("e after strict off: %s", state(e.ID))
	}
	if state(d.ID) != "open" {
		t.Fatal("the unknown wording was released too")
	}
	for _, i := range s.DarkPayTake(ctx) {
		if i.How != "auto" {
			t.Fatalf("how %+v", i)
		}
	}
}
