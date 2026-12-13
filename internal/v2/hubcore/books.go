package hubcore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The books (دفتر مالی): every toman the owner takes in, read from where it
// already lands — the main store's card orders, wallet top-ups, panel and
// credit sales to resellers, payments recorded the old way — plus what is
// entered by hand: costs (servers, tunnels, domains; once or every month,
// in toman or dollars), payments from connected shops, and other income.
// A connected shop pays for the traffic its users use: its bill grows each
// day by that day's traffic at its price per TB (1 TB = 1000 GB; a GB is
// 1024 MB, as everywhere in the panel). A month (Persian calendar, Tehran time) sets income
// against costs and the traffic every server carried.
//
// Only the owner's own money counts: a reseller's bot sells for the
// reseller, and a purchase paid from a wallet spent money already counted
// when the wallet was topped up. A row that is not real money (a receipt
// sent twice) can be set aside without changing the order itself.

const booksSchema = `
CREATE TABLE IF NOT EXISTS fin_entries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  unix INTEGER NOT NULL,
  kind TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT '',
  party TEXT NOT NULL DEFAULT '',
  node_id TEXT NOT NULL DEFAULT '',
  amount INTEGER NOT NULL DEFAULT 0,
  currency TEXT NOT NULL DEFAULT 'toman',
  foreign_amount REAL NOT NULL DEFAULT 0,
  rate INTEGER NOT NULL DEFAULT 0,
  bytes INTEGER NOT NULL DEFAULT 0,
  monthly INTEGER NOT NULL DEFAULT 0,
  until_unix INTEGER NOT NULL DEFAULT 0,
  note TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL DEFAULT '',
  created_unix INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS fin_entries_unix ON fin_entries(unix);
CREATE TABLE IF NOT EXISTS tenant_prices (
  tenant TEXT NOT NULL,
  from_day TEXT NOT NULL,
  per_gb INTEGER NOT NULL,
  PRIMARY KEY(tenant, from_day)
);
CREATE TABLE IF NOT EXISTS fin_void (
  ref TEXT PRIMARY KEY,
  unix INTEGER NOT NULL,
  actor TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT ''
);`

func (s *Store) ensureBooksSchema() error {
	if _, err := s.db.Exec(booksSchema + repBooksSchema + debtPaySchema); err != nil {
		return err
	}
	// v2.89.1: prices are kept per TB (exact), per GB only for show.
	return s.addColumn("tenant_prices", "per_tb", "INTEGER NOT NULL DEFAULT 0")
}

// FinEntry is a row entered by hand.
type FinEntry struct {
	ID       int64   `json:"id"`
	Unix     int64   `json:"unix"`
	Kind     string  `json:"kind"`     // cost | income | tenant | rep (a payment from a credit reseller)
	Category string  `json:"category"` // cost: server | tunnel | domain | other
	Party    string  `json:"party"`    // tenant: its id (a payment from it); otherwise who paid or was paid
	NodeID   string  `json:"node_id"`  // cost: the server it is for
	Amount   int64   `json:"amount"`   // toman (a dollar entry: what it came to)
	Currency string  `json:"currency"` // toman | usd
	Foreign  float64 `json:"foreign"`  // usd: the dollar amount
	Rate     int64   `json:"rate"`     // usd: toman per dollar used
	Bytes    int64   `json:"bytes"`    // unused (kept for rows of v2.88.0)
	Monthly  bool    `json:"monthly"`  // cost: repeats every month from Unix
	Until    int64   `json:"until"`    // monthly: last day it counts (0 = ongoing)
	Note     string  `json:"note"`
	Actor    string  `json:"actor"`
}

var finCostCats = map[string]bool{"server": true, "tunnel": true, "domain": true, "other": true}

const finEntryCols = `id,unix,kind,category,party,node_id,amount,currency,foreign_amount,rate,bytes,monthly,until_unix,note,actor`

func scanFinEntry(sc interface{ Scan(...any) error }) (FinEntry, error) {
	var e FinEntry
	err := sc.Scan(&e.ID, &e.Unix, &e.Kind, &e.Category, &e.Party, &e.NodeID, &e.Amount, &e.Currency, &e.Foreign, &e.Rate, &e.Bytes, &e.Monthly, &e.Until, &e.Note, &e.Actor)
	return e, err
}

// The dollar rate is kept per Persian month: a rate applies from the month
// it is set in onward, so a closed month keeps the rate it had.
func (s *Store) usdRates(ctx context.Context) map[string]int64 {
	m := map[string]int64{}
	_ = json.Unmarshal([]byte(s.Setting(ctx, "fin_usd_rates")), &m)
	return m
}

// USDRateFor is the dollar rate (toman) of a month; 0 = never set.
func (s *Store) USDRateFor(ctx context.Context, month string) int64 {
	best, rate := "", int64(0)
	for k, v := range s.usdRates(ctx) {
		if k <= month && k > best {
			best, rate = k, v
		}
	}
	return rate
}

