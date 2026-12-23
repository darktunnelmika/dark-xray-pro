package hubcore

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Statistics of one group on the resellers page (repgroupsweb.go): its
// resellers' usage by day, week (Saturday to Friday) and Persian month, its
// share of each server, its clients' figures and how many of them were
// online every hour. A group is a tab of the page (special | bot | other |
// cat:<id>) or one reseller (rep:<id>), each with everything under it, as
// the page lists them now: a reseller's history goes with it when it moves.
// Days are Tehran days (paneltime.go). Connected shops are not resellers
// and are never in a group.

// rep_online_hourly is how many of each reseller's own clients were online,
// sampled every five minutes and kept per hour: the hour's peak and the sum
// of its samples; online_samples counts the samples of each hour, so the
// hour's average is total/n even for a reseller that had nobody online in
// some of them. Kept for repOnlineDays.
const repOnlineSchema = `CREATE TABLE IF NOT EXISTS rep_online_hourly (
  rep TEXT NOT NULL,
  hour INTEGER NOT NULL,
  peak INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(rep, hour)
);
CREATE INDEX IF NOT EXISTS rep_online_hourly_hour ON rep_online_hourly(hour);
CREATE TABLE IF NOT EXISTS online_samples (
  hour INTEGER PRIMARY KEY,
  n INTEGER NOT NULL DEFAULT 0
);`

const repOnlineDays = 90

func (s *Store) ensureRepOnlineSchema() error {
	_, err := s.db.Exec(repOnlineSchema)
	return err
}

