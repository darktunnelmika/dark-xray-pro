package hubcore

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The owner's control room: how fast the whole panel is moving traffic right
// now, by group (each connected shop, the resellers, the owner's own
// customers), by node, and who is pulling the most.
//
// The nodes report usage every few seconds. As each report is stored
// (rateAdd, from usageinbox.go) its bytes are added to a ring of
// rateBucket-second slots in memory, by node and by client, at the time the
// hub received it. Nothing here reads the usage tables: a speed is the sum
// of rateWindow whole slots over their seconds, so "now" is an average of
// about fifteen seconds and trails the wire by ten to twenty-five. The
// newest whole slot is left out (rateSettle): reports received in its last
// second are still being stored when it ends, and with it the figure read
// 10% under the ledger and swung by a quarter from one look to the next
// (measured on the hub, 30 Dec 2026).
//
// A report covers the time since the node's report before it, so its bytes
// are spread over the slots of that time; the first report of a node after
// the hub starts, and one that covers more than rateStale seconds (a node
// that was cut off and sends what it kept), are not speed and are left out.

const (
	rateBucket = 5  // seconds a slot holds
	rateKeep   = 96 // slots kept: eight minutes
	rateWindow = 3  // whole slots "now" is averaged over
	rateSettle = 1  // newest whole slots left out: their reports are still being stored
	rateEmails = 6  // newest slots that keep sums by client
	rateStale  = 30 // seconds: a report covering more is not live
	rateHist   = 60 // points of the chart: five minutes

	roomSnapAge = 2 * time.Second  // one answer serves every open page
	roomBaseAge = 5 * time.Second  // counts, who is online, today's bytes
	roomOwnAge  = 20 * time.Second // which seller a client is whose
	rateWarm    = 45 * time.Second // after a start: no peak is taken from a ring still filling
)

type rateSlot struct {
	n     int64 // unix / rateBucket
	total int64
	node  map[string]int64
	email map[string]int64 // nil once the slot is older than rateEmails
}

type rateSeen struct {
	seq  uint64
	ts   int64
	span int64 // slots its report is spread over; 0 = not counted
}

type liveRate struct {
	mu     sync.Mutex
	slots  [rateKeep]rateSlot
	newest int64
	seen   map[string]rateSeen // node -> its last report
	start  time.Time

	ownGen int64
	ownAt  time.Time
	own    map[string]string // client -> rep_id

	peakDay   string
	peak      int64
	peakSaved int64
	peakAt    time.Time

	snapAt time.Time
	snap   *RoomLive
}

func (r *liveRate) slot(n int64, emails bool) *rateSlot {
	if n < 0 || n <= r.newest-rateKeep {
		return nil
	}
	sl := &r.slots[n%rateKeep]
	if sl.n != n || sl.node == nil {
		*sl = rateSlot{n: n, node: map[string]int64{}}
	}
	if emails && sl.email == nil {
		sl.email = map[string]int64{}
	}
	return sl
}

// rateAdd counts a stored report (a part of one: a large report is stored in
// parts with the same seq) toward the live speed.
func (s *Store) rateAdd(nodeID string, seq uint64, ts int64, adds []liveAdd) {
	if len(adds) == 0 || ts <= 0 {
		return
	}
	r := &s.rate
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.start.IsZero() {
		r.start = s.now()
	}
	if r.seen == nil {
		r.seen = map[string]rateSeen{}
	}
	last, ok := r.seen[nodeID]
	if !ok || last.seq != seq {
		var span int64
		switch {
		case !ok || ts < last.ts || ts-last.ts > rateStale:
		case ts == last.ts:
			span = 1
		default:
			span = (ts - last.ts + rateBucket - 1) / rateBucket
		}
		last = rateSeen{seq: seq, ts: ts, span: span}
		r.seen[nodeID] = last
	}
	if last.span == 0 {
		return
	}
	n := ts / rateBucket
	if n > r.newest {
		// Slots that have just grown too old for sums by client drop them.
		from := max(r.newest, n-rateKeep) - rateEmails + 1
		for k := max(from, 0); k <= n-rateEmails; k++ {
			if sl := &r.slots[k%rateKeep]; sl.n == k {
				sl.email = nil
			}
		}
		r.newest = n
	}
	for i := int64(0); i < last.span; i++ {
		keep := n-i > r.newest-rateEmails
		sl := r.slot(n-i, keep)
		if sl == nil {
			continue
		}
		for _, a := range adds {
			v := a.n / last.span
			if i == 0 {
				v += a.n % last.span
			}
			sl.total += v
			sl.node[nodeID] += v
			if keep {
				sl.email[a.email] += v
			}
		}
	}
}

