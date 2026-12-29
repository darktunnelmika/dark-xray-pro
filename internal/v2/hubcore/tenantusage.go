package hubcore

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Use a shop's clients had elsewhere.
//
// A shop moving its customers here from another panel brings what each one
// already used (used_bytes on create), and for the days its customers' apps
// still reach the old servers it adds the use those servers report
// (POST /bulk/add-usage). The use counts against the volume like use here
// and shows in the subscription's userinfo; it is not in the per-node or
// per-day history, which keep what this panel's nodes carried.

// maxUsageAdd caps one addition (1 PB): a typo must not be a client's volume
// a thousand times over.
const maxUsageAdd = int64(1) << 50

// addTenantUsage adds downloaded bytes to a client's total; rev is the
// revision to stamp (0 = a new one).
func addTenantUsage(ctx context.Context, tx *sql.Tx, email string, n, rev int64) error {
	if rev == 0 {
		if err := tx.QueryRowContext(ctx, `UPDATE rev_seq SET v=v+1 WHERE id=1 RETURNING v`).Scan(&rev); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO client_usage(email,up,down,first_seen_unix,last_seen_unix,rev,ext_bytes) VALUES(?,0,?,0,0,?,?)
ON CONFLICT(email) DO UPDATE SET down=down+excluded.down, rev=excluded.rev, ext_bytes=ext_bytes+excluded.ext_bytes`, email, n, rev, n)
	return err
}

// TenantUsageAdd is one item of /bulk/add-usage.
type TenantUsageAdd struct {
	Name     string `json:"name"`
	AddBytes int64  `json:"add_bytes"`
}

// TenantBulkAddUsage adds use to up to 500 of the shop's clients.
func (s *Store) TenantBulkAddUsage(ctx context.Context, tenant string, items []TenantUsageAdd, atomic bool) ([]TenantBulkResult, bool, error) {
	names := make([]string, len(items))
	for i := range items {
		names[i] = items[i].Name
	}
	return s.tenantBulk(ctx, tenant, names, atomic, func(tx *sql.Tx, t Tenant, i int) error {
		it := items[i]
		if it.AddBytes < 0 || it.AddBytes > maxUsageAdd {
			return fmt.Errorf("%w: add_bytes is 0 to 2^50", ErrInvalid)
		}
		c, err := s.tenantOwnTx(ctx, tx, t.ID, it.Name)
		if err != nil {
			return err
		}
		if it.AddBytes == 0 {
			return nil
		}
		return addTenantUsage(ctx, tx, c.Email, it.AddBytes, 0)
	})
}

func tenantUsageRoutes(s *Store, mux *docMux, auth func(func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc) {
	mux.HandleFunc("POST "+tenantAPI+"/bulk/add-usage", auth(func(w http.ResponseWriter, r *http.Request, tenant string) {
		var in struct {
			Clients []TenantUsageAdd `json:"clients"`
			Atomic  bool             `json:"atomic"`
		}
		if !tenantDecode(w, r, 1<<20, &in) {
			return
		}
		res, committed, err := s.TenantBulkAddUsage(r.Context(), tenant, in.Clients, in.Atomic)
		if err != nil {
			tenantFail(w, err)
			return
		}
		ok := 0
		for i := range res {
			if res[i].OK {
				ok++
			}
		}
		code := http.StatusOK
		if !committed {
			code = http.StatusUnprocessableEntity
		}
		tenantJSON(w, code, map[string]any{"committed": committed, "ok": ok, "failed": len(res) - ok, "results": res})
	}))
	// The shop's traffic per UTC day, deleted clients included: what the
	// owner bills, so the shop's books can match it.
	mux.HandleFunc("GET "+tenantAPI+"/usage", auth(func(w http.ResponseWriter, r *http.Request, tenant string) {
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		out, err := s.tenantDailyUsageShared(r.Context(), tenant, days)
		if err != nil {
			tenantFail(w, err)
			return
		}
		tenantJSON(w, http.StatusOK, map[string]any{"days": out, "now": s.now().Unix(), "tz": "UTC"})
	}))
}

// tenantEmailRange bounds a shop's client emails ("shop+name"): every email
// from shop+ up to (not including) the next character after the separator.
// Deleted clients keep their per-day rows, so they count too.
func tenantEmailRange(tenant string) (string, string) {
	return tenant + tenantSep, tenant + string(rune(tenantSep[0]+1))
}

// TenantNodeTraffic is NodeTraffic for one connected shop's clients, the
// clients deleted since included (their days stay in the history).
func (s *Store) TenantNodeTraffic(ctx context.Context, tenant string, days int) ([]NodeDay, error) {
	if _, err := s.TenantByID(ctx, tenant); err != nil {
		return nil, err
	}
	if days <= 0 || days > 400 {
		days = 30
	}
	cut := panelDay(panelTime(s.now()).AddDate(0, 0, -days+1))
	lo, hi := tenantEmailRange(tenant)
	rows, err := s.ro.QueryContext(ctx, `SELECT day,node_id,SUM(up),SUM(down) FROM usage_daily
WHERE email>=? AND email<? AND day>=? GROUP BY day,node_id ORDER BY day,node_id`, lo, hi, cut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NodeDay{}
	for rows.Next() {
		var d NodeDay
		if err := rows.Scan(&d.Day, &d.NodeID, &d.Up, &d.Down); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ShopUsageDay is the traffic (up+down bytes) a shop's clients moved on one UTC day.
type ShopUsageDay struct {
	Day   string `json:"day"`
	Bytes int64  `json:"bytes"`
}

// tenantUsageAge is how long a shop's days of traffic are kept. The answer
// is read from every usage row the shop's clients ever made (2.8 s of a
// core on the hub in Dec 2026, for a shop that asks every two minutes), and
// only today's figure moves.
const tenantUsageAge = 5 * time.Minute

// tenantDailyUsageShared is TenantDailyUsage, worked out once for all who
// ask within tenantUsageAge. Callers must not change what they get.
func (s *Store) tenantDailyUsageShared(ctx context.Context, tenant string, n int) ([]ShopUsageDay, error) {
	if n <= 0 || n > 90 {
		n = 30
	}
	v, err := s.cachedSlow(ctx, "tenant-usage/"+tenant+"/"+strconv.Itoa(n), tenantUsageAge, func(ctx context.Context) (any, error) {
		return s.TenantDailyUsage(ctx, tenant, n)
	})
	if err != nil {
		return nil, err
	}
	return v.([]ShopUsageDay), nil
}

// TenantDailyUsage is the shop's traffic per UTC day for the last n days
// (oldest first, today so far last), deleted clients included; n is 1-90.
func (s *Store) TenantDailyUsage(ctx context.Context, tenant string, n int) ([]ShopUsageDay, error) {
	if n <= 0 || n > 90 {
		n = 30
	}
	cut := s.now().AddDate(0, 0, -n+1).UTC().Format("2006-01-02")
	lo, hi := tenantEmailRange(tenant)
	rows, err := s.ro.QueryContext(ctx, `SELECT day,SUM(up+down) FROM usage_daily WHERE email>=? AND email<? AND day>=? GROUP BY day ORDER BY day`, lo, hi, cut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShopUsageDay{}
	for rows.Next() {
		var d ShopUsageDay
		if err := rows.Scan(&d.Day, &d.Bytes); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ShopStats are a connected shop's headline traffic figures: all of its
// history, this Persian calendar month against the one before (to the same
// point), today, the average full day of the last 30 and its clients.
type ShopStats struct {
	Total      int64  `json:"total"`
	Month      int64  `json:"month"`       // this Persian month so far
	PrevMonth  int64  `json:"prev_month"`  // the whole month before
	PrevSoFar  int64  `json:"prev_so_far"` // the month before, to the same day
	Today      int64  `json:"today"`       // today so far
	Avg30      int64  `json:"avg30"`       // average full day of the last 30
	PeakDay    string `json:"peak_day"`    // the busiest day there is
	PeakBytes  int64  `json:"peak_bytes"`
	FirstDay   string `json:"first_day"`   // the first day with traffic
	Clients    int    `json:"clients"`     // clients it has now
	Active30   int    `json:"active30"`    // clients with traffic in the last 30 days
	MonthLabel string `json:"month_label"` // "1405-10"
	PrevLabel  string `json:"prev_label"`
}

// shopDays is every day of a shop's traffic the hub keeps, shared for
// tenantUsageAge: it reads every usage row of the shop (some seconds for a
// shop of 20,000 clients), and only today's figure moves.
func (s *Store) shopDays(ctx context.Context, tenant string) ([]ShopUsageDay, error) {
	v, err := s.cachedSlow(ctx, "shop-days/"+tenant, tenantUsageAge, func(ctx context.Context) (any, error) {
		lo, hi := tenantEmailRange(tenant)
		rows, err := s.ro.QueryContext(ctx, `SELECT day,SUM(up+down) FROM usage_daily WHERE email>=? AND email<? GROUP BY day ORDER BY day`, lo, hi)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []ShopUsageDay{}
		for rows.Next() {
			var d ShopUsageDay
			if err := rows.Scan(&d.Day, &d.Bytes); err != nil {
				return nil, err
			}
			out = append(out, d)
		}
		return out, rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return v.([]ShopUsageDay), nil
}

// tenantNodeTrafficShared is TenantNodeTraffic, worked out once for all who
// ask within tenantUsageAge.
func (s *Store) tenantNodeTrafficShared(ctx context.Context, tenant string, days int) ([]NodeDay, error) {
	if days <= 0 || days > 400 {
		days = 30
	}
	if _, err := s.TenantByID(ctx, tenant); err != nil {
		return nil, err
	}
	v, err := s.cachedSlow(ctx, "shop-nodes/"+tenant+"/"+strconv.Itoa(days), tenantUsageAge, func(ctx context.Context) (any, error) {
		return s.TenantNodeTraffic(ctx, tenant, days)
	})
	if err != nil {
		return nil, err
	}
	return v.([]NodeDay), nil
}

func (s *Store) TenantStats(ctx context.Context, tenant string) (ShopStats, error) {
	var st ShopStats
	if _, err := s.TenantByID(ctx, tenant); err != nil {
		return st, err
	}
	list, err := s.shopDays(ctx, tenant)
	if err != nil {
		return st, err
	}
	now := s.now()
	today := panelDay(now)
	st.MonthLabel = jMonthOf(now.Unix())
	st.PrevLabel = jMonthShift(st.MonthLabel, -1)
	from, _, err := jMonthRange(st.MonthLabel)
	if err != nil {
		return st, err
	}
	pfrom, pto, err := jMonthRange(st.PrevLabel)
	if err != nil {
		return st, err
	}
	mDay, pDay, pEnd := panelDayUnix(from), panelDayUnix(pfrom), panelDayUnix(pto)
	pSame := panelDayUnix(min(pfrom+(now.Unix()-from), pto-1))
	d30 := panelDay(panelTime(now).AddDate(0, 0, -30))
	var full30, days30 int64
	for _, d := range list {
		if d.Bytes <= 0 {
			continue
		}
		if st.FirstDay == "" {
			st.FirstDay = d.Day
		}
		st.Total += d.Bytes
		switch {
		case d.Day >= mDay:
			st.Month += d.Bytes
		case d.Day >= pDay && d.Day < pEnd:
			st.PrevMonth += d.Bytes
			if d.Day <= pSame {
				st.PrevSoFar += d.Bytes
			}
		}
		if d.Day == today {
			st.Today += d.Bytes
		} else if d.Day >= d30 {
			full30 += d.Bytes
			days30++
		}
		if d.Bytes > st.PeakBytes && d.Day != today {
			st.PeakDay, st.PeakBytes = d.Day, d.Bytes
		}
	}
	if days30 > 0 {
		st.Avg30 = full30 / days30
	}
	// A month before the shop's first day is no measure to compare with.
	if st.FirstDay == "" || st.FirstDay > pDay {
		st.PrevSoFar = 0
	}
	lo, hi := tenantEmailRange(tenant)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(CASE WHEN cu.last_seen_unix>=? THEN 1 END) FROM clients c LEFT JOIN client_usage cu ON cu.email=c.email WHERE c.email>=? AND c.email<?`,
		now.Add(-30*24*time.Hour).Unix(), lo, hi).Scan(&st.Clients, &st.Active30)
	return st, nil
}

// ShopDay is one shop's traffic on one day, for the chart of all shops.
type ShopDay struct {
	Day    string `json:"day"`
	Tenant string `json:"tenant"`
	Bytes  int64  `json:"bytes"`
}

// AllShopsTraffic is every connected shop's daily traffic over days (1–400).
func (s *Store) AllShopsTraffic(ctx context.Context, days int) ([]ShopDay, error) {
	if days <= 0 || days > 400 {
		days = 30
	}
	cut := panelDay(panelTime(s.now()).AddDate(0, 0, -days+1))
	rows, err := s.ro.QueryContext(ctx, `SELECT id FROM tenants ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []ShopDay{}
	for _, id := range ids {
		list, err := s.shopDays(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, d := range list {
			if d.Day >= cut {
				out = append(out, ShopDay{Day: d.Day, Tenant: id, Bytes: d.Bytes})
			}
		}
	}
	return out, nil
}
