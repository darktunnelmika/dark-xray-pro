package hubcore

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Live statistics for the resellers' statistics page: every two seconds it
// asks for today's usage, the week's, the month's and who is online, for the
// group and for each reseller in it. None of that reads the usage tables:
// the usage the nodes report is added up in memory as it is stored
// (liveAddUsage, from usageinbox.go), on top of the group's full statistics
// read at most once a minute (groupBase). Who is online is read at most
// every few seconds for all resellers at once.

const (
	liveBaseAge   = time.Minute     // how old a group's full statistics may be
	liveSnapAge   = 2 * time.Second // one answer serves every open page
	liveOnlineAge = 4 * time.Second
)

type liveAdd struct {
	email string
	n     int64
}

type liveStats struct {
	mu  sync.Mutex
	day string           // the panel day the sums are for
	by  map[string]int64 // bytes stored today since the hub started, by client

	bases map[string]*liveBase
	snaps map[string]liveSnapEntry

	onlineAt time.Time
	online   map[string]int // reseller -> its clients online now

	repsGen int64
	repOf   map[string]string // client -> reseller, for repsGen
}

type liveBase struct {
	at  time.Time
	day string
	v   GroupStats
	by  map[string]int64 // liveStats.by when v was read
}

type liveSnapEntry struct {
	at time.Time
	v  LiveStats
}

// LiveStats is what the statistics page shows live.
type LiveStats struct {
	At     int64              `json:"at"`
	Today  int64              `json:"today"`
	Week   int64              `json:"week"`
	Month  int64              `json:"month"`
	Online int                `json:"online"`
	Reps   map[string]LiveRep `json:"reps"`
}

// LiveRep is one reseller's live figures.
type LiveRep struct {
	Today  int64 `json:"t"`
	Online int   `json:"o"`
}

// liveAddUsage counts stored usage (day: the panel day it was stored for).
func (s *Store) liveAddUsage(day string, adds []liveAdd) {
	if len(adds) == 0 {
		return
	}
	l := &s.live
	l.mu.Lock()
	defer l.mu.Unlock()
	if day != l.day {
		if day < l.day {
			return // a late batch of yesterday: today's sums are not its
		}
		l.day, l.by = day, map[string]int64{}
	}
	if l.by == nil {
		l.by = map[string]int64{}
	}
	for _, a := range adds {
		l.by[a.email] += a.n
	}
}

// liveCopy is today's sums so far.
func (s *Store) liveCopy(today string) map[string]int64 {
	l := &s.live
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int64, len(l.by))
	if l.day == today {
		for k, v := range l.by {
			out[k] = v
		}
	}
	return out
}

// groupBase is a group's full statistics, read at most once a minute, and
// what was counted in memory by then. The page's own refresh reads it too.
func (s *Store) groupBase(ctx context.Context, group string) (*liveBase, error) {
	now := s.now()
	today := panelDay(now)
	l := &s.live
	l.mu.Lock()
	b := l.bases[group]
	l.mu.Unlock()
	if b != nil && b.day == today && !now.Before(b.at) && now.Sub(b.at) < liveBaseAge {
		return b, nil
	}
	v, err := s.GroupStatsOf(ctx, group)
	if err != nil {
		return nil, err
	}
	// Taken after the read: usage stored while it ran is left out rather
	// than counted twice.
	b = &liveBase{at: now, day: today, v: v, by: s.liveCopy(today)}
	l.mu.Lock()
	if l.bases == nil || len(l.bases) > 64 {
		l.bases = map[string]*liveBase{}
	}
	l.bases[group] = b
	l.mu.Unlock()
	return b, nil
}