// RoomLive is what the control room shows. Speeds are bytes a second.
type RoomLive struct {
	At       int64       `json:"at"`
	BPS      int64       `json:"bps"`
	Hist     []int64     `json:"hist"` // oldest first, one point per Step seconds
	Step     int         `json:"step"`
	Window   int         `json:"window"` // seconds "now" is averaged over
	Warm     bool        `json:"warm"`   // false while the ring is still filling after a start
	Peak     int64       `json:"peak"`   // the day's highest speed seen
	Today    int64       `json:"today"`  // bytes today (the panel's day)
	Online   int         `json:"online"`
	Users    int         `json:"users"`
	Groups   []RoomGroup `json:"groups"`
	Nodes    []RoomNode  `json:"nodes"`
	TopReps  []RoomTop   `json:"top_reps"`
	TopUsers []RoomTop   `json:"top_users"`
}

// RoomGroup is a connected shop ("~id", statistics only), the resellers
// ("reps") or the owner's own customers ("own").
type RoomGroup struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	BPS       int64  `json:"bps"`
	Today     int64  `json:"today"`
	Users     int    `json:"users"`
	Online    int    `json:"online"`
	Panels    int    `json:"panels,omitempty"`
	StatsOnly bool   `json:"stats_only,omitempty"`
}

type RoomNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	BPS  int64  `json:"bps"`
	Down bool   `json:"down,omitempty"` // not heard from for a minute
}

