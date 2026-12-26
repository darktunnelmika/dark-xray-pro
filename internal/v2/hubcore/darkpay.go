package hubcore

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DarkPay: card-to-card payments confirmed by the bank's SMS, with no
// receipt and nobody pressing Approve.
//
// The owner's Android phone runs the DarkPay app. It forwards the bank's
// deposit and withdrawal SMS (only those: never codes or other messages)
// to the hub, signed with the phone's own key. Each payment in the main
// bot gets an amount of its own, a few hundred toman under the price, so a
// deposit of exactly that amount tells which payment it is.
//
// Every bank SMS carries the account balance. A message counts only when
// its balance follows from the one before it (balance before ± amount): a
// forged SMS cannot know the real balance, so it never pays anything by
// itself; it waits for the owner. A missed message breaks the chain the
// same way; once the owner confirms one message, the messages after it
// that follow from it are trusted again.
//
// When the phone has not been heard from for a few minutes, payments go
// back to receipts and the owner's Approve button, as before DarkPay.
// DarkPay serves the owner's sales only (the main bot and its Mini App).

const darkpaySchema = `
CREATE TABLE IF NOT EXISTS darkpay_devices (
  id TEXT PRIMARY KEY,
  secret TEXT NOT NULL,
  created_unix INTEGER NOT NULL,
  paired_unix INTEGER NOT NULL DEFAULT 0,
  seen_unix INTEGER NOT NULL DEFAULT 0,
  info TEXT NOT NULL DEFAULT '{}',
  revoked INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS darkpay_invoices (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ref TEXT NOT NULL,
  chat INTEGER NOT NULL DEFAULT 0,
  title TEXT NOT NULL DEFAULT '',
  price INTEGER NOT NULL,
  amount INTEGER NOT NULL,
  state TEXT NOT NULL DEFAULT 'open' CHECK(state IN ('open','paid','applying','done','failed','void')),
  created_unix INTEGER NOT NULL,
  expires_unix INTEGER NOT NULL,
  hold_until INTEGER NOT NULL,
  paid_unix INTEGER NOT NULL DEFAULT 0,
  paid_toman INTEGER NOT NULL DEFAULT 0,
  sms_id INTEGER NOT NULL DEFAULT 0,
  result TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS darkpay_inv_ref ON darkpay_invoices(ref, id);
CREATE INDEX IF NOT EXISTS darkpay_inv_amount ON darkpay_invoices(amount, state, hold_until);
CREATE INDEX IF NOT EXISTS darkpay_inv_state ON darkpay_invoices(state, id);
CREATE TABLE IF NOT EXISTS darkpay_sms (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  hash TEXT NOT NULL UNIQUE,
  device TEXT NOT NULL DEFAULT '',
  sender TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  sms_unix INTEGER NOT NULL DEFAULT 0,
  got_unix INTEGER NOT NULL,
  kind TEXT NOT NULL DEFAULT '',
  rial INTEGER NOT NULL DEFAULT 0,
  balance INTEGER NOT NULL DEFAULT -1,
  chain TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  invoice INTEGER NOT NULL DEFAULT 0,
  notified INTEGER NOT NULL DEFAULT 0,
  done_by TEXT NOT NULL DEFAULT '',
  done_unix INTEGER NOT NULL DEFAULT 0,
  note TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS darkpay_sms_state ON darkpay_sms(state, id);
`