// USDRate is this month's dollar rate.
func (s *Store) USDRate(ctx context.Context) int64 {
	return s.USDRateFor(ctx, jMonthOf(s.now().Unix()))
}

// SetUSDRate sets the dollar rate from this month on.
func (s *Store) SetUSDRate(ctx context.Context, rate int64) error {
	if rate < 0 || rate > 100_000_000 {
		return ErrInvalid
	}
	m := s.usdRates(ctx)
	m[jMonthOf(s.now().Unix())] = rate
	b, _ := json.Marshal(m)
	return s.SetSetting(ctx, "fin_usd_rates", string(b))
}

// PutFinEntry adds (ID 0) or changes a hand-made row.
func (s *Store) PutFinEntry(ctx context.Context, actor string, e FinEntry) (int64, error) {
	e.Note, e.Party, e.Category = strings.TrimSpace(e.Note), strings.TrimSpace(e.Party), strings.TrimSpace(e.Category)
	if e.Unix == 0 {
		e.Unix = s.now().Unix()
	}
	if len(e.Note) > 300 || len(e.Party) > 80 || e.Unix < 0 || e.Unix > s.now().AddDate(1, 0, 0).Unix() {
		return 0, ErrInvalid
	}
	switch e.Kind {
	case "cost":
		if e.Category == "" {
			e.Category = "other"
		}
		if !finCostCats[e.Category] {
			return 0, fmt.Errorf("%w: unknown cost type", ErrInvalid)
		}
		if e.NodeID != "" {
			var x int
			if s.ro.QueryRowContext(ctx, `SELECT 1 FROM nodes WHERE id=?`, e.NodeID).Scan(&x) != nil {
				return 0, fmt.Errorf("%w: unknown server", ErrInvalid)
			}
		}
		e.Bytes = 0
	case "tenant":
		var x int
		if s.ro.QueryRowContext(ctx, `SELECT 1 FROM tenants WHERE id=?`, e.Party).Scan(&x) != nil {
			return 0, fmt.Errorf("%w: unknown connected shop", ErrInvalid)
		}
		e.Monthly, e.Until, e.NodeID, e.Category, e.Bytes = false, 0, "", "", 0
	case "rep":
		if !s.topRep(ctx, e.Party) {
			return 0, fmt.Errorf("%w: unknown reseller", ErrInvalid)
		}
		e.Monthly, e.Until, e.NodeID, e.Category, e.Bytes = false, 0, "", "", 0
	case "income":
		e.Monthly, e.Until, e.NodeID, e.Bytes = false, 0, "", 0
	default:
		return 0, fmt.Errorf("%w: unknown entry kind", ErrInvalid)
	}
	switch e.Currency {
	case "", "toman":
		e.Currency, e.Foreign, e.Rate = "toman", 0, 0
	case "usd":
		if e.Foreign <= 0 || e.Foreign > 1e7 {
			return 0, fmt.Errorf("%w: write the dollar amount", ErrInvalid)
		}
		if e.Rate <= 0 {
			e.Rate = s.USDRate(ctx)
		}
		if e.Rate <= 0 {
			return 0, fmt.Errorf("%w: set the dollar rate first", ErrInvalid)
		}
		e.Amount = int64(math.Round(e.Foreign * float64(e.Rate)))
	default:
		return 0, fmt.Errorf("%w: unknown currency", ErrInvalid)
	}
	if e.Amount <= 0 || e.Amount > 1e13 {
		return 0, fmt.Errorf("%w: write the amount", ErrInvalid)
	}
	if !e.Monthly {
		e.Until = 0
	} else if e.Until != 0 && e.Until < e.Unix {
		return 0, fmt.Errorf("%w: the end is before the start", ErrInvalid)
	}
	if e.ID == 0 {
		r, err := s.db.ExecContext(ctx, `INSERT INTO fin_entries(unix,kind,category,party,node_id,amount,currency,foreign_amount,rate,bytes,monthly,until_unix,note,actor,created_unix)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, e.Unix, e.Kind, e.Category, e.Party, e.NodeID, e.Amount, e.Currency, e.Foreign, e.Rate, e.Bytes, e.Monthly, e.Until, e.Note, actor, s.now().Unix())
		if err != nil {
			return 0, err
		}
		return r.LastInsertId()
	}
	r, err := s.db.ExecContext(ctx, `UPDATE fin_entries SET unix=?,kind=?,category=?,party=?,node_id=?,amount=?,currency=?,foreign_amount=?,rate=?,bytes=?,monthly=?,until_unix=?,note=?,actor=? WHERE id=?`,
		e.Unix, e.Kind, e.Category, e.Party, e.NodeID, e.Amount, e.Currency, e.Foreign, e.Rate, e.Bytes, e.Monthly, e.Until, e.Note, actor, e.ID)
	if err != nil {
		return 0, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	return e.ID, nil
}

// DeleteFinEntry removes a hand-made row.
func (s *Store) DeleteFinEntry(ctx context.Context, id int64) error {
	r, err := s.db.ExecContext(ctx, `DELETE FROM fin_entries WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetFinVoid sets an automatic row aside (on) or counts it again (off).
func (s *Store) SetFinVoid(ctx context.Context, actor, ref, note string, on bool) error {
	if !finRefRE(ref) {
		return ErrInvalid
	}
	if !on {
		_, err := s.db.ExecContext(ctx, `DELETE FROM fin_void WHERE ref=?`, ref)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO fin_void(ref,unix,actor,note) VALUES(?,?,?,?) ON CONFLICT(ref) DO UPDATE SET note=excluded.note, actor=excluded.actor`,
		ref, s.now().Unix(), actor, strings.TrimSpace(note))
	return err
}

func finRefRE(ref string) bool {
	kind, id, ok := strings.Cut(ref, ":")
	if !ok || (kind != "o" && kind != "t" && kind != "r" && kind != "l") {
		return false
	}
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0
}

// ---- months ----

// jalaliToGregorian is the Gregorian date of a Persian calendar date.
func jalaliToGregorian(jy, jm, jd int) (int, int, int) {
	jy += 1595
	days := -355668 + 365*jy + (jy/33)*8 + ((jy%33)+3)/4 + jd
	if jm < 7 {
		days += (jm - 1) * 31
	} else {
		days += (jm-7)*30 + 186
	}
	gy := 400 * (days / 146097)
	days %= 146097
	if days > 36524 {
		days--
		gy += 100 * (days / 36524)
		days %= 36524
		if days >= 365 {
			days++
		}
	}
	gy += 4 * (days / 1461)
	days %= 1461
	if days > 365 {
		gy += (days - 1) / 365
		days = (days - 1) % 365
	}
	gd := days + 1
	feb := 28
	if gy%4 == 0 && gy%100 != 0 || gy%400 == 0 {
		feb = 29
	}
	months := []int{31, feb, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	gm := 0
	for gm < 12 && gd > months[gm] {
		gd -= months[gm]
		gm++
	}
	return gy, gm + 1, gd
}

// jMonth is a Persian calendar month, "1405-09".
func jMonthOf(unix int64) string {
	t := time.Unix(unix+tehranOffset, 0).UTC()
	jy, jm, _ := toJalali(t.Year(), int(t.Month()), t.Day())
	return fmt.Sprintf("%04d-%02d", jy, jm)
}

// jMonthStart is when the Persian month of a time began (Tehran): "this
// month" wherever the owner or a reseller reads it.
func jMonthStart(unix int64) int64 {
	from, _, _ := jMonthRange(jMonthOf(unix))
	return from
}

// jMonthRange is the start of a Persian month and of the next, as Unix times
// of Tehran midnight.
func jMonthRange(month string) (from, to int64, err error) {
	var jy, jm int
	if _, e := fmt.Sscanf(month, "%d-%d", &jy, &jm); e != nil || jy < 1390 || jy > 1500 || jm < 1 || jm > 12 {
		return 0, 0, fmt.Errorf("%w: month", ErrInvalid)
	}
	start := func(y, m int) int64 {
		gy, gm, gd := jalaliToGregorian(y, m, 1)
		return time.Date(gy, time.Month(gm), gd, 0, 0, 0, 0, time.UTC).Unix() - tehranOffset
	}
	ny, nm := jy, jm+1
	if nm > 12 {
		ny, nm = jy+1, 1
	}
	return start(jy, jm), start(ny, nm), nil
}

func jMonthShift(month string, by int) string {
	var jy, jm int
	_, _ = fmt.Sscanf(month, "%d-%d", &jy, &jm)
	n := jy*12 + (jm - 1) + by
	return fmt.Sprintf("%04d-%02d", n/12, n%12+1)
}

// ---- the month ----

// BookRow is one line of the books: money in (+) or out (−).
type BookRow struct {
	Ref    string    `json:"ref"`    // o:12 order, t:5 wallet top-up, r:9 panel/credit sale, l:4 old payment, e:3 by hand
	Unix   int64     `json:"unix"`   // when it was approved
	Source string    `json:"source"` // shop | wallet | panel | payment | income | tenant | cost
	Amount int64     `json:"amount"`
	Party  string    `json:"party"`
	Detail string    `json:"detail"`
	Card   string    `json:"card"` // last four digits of the card it was paid to
	Bank   string    `json:"bank"`
	Void   bool      `json:"void"`
	Test   bool      `json:"test"` // a top-up of an account marked as a test (not counted)
	Entry  *FinEntry `json:"entry,omitempty"`
}

// BookCard is what one card took in.
type BookCard struct {
	Card   string `json:"card"`
	Bank   string `json:"bank"`
	Holder string `json:"holder"`
	Amount int64  `json:"amount"`
	Count  int    `json:"count"`
}

// TenantPrice is a connected shop's price from a day on.
type TenantPrice struct {
	From  string `json:"from"`   // the Gregorian date of the Persian day it starts
	PerTB int64  `json:"per_tb"` // toman per TB
	PerGB int64  `json:"per_gb"` // the same per GB (a thousandth), rounded
}

// TenantDay is a day of a connected shop's bill.
type TenantDay struct {
	Day    string `json:"day"`
	Bytes  int64  `json:"bytes"`
	Charge int64  `json:"charge"`
}

// TenantBill is a connected shop's account: its traffic at its price
// since its first price, against what it paid.
type TenantBill struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Created      int64         `json:"created"`
	Prices       []TenantPrice `json:"prices"` // oldest first; none = not billed yet
	PerTB        int64         `json:"per_tb"` // today's price per TB
	Charged      int64         `json:"charged"`
	Paid         int64         `json:"paid"`
	Balance      int64         `json:"balance"` // owed (charged − paid); negative = paid ahead
	Bytes        int64         `json:"bytes"`   // traffic billed so far
	MonthBytes   int64         `json:"month_bytes"`
	MonthCharged int64         `json:"month_charged"`
	MonthPaid    int64         `json:"month_paid"`
	TodayBytes   int64         `json:"today_bytes"`
	TodayCharged int64         `json:"today_charged"`
	Daily        []TenantDay   `json:"daily"` // the last 30 days, oldest first
}

// BookMonth is a month in short, for the year chart.
type BookMonth struct {
	Month   string `json:"month"`
	Income  int64  `json:"income"`
	Costs   int64  `json:"costs"`
	Profit  int64  `json:"profit"`
	Traffic int64  `json:"traffic"`
}

// Books is the owner's month.
type Books struct {
	Month     string           `json:"month"`
	From      int64            `json:"from"`
	To        int64            `json:"to"`
	Income    int64            `json:"income"`
	BySource  map[string]int64 `json:"by_source"`
	ByCard    []BookCard       `json:"by_card"`
	Costs     int64            `json:"costs"`
	ByCat     map[string]int64 `json:"by_category"`
	Profit    int64            `json:"profit"`
	Traffic   int64            `json:"traffic"`
	CostPerTB int64            `json:"cost_per_tb"`
	Stars     int64            `json:"stars"` // Telegram Stars taken in the main store
	Rows      []BookRow        `json:"rows"`
	Tenants   []TenantBill     `json:"tenants"`
	Owed      int64            `json:"owed"`       // what connected shops and credit resellers owe now
	OwedShops int64            `json:"owed_shops"` // of it, connected shops
	OwedReps  int64            `json:"owed_reps"`  // of it, credit resellers
	Reps      []RepAccount     `json:"reps"`
	Prepaid   int64            `json:"prepaid"`  // customers' and resellers' wallets not spent yet
	USDRate   int64            `json:"usd_rate"` // toman per dollar this month (monthly dollar costs)
	Months    []BookMonth      `json:"months"`   // the last 12, oldest first
	Current   string           `json:"current"`  // this month
}

// bookRows are the rows of [from, to): money in from where it lands, and the
// hand-made rows (a monthly cost once per month it runs in).
func (s *Store) bookRows(ctx context.Context, from, to int64) ([]BookRow, error) {
	var out []BookRow
	add := func(q string, args []any, f func(*sql.Rows) (BookRow, error)) error {
		rows, err := s.ro.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := f(rows)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	}
	// Card orders of the main store (wallet and Stars orders are not new money).
	if err := add(`SELECT o.id, CASE WHEN o.done_unix>0 THEN o.done_unix ELSE o.created_unix END, o.amount, o.buyer, o.client_email, o.renew, COALESCE(c.number,''), COALESCE(c.bank,'')
FROM orders o LEFT JOIN pay_card_use u ON u.ref='o:'||o.id LEFT JOIN pay_cards c ON c.id=u.card_id
WHERE o.seller='' AND o.status='fulfilled' AND o.method='manual' AND o.amount>0 AND (CASE WHEN o.done_unix>0 THEN o.done_unix ELSE o.created_unix END) >= ? AND (CASE WHEN o.done_unix>0 THEN o.done_unix ELSE o.created_unix END) < ?`,
		[]any{from, to}, func(rows *sql.Rows) (BookRow, error) {
			var r BookRow
			var id int64
			var buyer, email, number string
			var renew bool
			err := rows.Scan(&id, &r.Unix, &r.Amount, &buyer, &email, &renew, &number, &r.Bank)
			r.Ref, r.Source, r.Party, r.Detail = "o:"+strconv.FormatInt(id, 10), "shop", firstNonEmpty(buyer, email), email
			if renew {
				r.Detail += " (renew)"
			}
			r.Card = cardTail(number)
			return r, err
		}); err != nil {
		return nil, err
	}
	// Wallet top-ups in the main store (resellers top up here too).
	chats := map[int]int64{} // row → customer, named after the rows are read
	if err := add(`SELECT t.id, t.done_unix, t.amount, t.chat_id, COALESCE(c.number,''), COALESCE(c.bank,'')
FROM toman_topups t LEFT JOIN pay_card_use u ON u.ref='t:'||t.id LEFT JOIN pay_cards c ON c.id=u.card_id
WHERE t.seller='' AND t.status='approved' AND t.done_unix >= ? AND t.done_unix < ?`, []any{from, to}, func(rows *sql.Rows) (BookRow, error) {
		var r BookRow
		var id, chat int64
		var number string
		err := rows.Scan(&id, &r.Unix, &r.Amount, &chat, &number, &r.Bank)
		r.Ref, r.Source, r.Party = "t:"+strconv.FormatInt(id, 10), "wallet", strconv.FormatInt(chat, 10)
		r.Card = cardTail(number)
		chats[len(out)] = chat
		return r, err
	}); err != nil {
		return nil, err
	}
	for i, chat := range chats {
		if n := s.TgName(ctx, chat); n != "" {
			out[i].Party = n
		}
	}
	// Panels, credit and reseller wallets sold from the main bot for a receipt.
	if err := add(`SELECT id, decided_unix, price, buyer_name, rep_id, kind FROM rep_orders
WHERE seller='' AND status='approved' AND receipt<>'' AND price>0 AND decided_unix >= ? AND decided_unix < ?`, []any{from, to}, func(rows *sql.Rows) (BookRow, error) {
		var r BookRow
		var id int64
		var name, rep, kind string
		err := rows.Scan(&id, &r.Unix, &r.Amount, &name, &rep, &kind)
		r.Ref, r.Source, r.Party, r.Detail = "r:"+strconv.FormatInt(id, 10), "panel", firstNonEmpty(rep, name), kind
		return r, err
	}); err != nil {
		return nil, err
	}
	// Payments recorded on the old finance page.
	if err := add(`SELECT id, unix, amount, rep_id, note FROM credit_ledger WHERE kind='payment' AND amount>0 AND unix >= ? AND unix < ?`, []any{from, to}, func(rows *sql.Rows) (BookRow, error) {
		var r BookRow
		var id int64
		err := rows.Scan(&id, &r.Unix, &r.Amount, &r.Party, &r.Detail)
		r.Ref, r.Source = "l:"+strconv.FormatInt(id, 10), "payment"
		return r, err
	}); err != nil {
		return nil, err
	}
	// By hand: one-off rows in the period, monthly costs once per month.
	rows, err := s.ro.QueryContext(ctx, `SELECT `+finEntryCols+` FROM fin_entries WHERE (monthly=0 AND unix >= ? AND unix < ?) OR (monthly=1 AND unix < ? AND (until_unix=0 OR until_unix >= ?)) ORDER BY unix`, from, to, to, from)
	if err != nil {
		return nil, err
	}
	var entries []FinEntry
	for rows.Next() {
		e, err := scanFinEntry(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		entries = append(entries, e)
	}
	rows.Close()
	for _, e := range entries {
		e := e
		if !e.Monthly {
			out = append(out, s.entryRow(e, e.Unix, e.Amount))
			continue
		}
		// A monthly cost counts in each Persian month it runs in, on the
		// day of the month it started; dollars at that month's rate.
		for m := jMonthOf(max(e.Unix, from)); ; m = jMonthShift(m, 1) {
			mf, mt, err := jMonthRange(m)
			if err != nil || mf >= to || e.Until != 0 && e.Until < mf {
				break
			}
			amount := e.Amount
			if r := s.USDRateFor(ctx, m); e.Currency == "usd" && r > 0 {
				amount = int64(math.Round(e.Foreign * float64(r)))
			}
			if at := max(e.Unix, mf); at >= from && at < mt {
				out = append(out, s.entryRow(e, at, amount))
			}
		}
	}
	voids := map[string]bool{}
	if vr, err := s.ro.QueryContext(ctx, `SELECT ref FROM fin_void`); err == nil {
		for vr.Next() {
			var ref string
			if vr.Scan(&ref) == nil {
				voids[ref] = true
			}
		}
		vr.Close()
	}
	for i := range out {
		out[i].Void = voids[out[i].Ref]
	}
	// Wallet top-ups: a reseller's are its money, not the store's; a test
	// account's are not money at all.
	tests, owners := s.testChats(ctx), s.repChats(ctx)
	for i, chat := range chats {
		if rep := owners[chat]; rep != "" {
			out[i].Source, out[i].Detail = "rep_wallet", rep
		}
		if tests[chat] {
			out[i].Test, out[i].Void = true, true
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Unix > out[j].Unix })
	return out, nil
}

func (s *Store) entryRow(e FinEntry, at, amount int64) BookRow {
	r := BookRow{Ref: "e:" + strconv.FormatInt(e.ID, 10), Unix: at, Source: e.Kind, Amount: amount, Party: e.Party, Detail: e.Note, Entry: &e}
	if e.Kind == "cost" {
		r.Amount = -amount
		r.Party = firstNonEmpty(e.NodeID, e.Party)
	}
	return r
}

// cardTail is the last four digits of the card money was paid to.
func cardTail(number string) string {
	if d := cleanCardNumber(number); len(d) >= 4 {
		return d[len(d)-4:]
	}
	return ""
}

// noonDay is the first UTC day whose noon is at or after u: usage is kept
// per UTC day, and a day belongs to the Persian month its noon falls in.
func noonDay(u int64) string { return time.Unix(u+12*3600, 0).UTC().Format("2006-01-02") }

// trafficBetween is what every server carried in [from, to).
func (s *Store) trafficBetween(ctx context.Context, from, to int64) int64 {
	var b int64
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(up+down),0) FROM usage_daily WHERE day >= ? AND day < ?`, noonDay(from), noonDay(to)).Scan(&b)
	return b
}

// BooksMonth is the owner's books for a Persian month ("" = this month).
func (s *Store) BooksMonth(ctx context.Context, month string) (Books, error) {
	cur := jMonthOf(s.now().Unix())
	if month == "" {
		month = cur
	}
	from, to, err := jMonthRange(month)
	if err != nil {
		return Books{}, err
	}
	b := Books{Month: month, Current: cur, From: from, To: to, BySource: map[string]int64{}, ByCat: map[string]int64{}, ByCard: []BookCard{}, USDRate: s.USDRateFor(ctx, month)}
	if b.Rows, err = s.bookRows(ctx, from, to); err != nil {
		return b, err
	}
	if b.Rows == nil {
		b.Rows = []BookRow{}
	}
	cards := map[string]*BookCard{}
	for _, r := range b.Rows {
		if r.Void {
			continue
		}
		if r.Amount < 0 {
			b.Costs += -r.Amount
			if r.Entry != nil {
				b.ByCat[r.Entry.Category] += -r.Amount
			}
			continue
		}
		b.Income += r.Amount
		b.BySource[r.Source] += r.Amount
		if r.Card != "" {
			c := cards[r.Card]
			if c == nil {
				c = &BookCard{Card: r.Card, Bank: r.Bank}
				cards[r.Card] = c
			}
			c.Amount += r.Amount
			c.Count++
		}
	}
	for _, c := range cards {
		_ = s.ro.QueryRowContext(ctx, `SELECT holder FROM pay_cards WHERE seller='' AND substr(replace(number,' ',''),-4)=? LIMIT 1`, c.Card).Scan(&c.Holder)
		b.ByCard = append(b.ByCard, *c)
	}
	sort.Slice(b.ByCard, func(i, j int) bool { return b.ByCard[i].Amount > b.ByCard[j].Amount })
	b.Profit = b.Income - b.Costs
	b.Traffic = s.trafficBetween(ctx, from, to)
	if tb := float64(b.Traffic) / bytesPerTB; tb >= 0.01 {
		b.CostPerTB = int64(float64(b.Costs) / tb)
	}
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(stars),0) FROM orders WHERE seller='' AND status='fulfilled' AND method='stars' AND done_unix >= ? AND done_unix < ?`, from, to).Scan(&b.Stars)
	var w1, w2 int64
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(delta),0) FROM toman_wallet WHERE seller='' AND chat_id NOT IN (SELECT chat_id FROM fin_test)`).Scan(&w1)
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(delta),0) FROM rep_wallet`).Scan(&w2)
	b.Prepaid = max(w1, 0) + max(w2, 0)
	if b.Tenants, err = s.tenantBills(ctx, from, to); err != nil {
		return b, err
	}
	for _, t := range b.Tenants {
		b.OwedShops += max(t.Balance, 0)
	}
	if b.Reps, err = s.repAccounts(ctx, from, to); err != nil {
		return b, err
	}
	for _, r := range b.Reps {
		if r.Mode == "credit" {
			b.OwedReps += max(r.Balance, 0)
		}
	}
	b.Owed = b.OwedShops + b.OwedReps
	b.Months = s.bookMonths(ctx, month)
	return b, nil
}

// bookMonths sums the 12 months up to month.
func (s *Store) bookMonths(ctx context.Context, month string) []BookMonth {
	first := jMonthShift(month, -11)
	from, _, err1 := jMonthRange(first)
	_, to, err2 := jMonthRange(month)
	if err1 != nil || err2 != nil {
		return nil
	}
	rows, err := s.bookRows(ctx, from, to)
	if err != nil {
		return nil
	}
	out := make([]BookMonth, 12)
	idx := map[string]int{}
	for i := range out {
		out[i].Month = jMonthShift(first, i)
		idx[out[i].Month] = i
	}
	for _, r := range rows {
		i, ok := idx[jMonthOf(r.Unix)]
		if !ok || r.Void {
			continue
		}
		if r.Amount < 0 {
			out[i].Costs += -r.Amount
		} else {
			out[i].Income += r.Amount
		}
	}
	// Traffic per UTC day, bucketed by the Persian month of its noon.
	if tr, err := s.ro.QueryContext(ctx, `SELECT day, SUM(up+down) FROM usage_daily WHERE day >= ? AND day < ? GROUP BY day`, noonDay(from), noonDay(to)); err == nil {
		for tr.Next() {
			var day string
			var bytes int64
			if tr.Scan(&day, &bytes) != nil {
				continue
			}
			if t, err := time.Parse("2006-01-02", day); err == nil {
				if i, ok := idx[jMonthOf(t.Add(12*time.Hour).Unix())]; ok {
					out[i].Traffic += bytes
				}
			}
		}
		tr.Close()
	}
	for i := range out {
		out[i].Profit = out[i].Income - out[i].Costs
	}
	return out
}

// bytesPerTB is a TB of traffic: 1000 of the panel's GB (1024 MB each).
const bytesPerTB = 1000 << 30

// tenantPrices is a connected shop's price list, oldest first.
func (s *Store) tenantPrices(ctx context.Context, tenant string) []TenantPrice {
	out := []TenantPrice{}
	rows, err := s.ro.QueryContext(ctx, `SELECT from_day, CASE WHEN per_tb>0 THEN per_tb ELSE per_gb*1000 END FROM tenant_prices WHERE tenant=? ORDER BY from_day`, tenant)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p TenantPrice
		if rows.Scan(&p.From, &p.PerTB) == nil {
			p.PerGB = int64(math.Round(float64(p.PerTB) / 1000))
			out = append(out, p)
		}
	}
	return out
}

// PutTenantPrice sets a connected shop's price per TB from a day on (its
// first price is the day its bill starts); a price < 0 removes that day's.
func (s *Store) PutTenantPrice(ctx context.Context, tenant, from string, perTB int64) error {
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return fmt.Errorf("%w: pick the day", ErrInvalid)
	}
	var x int
	if s.ro.QueryRowContext(ctx, `SELECT 1 FROM tenants WHERE id=?`, tenant).Scan(&x) != nil {
		return fmt.Errorf("%w: unknown connected shop", ErrInvalid)
	}
	if perTB < 0 {
		r, err := s.db.ExecContext(ctx, `DELETE FROM tenant_prices WHERE tenant=? AND from_day=?`, tenant, from)
		if err == nil {
			if n, _ := r.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		return err
	}
	if perTB > 100_000_000_000 {
		return fmt.Errorf("%w: check the price", ErrInvalid)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tenant_prices(tenant,from_day,per_gb,per_tb) VALUES(?,?,?,?)
ON CONFLICT(tenant,from_day) DO UPDATE SET per_gb=excluded.per_gb, per_tb=excluded.per_tb`, tenant, from, int64(math.Round(float64(perTB)/1000)), perTB)
	return err
}