// liveOnline is every reseller's clients online now.
func (s *Store) liveOnline(ctx context.Context) map[string]int {
	now := s.now()
	l := &s.live
	l.mu.Lock()
	if l.online != nil && !now.Before(l.onlineAt) && now.Sub(l.onlineAt) < liveOnlineAge {
		m := l.online
		l.mu.Unlock()
		return m
	}
	l.mu.Unlock()
	m := map[string]int{}
	rows, err := s.ro.QueryContext(ctx, `SELECT c.rep_id, COUNT(DISTINCT o.email) FROM online o JOIN clients c ON c.email=o.email
WHERE o.seen_unix>=? AND c.rep_id<>'' AND substr(c.rep_id,1,1)<>'~' GROUP BY c.rep_id`, now.Unix()-OnlineWindow)
	if err != nil {
		return m
	}
	for rows.Next() {
		var rep string
		var n int
		if rows.Scan(&rep, &n) == nil {
			m[rep] = n
		}
	}
	rows.Close()
	l.mu.Lock()
	l.online, l.onlineAt = m, now
	l.mu.Unlock()
	return m
}

// liveRepOf maps clients to their resellers, read again when the clients change.
func (s *Store) liveRepOf(ctx context.Context) map[string]string {
	gen := s.configGen(ctx)
	l := &s.live
	l.mu.Lock()
	if l.repOf != nil && gen >= 0 && gen == l.repsGen {
		m := l.repOf
		l.mu.Unlock()
		return m
	}
	l.mu.Unlock()
	m := map[string]string{}
	rows, err := s.ro.QueryContext(ctx, `SELECT email, rep_id FROM clients WHERE rep_id<>'' AND substr(rep_id,1,1)<>'~'`)
	if err != nil {
		return m
	}
	for rows.Next() {
		var e, r string
		if rows.Scan(&e, &r) == nil {
			m[e] = r
		}
	}
	rows.Close()
	l.mu.Lock()
	l.repOf, l.repsGen = m, gen
	l.mu.Unlock()
	return m
}

// GroupLive is a group's live figures.
func (s *Store) GroupLive(ctx context.Context, group string) (LiveStats, error) {
	now := s.now()
	l := &s.live
	l.mu.Lock()
	if e, ok := l.snaps[group]; ok && !now.Before(e.at) && now.Sub(e.at) < liveSnapAge {
		l.mu.Unlock()
		return e.v, nil
	}
	l.mu.Unlock()
	b, err := s.groupBase(ctx, group)
	if err != nil {
		return LiveStats{}, err
	}
	in := make(map[string]bool, len(b.v.Reps))
	for _, r := range b.v.Reps {
		in[r.ID] = true
	}
	add := map[string]int64{}
	if cur := s.liveCopy(b.day); len(cur) > 0 {
		repOf := s.liveRepOf(ctx)
		for e, n := range cur {
			if d := n - b.by[e]; d > 0 {
				if r := repOf[e]; in[r] {
					add[r] += d
				}
			}
		}
	}
	online := s.liveOnline(ctx)
	t := b.v.Totals
	out := LiveStats{At: now.Unix(), Today: t.Today, Week: t.Week, Month: t.Month, Reps: make(map[string]LiveRep, len(b.v.Reps))}
	for _, r := range b.v.Reps {
		d := add[r.ID]
		out.Today += d
		out.Week += d
		out.Month += d
		out.Online += online[r.ID]
		out.Reps[r.ID] = LiveRep{Today: r.Today + d, Online: online[r.ID]}
	}
	l.mu.Lock()
	if l.snaps == nil || len(l.snaps) > 64 {
		l.snaps = map[string]liveSnapEntry{}
	}
	l.snaps[group] = liveSnapEntry{at: now, v: out}
	l.mu.Unlock()
	return out, nil
}

func (s *Store) liveRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v2/admin/rep-groups/live", guard(func(w http.ResponseWriter, r *http.Request) {
		g := strings.TrimSpace(r.URL.Query().Get("group"))
		if g == "" {
			g = "special"
		}
		v, err := s.GroupLive(r.Context(), g)
		reply(w, v, err)
	}))
}