func (s *Store) ensureDarkPaySchema() error {
	if _, err := s.db.Exec(darkpaySchema); err != nil {
		return err
	}
	if !s.hasColumn("darkpay_invoices", "how") {
		// How a paid invoice was confirmed: auto | approved | assigned | manual.
		if _, err := s.db.Exec(`ALTER TABLE darkpay_invoices ADD COLUMN how TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !s.hasColumn("darkpay_sms", "body_sum") {
		if _, err := s.db.Exec(`ALTER TABLE darkpay_sms ADD COLUMN body_sum TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	// Only deposits keep their text: the owner's withdrawals (and anything
	// else) keep just the numbers the balance check needs.
	_, err := s.db.Exec(`UPDATE darkpay_sms SET body='' WHERE kind<>'in' AND body<>''`)
	return err
}

// DarkPay timings.
const (
	darkpayOnline     = 3 * time.Minute // a phone not heard from for longer is offline
	darkpayHold       = 24 * time.Hour  // an amount stays reserved this long after its invoice expires
	darkpayClockSkew  = 5 * time.Minute // signed requests: allowed difference from the hub's clock
	darkpayDefaultMin = 30              // minutes to pay, unless set
	darkpayMaxBatch   = 200             // SMS per request
)

// ErrDarkPayOff: DarkPay cannot take this payment now (off, no phone online,
// not the owner's sale); the caller shows the card and asks for a receipt.
var ErrDarkPayOff = errors.New("darkpay is not available")

// darkpayMu keeps the balance chain in order: one batch of messages, or
// one decision of the owner, at a time.
var darkpayMu sync.Mutex

// darkpayHook wakes the main bot when a payment matched or a message needs
// the owner (the bot also checks on its own ticker).
var darkpayHook func()

// SetDarkPayHook registers the wake-up call (the main bot).
func SetDarkPayHook(f func()) { darkpayHook = f }

func darkpayWake() {
	if f := darkpayHook; f != nil {
		go f()
	}
}

// ---- settings ----

// DarkPaySettings is the owner's DarkPay setup.
type DarkPaySettings struct {
	On      bool   `json:"on"`
	Card    string `json:"card"`    // the card buyers pay to (the account whose SMS the phone gets)
	Holder  string `json:"holder"`  // name on the card
	Bank    string `json:"bank"`    // bank name shown to buyers
	Minutes int    `json:"minutes"` // time to pay
	Sender  string `json:"sender"`  // the bank's SMS sender (set from the phone)
	// Strict holds a deposit for the owner when its balance does not follow
	// from the message before it (a forged SMS can't fake the account's
	// balance). Off by default: in-app payments and fees with no SMS break
	// the chain, and messages can arrive out of order. Off, an exact deposit
	// pays at once and the balance is only shown.
	Strict bool `json:"strict"`
}

func (s *Store) DarkPayConfig(ctx context.Context) DarkPaySettings {
	var v DarkPaySettings
	_ = json.Unmarshal([]byte(s.Setting(ctx, "darkpay")), &v)
	if v.Minutes <= 0 {
		v.Minutes = darkpayDefaultMin
	}
	if v.Bank == "" {
		v.Bank = "بلو"
	}
	return v
}

// PutDarkPayConfig stores the setup. The sender is kept as the phone set it
// unless the new value says otherwise.
func (s *Store) PutDarkPayConfig(ctx context.Context, v DarkPaySettings) error {
	v.Card = cleanCardNumber(v.Card)
	if v.Card != "" && len(v.Card) != 16 {
		return fmt.Errorf("%w: card number: 16 digits", ErrInvalid)
	}
	v.Holder, v.Bank, v.Sender = strings.TrimSpace(v.Holder), strings.TrimSpace(v.Bank), strings.TrimSpace(v.Sender)
	if len(v.Holder) > 80 || len(v.Bank) > 60 || len(v.Sender) > 60 {
		return ErrInvalid
	}
	if v.Minutes == 0 {
		v.Minutes = darkpayDefaultMin
	}
	if v.Minutes < 5 || v.Minutes > 180 {
		return fmt.Errorf("%w: time to pay: 5 to 180 minutes", ErrInvalid)
	}
	if v.On && v.Card == "" {
		return fmt.Errorf("%w: set the card number first", ErrInvalid)
	}
	raw, _ := json.Marshal(v)
	if err := s.SetSetting(ctx, "darkpay", string(raw)); err != nil {
		return err
	}
	if !v.Strict {
		darkpayMu.Lock()
		woke := s.darkpayReleaseHeld(ctx)
		darkpayMu.Unlock()
		if woke {
			darkpayWake()
		}
	}
	return nil
}

// ---- the phone ----

// DarkPayDevice is the paired phone.
type DarkPayDevice struct {
	ID       string   `json:"id"`
	Created  int64    `json:"created"`
	Paired   int64    `json:"paired"` // first contact (0 = waiting for the phone)
	Seen     int64    `json:"seen"`
	Online   bool     `json:"online"`
	Model    string   `json:"model,omitempty"`
	Android  string   `json:"android,omitempty"`
	App      string   `json:"app,omitempty"`
	Battery  int      `json:"battery"`
	Charging bool     `json:"charging"`
	Queued   int      `json:"queued"`             // messages the phone still has to send
	Sender   string   `json:"sender"`             // the bank sender the phone watches
	LastSMS  int64    `json:"last_sms"`           // newest bank SMS on the phone (unix)
	Warnings []string `json:"warnings,omitempty"` // what the phone says is wrong (permissions, battery saver)
}

type darkpayInfo struct {
	Model    string   `json:"model"`
	Android  string   `json:"android"`
	App      string   `json:"app"`
	Battery  int      `json:"battery"`
	Charging bool     `json:"charging"`
	Queued   int      `json:"queued"`
	Sender   string   `json:"sender"`
	LastSMS  int64    `json:"last_sms"`
	Warnings []string `json:"warnings"`
}

func randKey(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewDarkPayDevice makes the key for a phone to pair with. The phone that
// was paired before keeps working until the new one first reaches the hub.
func (s *Store) NewDarkPayDevice(ctx context.Context) (id, secret string, err error) {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	id, secret = "dp"+hex.EncodeToString(b), randKey(32)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM darkpay_devices WHERE paired_unix=0 AND revoked=0`) // codes never used
	_, err = s.db.ExecContext(ctx, `INSERT INTO darkpay_devices(id,secret,created_unix) VALUES(?,?,?)`, id, secret, s.now().Unix())
	return id, secret, err
}

// RevokeDarkPay unpairs every phone.
func (s *Store) RevokeDarkPay(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE darkpay_devices SET revoked=1 WHERE revoked=0`)
	return err
}

// DarkPayPhone is the phone in use: the newest that reached the hub.
func (s *Store) DarkPayPhone(ctx context.Context) (DarkPayDevice, bool) {
	var d DarkPayDevice
	var info string
	err := s.ro.QueryRowContext(ctx, `SELECT id,created_unix,paired_unix,seen_unix,info FROM darkpay_devices WHERE revoked=0 AND paired_unix>0 ORDER BY paired_unix DESC LIMIT 1`).
		Scan(&d.ID, &d.Created, &d.Paired, &d.Seen, &info)
	if err != nil {
		return d, false
	}
	var in darkpayInfo
	_ = json.Unmarshal([]byte(info), &in)
	d.Model, d.Android, d.App, d.Battery, d.Charging, d.Queued, d.Sender, d.LastSMS, d.Warnings = in.Model, in.Android, in.App, in.Battery, in.Charging, in.Queued, in.Sender, in.LastSMS, in.Warnings
	d.Online = s.now().Sub(time.Unix(d.Seen, 0)) <= darkpayOnline
	return d, true
}

// darkpayVerify checks a phone's signed request: the device id, the time
// (within a few minutes of the hub's) and the HMAC of time + "." + body.
func (s *Store) darkpayVerify(ctx context.Context, device, ts, sig string, body []byte) error {
	var secret string
	var revoked int
	if err := s.ro.QueryRowContext(ctx, `SELECT secret,revoked FROM darkpay_devices WHERE id=?`, device).Scan(&secret, &revoked); err != nil || revoked != 0 {
		return ErrAuth
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrAuth
	}
	if d := s.now().Sub(time.Unix(t, 0)); d > darkpayClockSkew || d < -darkpayClockSkew {
		return fmt.Errorf("%w: the phone's clock is off by %s", ErrAuth, d.Round(time.Second))
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(strings.ToLower(sig))) {
		return ErrAuth
	}
	return nil
}

// darkpaySeen records a phone's report. Its first report makes it the
// phone in use and retires the ones before it.
func (s *Store) darkpaySeen(ctx context.Context, device string, in darkpayInfo) error {
	now := s.now().Unix()
	raw, _ := json.Marshal(in)
	var paired int64
	_ = s.ro.QueryRowContext(ctx, `SELECT paired_unix FROM darkpay_devices WHERE id=?`, device).Scan(&paired)
	if _, err := s.db.ExecContext(ctx, `UPDATE darkpay_devices SET seen_unix=?, info=?, paired_unix=CASE WHEN paired_unix=0 THEN ? ELSE paired_unix END WHERE id=?`, now, string(raw), now, device); err != nil {
		return err
	}
	if paired == 0 {
		_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_devices SET revoked=1 WHERE id<>? AND revoked=0`, device)
		_ = s.SetSetting(ctx, "darkpay_alert", "") // a new phone: tell about the next outage again
	}
	if in.Sender != "" {
		if c := s.DarkPayConfig(ctx); c.Sender != in.Sender {
			c.Sender = in.Sender
			raw, _ := json.Marshal(c)
			_ = s.SetSetting(ctx, "darkpay", string(raw))
		}
	}
	return nil
}

// DarkPayHeard records a report from the phone without its HTTP request
// (tests and tools).
func (s *Store) DarkPayHeard(ctx context.Context, device, sender string) error {
	return s.darkpaySeen(ctx, device, darkpayInfo{Sender: sender})
}

// DarkPayReady: the main bot's payments can go through DarkPay now.
func (s *Store) DarkPayReady(ctx context.Context, seller string) bool {
	if seller != "" {
		return false
	}
	c := s.DarkPayConfig(ctx)
	if !c.On || c.Card == "" {
		return false
	}
	d, ok := s.DarkPayPhone(ctx)
	return ok && d.Online
}

// ---- invoices ----

// DarkPayInvoice is one payment waiting for its deposit.
type DarkPayInvoice struct {
	ID        int64  `json:"id"`
	Ref       string `json:"ref"` // o:<order> t:<top-up> d:<debt payment> p:<reseller order>
	Chat      int64  `json:"chat"`
	Title     string `json:"title"`
	Price     int64  `json:"price"`  // toman, what is being paid for
	Amount    int64  `json:"amount"` // toman to transfer, exactly
	State     string `json:"state"`  // open | paid | applying | done | failed | void ("expired" when shown)
	Created   int64  `json:"created"`
	Expires   int64  `json:"expires"`
	Paid      int64  `json:"paid,omitempty"`
	PaidToman int64  `json:"paid_toman,omitempty"`
	SMS       int64  `json:"sms,omitempty"`
	Result    string `json:"result,omitempty"`
	How       string `json:"how,omitempty"`  // how a paid one was confirmed: auto | approved | assigned | manual
	Name      string `json:"name,omitempty"` // the payer's Telegram name (owner's page)
	Card      string `json:"card,omitempty"`
	Holder    string `json:"holder,omitempty"`
	Bank      string `json:"bank,omitempty"`
}

// DarkPayCard is the card DarkPay payments go to.
func (s *Store) DarkPayCard(ctx context.Context) CardInfo {
	c := s.DarkPayConfig(ctx)
	return CardInfo{Number: c.Card, Holder: c.Holder, Bank: c.Bank}
}

// RepOrderRef is a reseller-panel order's payment reference.
func RepOrderRef(id int64) string { return "p:" + strconv.FormatInt(id, 10) }

// RepOrderTitle names a reseller-panel order for an invoice.
func RepOrderTitle(o RepOrder) string {
	switch o.Kind {
	case "wallet":
		return "شارژ کیف پول نماینده " + o.RepID
	case "topup":
		return "شارژ پنل " + o.RepID
	}
	return "پنل نمایندگی " + o.RepID
}

// Rial is the amount in rial (what most bank apps ask for).
func (i DarkPayInvoice) Rial() int64 { return i.Amount * 10 }

const darkpayInvCols = `id,ref,chat,title,price,amount,state,created_unix,expires_unix,paid_unix,paid_toman,sms_id,result,how`

func scanDarkPayInvoice(r interface{ Scan(...any) error }) (DarkPayInvoice, error) {
	var i DarkPayInvoice
	err := r.Scan(&i.ID, &i.Ref, &i.Chat, &i.Title, &i.Price, &i.Amount, &i.State, &i.Created, &i.Expires, &i.Paid, &i.PaidToman, &i.SMS, &i.Result, &i.How)
	if errors.Is(err, sql.ErrNoRows) {
		return i, ErrNotFound
	}
	return i, err
}

func (s *Store) darkpayDecorate(ctx context.Context, i DarkPayInvoice) DarkPayInvoice {
	c := s.DarkPayConfig(ctx)
	i.Card, i.Holder, i.Bank = c.Card, c.Holder, c.Bank
	if i.State == "open" && i.Expires <= s.now().Unix() {
		i.State = "expired"
	}
	return i
}

// DarkPayInvoiceByID reads one invoice.
func (s *Store) DarkPayInvoiceByID(ctx context.Context, id int64) (DarkPayInvoice, error) {
	i, err := scanDarkPayInvoice(s.ro.QueryRowContext(ctx, `SELECT `+darkpayInvCols+` FROM darkpay_invoices WHERE id=?`, id))
	if err != nil {
		return i, err
	}
	return s.darkpayDecorate(ctx, i), nil
}

// DarkPayLatest is the newest invoice of a payment (ErrNotFound if none).
func (s *Store) DarkPayLatest(ctx context.Context, ref string) (DarkPayInvoice, error) {
	i, err := scanDarkPayInvoice(s.ro.QueryRowContext(ctx, `SELECT `+darkpayInvCols+` FROM darkpay_invoices WHERE ref=? ORDER BY id DESC LIMIT 1`, ref))
	if err != nil {
		return i, err
	}
	return s.darkpayDecorate(ctx, i), nil
}

// darkpayPick chooses an amount near price that no reserved invoice has:
// a random 1–999 toman under the price (over it for small prices), then
// further out if those are all taken.
func darkpayPick(price int64, taken func(int64) bool) (int64, bool) {
	for _, span := range [][2]int64{{1, 999}, {1000, 4999}} {
		n := span[1] - span[0] + 1
		start := mrand.Int64N(n)
		for k := int64(0); k < n; k++ {
			d := span[0] + (start+k)%n
			a := price - d
			if price < 20000 {
				a = price + d
			}
			if a > 0 && !taken(a) {
				return a, true
			}
		}
	}
	return 0, false
}

// DarkPayInvoiceFor gives the invoice to show for a payment: the open one
// while it has a few minutes left, else a new one with a new amount. The
// old one stays reserved for a day, so a late transfer still finds it.
func (s *Store) DarkPayInvoiceFor(ctx context.Context, ref string, chat int64, title string, price int64) (DarkPayInvoice, error) {
	if !s.DarkPayReady(ctx, "") {
		return DarkPayInvoice{}, ErrDarkPayOff
	}
	if price < 1000 || price > 500_000_000 || ref == "" {
		return DarkPayInvoice{}, fmt.Errorf("%w: amount", ErrInvalid)
	}
	now := s.now().Unix()
	if i, err := s.DarkPayLatest(ctx, ref); err == nil {
		switch {
		case i.State == "open" && i.Price == price && i.Expires-now >= 120:
			return i, nil
		case i.State == "paid" || i.State == "applying" || i.State == "done":
			return i, nil // already paid: the caller tells so
		}
	}
	mins := s.DarkPayConfig(ctx).Minutes
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DarkPayInvoice{}, err
	}
	defer tx.Rollback()
	amount, ok := darkpayPick(price, func(a int64) bool {
		var n int
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM darkpay_invoices WHERE amount=? AND state='open' AND hold_until>=?`, a, now).Scan(&n)
		return n > 0
	})
	if !ok {
		return DarkPayInvoice{}, ErrDarkPayOff
	}
	exp := now + int64(mins)*60
	r, err := tx.ExecContext(ctx, `INSERT INTO darkpay_invoices(ref,chat,title,price,amount,created_unix,expires_unix,hold_until) VALUES(?,?,?,?,?,?,?,?)`,
		ref, chat, title, price, amount, now, exp, exp+int64(darkpayHold/time.Second))
	if err != nil {
		return DarkPayInvoice{}, err
	}
	id, _ := r.LastInsertId()
	if err := tx.Commit(); err != nil {
		return DarkPayInvoice{}, err
	}
	return s.DarkPayInvoiceByID(ctx, id)
}