// tenantBills are the connected shops' accounts; from, to frame the month.
func (s *Store) tenantBills(ctx context.Context, from, to int64) ([]TenantBill, error) {
	list, err := s.Tenants(ctx)
	if err != nil {
		return nil, err
	}
	out := []TenantBill{}
	for _, t := range list {
		tb := TenantBill{ID: t.ID, Name: firstNonEmpty(t.Name, t.ID), Created: t.CreatedUnix, Prices: s.tenantPrices(ctx, t.ID)}
		_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM fin_entries WHERE kind='tenant' AND party=?`, t.ID).Scan(&tb.Paid)
		_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM fin_entries WHERE kind='tenant' AND party=? AND unix >= ? AND unix < ?`, t.ID, from, to).Scan(&tb.MonthPaid)
		m, err := s.meter(ctx, []string{tenantRep(t.ID)}, tb.Prices, from, to)
		if err != nil {
			return nil, err
		}
		tb.PerTB, tb.Charged, tb.Bytes, tb.MonthBytes, tb.MonthCharged, tb.TodayBytes, tb.TodayCharged, tb.Daily =
			m.PerTB, m.Charged, m.Bytes, m.MonthBytes, m.MonthCharged, m.TodayBytes, m.TodayCharged, m.Daily
		tb.Balance = tb.Charged - tb.Paid
		out = append(out, tb)
	}
	return out, nil
}

