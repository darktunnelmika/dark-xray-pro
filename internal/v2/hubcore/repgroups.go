package hubcore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// The owner's bot sorts the resellers into groups. Each panel has one home:
//
//   - special: it may sell panels (rep_resale.allowed)
//   - under: a sub-seller, or a panel a special reseller sold (sold_by)
//   - bot: bought in the main bot (or put here by hand)
//   - api: made through the partner API (partner_reps)
//   - normal: the rest (the old ones, made by hand)
//
// and the ones on credit in the books are listed together as well, without
// leaving their home. The owner moves a panel between homes from the bot;
// a sub-seller first becomes a panel of its own (DetachSub).

const (
	RepGroupSpecial = "special"
	RepGroupUnder   = "under"
	RepGroupBot     = "bot"
	RepGroupAPI     = "api"
	RepGroupNormal  = "normal"
	RepGroupCredit  = "credit" // a list, not a home
)

func repGroupKey(rep string) string { return "rep_group:" + rep }

// RepCard is a reseller as the owner's bot shows it.
type RepCard struct {
	Rep
	Group   string   // its home
	Credit  bool     // on credit in the books
	Special bool     // may sell panels
	SoldBy  string   // the special reseller that sold it, "" for none
	Subs    []string // its sub-sellers
	Panels  []string // the panels it sold
	// The month's traffic: for a panel of the owner's own, its account's
	// (with its sub-sellers', and on credit the panels it sold); for a
	// sub-seller, its own.
	MonthBytes, TodayBytes int64
	Balance                int64 // credit: owed now
	MonthCharged           int64
}