// DarkPayRecent lists the newest invoices.
func (s *Store) DarkPayRecent(ctx context.Context, limit int) ([]DarkPayInvoice, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT `+darkpayInvCols+` FROM darkpay_invoices ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DarkPayInvoice{}
	for rows.Next() {
		i, err := scanDarkPayInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // before darkpayDecorate reads the settings: one connection at a time
	for n := range out {
		out[n] = s.darkpayDecorate(ctx, out[n])
	}
	return out, nil
}

// ---- reading the bank's SMS ----

var (
	dpNormalizer = strings.NewReplacer(
		"۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4", "۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9",
		"٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4", "٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9",
		"ي", "ی", "ك", "ک", "٬", ",", "‏", "", "‎", "", "‪", "", "‫", "", "‬", "", "‌", " ", " ", " ", "\r", "\n")
	dpBalanceRE = regexp.MustCompile(`(?:موجودی|مانده)\s*[:：]?\s*([0-9][0-9,]*)\s*ریال`)
	dpAmountRE  = regexp.MustCompile(`([0-9][0-9,]*)\s*ریال`)
)

func dpNumber(s string) int64 {
	n, err := strconv.ParseInt(strings.ReplaceAll(s, ",", ""), 10, 64)
	if err != nil || n < 0 || n > 1e16 {
		return -1
	}
	return n
}

// parseBankSMS reads a transaction SMS: "in" (deposit) or "out", the
// amount and the balance after it, both in rial. kind is "" when the text
// does not say; the balance then tells. ok=false: not a transaction.
func parseBankSMS(body string) (kind string, rial, balance int64, ok bool) {
	t := dpNormalizer.Replace(body)
	bm := dpBalanceRE.FindStringSubmatchIndex(t)
	if bm == nil {
		return "", 0, 0, false
	}
	balance = dpNumber(t[bm[2]:bm[3]])
	rial = -1
	for _, m := range dpAmountRE.FindAllStringSubmatchIndex(t, -1) {
		if m[0] >= bm[0] && m[0] < bm[1] {
			continue // the balance itself
		}
		rial = dpNumber(t[m[2]:m[3]])
		break
	}
	if rial <= 0 || balance < 0 {
		return "", 0, 0, false
	}
	in := strings.Contains(t, "واریز") || strings.Contains(t, "نشست")
	out := strings.Contains(t, "برداشت") || strings.Contains(t, "پرید") || strings.Contains(t, "خرید")
	switch {
	case in && !out:
		kind = "in"
	case out && !in:
		kind = "out"
	}
	return kind, rial, balance, true
}

func sameSender(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		s = strings.TrimPrefix(s, "+")
		if strings.HasPrefix(s, "98") && len(s) > 6 {
			s = s[2:]
		}
		return strings.TrimLeft(s, "0")
	}
	return norm(a) == norm(b)
}