// metered is traffic priced per day: what the sellers' clients used, and
// at the prices given (from the first price on) what it came to.
type metered struct {
	PerTB, Charged, Bytes, MonthBytes, MonthCharged, TodayBytes, TodayCharged int64
	Daily                                                                     []TenantDay // the last 30 days
}

// meter prices the traffic of sellers; from, to frame the month.
func (s *Store) meter(ctx context.Context, sellers []string, prices []TenantPrice, from, to int64) (metered, error) {
	m := metered{Daily: []TenantDay{}}
	now := s.now().Unix()
	today := noonDay(now - (now+tehranOffset)%86400) // today's Persian day, as its Gregorian date
	monthFrom, monthTo := noonDay(from), noonDay(to)
	last30 := time.Unix(now, 0).UTC().AddDate(0, 0, -29).Format("2006-01-02")
	start := min(last30, monthFrom)
	if len(prices) > 0 && prices[0].From < start {
		start = prices[0].From
	}
	days := map[string]int64{}
	for _, seller := range sellers {
		d, err := s.sellerBytes(ctx, seller, start)
		if err != nil {
			return m, err
		}
		for k, v := range d {
			days[k] += v
		}
	}
	price := func(day string) int64 { // the price that day (0 before the first)
		p := int64(0)
		for _, x := range prices {
			if x.From <= day {
				p = x.PerTB
			}
		}
		return p
	}
	m.PerTB = price(today)
	keys := make([]string, 0, len(days))
	for d := range days {
		keys = append(keys, d)
	}
	sort.Strings(keys)
	for _, d := range keys {
		b := days[d]
		c := int64(math.Round(float64(b) * float64(price(d)) / bytesPerTB))
		if len(prices) > 0 && d >= prices[0].From {
			m.Charged += c
			m.Bytes += b
		}
		if d >= monthFrom && d < monthTo {
			m.MonthBytes += b
			m.MonthCharged += c
		}
		if d == today {
			m.TodayBytes, m.TodayCharged = b, c
		}
		if d >= last30 {
			m.Daily = append(m.Daily, TenantDay{Day: d, Bytes: b, Charge: c})
		}
	}
	return m, nil
}

