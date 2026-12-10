package hubcore

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Resellers in the books. A reseller is "cash" (the default: it buys its
// volume in the hub bot, by card or from its wallet, and those orders are
// its account) or "credit" (it works first and pays later: its clients'
// traffic and its sub-sellers', at its own price per TB from a day on,
// against the payments recorded for it). Credit added by hand changes
// neither: a cash reseller's account is what it bought, a credit
// reseller's is what it used. A credit reseller's traffic includes its
// sub-sellers' and the panels it sold (named its seller), unless such a
// panel is on credit itself.
//
// Telegram accounts marked as tests are left out of the books: their
// wallet top-ups do not count and their balances are not money owed.

const repBooksSchema = `
CREATE TABLE IF NOT EXISTS rep_prices (
  rep TEXT NOT NULL,
  from_day TEXT NOT NULL,
  per_tb INTEGER NOT NULL,
  PRIMARY KEY(rep, from_day)
);
CREATE TABLE IF NOT EXISTS fin_test (
  chat_id INTEGER PRIMARY KEY,
  unix INTEGER NOT NULL,
  actor TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT ''
);`

// RepPurchase is an order a cash reseller paid in the hub bot.
type RepPurchase struct {
	ID    int64  `json:"id"`
	Unix  int64  `json:"unix"`
	Kind  string `json:"kind"`  // new | topup | wallet
	Bytes int64  `json:"bytes"` // volume bought (0 for a wallet top-up)
	Price int64  `json:"price"`
	Card  bool   `json:"card"` // paid by card (else from its wallet)
}

// RepAccount is a reseller in the books.
type RepAccount struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Mode       string   `json:"mode"`   // cash | credit
	Subs       []string `json:"subs"`   // sub-sellers, whose traffic is on this account
	Panels     []string `json:"panels"` // panels it sold (named its seller), on this account while it is on credit
	Clients    int      `json:"clients"`
	MonthBytes int64    `json:"month_bytes"`
	TodayBytes int64    `json:"today_bytes"`
	// credit
	Prices       []TenantPrice `json:"prices"`
	PerTB        int64         `json:"per_tb"`
	Bytes        int64         `json:"bytes"` // billed traffic since the first price
	Charged      int64         `json:"charged"`
	Paid         int64         `json:"paid"`
	Balance      int64         `json:"balance"`
	MonthCharged int64         `json:"month_charged"`
	MonthPaid    int64         `json:"month_paid"`
	// Panels it sold on credit, at their wholesale price (in Charged too).
	PanelCharged      int64 `json:"panel_charged"`
	MonthPanelCharged int64 `json:"month_panel_charged"`
	// Debts the owner wrote by hand (in Charged too; repgroupsweb.go).
	WrittenCharged      int64       `json:"written_charged"`
	MonthWrittenCharged int64       `json:"month_written_charged"`
	Daily               []TenantDay `json:"daily"`
	// cash
	MonthBought int64         `json:"month_bought"` // bytes bought this month
	MonthSpent  int64         `json:"month_spent"`  // toman paid this month
	Bought      int64         `json:"bought"`       // all time
	Spent       int64         `json:"spent"`
	Orders      []RepPurchase `json:"orders"` // the last ten
	Wallet      int64         `json:"wallet"` // its reseller wallet (panel sale)
}

// RepFinMode is "credit" or "cash".
func (s *Store) RepFinMode(ctx context.Context, rep string) string {
	if s.Setting(ctx, "fin_mode:"+rep) == "credit" {
		return "credit"
	}
	return "cash"
}

// SetRepFinMode sets how a reseller pays.
func (s *Store) SetRepFinMode(ctx context.Context, rep, mode string) error {
	if mode != "cash" && mode != "credit" {
		return fmt.Errorf("%w: cash or credit", ErrInvalid)
	}
	if !s.topRep(ctx, rep) {
		return fmt.Errorf("%w: unknown reseller", ErrInvalid)
	}
	if mode == "cash" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, "fin_mode:"+rep)
		return err
	}
	if err := s.SetSetting(ctx, "fin_mode:"+rep, "credit"); err != nil {
		return err
	}
	_, err := s.BillsToDebt(ctx, rep)
	return err
}