// DarkPaySMSIn is one message from the phone.
type DarkPaySMSIn struct {
	Sender string `json:"sender"`
	Body   string `json:"body"`
	Date   int64  `json:"date"` // when the phone got it (unix ms)
}

// DarkPaySMS is a stored bank message.
type DarkPaySMS struct {
	ID       int64  `json:"id"`
	Sender   string `json:"sender"`
	Body     string `json:"body"`
	SMSUnix  int64  `json:"sms_unix"`
	GotUnix  int64  `json:"got_unix"`
	Kind     string `json:"kind"` // in | out | "" (not a transaction)
	Rial     int64  `json:"rial"`
	Balance  int64  `json:"balance"`
	Chain    string `json:"chain"` // ok | break | ""
	State    string `json:"state"` // matched | held | unmatched | out | history | ignored | assigned | wallet | dismissed | rejected
	Invoice  int64  `json:"invoice"`
	DoneBy   string `json:"done_by,omitempty"`
	DoneUnix int64  `json:"done_unix,omitempty"`
	Note     string `json:"note,omitempty"`
}

// Toman is the amount in toman.
func (m DarkPaySMS) Toman() int64 { return m.Rial / 10 }

const darkpaySMSCols = `id,sender,body,sms_unix,got_unix,kind,rial,balance,chain,state,invoice,done_by,done_unix,note`

