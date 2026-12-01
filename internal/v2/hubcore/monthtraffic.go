package hubcore

import (
	"context"
	"net/http"
	"sort"
	"strings"
)

// MonthTraffic is what the panel carried in a Persian month, split in two:
// Dark (the main store and its resellers) and the connected shops, each shop
// on its own line. It comes from seller_usage_daily, so it starts on the
// first day that table holds (Since).
type MonthTraffic struct {
	Month     string      `json:"month"`   // "1405-09"
	Current   string      `json:"current"` // this month
	Since     string      `json:"since"`   // first day on record, "" = none yet
	Partial   bool        `json:"partial"` // the record starts after the month does
	Dark      int64       `json:"dark"`
	Shops     int64       `json:"shops"`
	ByShop    []ShopBytes `json:"by_shop"`
	PrevDark  int64       `json:"prev_dark"` // the month before, for the change
	PrevShops int64       `json:"prev_shops"`
}

// ShopBytes is one connected shop's traffic.
type ShopBytes struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// MonthTraffic for a Persian month ("" = this month).
func (s *Store) MonthTraffic(ctx context.Context, month string) (MonthTraffic, error) {
	cur := jMonthOf(s.now().Unix())
	if month == "" {
		month = cur
	}
	from, to, err := jMonthRange(month)
	if err != nil {
		return MonthTraffic{}, err
	}
	out := MonthTraffic{Month: month, Current: cur, ByShop: []ShopBytes{}}
	// Days as the books count them: a UTC day belongs to the month its noon
	// falls in; traffic of a client gone when it arrived ("?") is Dark's.
	split := func(from, to int64) (int64, map[string]int64, error) {
		rows, err := s.ro.QueryContext(ctx, `SELECT seller, SUM(bytes) FROM seller_usage_daily WHERE day >= ? AND day < ? GROUP BY seller`, noonDay(from), noonDay(to))
		if err != nil {
			return 0, nil, err
		}
		defer rows.Close()
		var dark int64
		shops := map[string]int64{}
		for rows.Next() {
			var seller string
			var b int64
			if err := rows.Scan(&seller, &b); err != nil {
				return 0, nil, err
			}
			if id, ok := strings.CutPrefix(seller, tenantMark); ok {
				shops[id] += b
			} else {
				dark += b
			}
		}
		return dark, shops, rows.Err()
	}
	dark, shops, err := split(from, to)
	if err != nil {
		return out, err
	}
	pf, pt, _ := jMonthRange(jMonthShift(month, -1))
	prevDark, prevShops, err := split(pf, pt)
	if err != nil {
		return out, err
	}
	out.Dark, out.PrevDark = dark, prevDark
	for _, b := range prevShops {
		out.PrevShops += b
	}
	names := map[string]string{}
	if ts, err := s.Tenants(ctx); err == nil {
		for _, t := range ts {
			names[t.ID] = t.Name
		}
	}
	for id, b := range shops {
		name := names[id]
		if name == "" {
			name = id
		}
		out.Shops += b
		out.ByShop = append(out.ByShop, ShopBytes{ID: id, Name: name, Bytes: b})
	}
	sort.Slice(out.ByShop, func(i, j int) bool { return out.ByShop[i].Bytes > out.ByShop[j].Bytes })
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(MIN(day),'') FROM seller_usage_daily`).Scan(&out.Since)
	out.Partial = out.Since > noonDay(from)
	return out, nil
}

func (s *Store) monthTrafficRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v2/admin/traffic/month", guard(func(w http.ResponseWriter, r *http.Request) {
		m, err := s.MonthTraffic(r.Context(), r.URL.Query().Get("month"))
		reply(w, m, err)
	}))
}