// topRep reports whether rep is a reseller of the owner's own (not a
// sub-seller, not a connected shop).
func (s *Store) topRep(ctx context.Context, rep string) bool {
	var parent string
	return rep != "" && !strings.HasPrefix(rep, tenantMark) &&
		s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, rep).Scan(&parent) == nil && parent == ""
}

func (s *Store) repPrices(ctx context.Context, rep string) []TenantPrice {
	out := []TenantPrice{}
	rows, err := s.ro.QueryContext(ctx, `SELECT from_day, per_tb FROM rep_prices WHERE rep=? ORDER BY from_day`, rep)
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

// PutRepPrice sets a credit reseller's price per TB from a day on; a price
// < 0 removes that day's.
func (s *Store) PutRepPrice(ctx context.Context, rep, from string, perTB int64) error {
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return fmt.Errorf("%w: pick the day", ErrInvalid)
	}
	if !s.topRep(ctx, rep) {
		return fmt.Errorf("%w: unknown reseller", ErrInvalid)
	}
	if perTB < 0 {
		r, err := s.db.ExecContext(ctx, `DELETE FROM rep_prices WHERE rep=? AND from_day=?`, rep, from)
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
	_, err := s.db.ExecContext(ctx, `INSERT INTO rep_prices(rep,from_day,per_tb) VALUES(?,?,?) ON CONFLICT(rep,from_day) DO UPDATE SET per_tb=excluded.per_tb`, rep, from, perTB)
	return err
}

// repAccounts are the owner's resellers in the books; from, to frame the month.
func (s *Store) repAccounts(ctx context.Context, from, to int64) ([]RepAccount, error) {
	all, err := s.Reps(ctx)
	if err != nil {
		return nil, err
	}
	subs, panels := map[string][]string{}, map[string][]string{}
	for _, r := range all {
		if r.ParentID != "" {
			subs[r.ParentID] = append(subs[r.ParentID], r.ID)
		}
	}
	for panel, seller := range s.PanelSellers(ctx) {
		if s.RepFinMode(ctx, panel) != "credit" {
			panels[seller] = append(panels[seller], panel)
		}
	}
	out := []RepAccount{}
	for _, r := range all {
		if r.ParentID != "" || strings.HasPrefix(r.ID, tenantMark) {
			continue
		}
		a := RepAccount{ID: r.ID, Name: firstNonEmpty(r.Name, r.ID), Mode: s.RepFinMode(ctx, r.ID), Subs: subs[r.ID], Clients: r.Clients, Orders: []RepPurchase{}}
		if a.Subs == nil {
			a.Subs = []string{}
		}
		a.Panels = panels[r.ID]
		sort.Strings(a.Panels)
		if a.Panels == nil {
			a.Panels = []string{}
		}
		for _, sub := range a.Subs {
			for _, x := range all {
				if x.ID == sub {
					a.Clients += x.Clients
				}
			}
		}
		if a.Mode == "credit" {
			a.Prices = s.repPrices(ctx, r.ID)
			_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM fin_entries WHERE kind='rep' AND party=?`, r.ID).Scan(&a.Paid)
			_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM fin_entries WHERE kind='rep' AND party=? AND unix >= ? AND unix < ?`, r.ID, from, to).Scan(&a.MonthPaid)
		} else {
			a.Prices = []TenantPrice{}
		}
		// Traffic is billed for itself and its sub-sellers; the panels it
		// sold are billed at their wholesale price when sold (creditsale.go).
		sellers := append([]string{r.ID}, a.Subs...)
		m, err := s.meter(ctx, sellers, a.Prices, from, to)
		if err != nil {
			return nil, err
		}
		a.MonthBytes, a.TodayBytes, a.Daily = m.MonthBytes, m.TodayBytes, m.Daily
		if a.Mode == "credit" {
			a.PerTB, a.Bytes, a.Charged, a.MonthCharged = m.PerTB, m.Bytes, m.Charged, m.MonthCharged
			a.PanelCharged, a.MonthPanelCharged, a.WrittenCharged, a.MonthWrittenCharged = s.repChargeSums(ctx, r.ID, from, to)
			a.Charged += a.PanelCharged + a.WrittenCharged
			a.MonthCharged += a.MonthPanelCharged + a.MonthWrittenCharged
			a.Balance = a.Charged - a.Paid
		}
		// What it bought in the hub bot (a cash reseller's account; shown for
		// a credit one too).
		rows, err := s.ro.QueryContext(ctx, `SELECT id, decided_unix, kind, gb, price, receipt<>'' FROM rep_orders
WHERE seller='' AND status='approved' AND rep_id=? ORDER BY decided_unix DESC`, r.ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p RepPurchase
			var gb int64
			if err := rows.Scan(&p.ID, &p.Unix, &p.Kind, &gb, &p.Price, &p.Card); err != nil {
				rows.Close()
				return nil, err
			}
			if p.Kind != "wallet" {
				p.Bytes = gb << 30
			}
			a.Bought += p.Bytes
			a.Spent += p.Price
			if p.Unix >= from && p.Unix < to {
				a.MonthBought += p.Bytes
				a.MonthSpent += p.Price
			}
			if len(a.Orders) < 10 {
				a.Orders = append(a.Orders, p)
			}
		}
		rows.Close()
		a.Wallet = s.RepWallet(ctx, r.ID)
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Mode != out[j].Mode {
			return out[i].Mode == "credit"
		}
		return out[i].MonthBytes > out[j].MonthBytes
	})
	return out, nil
}