func scanDarkPaySMS(r interface{ Scan(...any) error }) (DarkPaySMS, error) {
	var m DarkPaySMS
	err := r.Scan(&m.ID, &m.Sender, &m.Body, &m.SMSUnix, &m.GotUnix, &m.Kind, &m.Rial, &m.Balance, &m.Chain, &m.State, &m.Invoice, &m.DoneBy, &m.DoneUnix, &m.Note)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

func (s *Store) DarkPaySMSByID(ctx context.Context, id int64) (DarkPaySMS, error) {
	return scanDarkPaySMS(s.ro.QueryRowContext(ctx, `SELECT `+darkpaySMSCols+` FROM darkpay_sms WHERE id=?`, id))
}

// DarkPayMessages lists the deposits, newest first (the owner's
// withdrawals are never listed); state "" = all, "attention" = the ones
// that wait for the owner.
func (s *Store) DarkPayMessages(ctx context.Context, state string, limit int) ([]DarkPaySMS, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q, args := `SELECT `+darkpaySMSCols+` FROM darkpay_sms WHERE kind='in' AND state NOT IN ('ignored')`, []any{}
	switch state {
	case "":
	case "attention":
		q += ` AND state IN ('held','unmatched')`
	default:
		q += ` AND state=?`
		args = append(args, state)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.ro.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DarkPaySMS{}
	for rows.Next() {
		m, err := scanDarkPaySMS(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// The chain's last trusted balance (rial), the message it came from and
// that message's time.
type darkpayAnchor struct {
	Balance int64 `json:"balance"`
	SMS     int64 `json:"sms"`
	At      int64 `json:"at,omitempty"`
}

func (s *Store) darkpayAnchor(ctx context.Context) (darkpayAnchor, bool) {
	var a darkpayAnchor
	if json.Unmarshal([]byte(s.Setting(ctx, "darkpay_anchor")), &a) != nil || a.SMS == 0 {
		return a, false
	}
	return a, true
}

func (s *Store) setDarkPayAnchor(ctx context.Context, a darkpayAnchor) {
	raw, _ := json.Marshal(a)
	_ = s.SetSetting(ctx, "darkpay_anchor", string(raw))
}

// DarkPayIngest takes messages from the phone, oldest first. history marks
// the messages the phone already had when it was paired: they only give the
// starting balance and pay nothing. A message in that batch that arrived
// after the pairing code was made is a live one (the phone sends its first
// batch only once the bank is picked, which can be after a deposit), so it
// can pay. It returns how many were new.
func (s *Store) DarkPayIngest(ctx context.Context, device string, msgs []DarkPaySMSIn, history bool) (int, error) {
	if len(msgs) > darkpayMaxBatch {
		return 0, fmt.Errorf("%w: at most %d messages at once", ErrInvalid, darkpayMaxBatch)
	}
	darkpayMu.Lock()
	defer darkpayMu.Unlock()
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].Date < msgs[j].Date })
	cfg := s.DarkPayConfig(ctx)
	woke := false
	if !cfg.Strict {
		woke = s.darkpayReleaseHeld(ctx)
	}
	var paired int64 // when this phone's pairing code was made
	_ = s.ro.QueryRowContext(ctx, `SELECT created_unix FROM darkpay_devices WHERE id=?`, device).Scan(&paired)
	n := 0
	for _, m := range msgs {
		if len(m.Body) > 2000 || len(m.Sender) > 100 {
			continue
		}
		sum := sha256.Sum256([]byte(m.Sender + "\n" + strconv.FormatInt(m.Date, 10) + "\n" + m.Body))
		hash := hex.EncodeToString(sum[:])
		bsum := sha256.Sum256([]byte(m.Body))
		bodySum := hex.EncodeToString(bsum[:])
		var dup int
		_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM darkpay_sms WHERE body_sum=? AND sms_unix BETWEEN ? AND ?`, bodySum, m.Date/1000-180, m.Date/1000+180).Scan(&dup)
		if dup > 0 {
			continue // the same message again under another time (the phone stored it twice)
		}
		kind, rial, bal, isTx := parseBankSMS(m.Body)
		state := ""
		switch {
		case cfg.Sender != "" && !sameSender(m.Sender, cfg.Sender):
			state = "ignored"
		case !isTx:
			state = "ignored"
		case history && (paired == 0 || m.Date/1000 <= paired):
			state = "history"
		}
		if !isTx {
			kind, rial, bal = "", 0, -1
		}
		r, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO darkpay_sms(hash,device,sender,body,body_sum,sms_unix,got_unix,kind,rial,balance,state) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			hash, device, m.Sender, m.Body, bodySum, m.Date/1000, s.now().Unix(), kind, rial, bal, state)
		if err != nil {
			return n, err
		}
		if k, _ := r.RowsAffected(); k == 0 {
			continue // sent before
		}
		n++
		id, _ := r.LastInsertId()
		switch state {
		case "ignored":
		case "history":
			s.setDarkPayAnchor(ctx, darkpayAnchor{Balance: bal, SMS: id, At: m.Date / 1000})
		default:
			if s.darkpayProcess(ctx, id, cfg.Strict) {
				woke = true
			}
		}
		// Only a deposit keeps its text; a withdrawal keeps the numbers.
		_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET body='' WHERE id=? AND kind<>'in'`, id)
	}
	if woke {
		darkpayWake()
	}
	return n, nil
}

// darkpayProcess places one new transaction message: chain check, then a
// deposit pays its invoice, waits for the owner, or stays unmatched. It
// reports whether the bot has something to do. Not strict, a message the
// bank's wording calls a deposit is trusted whatever its balance, and the
// anchor follows the newest message so the chain shown stays meaningful.
func (s *Store) darkpayProcess(ctx context.Context, id int64, strict bool) bool {
	m, err := s.DarkPaySMSByID(ctx, id)
	if err != nil {
		return false
	}
	a, have := s.darkpayAnchor(ctx)
	chain := "break"
	if have {
		switch {
		case (m.Kind == "in" || m.Kind == "") && a.Balance+m.Rial == m.Balance:
			chain, m.Kind = "ok", "in"
		case (m.Kind == "out" || m.Kind == "") && a.Balance-m.Rial == m.Balance:
			chain, m.Kind = "ok", "out"
		}
	}
	known := m.Kind != ""
	if !known {
		m.Kind = "in" // unknown wording and no chain: treat as a deposit, which waits for the owner
	}
	switch {
	case chain == "ok":
		s.setDarkPayAnchor(ctx, darkpayAnchor{Balance: m.Balance, SMS: m.ID, At: m.SMSUnix})
	case !strict && known && (!have || m.SMSUnix >= a.At):
		s.setDarkPayAnchor(ctx, darkpayAnchor{Balance: m.Balance, SMS: m.ID, At: m.SMSUnix})
	}
	return s.darkpayPlace(ctx, m, chain, chain == "ok" || (!strict && known))
}

// darkpayPlace sets a message's state: a deposit that is trusted (by the
// chain, or by its wording when not strict) pays the invoice of its exact
// amount; one that is not waits for the owner.
func (s *Store) darkpayPlace(ctx context.Context, m DarkPaySMS, chain string, trusted bool) bool {
	if m.Kind == "out" {
		_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET kind='out', chain=?, state='out' WHERE id=?`, chain, m.ID)
		return false
	}
	inv := int64(0)
	if m.Rial%10 == 0 {
		_ = s.ro.QueryRowContext(ctx, `SELECT id FROM darkpay_invoices WHERE amount=? AND state='open' AND hold_until>=? ORDER BY id DESC LIMIT 1`,
			m.Toman(), s.now().Unix()).Scan(&inv)
	}
	state := "unmatched"
	switch {
	case inv != 0 && trusted:
		state = "matched"
	case inv != 0:
		state = "held"
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET kind='in', chain=?, state=?, invoice=? WHERE id=?`, chain, state, inv, m.ID)
	if state == "matched" {
		return s.darkpayMarkPaid(ctx, inv, m, "auto")
	}
	return true // the owner hears about it
}

// darkpayReleaseHeld pays the deposits that wait only because their balance
// did not follow (strict was on, or an older version held them), now that
// strict is off. A message whose wording does not say deposit keeps
// waiting. Call with darkpayMu held.
func (s *Store) darkpayReleaseHeld(ctx context.Context) bool {
	held, _ := s.DarkPayMessages(ctx, "held", 100)
	woke := false
	for _, m := range held {
		if kind, _, _, ok := parseBankSMS(m.Body); !ok || kind != "in" || m.Invoice == 0 {
			continue
		}
		r, err := s.db.ExecContext(ctx, `UPDATE darkpay_sms SET state='matched', note='released' WHERE id=? AND state='held'`, m.ID)
		if err != nil {
			continue
		}
		if k, _ := r.RowsAffected(); k != 1 {
			continue
		}
		if s.darkpayMarkPaid(ctx, m.Invoice, m, "auto") {
			woke = true
		} else {
			_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET state='held', note='' WHERE id=?`, m.ID) // its invoice is closed: the owner decides
		}
	}
	return woke
}

// darkpayMarkPaid records that a deposit paid an invoice; the bot then
// delivers. Other open invoices of the same payment are dropped.
func (s *Store) darkpayMarkPaid(ctx context.Context, inv int64, m DarkPaySMS, how string) bool {
	r, err := s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='paid', paid_unix=?, paid_toman=?, sms_id=?, how=? WHERE id=? AND state='open'`, s.now().Unix(), m.Toman(), m.ID, how, inv)
	if err != nil {
		return false
	}
	if k, _ := r.RowsAffected(); k != 1 {
		return false
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET notified=1 WHERE id=?`, m.ID)
	_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='void', result='replaced' WHERE ref=(SELECT ref FROM darkpay_invoices WHERE id=?) AND state='open' AND id<>?`, inv, inv)
	return true
}

// rechain trusts the messages after a confirmed one while each follows from
// the one before it, and moves the anchor to the last of them.
func (s *Store) darkpayRechain(ctx context.Context, from DarkPaySMS) {
	a := darkpayAnchor{Balance: from.Balance, SMS: from.ID}
	rows, err := s.ro.QueryContext(ctx, `SELECT `+darkpaySMSCols+` FROM darkpay_sms WHERE id>? AND state NOT IN ('ignored','history') ORDER BY id`, from.ID)
	if err != nil {
		return
	}
	var later []DarkPaySMS
	for rows.Next() {
		if m, err := scanDarkPaySMS(rows); err == nil {
			later = append(later, m)
		}
	}
	rows.Close()
	for _, m := range later {
		var kind string
		switch {
		case a.Balance+m.Rial == m.Balance && m.Kind != "out":
			kind = "in"
		case a.Balance-m.Rial == m.Balance && m.Kind != "in":
			kind = "out"
		default:
			s.setDarkPayAnchor(ctx, a)
			return // the chain breaks again here
		}
		a = darkpayAnchor{Balance: m.Balance, SMS: m.ID}
		if m.Chain == "ok" {
			continue
		}
		m.Kind = kind
		if m.State == "held" || m.State == "unmatched" || m.State == "out" {
			s.darkpayPlace(ctx, m, "ok", true)
		} else {
			_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET chain='ok' WHERE id=?`, m.ID)
		}
	}
	s.setDarkPayAnchor(ctx, a)
}

// DarkPayDecide is the owner's answer on a message that waits:
//   - approve: the message is real (checked in the bank app); a held deposit
//     pays its invoice and the chain continues from this balance;
//   - reject: not real (or not a payment); nothing is paid;
//   - assign: an unmatched deposit pays invoice inv;
//   - wallet: an unmatched deposit is added to chat's toman wallet;
//   - dismiss: handled outside DarkPay (a receipt, a refund…).
func (s *Store) DarkPayDecide(ctx context.Context, id int64, action string, inv, chat int64, by string) (DarkPaySMS, error) {
	darkpayMu.Lock()
	defer darkpayMu.Unlock()
	m, err := s.DarkPaySMSByID(ctx, id)
	if err != nil {
		return m, err
	}
	if m.State != "held" && m.State != "unmatched" {
		return m, fmt.Errorf("%w: this message was already handled (%s)", ErrInvalid, m.State)
	}
	now := s.now().Unix()
	done := func(state, note string, invoice int64) error {
		r, err := s.db.ExecContext(ctx, `UPDATE darkpay_sms SET state=?, note=?, invoice=?, done_by=?, done_unix=?, notified=1 WHERE id=? AND state IN ('held','unmatched')`, state, note, invoice, by, now, id)
		if err != nil {
			return err
		}
		if k, _ := r.RowsAffected(); k != 1 {
			return fmt.Errorf("%w: this message was already handled", ErrInvalid)
		}
		return nil
	}
	switch action {
	case "approve":
		if m.State == "held" && m.Invoice != 0 {
			if err := done("matched", "approved", m.Invoice); err != nil {
				return m, err
			}
			if !s.darkpayMarkPaid(ctx, m.Invoice, m, "approved") {
				_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET state='unmatched', note='invoice closed' WHERE id=?`, id)
			}
		} else {
			// Real, but it pays nothing by itself: it still waits to be assigned.
			if _, err := s.db.ExecContext(ctx, `UPDATE darkpay_sms SET state='unmatched', note='approved', done_by=?, done_unix=?, notified=1 WHERE id=?`, by, now, id); err != nil {
				return m, err
			}
		}
		_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_sms SET chain='ok' WHERE id=?`, id)
		s.darkpayRechain(ctx, m)
		darkpayWake()
	case "reject":
		if err := done("rejected", "rejected", m.Invoice); err != nil {
			return m, err
		}
	case "assign":
		i, err := s.DarkPayInvoiceByID(ctx, inv)
		if err != nil || (i.State != "open" && i.State != "expired") {
			return m, fmt.Errorf("%w: that invoice is not waiting for a payment", ErrInvalid)
		}
		if err := done("assigned", "", inv); err != nil {
			return m, err
		}
		_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='open' WHERE id=? AND state='open'`, inv)
		if !s.darkpayMarkPaid(ctx, inv, m, "assigned") {
			return m, fmt.Errorf("%w: that invoice is not waiting for a payment", ErrInvalid)
		}
		darkpayWake()
	case "wallet":
		if chat == 0 || m.Kind != "in" {
			return m, fmt.Errorf("%w: a Telegram id", ErrInvalid)
		}
		if err := done("wallet", "wallet "+strconv.FormatInt(chat, 10), 0); err != nil {
			return m, err
		}
		if err := s.DarkPayToWallet(ctx, chat, m.Toman(), "DarkPay #"+strconv.FormatInt(m.ID, 10)); err != nil {
			return m, err
		}
	case "dismiss":
		if err := done("dismissed", "", m.Invoice); err != nil {
			return m, err
		}
	default:
		return m, ErrInvalid
	}
	return s.DarkPaySMSByID(ctx, id)
}

