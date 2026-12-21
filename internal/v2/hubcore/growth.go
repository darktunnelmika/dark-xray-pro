package hubcore

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client growth of a group of resellers (groupstats.go): new clients,
// deleted clients and renewals by day, week and Persian month, the number of
// clients day by day, and each reseller's share of it.
//
// A new client is counted on the day it was made: the clients there are now
// and the deleted ones (rep_client_events keeps their creation time). A
// deletion is recorded by a trigger from growthSince on, whichever path
// deletes; before it, deleted clients are not known, so the new counts and
// the totals of those days miss the clients deleted since. Renewals come from
// usage_resets (renew.go logs every one), kept here with the reseller too so
// a later deletion does not lose them.

const repGrowthSchema = `CREATE TABLE IF NOT EXISTS rep_client_events (
  rep TEXT NOT NULL,
  kind TEXT NOT NULL,              -- del | renew
  unix INTEGER NOT NULL,
  created INTEGER NOT NULL DEFAULT 0 -- the client's creation time
);
CREATE INDEX IF NOT EXISTS rep_client_events_unix ON rep_client_events(unix);
CREATE TRIGGER IF NOT EXISTS clients_growth_del AFTER DELETE ON clients
WHEN OLD.rep_id<>'' AND substr(OLD.rep_id,1,1)<>'~' BEGIN
  INSERT INTO rep_client_events(rep,kind,unix,created) VALUES(OLD.rep_id,'del',CAST(strftime('%s','now') AS INTEGER),OLD.created_unix);
END;
CREATE TRIGGER IF NOT EXISTS clients_growth_renew AFTER INSERT ON usage_resets
WHEN NEW.reason='renew' BEGIN
  INSERT INTO rep_client_events(rep,kind,unix,created)
  SELECT rep_id,'renew',NEW.unix,created_unix FROM clients WHERE email=NEW.email AND rep_id<>'' AND substr(rep_id,1,1)<>'~';
END;`

// growthKeep is how long the events are kept: the twelve months shown and
// a little more.
const growthKeep = 400 * 86400

func (s *Store) ensureRepGrowthSchema() error {
	var have int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='rep_client_events'`).Scan(&have)
	if _, err := s.db.Exec(repGrowthSchema); err != nil {
		return err
	}
	if have == 0 {
		// The renewals so far, of the clients there still are.
		if _, err := s.db.Exec(`INSERT INTO rep_client_events(rep,kind,unix,created)
SELECT c.rep_id,'renew',u.unix,c.created_unix FROM usage_resets u JOIN clients c ON c.email=u.email
WHERE u.reason='renew' AND c.rep_id<>'' AND substr(c.rep_id,1,1)<>'~'`); err != nil {
			return err
		}
	}
	if s.Setting(context.Background(), "growth_since") == "" {
		_ = s.SetSetting(context.Background(), "growth_since", strconv.FormatInt(time.Now().Unix(), 10))
	}
	return nil
}

// growthSince is when deletions began to be recorded.
func (s *Store) growthSince(ctx context.Context) int64 {
	u, _ := strconv.ParseInt(s.Setting(ctx, "growth_since"), 10, 64)
	return u
}

// pruneGrowth drops events older than growthKeep.
func (s *Store) pruneGrowth(ctx context.Context) {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM rep_client_events WHERE unix<?`, s.now().Unix()-growthKeep)
}

// GrowthPoint is one day, week or month of a group's clients.
type GrowthPoint struct {
	New   int `json:"new"`
	Del   int `json:"del"`
	Renew int `json:"renew"`
	Total int `json:"total,omitempty"` // days only: clients at the day's end (today: now)
}

// GroupGrowth is a group's client growth. Week and month comparisons are of
// whole days, as for the usage.
type GroupGrowth struct {
	Since     int64         `json:"since"` // deletions are known from here
	Days      []GrowthPoint `json:"days"`  // as GroupStats.Days
	Weeks     []GrowthPoint `json:"weeks"`
	Months    []GrowthPoint `json:"months"`
	Today     int           `json:"today"` // new today
	Yesterday int           `json:"yesterday"`
	Week      int           `json:"week"`
	WeekDone  int           `json:"week_done"`
	PrevWeek  int           `json:"prev_week"`
	Month     int           `json:"month"`
	MonthDone int           `json:"month_done"`
	PrevMonth int           `json:"prev_month"`
	New30     int           `json:"new30"`
	Del30     int           `json:"del30"`
	Renew30   int           `json:"renew30"`
	Ended30   int           `json:"ended30"` // ran out of time in the last 30 days and not renewed
	Total     int           `json:"total"`
	Total30   int           `json:"total30"` // 30 days ago
}