// RoomTop is a reseller or a client among the fastest right now.
type RoomTop struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`  // a reseller's name
	Owner string `json:"owner,omitempty"` // a client's reseller ("" = the owner's own)
	Users int    `json:"users,omitempty"`
	BPS   int64  `json:"bps"`
}

type roomBase struct {
	users   map[string]int   // rep_id -> clients
	online  map[string]int   // rep_id -> clients online
	today   map[string]int64 // seller -> bytes today
	repName map[string]string
	shops   map[string]string // tenant id -> name
	nodes   []RoomNode
	seen    map[string]int64 // node -> last seen
}

// roomBase reads the slow-moving half: a few small grouped reads, shared for
// roomBaseAge by everyone looking.
func (s *Store) roomBase(ctx context.Context) (*roomBase, error) {
	v, err := s.cachedSlow(ctx, "room/base", roomBaseAge, func(ctx context.Context) (any, error) {
		now := s.now()
		b := &roomBase{users: map[string]int{}, online: map[string]int{}, today: map[string]int64{},
			repName: map[string]string{}, shops: map[string]string{}, seen: map[string]int64{}}
		pairs := func(q string, each func(k string, n int64, name string), args ...any) error {
			rows, err := s.ro.QueryContext(ctx, q, args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var k, name string
				var n int64
				if err := rows.Scan(&k, &n, &name); err != nil {
					return err
				}
				each(k, n, name)
			}
			return rows.Err()
		}
		if err := pairs(`SELECT rep_id, COUNT(*), '' FROM clients GROUP BY rep_id`, func(k string, n int64, _ string) { b.users[k] = int(n) }); err != nil {
			return nil, err
		}
		if err := pairs(`SELECT c.rep_id, COUNT(DISTINCT o.email), '' FROM online o JOIN clients c ON c.email=o.email WHERE o.seen_unix>=? GROUP BY c.rep_id`,
			func(k string, n int64, _ string) { b.online[k] = int(n) }, now.Unix()-OnlineWindow); err != nil {
			return nil, err
		}
		if err := pairs(`SELECT seller, SUM(bytes), '' FROM seller_usage_daily WHERE day=? GROUP BY seller`,
			func(k string, n int64, _ string) { b.today[k] = n }, panelDay(now)); err != nil {
			return nil, err
		}
		if err := pairs(`SELECT id, 0, name FROM reps`, func(k string, _ int64, name string) { b.repName[k] = name }); err != nil {
			return nil, err
		}
		if err := pairs(`SELECT id, 0, name FROM tenants`, func(k string, _ int64, name string) { b.shops[k] = name }); err != nil {
			return nil, err
		}
		if err := pairs(`SELECT id, last_seen_unix, name FROM nodes ORDER BY id`, func(k string, n int64, name string) {
			b.nodes = append(b.nodes, RoomNode{ID: k, Name: name})
			b.seen[k] = n
		}); err != nil {
			return nil, err
		}
		return b, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*roomBase), nil
}

// rateOwners maps every client to its rep_id. Read again when the clients
// have changed, and then at most every roomOwnAge: a client made since is
// placed by its name (a shop's start with "<shop>+") or not at all for a few
// seconds, and its bytes still count in the total.
func (s *Store) rateOwners(ctx context.Context) map[string]string {
	gen, now := s.configGen(ctx), s.now()
	r := &s.rate
	r.mu.Lock()
	if r.own != nil && ((gen >= 0 && gen == r.ownGen) || (!now.Before(r.ownAt) && now.Sub(r.ownAt) < roomOwnAge)) {
		m := r.own
		r.mu.Unlock()
		return m
	}
	old := r.own
	r.mu.Unlock()
	m := map[string]string{}
	rows, err := s.ro.QueryContext(ctx, `SELECT email, rep_id FROM clients`)
	if err != nil {
		if old != nil {
			return old
		}
		return m
	}
	for rows.Next() {
		var e, rep string
		if rows.Scan(&e, &rep) == nil {
			m[e] = rep
		}
	}
	rows.Close()
	r.mu.Lock()
	r.own, r.ownGen, r.ownAt = m, gen, now
	r.mu.Unlock()
	return m
}

// RoomLive is the control room's live figures, worked out at most every
// roomSnapAge for everyone looking.
func (s *Store) RoomLive(ctx context.Context) (RoomLive, error) {
	now := s.now()
	r := &s.rate
	r.mu.Lock()
	if r.start.IsZero() {
		r.start = now
	}
	if r.snap != nil && !now.Before(r.snapAt) && now.Sub(r.snapAt) < roomSnapAge {
		v := *r.snap
		r.mu.Unlock()
		return v, nil
	}
	warm := now.Sub(r.start) >= rateWarm
	r.mu.Unlock()

	base, err := s.roomBase(ctx)
	if err != nil {
		return RoomLive{}, err
	}
	own := s.rateOwners(ctx)

	// The ring: the chart's slots, and the window's sums by node and client.
	nowN := now.Unix()/rateBucket - rateSettle
	raw := make([]int64, rateHist+rateWindow-1)
	byNode, byEmail := map[string]int64{}, map[string]int64{}
	var winTotal int64
	r.mu.Lock()
	for i := range raw {
		n := nowN - int64(len(raw)) + int64(i)
		if n < 0 {
			continue
		}
		if sl := &r.slots[n%rateKeep]; sl.n == n {
			raw[i] = sl.total
			if n >= nowN-rateWindow {
				winTotal += sl.total
				for k, v := range sl.node {
					byNode[k] += v
				}
				for k, v := range sl.email {
					byEmail[k] += v
				}
			}
		}
	}
	r.mu.Unlock()

	const winSecs = rateWindow * rateBucket
	out := RoomLive{At: now.Unix(), Step: rateBucket, Window: winSecs, Warm: warm, BPS: winTotal / winSecs, Hist: make([]int64, rateHist)}
	for i := range out.Hist { // each point: the same moving window, so the chart ends on BPS
		var sum int64
		for k := 0; k < rateWindow; k++ {
			sum += raw[i+k]
		}
		out.Hist[i] = sum / winSecs
	}

	// By seller: which rep_id each client of the window is whose.
	bySeller := map[string]int64{}
	type fast struct {
		email, rep string
		n          int64
	}
	var users []fast
	for e, n := range byEmail {
		rep, ok := own[e]
		if !ok {
			i := strings.Index(e, tenantSep)
			if i <= 0 {
				continue
			}
			if _, shop := base.shops[e[:i]]; !shop {
				continue
			}
			rep = tenantRep(e[:i])
		}
		bySeller[rep] += n
		if _, shop := tenantOfRep(rep); !shop {
			users = append(users, fast{e, rep, n})
		}
	}

	// The groups: every connected shop, then the resellers, then the owner's own.
	reps, mine := RoomGroup{Key: "reps"}, RoomGroup{Key: "own"}
	shops := map[string]*RoomGroup{}
	group := func(rep string) *RoomGroup {
		if id, shop := tenantOfRep(rep); shop {
			g := shops[id]
			if g == nil {
				name := base.shops[id]
				if name == "" {
					name = id
				}
				g = &RoomGroup{Key: tenantRep(id), Name: name, StatsOnly: true}
				shops[id] = g
			}
			return g
		}
		if rep == "" {
			return &mine
		}
		return &reps
	}
	for id := range base.shops {
		group(tenantRep(id))
	}
	for rep, n := range base.users {
		g := group(rep)
		g.Users += n
		out.Users += n
		if g == &reps && n > 0 {
			reps.Panels++
		}
	}
	for rep, n := range base.online {
		group(rep).Online += n
		out.Online += n
	}
	for seller, n := range base.today {
		out.Today += n
		if seller != "?" { // traffic of a client that was gone when it arrived
			group(seller).Today += n
		}
	}
	for rep, n := range bySeller {
		group(rep).BPS += n / winSecs
	}
	for _, g := range shops {
		out.Groups = append(out.Groups, *g)
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		if out.Groups[i].Users != out.Groups[j].Users {
			return out.Groups[i].Users > out.Groups[j].Users
		}
		return out.Groups[i].Key < out.Groups[j].Key
	})
	out.Groups = append(out.Groups, reps, mine)

	// The nodes, fastest first.
	out.Nodes = make([]RoomNode, len(base.nodes))
	for i, n := range base.nodes {
		n.BPS = byNode[n.ID] / winSecs
		n.Down = now.Unix()-base.seen[n.ID] > 60
		out.Nodes[i] = n
	}
	sort.SliceStable(out.Nodes, func(i, j int) bool { return out.Nodes[i].BPS > out.Nodes[j].BPS })

	// The fastest resellers and clients (a shop's are its own business).
	const top = 5
	for rep, n := range bySeller {
		if _, shop := tenantOfRep(rep); shop || rep == "" || n < winSecs {
			continue
		}
		out.TopReps = append(out.TopReps, RoomTop{ID: rep, Name: base.repName[rep], Users: base.users[rep], BPS: n / winSecs})
	}
	sort.Slice(out.TopReps, func(i, j int) bool {
		if out.TopReps[i].BPS != out.TopReps[j].BPS {
			return out.TopReps[i].BPS > out.TopReps[j].BPS
		}
		return out.TopReps[i].ID < out.TopReps[j].ID
	})
	if len(out.TopReps) > top {
		out.TopReps = out.TopReps[:top]
	}
	sort.Slice(users, func(i, j int) bool {
		if users[i].n != users[j].n {
			return users[i].n > users[j].n
		}
		return users[i].email < users[j].email
	})
	for _, u := range users {
		if len(out.TopUsers) == top || u.n < winSecs {
			break
		}
		out.TopUsers = append(out.TopUsers, RoomTop{ID: u.email, Owner: u.rep, Name: base.repName[u.rep], BPS: u.n / winSecs})
	}
	if out.TopReps == nil {
		out.TopReps = []RoomTop{}
	}
	if out.TopUsers == nil {
		out.TopUsers = []RoomTop{}
	}

	out.Peak = s.roomPeak(ctx, now, out.BPS, warm)

	r.mu.Lock()
	r.snap, r.snapAt = &out, now
	r.mu.Unlock()
	return out, nil
}

// roomPeak is the day's highest speed so far, kept in a setting (written at
// most once a minute) so that an install does not lose it.
func (s *Store) roomPeak(ctx context.Context, now time.Time, bps int64, warm bool) int64 {
	day := panelDay(now)
	r := &s.rate
	r.mu.Lock()
	fresh := r.peakDay != day
	r.mu.Unlock()
	var kept int64
	if fresh {
		if f := strings.Fields(s.Setting(ctx, "room_peak")); len(f) == 2 && f[0] == day {
			kept, _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	r.mu.Lock()
	if r.peakDay != day {
		r.peakDay, r.peak, r.peakSaved = day, kept, kept
	}
	if warm && bps > r.peak {
		r.peak = bps
	}
	peak := r.peak
	save := peak > r.peakSaved && (r.peakAt.IsZero() || now.Before(r.peakAt) || now.Sub(r.peakAt) >= time.Minute)
	if save {
		r.peakSaved, r.peakAt = peak, now
	}
	r.mu.Unlock()
	if save {
		_ = s.SetSetting(ctx, "room_peak", day+" "+strconv.FormatInt(peak, 10))
	}
	return peak
}

// roomSpeeds is each client's speed in the window (bytes a second), for the
// control room's list of users.
func (s *Store) roomSpeeds() map[string]int64 {
	nowN := s.now().Unix()/rateBucket - rateSettle
	out := map[string]int64{}
	r := &s.rate
	r.mu.Lock()
	for n := nowN - rateWindow; n < nowN; n++ {
		if n < 0 {
			continue
		}
		if sl := &r.slots[n%rateKeep]; sl.n == n {
			for k, v := range sl.email {
				out[k] += v
			}
		}
	}
	r.mu.Unlock()
	for k, v := range out {
		out[k] = v / (rateWindow * rateBucket)
	}
	return out
}