// DarkPayToWallet adds a deposit to a customer's toman wallet with the owner.
func (s *Store) DarkPayToWallet(ctx context.Context, chat, toman int64, note string) error {
	if toman <= 0 {
		return ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO toman_wallet(seller,chat_id,unix,delta,kind,note) VALUES('',?,?,?,?,?)`, chat, s.now().Unix(), toman, "darkpay", note)
	return err
}

// ---- what the bot does with it ----

// DarkPayTake hands the bot the paid invoices to deliver, each once: they
// move to "applying" until DarkPayDone.
func (s *Store) DarkPayTake(ctx context.Context) []DarkPayInvoice {
	rows, err := s.ro.QueryContext(ctx, `SELECT `+darkpayInvCols+` FROM darkpay_invoices WHERE state='paid' ORDER BY id LIMIT 50`)
	if err != nil {
		return nil
	}
	var list []DarkPayInvoice
	for rows.Next() {
		if i, err := scanDarkPayInvoice(rows); err == nil {
			list = append(list, i)
		}
	}
	rows.Close()
	out := list[:0]
	for _, i := range list {
		r, err := s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='applying', result=? WHERE id=? AND state='paid'`, strconv.FormatInt(s.now().Unix(), 10), i.ID)
		if err != nil {
			continue
		}
		if k, _ := r.RowsAffected(); k == 1 {
			i.State = "applying"
			out = append(out, i)
		}
	}
	return out
}

