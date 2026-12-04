package hubcore

import (
	"context"
	"net/http"
	"sort"
	"strconv"
)

// The owner's report on the resellers: over the last days, what each sold
// (users made or renewed and their volume, the toman taken in its own
// shop), what each special reseller sold as panels (and the wholesale part
// that is the owner's), and who owes what on credit.

// RepSaleRow is one reseller in the report.
type RepSaleRow struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Tab        string `json:"tab"` // normal | special | api | bot | under
	Parent     string `json:"parent"`
	Special    bool   `json:"special"`
	Credit     bool   `json:"credit"`
	Enabled    bool   `json:"enabled"`
	Sales      int64  `json:"sales"`       // users made or renewed
	Sold       int64  `json:"sold"`        // their volume (bytes), less what came back
	ShopToman  int64  `json:"shop_toman"`  // paid in its own shop
	Panels     int64  `json:"panels"`      // panels (and top-ups) a special reseller sold
	PanelToman int64  `json:"panel_toman"` // what its buyers paid
	PanelCost  int64  `json:"panel_cost"`  // the wholesale part (the owner's)
	Balance    int64  `json:"balance"`     // on credit: owed now (< 0: in credit)
	Wallet     int64  `json:"wallet"`      // a special reseller's wallet
	MonthBytes int64  `json:"month_bytes"`
}

// RepSalesReport is the report over Days days.
type RepSalesReport struct {
	Days  int          `json:"days"`
	From  int64        `json:"from"`
	Rows  []RepSaleRow `json:"rows"`
	Total RepSaleRow   `json:"total"`
	Owed  int64        `json:"owed"` // what the resellers on credit owe, all told
}

// tabOfCard is the list a reseller is shown in (each top-level panel once).
func tabOfCard(c RepCard) string {
	switch {
	case c.Group == RepGroupUnder || c.Group == RepGroupSpecial:
		return c.Group
	case c.Credit:
		return RepGroupNormal
	}
	return c.Group
}

func (s *Store) RepSalesReport(ctx context.Context, days int) (RepSalesReport, error) {
	if days != 1 && days != 7 && days != 30 && days != 90 {
		days = 30
	}
	from := s.tehranToday() - int64(days-1)*86400
	rep := RepSalesReport{Days: days, From: from, Rows: []RepSaleRow{}}
	cards, err := s.RepCards(ctx)
	if err != nil {
		return rep, err
	}
	rows := map[string]*RepSaleRow{}
	for _, c := range cards {
		r := &RepSaleRow{ID: c.ID, Name: firstNonEmpty(c.Name, c.ID), Tab: tabOfCard(c), Parent: firstNonEmpty(c.ParentID, c.SoldBy),
			Special: c.Special, Credit: c.Credit, Enabled: c.Enabled, MonthBytes: c.MonthBytes}
		if c.Credit {
			r.Balance = c.Balance
			if c.Balance > 0 {
				rep.Owed += c.Balance
			}
		}
		if c.Special {
			r.Wallet = s.RepWallet(ctx, c.ID)
		}
		rows[c.ID] = r
	}
	q, err := s.ro.QueryContext(ctx, `SELECT rep_id,
  COALESCE(SUM(CASE WHEN kind='charge' AND client_email<>'' THEN 1 END),0),
  COALESCE(SUM(CASE WHEN kind='charge' THEN -volume_delta WHEN kind='refund' THEN -volume_delta END),0)
FROM credit_ledger WHERE unix>=? GROUP BY rep_id`, from)
	if err != nil {
		return rep, err
	}
	for q.Next() {
		var id string
		var n, b int64
		if q.Scan(&id, &n, &b) == nil {
			if r := rows[id]; r != nil {
				r.Sales, r.Sold = n, max(b, 0)
			}
		}
	}
	q.Close()
	q, err = s.ro.QueryContext(ctx, `SELECT seller, COALESCE(SUM(amount),0) FROM orders WHERE status='fulfilled' AND method<>'stars' AND created_unix>=? AND seller<>'' GROUP BY seller`, from)
	if err != nil {
		return rep, err
	}
	for q.Next() {
		var id string
		var t int64
		if q.Scan(&id, &t) == nil {
			if r := rows[id]; r != nil {
				r.ShopToman = t
			}
		}
	}
	q.Close()
	q, err = s.ro.QueryContext(ctx, `SELECT seller, COUNT(*), COALESCE(SUM(price),0), COALESCE(SUM(cost),0) FROM rep_orders
WHERE seller<>'' AND status='approved' AND kind IN ('new','topup') AND decided_unix>=? GROUP BY seller`, from)
	if err != nil {
		return rep, err
	}
	for q.Next() {
		var id string
		var n, t, c int64
		if q.Scan(&id, &n, &t, &c) == nil {
			if r := rows[id]; r != nil {
				r.Panels, r.PanelToman, r.PanelCost = n, t, c
			}
		}
	}
	q.Close()
	for _, r := range rows {
		rep.Rows = append(rep.Rows, *r)
		t := &rep.Total
		t.Sales += r.Sales
		t.Sold += r.Sold
		t.ShopToman += r.ShopToman
		t.Panels += r.Panels
		t.PanelToman += r.PanelToman
		t.PanelCost += r.PanelCost
	}
	sort.SliceStable(rep.Rows, func(i, j int) bool {
		a, b := rep.Rows[i], rep.Rows[j]
		if a.Sold != b.Sold {
			return a.Sold > b.Sold
		}
		if a.PanelToman != b.PanelToman {
			return a.PanelToman > b.PanelToman
		}
		return a.ID < b.ID
	})
	return rep, nil
}

func registerRepSalesReport(mux *http.ServeMux, s *Store,
	mgr func(http.ResponseWriter, *http.Request) (miniMgr, bool), deny func(http.ResponseWriter, miniMgr, string) bool) {
	mux.HandleFunc("GET /app/api/m/report/reps", func(w http.ResponseWriter, r *http.Request) {
		m, okm := mgr(w, r)
		if !okm || deny(w, m, "reports") {
			return
		}
		if !m.Owner {
			http.Error(w, "فقط مالک هاب این گزارش را می‌بیند.", http.StatusForbidden)
			return
		}
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		rep, err := s.RepSalesReport(r.Context(), days)
		if err != nil {
			miniErr(w, err)
			return
		}
		reply(w, rep, nil)
	})
}