// ---- wallets and test accounts ----

// FinWallet is a Telegram account's toman wallet in the main store.
type FinWallet struct {
	Chat     int64  `json:"chat"`
	Name     string `json:"name"`
	Balance  int64  `json:"balance"`
	TopUps   int64  `json:"topups"`   // approved top-ups
	Imported int64  `json:"imported"` // brought from the old panel
	Gifts    int64  `json:"gifts"`    // gifts and corrections
	Spent    int64  `json:"spent"`    // paid for orders (negative)
	Last     int64  `json:"last"`
	Rep      string `json:"rep"` // the reseller panel this account runs, if any
	Test     bool   `json:"test"`
}

// FinRepWallet is a reseller's wallet (panel sale).
type FinRepWallet struct {
	Rep     string `json:"rep"`
	Name    string `json:"name"`
	Balance int64  `json:"balance"`
	Last    int64  `json:"last"`
}

// FinWalletList is every wallet with money in it (or marked as a test).
type FinWalletList struct {
	Customers []FinWallet    `json:"customers"`
	Reps      []FinRepWallet `json:"reps"`
	Total     int64          `json:"total"` // owed as service: balances of accounts that are not tests
	Tests     int64          `json:"tests"` // balances of test accounts
}

// testChats are the Telegram accounts marked as tests.
func (s *Store) testChats(ctx context.Context) map[int64]bool {
	out := map[int64]bool{}
	rows, err := s.ro.QueryContext(ctx, `SELECT chat_id FROM fin_test`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c int64
		if rows.Scan(&c) == nil {
			out[c] = true
		}
	}
	return out
}

// repChats maps the Telegram accounts that run a reseller panel to it.
func (s *Store) repChats(ctx context.Context) map[int64]string {
	out := map[int64]string{}
	rows, err := s.ro.QueryContext(ctx, `SELECT tg_chat, id FROM reps WHERE tg_chat<>0 UNION ALL SELECT chat_id, rep_id FROM rep_chat_panels`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c int64
		var rep string
		if rows.Scan(&c, &rep) == nil && out[c] == "" && !strings.HasPrefix(rep, tenantMark) {
			out[c] = rep
		}
	}
	return out
}