// DarkPayDone records how a paid invoice ended: ok (delivered, or credited
// to the wallet) or failed (the owner delivers by hand).
func (s *Store) DarkPayDone(ctx context.Context, id int64, ok bool, result string) {
	state := "done"
	if !ok {
		state = "failed"
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state=?, result=? WHERE id=?`, state, result, id)
}

// DarkPayInterrupted returns paid invoices whose delivery was cut off and
// marks them failed: the owner checks them, since delivering again could
// deliver twice. The main bot calls it once when it starts, when nothing
// can be in the middle of a delivery.
func (s *Store) DarkPayInterrupted(ctx context.Context) []DarkPayInvoice {
	rows, err := s.ro.QueryContext(ctx, `SELECT `+darkpayInvCols+` FROM darkpay_invoices WHERE state='applying'`)
	if err != nil {
		return nil
	}
	var out []DarkPayInvoice
	for rows.Next() {
		if i, err := scanDarkPayInvoice(rows); err == nil {
			out = append(out, i)
		}
	}
	rows.Close()
	for _, i := range out {
		_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='failed', result='interrupted' WHERE id=? AND state='applying'`, i.ID)
	}
	return out
}

// DarkPayNotices are the messages the owner has not heard about yet: held
// deposits (balance does not follow) and deposits that match no invoice.
// Each is returned once.
func (s *Store) DarkPayNotices(ctx context.Context) []DarkPaySMS {
	rows, err := s.ro.QueryContext(ctx, `SELECT `+darkpaySMSCols+` FROM darkpay_sms WHERE notified=0 AND state IN ('held','unmatched') ORDER BY id LIMIT 20`)
	if err != nil {
		return nil
	}
	var list []DarkPaySMS
	for rows.Next() {
		if m, err := scanDarkPaySMS(rows); err == nil {
			list = append(list, m)
		}
	}
	rows.Close()
	out := list[:0]
	for _, m := range list {
		r, err := s.db.ExecContext(ctx, `UPDATE darkpay_sms SET notified=1 WHERE id=? AND notified=0`, m.ID)
		if err != nil {
			continue
		}
		if k, _ := r.RowsAffected(); k == 1 {
			out = append(out, m)
		}
	}
	return out
}

// DarkPayAlert tells whether the phone's state changed since the last
// alert: "down" when DarkPay is on but the phone went quiet, "up" when it
// came back. "" = nothing new.
func (s *Store) DarkPayAlert(ctx context.Context) string {
	c := s.DarkPayConfig(ctx)
	if !c.On {
		return ""
	}
	d, ok := s.DarkPayPhone(ctx)
	if !ok {
		return ""
	}
	last := s.Setting(ctx, "darkpay_alert")
	now := "up"
	if !d.Online {
		now = "down"
	}
	if last == now || (last == "" && now == "up") {
		if last == "" {
			_ = s.SetSetting(ctx, "darkpay_alert", now)
		}
		return ""
	}
	_ = s.SetSetting(ctx, "darkpay_alert", now)
	return now
}

func tehranDayStart(t time.Time) int64 {
	l := t.In(tehranLoc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, tehranLoc).Unix()
}