// RepCards are the resellers (not the connected shops), by id.
func (s *Store) RepCards(ctx context.Context) ([]RepCard, error) {
	all, err := s.Reps(ctx)
	if err != nil {
		return nil, err
	}
	from, to, err := jMonthRange(jMonthOf(s.now().Unix()))
	if err != nil {
		return nil, err
	}
	accs, err := s.repAccounts(ctx, from, to)
	if err != nil {
		return nil, err
	}
	acc := map[string]RepAccount{}
	for _, a := range accs {
		acc[a.ID] = a
	}
	sold := s.PanelSellers(ctx)
	fromBot := map[string]bool{}
	rows, err := s.ro.QueryContext(ctx, `SELECT DISTINCT rep_id FROM rep_orders WHERE kind='new' AND status='approved' AND seller=''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			fromBot[id] = true
		}
	}
	rows.Close()
	fromAPI := map[string]bool{}
	if rows, err := s.ro.QueryContext(ctx, `SELECT rep_id FROM partner_reps`); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				fromAPI[id] = true
			}
		}
		rows.Close()
	}
	subs, panels := map[string][]string{}, map[string][]string{}
	for _, r := range all {
		if r.ParentID != "" {
			subs[r.ParentID] = append(subs[r.ParentID], r.ID)
		}
	}
	for panel, seller := range sold {
		panels[seller] = append(panels[seller], panel)
	}
	out := []RepCard{}
	for _, r := range all {
		if strings.HasPrefix(r.ID, tenantMark) {
			continue
		}
		c := RepCard{Rep: r, SoldBy: sold[r.ID], Subs: subs[r.ID], Panels: panels[r.ID]}
		sort.Strings(c.Panels)
		c.Special = r.ParentID == "" && s.ResaleOf(ctx, r.ID).Allowed
		if a, ok := acc[r.ID]; ok {
			c.Credit = a.Mode == "credit"
			c.MonthBytes, c.TodayBytes, c.Balance, c.MonthCharged = a.MonthBytes, a.TodayBytes, a.Balance, a.MonthCharged
		} else {
			m, err := s.meter(ctx, []string{r.ID}, nil, from, to)
			if err != nil {
				return nil, err
			}
			c.MonthBytes, c.TodayBytes = m.MonthBytes, m.TodayBytes
		}
		mark := s.Setting(ctx, repGroupKey(r.ID))
		switch {
		case r.ParentID != "" || c.SoldBy != "":
			c.Group = RepGroupUnder
		case c.Special:
			c.Group = RepGroupSpecial
		case mark == RepGroupAPI || mark == "" && fromAPI[r.ID]:
			c.Group = RepGroupAPI
		case mark == RepGroupBot || mark == "" && fromBot[r.ID]:
			c.Group = RepGroupBot
		default:
			c.Group = RepGroupNormal
		}
		out = append(out, c)
	}
	return out, nil
}

// MoveRep gives a panel of the owner's own a new home: special, bot, normal,
// or under (sold by the special reseller named in seller).
func (s *Store) MoveRep(ctx context.Context, actor, rep, to, seller string) error {
	var parent, soldBy string
	if err := s.ro.QueryRowContext(ctx, `SELECT parent_id, sold_by FROM reps WHERE id=?`, rep).Scan(&parent, &soldBy); err != nil || strings.HasPrefix(rep, tenantMark) {
		return ErrNotFound
	}
	if parent != "" {
		return fmt.Errorf("%w: a sub-seller becomes a panel of its own first", ErrPolicy)
	}
	rs := s.ResaleOf(ctx, rep)
	var sold int
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM reps WHERE sold_by=? AND parent_id=''`, rep).Scan(&sold)
	if rs.Allowed && to != RepGroupSpecial && sold > 0 {
		return fmt.Errorf("%w: it still has %d panels it sold: move them first", ErrPolicy, sold)
	}
	note := ""
	switch to {
	case RepGroupSpecial:
		if soldBy != "" {
			if err := s.SetPanelSeller(ctx, rep, ""); err != nil {
				return err
			}
		}
		if err := s.PutResaleOwner(ctx, rep, true, rs.Credit, rs.PriceTB); err != nil {
			return err
		}
		note = "now a special reseller (may sell panels)"
	case RepGroupBot, RepGroupNormal, RepGroupAPI:
		if rs.Allowed {
			if err := s.PutResaleOwner(ctx, rep, false, rs.Credit, rs.PriceTB); err != nil {
				return err
			}
		}
		if soldBy != "" {
			if err := s.SetPanelSeller(ctx, rep, ""); err != nil {
				return err
			}
		}
		if err := s.SetSetting(ctx, repGroupKey(rep), to); err != nil {
			return err
		}
		note = map[string]string{RepGroupBot: "listed with the panels bought in the bot", RepGroupNormal: "listed with the old resellers", RepGroupAPI: "listed with the panels sold through the API"}[to]
	case RepGroupUnder:
		var subs int
		_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM reps WHERE parent_id=?`, rep).Scan(&subs)
		if subs > 0 {
			return fmt.Errorf("%w: it has %d sub-sellers of its own", ErrPolicy, subs)
		}
		if seller == "" || seller == rep || !s.ResaleOf(ctx, seller).Allowed || !s.topRep(ctx, seller) {
			return fmt.Errorf("%w: pick a special reseller", ErrInvalid)
		}
		if rs.Allowed {
			if err := s.PutResaleOwner(ctx, rep, false, rs.Credit, rs.PriceTB); err != nil {
				return err
			}
		}
		if err := s.SetPanelSeller(ctx, rep, seller); err != nil {
			return err
		}
		note = "now sold by " + seller
	default:
		return fmt.Errorf("%w: unknown group", ErrInvalid)
	}
	if to != RepGroupBot && to != RepGroupNormal && to != RepGroupAPI {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, repGroupKey(rep))
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, repCatKey(rep)) // out of the owner's category (repgroupsweb.go)
	_, _ = s.db.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,note) VALUES(?,?,?,'adjust',?)`, s.now().Unix(), rep, actor, note)
	return nil
}

// DetachSub makes a sub-seller a panel of its own: it keeps its clients,
// its credit and its logins, may make its own products, and, when its old
// parent may sell panels, stays under it as a panel that parent sold. It
// returns that seller ("" for none).
func (s *Store) DetachSub(ctx context.Context, actor, rep string) (string, error) {
	var parent string
	if err := s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, rep).Scan(&parent); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	if parent == "" {
		return "", fmt.Errorf("%w: not a sub-seller", ErrInvalid)
	}
	seller := ""
	if s.topRep(ctx, parent) && s.ResaleOf(ctx, parent).Allowed {
		seller = parent
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `UPDATE reps SET parent_id='', sold_by=?, manage_products=1 WHERE id=? AND parent_id=?`, seller, rep, parent)
	if err != nil {
		return "", err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return "", ErrNotFound
	}
	now := s.now().Unix()
	note := "moved out from under " + parent + ": now a panel of its own"
	if seller != "" {
		note += ", sold by " + seller
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,note) VALUES(?,?,?,'adjust',?),(?,?,?,'adjust',?)`,
		now, rep, actor, note, now, parent, actor, "sub-seller "+rep+" became a panel of its own"); err != nil {
		return "", err
	}
	return seller, tx.Commit()
}