// SetFinTest marks a Telegram account as a test (on) or a real one (off).
func (s *Store) SetFinTest(ctx context.Context, actor string, chat int64, note string, on bool) error {
	if chat == 0 {
		return ErrInvalid
	}
	if !on {
		_, err := s.db.ExecContext(ctx, `DELETE FROM fin_test WHERE chat_id=?`, chat)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO fin_test(chat_id,unix,actor,note) VALUES(?,?,?,?) ON CONFLICT(chat_id) DO UPDATE SET note=excluded.note`,
		chat, s.now().Unix(), actor, strings.TrimSpace(note))
	return err
}

// FinWallets lists the wallets with money in them.
func (s *Store) FinWallets(ctx context.Context) (FinWalletList, error) {
	w := FinWalletList{Customers: []FinWallet{}, Reps: []FinRepWallet{}}
	tests, owners := s.testChats(ctx), s.repChats(ctx)
	rows, err := s.ro.QueryContext(ctx, `SELECT chat_id, SUM(delta),
COALESCE(SUM(CASE WHEN kind='topup' THEN delta END),0), COALESCE(SUM(CASE WHEN kind='import' THEN delta END),0),
COALESCE(SUM(CASE WHEN kind IN ('gift','correction') THEN delta END),0), COALESCE(SUM(CASE WHEN delta<0 AND kind NOT IN ('gift','correction') THEN delta END),0), MAX(unix)
FROM toman_wallet WHERE seller='' GROUP BY chat_id`)
	if err != nil {
		return w, err
	}
	for rows.Next() {
		var x FinWallet
		if err := rows.Scan(&x.Chat, &x.Balance, &x.TopUps, &x.Imported, &x.Gifts, &x.Spent, &x.Last); err != nil {
			rows.Close()
			return w, err
		}
		x.Test, x.Rep = tests[x.Chat], owners[x.Chat]
		if x.Balance != 0 || x.Test {
			w.Customers = append(w.Customers, x)
		}
	}
	rows.Close()
	for i := range w.Customers {
		x := &w.Customers[i]
		x.Name = s.TgName(ctx, x.Chat)
		if x.Test {
			w.Tests += x.Balance
		} else {
			w.Total += x.Balance
		}
	}
	sort.SliceStable(w.Customers, func(i, j int) bool { return w.Customers[i].Balance > w.Customers[j].Balance })
	rows, err = s.ro.QueryContext(ctx, `SELECT w.rep_id, COALESCE(r.name,''), SUM(w.delta), MAX(w.unix) FROM rep_wallet w LEFT JOIN reps r ON r.id=w.rep_id GROUP BY w.rep_id HAVING SUM(w.delta)<>0 ORDER BY 3 DESC`)
	if err != nil {
		return w, err
	}
	defer rows.Close()
	for rows.Next() {
		var x FinRepWallet
		if err := rows.Scan(&x.Rep, &x.Name, &x.Balance, &x.Last); err != nil {
			return w, err
		}
		w.Total += x.Balance
		w.Reps = append(w.Reps, x)
	}
	return w, rows.Err()
}

func (s *Store) repBooksRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("PUT /api/v2/admin/finance/rep-mode", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Rep  string `json:"rep"`
			Mode string `json:"mode"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := s.SetRepFinMode(r.Context(), in.Rep, in.Mode)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("PUT /api/v2/admin/finance/rep-price", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Rep   string `json:"rep"`
			From  string `json:"from"`
			PerTB int64  `json:"per_tb"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := s.PutRepPrice(r.Context(), in.Rep, in.From, in.PerTB)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("GET /api/v2/admin/finance/wallets", guard(func(w http.ResponseWriter, r *http.Request) {
		list, err := s.FinWallets(r.Context())
		reply(w, list, err)
	}))
	mux.HandleFunc("PUT /api/v2/admin/finance/test", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Chat int64  `json:"chat"`
			Test bool   `json:"test"`
			Note string `json:"note"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := s.SetFinTest(r.Context(), who(r).User, in.Chat, in.Note, in.Test)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
}