// RunRepOnline samples the resellers' online clients every five minutes.
func (s *Store) RunRepOnline(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if err := s.SampleRepOnline(ctx); err != nil && ctx.Err() == nil {
			log.Printf("resellers online: %v", err)
		}
		if s.now().Unix()%3600 < 300 {
			s.pruneGrowth(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SampleRepOnline records one sample: each reseller's own clients online now.
func (s *Store) SampleRepOnline(ctx context.Context) error {
	now := s.now().Unix()
	hour := now / 3600 * 3600
	rows, err := s.ro.QueryContext(ctx, `SELECT c.rep_id, COUNT(DISTINCT o.email) FROM online o JOIN clients c ON c.email=o.email
WHERE o.seen_unix>=? AND c.rep_id<>'' AND substr(c.rep_id,1,1)<>'~' GROUP BY c.rep_id`, now-OnlineWindow)
	if err != nil {
		return err
	}
	on := map[string]int{}
	for rows.Next() {
		var rep string
		var n int
		if rows.Scan(&rep, &n) == nil && n > 0 {
			on[rep] = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO online_samples(hour,n) VALUES(?,1) ON CONFLICT(hour) DO UPDATE SET n=n+1`, hour); err != nil {
		return err
	}
	for rep, n := range on {
		if _, err := tx.ExecContext(ctx, `INSERT INTO rep_online_hourly(rep,hour,peak,total) VALUES(?,?,?,?)
ON CONFLICT(rep,hour) DO UPDATE SET peak=MAX(peak,excluded.peak), total=total+excluded.total`, rep, hour, n, n); err != nil {
			return err
		}
	}
	if now%3600 < 300 { // once an hour
		cut := hour - repOnlineDays*86400
		_, _ = tx.ExecContext(ctx, `DELETE FROM rep_online_hourly WHERE hour<?`, cut)
		_, _ = tx.ExecContext(ctx, `DELETE FROM online_samples WHERE hour<?`, cut)
	}
	return tx.Commit()
}

// GroupStats is one group's statistics.
type GroupStats struct {
	Group  string         `json:"group"`
	Name   string         `json:"name"`  // rep:<id>: the reseller's name
	Month  string         `json:"month"` // this Persian month, "1405-09"
	Totals GroupTotals    `json:"totals"`
	Days   []GroupPoint   `json:"days"`   // the last 30 days, oldest first ("2026-12-19")
	Weeks  []GroupPoint   `json:"weeks"`  // the last 12 weeks, oldest first (the Saturday's date)
	Months []GroupPoint   `json:"months"` // the last 12 Persian months, oldest first ("1405-09")
	Nodes  []GroupNode    `json:"nodes"`  // the last 30 days per server, most first
	Online []GroupOnline  `json:"online"` // per hour, the last 30 days, oldest first
	Reps   []GroupRepStat `json:"reps"`   // most used this month first
	Growth GroupGrowth    `json:"growth"` // new, deleted and renewed clients (growth.go)
}

type GroupTotals struct {
	Reps        int   `json:"reps"`  // in the group, with everything under them
	Under       int   `json:"under"` // of them, sub-sellers and panels sold under another
	Clients     int   `json:"clients"`
	Active      int   `json:"active"`
	Online      int   `json:"online"`
	ActiveToday int   `json:"active_today"` // clients that used something today
	NewMonth    int   `json:"new_month"`    // clients made this Persian month
	Expiring    int   `json:"expiring"`     // ending within 3 days or under 10% left
	Today       int64 `json:"today"`
	Week        int64 `json:"week"`
	Month       int64 `json:"month"`
	// To compare whole days: this week and month up to yesterday, and the
	// same stretch of last week and of last month; and yesterday.
	Yesterday int64 `json:"yesterday"`
	WeekDone  int64 `json:"week_done"`
	PrevWeek  int64 `json:"prev_week"`
	MonthDone int64 `json:"month_done"`
	PrevMonth int64 `json:"prev_month"`
}

type GroupPoint struct {
	Key   string `json:"key"`
	From  int64  `json:"from"` // Tehran midnight it starts at
	Bytes int64  `json:"bytes"`
}

type GroupNode struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

type GroupOnline struct {
	Hour int64   `json:"hour"`
	Avg  float64 `json:"avg"`
	Peak int     `json:"peak"` // the sum of each reseller's peak: at most this many
}

type GroupRepStat struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Under    string    `json:"under,omitempty"` // the reseller it sits under
	Clients  int       `json:"clients"`
	Active   int       `json:"active"`
	Online   int       `json:"online"`
	Expiring int       `json:"expiring"`
	Today    int64     `json:"today"`
	Week     int64     `json:"week"`
	Month    int64     `json:"month"`
	Days     []int64   `json:"days"`   // as GroupStats.Days
	Weeks    []int64   `json:"weeks"`  // as GroupStats.Weeks
	Months   []int64   `json:"months"` // as GroupStats.Months
	Growth   RepGrowth `json:"growth"`
}

// groupTab is the resellers page's tab of a reseller listed on its own.
func groupTab(r RepGroupRow) string {
	switch {
	case r.Cat != "":
		return "cat:" + r.Cat
	case r.Group == "special" || r.Group == "bot":
		return r.Group
	}
	return "other"
}

// groupMembers are a group's resellers with everything under them, the way
// the resellers page lists them; name is a single reseller's name.
func (s *Store) groupMembers(ctx context.Context, group string) (rows []RepGroupRow, name string, err error) {
	v, err := s.RepGroups(ctx, false)
	if err != nil {
		return nil, "", err
	}
	byID := map[string]RepGroupRow{}
	for _, r := range v.Reps {
		byID[r.ID] = r
	}
	parent := func(r RepGroupRow) string {
		if up := r.Under; up != "" && up != r.ID {
			if _, ok := byID[up]; ok {
				return up
			}
		}
		return ""
	}
	kids := map[string][]string{}
	var roots []string
	one, single := strings.CutPrefix(group, "rep:")
	for _, r := range v.Reps {
		if up := parent(r); up != "" {
			kids[up] = append(kids[up], r.ID)
		} else if !single && groupTab(r) == group {
			roots = append(roots, r.ID)
		}
	}
	if single {
		if _, ok := byID[one]; !ok {
			return nil, "", fmt.Errorf("%w: reseller", ErrNotFound)
		}
		roots = []string{one}
	} else if group != "special" && group != "bot" && group != "other" {
		cat, ok := strings.CutPrefix(group, "cat:")
		found := false
		for _, c := range v.Cats {
			found = found || (ok && c.ID == cat)
		}
		if !found {
			return nil, "", fmt.Errorf("%w: group", ErrInvalid)
		}
	}
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		rows = append(rows, byID[id])
		for _, k := range kids[id] {
			walk(k)
		}
	}
	for _, id := range roots {
		walk(id)
	}
	if single {
		reps, _ := s.Reps(ctx)
		for _, r := range reps {
			if r.ID == one {
				name = r.Name
			}
		}
	}
	return rows, name, nil
}

var groupStatsCache = struct {
	sync.Mutex
	m map[string]groupStatsEntry
}{m: map[string]groupStatsEntry{}}

type groupStatsEntry struct {
	at time.Time
	v  GroupStats
}

// GroupStatsOf is a group's statistics, at most a minute old.
func (s *Store) GroupStatsOf(ctx context.Context, group string) (GroupStats, error) {
	key := fmt.Sprintf("%p|%s", s, group)
	now := s.now()
	groupStatsCache.Lock()
	if e, ok := groupStatsCache.m[key]; ok && now.Sub(e.at) < time.Minute && !now.Before(e.at) {
		groupStatsCache.Unlock()
		return e.v, nil
	}
	groupStatsCache.Unlock()
	v, err := s.groupStats(ctx, group)
	if err != nil {
		return v, err
	}
	groupStatsCache.Lock()
	if len(groupStatsCache.m) > 200 {
		groupStatsCache.m = map[string]groupStatsEntry{}
	}
	groupStatsCache.m[key] = groupStatsEntry{now, v}
	groupStatsCache.Unlock()
	return v, nil
}

// dayStart is the Tehran midnight that starts a panel date.
func dayStart(day string) (int64, bool) {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return 0, false
	}
	return t.Unix() - tehranOffset, true
}

func (s *Store) groupStats(ctx context.Context, group string) (GroupStats, error) {
	members, name, err := s.groupMembers(ctx, group)
	if err != nil {
		return GroupStats{}, err
	}
	now := s.now().Unix()
	today := s.tehranToday()
	month := jMonthOf(now)
	monthFrom, _, err := jMonthRange(month)
	if err != nil {
		return GroupStats{}, err
	}
	// The week starts on Saturday.
	weekFrom := today - int64((time.Unix(today+tehranOffset, 0).UTC().Weekday()+1)%7)*86400
	v := GroupStats{Group: group, Name: name, Month: month, Days: []GroupPoint{}, Weeks: []GroupPoint{}, Months: []GroupPoint{},
		Nodes: []GroupNode{}, Online: []GroupOnline{}, Reps: []GroupRepStat{}}
	for i := 29; i >= 0; i-- {
		u := today - int64(i)*86400
		v.Days = append(v.Days, GroupPoint{Key: noonDay(u), From: u})
	}
	for i := 11; i >= 0; i-- {
		u := weekFrom - int64(i)*7*86400
		v.Weeks = append(v.Weeks, GroupPoint{Key: noonDay(u), From: u})
	}
	for i := 11; i >= 0; i-- {
		m := jMonthShift(month, -i)
		from, _, err := jMonthRange(m)
		if err != nil {
			return v, err
		}
		v.Months = append(v.Months, GroupPoint{Key: m, From: from})
	}
	idx := map[string]int{}
	ids := make([]any, 0, len(members))
	in0 := map[string]bool{}
	for _, r := range members {
		in0[r.ID] = true
	}
	for _, r := range members {
		idx[r.ID] = len(v.Reps)
		ids = append(ids, r.ID)
		g := GroupRepStat{ID: r.ID, Name: r.ID}
		if r.Under != "" && r.Under != r.ID && in0[r.Under] {
			g.Under = r.Under
			v.Totals.Under++
		}
		v.Reps = append(v.Reps, g)
	}
	v.Totals.Reps = len(members)
	if len(members) == 0 {
		return v, nil
	}
	if reps, err := s.Reps(ctx); err == nil {
		for _, r := range reps {
			if i, ok := idx[r.ID]; ok && r.Name != "" {
				v.Reps[i].Name = r.Name
			}
		}
	}
	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	args := func(more ...any) []any { return append(append([]any{}, ids...), more...) }

	// Usage per reseller and day over the twelve months, bucketed into days,
	// weeks and months, for the group and for each reseller; and the same
	// stretch of the week and month before, to compare with.
	first := v.Months[0].From
	if v.Weeks[0].From < first {
		first = v.Weeks[0].From
	}
	for i := range v.Reps {
		v.Reps[i].Days, v.Reps[i].Weeks, v.Reps[i].Months = make([]int64, 30), make([]int64, 12), make([]int64, 12)
	}
	lastWeek, lastMonth := weekFrom-7*86400, v.Months[10].From
	rows, err := s.ro.QueryContext(ctx, `SELECT seller, day, SUM(bytes) FROM seller_usage_daily WHERE seller IN `+in+` AND day>=? GROUP BY seller, day`, args(noonDay(first))...)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var seller, day string
		var b int64
		if rows.Scan(&seller, &day, &b) != nil {
			continue
		}
		u, ok := dayStart(day)
		ri, mine := idx[seller]
		if !ok || !mine || u > today {
			continue
		}
		g := &v.Reps[ri]
		if i := 29 - int((today-u)/86400); i >= 0 && i < 30 {
			v.Days[i].Bytes += b
			g.Days[i] += b
		}
		if u >= v.Weeks[0].From {
			i := 11 - int((weekFrom-u+7*86400-1)/(7*86400))
			v.Weeks[i].Bytes += b
			g.Weeks[i] += b
		}
		for i := 11; i >= 0; i-- {
			if u >= v.Months[i].From {
				v.Months[i].Bytes += b
				g.Months[i] += b
				break
			}
		}
		if u == today-86400 {
			v.Totals.Yesterday += b
		}
		// Whole days only: today is not over, so the comparison stops at
		// yesterday on both sides.
		if u >= lastWeek && u < today-7*86400 {
			v.Totals.PrevWeek += b
		}
		if u >= weekFrom && u < today {
			v.Totals.WeekDone += b
		}
		if u >= lastMonth && u < monthFrom && u-lastMonth < today-monthFrom {
			v.Totals.PrevMonth += b
		}
		if u >= monthFrom && u < today {
			v.Totals.MonthDone += b
		}
	}
	rows.Close()
	v.Totals.Today, v.Totals.Week, v.Totals.Month = v.Days[29].Bytes, v.Weeks[11].Bytes, v.Months[11].Bytes
	for i := range v.Reps {
		g := &v.Reps[i]
		g.Today, g.Week, g.Month = g.Days[29], g.Weeks[11], g.Months[11]
	}

	// The servers, the last 30 days.
	names := map[string]string{}
	if list, err := s.Nodes(ctx); err == nil {
		for _, n := range list {
			names[n.ID] = n.Name
		}
	}
	rows, err = s.ro.QueryContext(ctx, `SELECT node_id, SUM(bytes) FROM seller_usage_daily WHERE seller IN `+in+` AND day>=? GROUP BY node_id`, args(noonDay(v.Days[0].From))...)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var n GroupNode
		if rows.Scan(&n.ID, &n.Bytes) == nil && n.Bytes > 0 {
			n.Name = names[n.ID]
			if n.Name == "" {
				n.Name = n.ID
			}
			v.Nodes = append(v.Nodes, n)
		}
	}
	rows.Close()
	sort.Slice(v.Nodes, func(i, j int) bool { return v.Nodes[i].Bytes > v.Nodes[j].Bytes })

	// The clients.
	clients, err := s.Clients(ctx)
	if err != nil {
		return v, err
	}
	repOf := map[string]int{}
	for _, c := range clients {
		i, ok := idx[c.RepID]
		if !ok {
			continue
		}
		repOf[c.Email] = i
		g := &v.Reps[i]
		g.Clients++
		if c.Enabled && !clientEnded(c, now) {
			g.Active++
			if expiringSoon(c, now) {
				g.Expiring++
			}
		}
		if c.Online {
			g.Online++
		}
	}
	for _, g := range v.Reps {
		v.Totals.Clients += g.Clients
		v.Totals.Active += g.Active
		v.Totals.Online += g.Online
		v.Totals.Expiring += g.Expiring
	}
	if rows, err := s.ro.QueryContext(ctx, `SELECT DISTINCT email FROM usage_daily WHERE day=? AND up+down>0`, noonDay(today)); err == nil {
		for rows.Next() {
			var e string
			if rows.Scan(&e) == nil {
				if _, ok := repOf[e]; ok {
					v.Totals.ActiveToday++
				}
			}
		}
		rows.Close()
	}
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients WHERE rep_id IN `+in+` AND created_unix>=?`, args(monthFrom)...).Scan(&v.Totals.NewMonth)
	if err := s.groupGrowth(ctx, &v, idx, in, args); err != nil {
		return v, err
	}

	// Online per hour: every sampled hour, zero where nobody was online.
	since := now/3600*3600 - 30*86400
	type hr struct {
		total, peak int64
	}
	got := map[int64]hr{}
	rows, err = s.ro.QueryContext(ctx, `SELECT hour, SUM(total), SUM(peak) FROM rep_online_hourly WHERE rep IN `+in+` AND hour>=? GROUP BY hour`, args(since)...)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var h int64
		var x hr
		if rows.Scan(&h, &x.total, &x.peak) == nil {
			got[h] = x
		}
	}
	rows.Close()
	rows, err = s.ro.QueryContext(ctx, `SELECT hour, n FROM online_samples WHERE hour>=? ORDER BY hour`, since)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var h, n int64
		if rows.Scan(&h, &n) != nil || n <= 0 {
			continue
		}
		x := got[h]
		v.Online = append(v.Online, GroupOnline{Hour: h, Avg: float64(x.total) / float64(n), Peak: int(x.peak)})
	}
	rows.Close()

	sort.SliceStable(v.Reps, func(i, j int) bool { return v.Reps[i].Month > v.Reps[j].Month })
	return v, nil
}

func (s *Store) groupStatsRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	// One group's statistics: ?group=special|bot|other|cat:<id>|rep:<id>.
	mux.HandleFunc("GET /api/v2/admin/rep-groups/stats", guard(func(w http.ResponseWriter, r *http.Request) {
		g := strings.TrimSpace(r.URL.Query().Get("group"))
		if g == "" {
			g = "special"
		}
		// Read at most once a minute; the page's live figures are added on
		// top of the same read (livestats.go).
		b, err := s.groupBase(r.Context(), g)
		if err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, b.v, nil)
	}))
	s.liveRoutes(mux, guard)
}