// ---- HTTP (owner only: /api/v2/admin/finance is owner-only, staff.go) ----

func (s *Store) booksRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	s.repBooksRoutes(mux, guard)     // resellers, wallets, test accounts (books_reps.go)
	s.monthTrafficRoutes(mux, guard) // the dashboard's month: Dark against the connected shops (monthtraffic.go)
	s.debtRoutes(mux, guard)         // credit resellers' payments from the bot, reminders (books_debt.go)
	mux.HandleFunc("GET /api/v2/admin/finance/books", guard(func(w http.ResponseWriter, r *http.Request) {
		b, err := s.BooksMonth(r.Context(), r.URL.Query().Get("month"))
		reply(w, b, err)
	}))
	save := func(w http.ResponseWriter, r *http.Request, id int64) {
		var e FinEntry
		if !decode(w, r, &e) {
			return
		}
		e.ID = id
		nid, err := s.PutFinEntry(r.Context(), who(r).User, e)
		reply(w, map[string]any{"ok": err == nil, "id": nid}, err)
	}
	mux.HandleFunc("POST /api/v2/admin/finance/entries", guard(func(w http.ResponseWriter, r *http.Request) { save(w, r, 0) }))
	mux.HandleFunc("PUT /api/v2/admin/finance/entries/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			reply(w, nil, ErrNotFound)
			return
		}
		save(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/v2/admin/finance/entries/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		err := s.DeleteFinEntry(r.Context(), id)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("PUT /api/v2/admin/finance/tenant-price", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Tenant string `json:"tenant"`
			From   string `json:"from"`
			PerTB  int64  `json:"per_tb"`
			PerGB  *int64 `json:"per_gb"` // the v2.89.0 form
		}
		if !decode(w, r, &in) {
			return
		}
		if in.PerGB != nil && in.PerTB == 0 {
			in.PerTB = *in.PerGB
			if in.PerTB > 0 {
				in.PerTB *= 1000
			}
		}
		err := s.PutTenantPrice(r.Context(), in.Tenant, in.From, in.PerTB)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("PUT /api/v2/admin/finance/void", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Ref  string `json:"ref"`
			Void bool   `json:"void"`
			Note string `json:"note"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := s.SetFinVoid(r.Context(), who(r).User, in.Ref, in.Note, in.Void)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("PUT /api/v2/admin/finance/settings", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			USDRate int64 `json:"usd_rate"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := s.SetUSDRate(r.Context(), in.USDRate)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
}
