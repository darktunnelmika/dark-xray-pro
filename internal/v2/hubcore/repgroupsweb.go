package hubcore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// The web panel's resellers page groups the resellers the way the owner's
// bot does (repgroups.go): special resellers, panels bought in the main bot
// and the rest. Sub-sellers and the panels a special reseller sold are not
// listed on their own: they sit under the reseller they belong to, and the
// page adds their traffic to its group.
//
// A reseller's debt is its credit account in the books (books_reps.go). The
// owner can add a debt by hand (a rep_charges row with no order and no bill)
// next to the panels a special reseller sold on credit, and records payments
// as before (fin_entries, kind rep); one balance, which the reseller sees and
// pays in the main bot.

// The owner may also make categories of its own (rep_cats) and list any
// reseller in one (rep_cat:<rep>): only where the page lists it changes; a
// special reseller keeps selling panels, a sold panel keeps its seller, and
// the owner's bot keeps its own groups. Moving a reseller to one of the
// built-in groups takes it out of its category.

// RepCat is a category the owner made.
type RepCat struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

const repCatsKey = "rep_cats"

func repCatKey(rep string) string { return "rep_cat:" + rep }

// RepCats are the owner's categories, in its order.
func (s *Store) RepCats(ctx context.Context) []RepCat {
	out := []RepCat{}
	if v := s.Setting(ctx, repCatsKey); v != "" {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}

// PutRepCats saves the owner's categories in order (a new one without an
// id gets one); the resellers of a category left out go back to their own
// groups.
func (s *Store) PutRepCats(ctx context.Context, list []RepCat) ([]RepCat, error) {
	if len(list) > 30 {
		return nil, fmt.Errorf("%w: at most 30 categories", ErrInvalid)
	}
	old := map[string]bool{}
	for _, c := range s.RepCats(ctx) {
		old[c.ID] = true
	}
	seen, names := map[string]bool{}, map[string]bool{}
	out := make([]RepCat, 0, len(list))
	for _, c := range list {
		c.Name = strings.Join(strings.Fields(c.Name), " ")
		if n := len([]rune(c.Name)); n == 0 || n > 40 {
			return nil, fmt.Errorf("%w: a category name is 1 to 40 letters", ErrInvalid)
		}
		if names[strings.ToLower(c.Name)] {
			return nil, fmt.Errorf("%w: two categories with one name", ErrInvalid)
		}
		names[strings.ToLower(c.Name)] = true
		if !old[c.ID] {
			b := make([]byte, 4)
			_, _ = rand.Read(b)
			c.ID = "c" + hex.EncodeToString(b)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("%w: a category twice", ErrInvalid)
		}
		seen[c.ID] = true
		out = append(out, c)
	}
	b, _ := json.Marshal(out)
	if err := s.SetSetting(ctx, repCatsKey, string(b)); err != nil {
		return nil, err
	}
	for id := range old {
		if !seen[id] {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key LIKE 'rep_cat:%' AND value=?`, id); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// SetRepCat lists a reseller in one of the owner's categories.
func (s *Store) SetRepCat(ctx context.Context, actor, rep, cat string) error {
	var x int
	if strings.HasPrefix(rep, tenantMark) || s.ro.QueryRowContext(ctx, `SELECT 1 FROM reps WHERE id=?`, rep).Scan(&x) != nil {
		return ErrNotFound
	}
	name := ""
	for _, c := range s.RepCats(ctx) {
		if c.ID == cat {
			name = c.Name
		}
	}
	if name == "" {
		return fmt.Errorf("%w: unknown category", ErrInvalid)
	}
	if err := s.SetSetting(ctx, repCatKey(rep), cat); err != nil {
		return err
	}
	_, _ = s.db.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,note) VALUES(?,?,?,'adjust',?)`, s.now().Unix(), rep, actor, "listed in the category "+name)
	return nil
}

// RepGroupRow is one reseller on the web panel's resellers page.
type RepGroupRow struct {
	ID      string   `json:"id"`
	Group   string   `json:"group"`   // special | bot | api | normal | under
	Under   string   `json:"under"`   // under: the reseller it sits under
	Kind    string   `json:"kind"`    // under: sub (a sub-seller) | sold (a panel a special reseller sold)
	Cat     string   `json:"cat"`     // the owner's category it is listed in, "" for none
	Special bool     `json:"special"` // may sell panels
	Subs    []string `json:"subs"`
	Panels  []string `json:"panels"`
	PKey    string   `json:"pkey,omitempty"` // the partner key that runs it (partnerattach.go)
	// Its own clients' traffic (not its sub-sellers' or panels'), this
	// Persian month and today.
	MonthBytes int64 `json:"month_bytes"`
	TodayBytes int64 `json:"today_bytes"`
	// Full owners only: its account in the books.
	Credit  bool  `json:"credit"`
	Balance int64 `json:"balance"` // on credit: owed now (< 0: paid ahead)
}

// RepGroupsView is the page's list.
type RepGroupsView struct {
	Month string        `json:"month"` // the Persian month of month_bytes, e.g. 1405-09
	Cats  []RepCat      `json:"cats"`  // the owner's categories, in order
	Reps  []RepGroupRow `json:"reps"`
	Owed  int64         `json:"owed"` // full owners: what the special resellers owe together
}

// RepGroups is the resellers page's list; money only when withMoney.
func (s *Store) RepGroups(ctx context.Context, withMoney bool) (RepGroupsView, error) {
	month := jMonthOf(s.now().Unix())
	v := RepGroupsView{Month: month, Cats: s.RepCats(ctx), Reps: []RepGroupRow{}}
	catOK := map[string]bool{}
	for _, c := range v.Cats {
		catOK[c.ID] = true
	}
	cat := map[string]string{}
	if rows, err := s.ro.QueryContext(ctx, `SELECT substr(key, 9), value FROM settings WHERE key LIKE 'rep_cat:%'`); err == nil {
		for rows.Next() {
			var rep, c string
			if rows.Scan(&rep, &c) == nil && catOK[c] {
				cat[rep] = c
			}
		}
		rows.Close()
	}
	pkey := map[string]string{}
	if rows, err := s.ro.QueryContext(ctx, `SELECT rep_id, key_id FROM partner_reps`); err == nil {
		for rows.Next() {
			var rep, k string
			if rows.Scan(&rep, &k) == nil {
				pkey[rep] = k
			}
		}
		rows.Close()
	}
	cards, err := s.RepCards(ctx)
	if err != nil {
		return v, err
	}
	from, to, err := jMonthRange(month)
	if err != nil {
		return v, err
	}
	monthBytes, todayBytes, err := s.ownTraffic(ctx, from, to)
	if err != nil {
		return v, err
	}
	for _, c := range cards {
		row := RepGroupRow{ID: c.ID, Group: c.Group, Cat: cat[c.ID], Special: c.Special, Subs: c.Subs, Panels: c.Panels, PKey: pkey[c.ID],
			MonthBytes: monthBytes[c.ID], TodayBytes: todayBytes[c.ID]}
		switch {
		case c.ParentID != "":
			row.Under, row.Kind = c.ParentID, "sub"
		case c.SoldBy != "":
			row.Under, row.Kind = c.SoldBy, "sold"
		}
		if row.Subs == nil {
			row.Subs = []string{}
		}
		if row.Panels == nil {
			row.Panels = []string{}
		}
		if withMoney {
			row.Credit, row.Balance = c.Credit, c.Balance
			if c.Special && c.Credit && c.Balance > 0 {
				v.Owed += c.Balance
			}
		}
		v.Reps = append(v.Reps, row)
	}
	return v, nil
}

// ownTraffic is each seller's own traffic in the month [from, to) and today
// (Persian days, as the books count them).
func (s *Store) ownTraffic(ctx context.Context, from, to int64) (month, today map[string]int64, err error) {
	now := s.now().Unix()
	day := noonDay(now - (now+tehranOffset)%86400)
	rows, err := s.ro.QueryContext(ctx, `SELECT seller, COALESCE(SUM(CASE WHEN day < ? THEN bytes END),0), COALESCE(SUM(CASE WHEN day = ? THEN bytes END),0)
FROM seller_usage_daily WHERE day >= ? GROUP BY seller`, noonDay(to), day, noonDay(from))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	month, today = map[string]int64{}, map[string]int64{}
	for rows.Next() {
		var seller string
		var m, t int64
		if err := rows.Scan(&seller, &m, &t); err != nil {
			return nil, nil, err
		}
		month[seller], today[seller] = m, t
	}
	return month, today, rows.Err()
}

// ---- debts written by hand ----

// RepDebtLine is a line of a reseller's account: a debt (a panel it sold on
// credit, or one the owner wrote) or a payment.
type RepDebtLine struct {
	Type   string `json:"type"` // debt | payment
	ID     int64  `json:"id"`   // rep_charges id (debt) or fin_entries id (payment)
	Unix   int64  `json:"unix"`
	Amount int64  `json:"amount"`
	Note   string `json:"note"`
	Manual bool   `json:"manual"` // a debt the owner wrote (may be removed)
	Order  int64  `json:"order"`  // a panel sold on credit: its order
	By     string `json:"by"`
}

// RepDebtView is a reseller's account for the resellers page.
type RepDebtView struct {
	Rep     string        `json:"rep"`
	Name    string        `json:"name"`
	Mode    string        `json:"mode"` // cash | credit
	PerTB   int64         `json:"per_tb"`
	Charged int64         `json:"charged"`
	Paid    int64         `json:"paid"`
	Balance int64         `json:"balance"`
	Traffic int64         `json:"traffic"` // billed traffic, toman (with a price per TB)
	Panels  int64         `json:"panels"`  // panels sold on credit, toman
	Written int64         `json:"written"` // debts written by hand, toman
	Lines   []RepDebtLine `json:"lines"`   // the newest first
}

// RepDebtOf is a reseller's account with its last lines.
func (s *Store) RepDebtOf(ctx context.Context, rep string, limit int) (RepDebtView, error) {
	v := RepDebtView{Rep: rep, Lines: []RepDebtLine{}}
	if !s.topRep(ctx, rep) {
		return v, ErrNotFound
	}
	a, err := s.RepAccountOf(ctx, rep)
	if err != nil {
		return v, err
	}
	v.Name, v.Mode = a.Name, a.Mode
	if a.Mode == "credit" {
		v.PerTB, v.Charged, v.Paid, v.Balance = a.PerTB, a.Charged, a.Paid, a.Balance
		v.Panels, v.Written = a.PanelCharged, a.WrittenCharged
		v.Traffic = a.Charged - a.PanelCharged - a.WrittenCharged
	}
	if limit <= 0 {
		limit = 40
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT 'debt', id, unix, amount, note, order_id=0 AND bill_id=0, order_id, actor FROM rep_charges WHERE rep_id=?
UNION ALL SELECT 'payment', id, unix, amount, note, 0, 0, actor FROM fin_entries WHERE kind='rep' AND party=?
ORDER BY 3 DESC, 2 DESC LIMIT ?`, rep, rep, limit)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var l RepDebtLine
		if err := rows.Scan(&l.Type, &l.ID, &l.Unix, &l.Amount, &l.Note, &l.Manual, &l.Order, &l.By); err != nil {
			return v, err
		}
		v.Lines = append(v.Lines, l)
	}
	return v, rows.Err()
}

// AddRepDebt writes a debt on a reseller's account by hand. A reseller that
// pays cash goes on credit first (only when makeCredit), so the debt is on
// the account it sees and pays in the main bot.
func (s *Store) AddRepDebt(ctx context.Context, actor, rep string, amount, unix int64, note string, makeCredit bool) (int64, error) {
	if !s.topRep(ctx, rep) {
		return 0, ErrNotFound
	}
	if amount < 1000 || amount > 100_000_000_000 {
		return 0, fmt.Errorf("%w: the debt is from 1,000 toman", ErrInvalid)
	}
	now := s.now().Unix()
	if unix <= 0 || unix > now+86400 {
		unix = now
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 300 {
		return 0, fmt.Errorf("%w: the note is too long", ErrInvalid)
	}
	if s.RepFinMode(ctx, rep) != "credit" {
		if !makeCredit {
			return 0, fmt.Errorf("%w: this reseller pays cash: put it on credit first", ErrInvalid)
		}
		if err := s.SetRepFinMode(ctx, rep, "credit"); err != nil {
			return 0, err
		}
	}
	r, err := s.db.ExecContext(ctx, `INSERT INTO rep_charges(unix,rep_id,amount,order_id,bill_id,note,actor) VALUES(?,?,?,0,0,?,?)`, unix, rep, amount, note, actor)
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	_, _ = s.db.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,note) VALUES(?,?,?,'adjust',?)`, now, rep, actor,
		fmt.Sprintf("debt written: %d toman%s", amount, map[bool]string{true: " (" + note + ")", false: ""}[note != ""]))
	return id, nil
}

// DeleteRepDebt removes a debt the owner wrote (never a panel sold on credit).
func (s *Store) DeleteRepDebt(ctx context.Context, actor, rep string, id int64) error {
	var amount int64
	var manual bool
	err := s.ro.QueryRowContext(ctx, `SELECT amount, order_id=0 AND bill_id=0 FROM rep_charges WHERE id=? AND rep_id=?`, id, rep).Scan(&amount, &manual)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !manual {
		return fmt.Errorf("%w: a panel sold on credit stays on the account", ErrPolicy)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM rep_charges WHERE id=? AND rep_id=?`, id, rep); err != nil {
		return err
	}
	_, _ = s.db.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,note) VALUES(?,?,?,'adjust',?)`, s.now().Unix(), rep, actor,
		fmt.Sprintf("written debt removed: %d toman", amount))
	return nil
}

// hasCreditAccount: a reseller on credit with something on its account (a
// price per TB, a debt, or a payment), so it may pay from the bot.
func (s *Store) hasCreditAccount(ctx context.Context, rep string) bool {
	if s.RepFinMode(ctx, rep) != "credit" {
		return false
	}
	var x int
	return len(s.repPrices(ctx, rep)) > 0 ||
		s.ro.QueryRowContext(ctx, `SELECT 1 FROM rep_charges WHERE rep_id=? UNION ALL SELECT 1 FROM fin_entries WHERE kind='rep' AND party=? LIMIT 1`, rep, rep).Scan(&x) == nil
}

// ---- HTTP ----

func (s *Store) repGroupRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v2/admin/rep-groups", guard(func(w http.ResponseWriter, r *http.Request) {
		p := who(r)
		v, err := s.RepGroups(r.Context(), p.Role == "owner" && p.Level == "")
		reply(w, v, err)
	}))
	// Another group: special | bot | normal | api, under a special reseller
	// (seller), or cat:<id> one of the owner's categories.
	mux.HandleFunc("PUT /api/v2/admin/reps/{id}/group", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Group  string `json:"group"`
			Seller string `json:"seller"`
		}
		if !decode(w, r, &in) {
			return
		}
		var err error
		if cat, ok := strings.CutPrefix(in.Group, "cat:"); ok {
			err = s.SetRepCat(r.Context(), who(r).User, r.PathValue("id"), cat)
		} else {
			err = s.MoveRep(r.Context(), who(r).User, r.PathValue("id"), in.Group, strings.TrimSpace(in.Seller))
		}
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	// The owner's categories, the whole list in order (a new one without an id).
	mux.HandleFunc("PUT /api/v2/admin/rep-cats", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Cats []RepCat `json:"cats"`
		}
		if !decode(w, r, &in) {
			return
		}
		list, err := s.PutRepCats(r.Context(), in.Cats)
		reply(w, map[string]any{"ok": err == nil, "cats": list}, err)
	}))
	// A sub-seller becomes a panel of its own (under its parent when that one is special).
	mux.HandleFunc("POST /api/v2/admin/reps/{id}/detach", guard(func(w http.ResponseWriter, r *http.Request) {
		seller, err := s.DetachSub(r.Context(), who(r).User, r.PathValue("id"))
		reply(w, map[string]any{"ok": err == nil, "seller": seller}, err)
	}))
	// Debts: under /finance, so for full owners only (staff.go).
	mux.HandleFunc("GET /api/v2/admin/finance/rep-debt/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.RepDebtOf(r.Context(), r.PathValue("id"), 40)
		reply(w, v, err)
	}))
	mux.HandleFunc("POST /api/v2/admin/finance/rep-debt/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Amount     int64  `json:"amount"`
			Unix       int64  `json:"unix"`
			Note       string `json:"note"`
			MakeCredit bool   `json:"make_credit"`
		}
		if !decode(w, r, &in) {
			return
		}
		id, err := s.AddRepDebt(r.Context(), who(r).User, r.PathValue("id"), in.Amount, in.Unix, in.Note, in.MakeCredit)
		reply(w, map[string]any{"ok": err == nil, "id": id}, err)
	}))
	mux.HandleFunc("DELETE /api/v2/admin/finance/rep-debt/{id}/{line}", guard(func(w http.ResponseWriter, r *http.Request) {
		line, _ := strconv.ParseInt(r.PathValue("line"), 10, 64)
		err := s.DeleteRepDebt(r.Context(), who(r).User, r.PathValue("id"), line)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
}