// RepGrowth is one reseller's part, in GroupRepStat.
type RepGrowth struct {
	New     []int `json:"new"` // the 30 days
	Week    int   `json:"week"`
	Month   int   `json:"month"`
	Last7   int   `json:"last7"` // the last seven whole days
	Prev7   int   `json:"prev7"` // the seven before
	New30   int   `json:"new30"`
	Del30   int   `json:"del30"`
	Renew30 int   `json:"renew30"`
	Ended30 int   `json:"ended30"`
	Total30 int   `json:"total30"`
}

// dayOfUnix is the Tehran midnight that starts the day of u.
func dayOfUnix(u int64) int64 { return (u+tehranOffset)/86400*86400 - tehranOffset }

// groupGrowth fills v.Growth and each reseller's Growth; v.Reps already has
// the clients counted (Clients), idx maps a reseller to its row.
func (s *Store) groupGrowth(ctx context.Context, v *GroupStats, idx map[string]int, in string, args func(...any) []any) error {
	now := s.now().Unix()
	today := v.Days[29].From
	weekFrom := v.Weeks[11].From
	monthFrom := v.Months[11].From
	lastMonth := v.Months[10].From
	g := &v.Growth
	g.Since = s.growthSince(ctx)
	g.Days, g.Weeks, g.Months = make([]GrowthPoint, 30), make([]GrowthPoint, 12), make([]GrowthPoint, 12)
	for i := range v.Reps {
		v.Reps[i].Growth = RepGrowth{New: make([]int, 30)}
	}
	first := v.Months[0].From
	if v.Weeks[0].From < first {
		first = v.Weeks[0].From
	}
	day0 := v.Days[0].From
	// bucket counts one event of a kind at time u for reseller ri.
	bucket := func(ri int, u int64, kind string) {
		d := dayOfUnix(u)
		if d > today || d < first {
			return
		}
		at := func(p *GrowthPoint) {
			switch kind {
			case "new":
				p.New++
			case "del":
				p.Del++
			case "renew":
				p.Renew++
			}
		}
		r := &v.Reps[ri].Growth
		if i := 29 - int((today-d)/86400); i >= 0 && i < 30 {
			at(&g.Days[i])
			if kind == "new" {
				r.New[i]++
			}
		}
		if d >= v.Weeks[0].From {
			at(&g.Weeks[11-int((weekFrom-d+7*86400-1)/(7*86400))])
		}
		for i := 11; i >= 0; i-- {
			if d >= v.Months[i].From {
				at(&g.Months[i])
				break
			}
		}
		if d >= day0 {
			switch kind {
			case "new":
				g.New30++
				r.New30++
			case "del":
				g.Del30++
				r.Del30++
			case "renew":
				g.Renew30++
				r.Renew30++
			}
		}
		if kind != "new" {
			return
		}
		if d == today-86400 {
			g.Yesterday++
		}
		if d >= weekFrom {
			r.Week++
			if d < today {
				g.WeekDone++
			}
		}
		if d >= weekFrom-7*86400 && d < today-7*86400 {
			g.PrevWeek++
		}
		if d >= monthFrom {
			r.Month++
			if d < today {
				g.MonthDone++
			}
		}
		if d >= lastMonth && d < monthFrom && d-lastMonth < today-monthFrom {
			g.PrevMonth++
		}
		if d >= today-7*86400 && d < today {
			r.Last7++
		}
		if d >= today-14*86400 && d < today-7*86400 {
			r.Prev7++
		}
	}
	// madeAfter counts, per day of the 30, the clients made after its end
	// that are still there, and those deleted after its end that had been
	// made by then: the day's total is the clients now less the first plus
	// the second.
	madeAfter := make([]int, 30)
	goneAfter := make([]int, 30)
	repMadeAfter0 := map[int]int{}
	repGoneAfter0 := map[int]int{}
	end := func(i int) int64 { return v.Days[i].From + 86400 }

	rows, err := s.ro.QueryContext(ctx, `SELECT rep_id, created_unix FROM clients WHERE rep_id IN `+in+` AND created_unix>=?`, args(first)...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var rep string
		var u int64
		if rows.Scan(&rep, &u) != nil {
			continue
		}
		ri, ok := idx[rep]
		if !ok {
			continue
		}
		bucket(ri, u, "new")
		for i := 0; i < 29; i++ {
			if u >= end(i) {
				madeAfter[i]++
			}
		}
		if u >= day0 {
			repMadeAfter0[ri]++
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = s.ro.QueryContext(ctx, `SELECT rep, kind, unix, created FROM rep_client_events WHERE rep IN `+in+` AND (unix>=? OR created>=?)`, args(first, first)...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var rep, kind string
		var u, c int64
		if rows.Scan(&rep, &kind, &u, &c) != nil {
			continue
		}
		ri, ok := idx[rep]
		if !ok {
			continue
		}
		if u >= first {
			bucket(ri, u, kind)
		}
		if kind != "del" {
			continue
		}
		if c >= first {
			bucket(ri, c, "new") // made, then deleted
		}
		for i := 0; i < 29; i++ {
			if u >= end(i) && c < end(i) {
				goneAfter[i]++
			}
		}
		if u >= day0 && c < day0 {
			repGoneAfter0[ri]++
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	g.Total = v.Totals.Clients
	for i := 0; i < 30; i++ {
		g.Days[i].Total = g.Total - madeAfter[i] + goneAfter[i]
	}
	// 30 days ago: the end of the day before the first of the 30.
	g.Total30 = g.Total
	for i := range v.Reps {
		r := &v.Reps[i]
		r.Growth.Total30 = r.Clients - repMadeAfter0[i] + repGoneAfter0[i]
		g.Total30 += -repMadeAfter0[i] + repGoneAfter0[i]
	}
	g.Today, g.Week, g.Month = g.Days[29].New, g.Weeks[11].New, g.Months[11].New

	// Ran out of time in the last 30 days and still not renewed.
	rows, err = s.ro.QueryContext(ctx, `SELECT rep_id, COUNT(*) FROM clients WHERE rep_id IN `+in+` AND expires_unix>=? AND expires_unix<? GROUP BY rep_id`, args(now-30*86400, now)...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var rep string
		var n int
		if rows.Scan(&rep, &n) == nil {
			if ri, ok := idx[rep]; ok {
				v.Reps[ri].Growth.Ended30 += n
				g.Ended30 += n
			}
		}
	}
	rows.Close()
	return rows.Err()
}

// GrowthDrop is a reseller whose new clients fell sharply this week.
type GrowthDrop struct {
	Rep   string
	Name  string
	Last7 int // new clients in the last seven whole days
	Prev7 int // in the seven before
}

// growthDropMin is the week before that counts: below it a drop is noise.
const growthDropMin = 20

// DueGrowthDrops is, once a day after 11:00 Tehran time, the resellers whose
// new clients in the last seven whole days fell 30% or more below the seven
// before (which had at least growthDropMin), each at most once a week.
func (s *Store) DueGrowthDrops(ctx context.Context) []GrowthDrop {
	l := s.now().In(tehranLoc)
	if l.Hour() < 11 {
		return nil
	}
	day := l.Format("2006-01-02")
	if s.Setting(ctx, "growth_alert_day") == day {
		return nil
	}
	_ = s.SetSetting(ctx, "growth_alert_day", day)
	today := s.tehranToday()
	from, mid := today-14*86400, today-7*86400
	last, prev := map[string]int{}, map[string]int{}
	count := func(rep string, c int64) {
		switch {
		case c >= mid && c < today:
			last[rep]++
		case c >= from && c < mid:
			prev[rep]++
		}
	}
	if rows, err := s.ro.QueryContext(ctx, `SELECT rep_id, created_unix FROM clients WHERE rep_id<>'' AND substr(rep_id,1,1)<>'~' AND created_unix>=? AND created_unix<?`, from, today); err == nil {
		for rows.Next() {
			var rep string
			var c int64
			if rows.Scan(&rep, &c) == nil {
				count(rep, c)
			}
		}
		rows.Close()
	}
	if rows, err := s.ro.QueryContext(ctx, `SELECT rep, created FROM rep_client_events WHERE kind='del' AND created>=? AND created<?`, from, today); err == nil {
		for rows.Next() {
			var rep string
			var c int64
			if rows.Scan(&rep, &c) == nil {
				count(rep, c)
			}
		}
		rows.Close()
	}
	reps, err := s.Reps(ctx)
	if err != nil {
		return nil
	}
	now := s.now().Unix()
	var out []GrowthDrop
	for _, r := range reps {
		p, n := prev[r.ID], last[r.ID]
		if !r.Enabled || p < growthDropMin || n*10 > p*7 {
			continue
		}
		key := "growth_alert:" + r.ID
		if t, _ := strconv.ParseInt(s.Setting(ctx, key), 10, 64); now-t < 7*86400 {
			continue
		}
		_ = s.SetSetting(ctx, key, strconv.FormatInt(now, 10))
		out = append(out, GrowthDrop{Rep: r.ID, Name: strings.TrimSpace(r.Name), Last7: n, Prev7: p})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Prev7-out[i].Last7 > out[j].Prev7-out[j].Last7 })
	return out
}
