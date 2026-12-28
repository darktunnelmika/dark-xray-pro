package hubcore

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/sub"
)

// What every node poll, render and subscription read again and again,
// read once and shared while it cannot have changed (config_gen, see
// configgen.go) or for a few seconds. With 13 nodes polling every
// PollSeconds and ~20k clients, the same queries per node kept a core busy.

type hotCache struct {
	mu sync.Mutex
	// clients of every routed inbound (clientsByInbound), and each inbound's
	// client names as client_inbounds has them (the nodes' limits)
	tagsGen   int64
	tagsAt    time.Time
	byTag     map[string][]Client
	namesBy   map[string][]string
	nodeNames map[string]map[string]bool // node -> its clients, for tagsGen
	// an inbound's subscription addresses (routeEndpoints)
	eps map[string]epsEntry
	// node health for ranking addresses (nodeScores)
	scoresAt time.Time
	scores   map[string]int
}

type epsEntry struct {
	gen int64
	at  time.Time
	eps []sub.Endpoint
}

// hotMaxAge bounds anything kept by config_gen, as renders are.
const hotMaxAge = renderMaxAge

// scoresMaxAge: node health moves with every poll; a few seconds is enough.
const scoresMaxAge = 5 * time.Second

func (s *Store) configGen(ctx context.Context) int64 {
	gen := int64(-1)
	if err := s.ro.QueryRowContext(ctx, `SELECT n FROM config_gen WHERE id=1`).Scan(&gen); err != nil {
		return -1
	}
	return gen
}

// clientTags returns every routed inbound's clients (one per name ignoring
// letter case, oldest first, sorted by name) and its client names as stored.
// Callers must not change what they get.
func (s *Store) clientTags(ctx context.Context) (map[string][]Client, map[string][]string, int64, error) {
	gen := s.configGen(ctx)
	now := s.now()
	h := &s.hot
	h.mu.Lock()
	if gen >= 0 && h.byTag != nil && h.tagsGen == gen && !now.Before(h.tagsAt) && now.Sub(h.tagsAt) < hotMaxAge {
		by, names := h.byTag, h.namesBy
		h.mu.Unlock()
		return by, names, gen, nil
	}
	h.mu.Unlock()
	// The oldest client of a name comes first, so it is the one kept below.
	rows, err := s.ro.QueryContext(ctx, `SELECT ci.tag,c.email,c.uuid,c.secret FROM client_inbounds ci
JOIN clients c ON c.email=ci.email WHERE ci.tag IN (SELECT tag FROM inbound_routes)
ORDER BY ci.tag, c.created_unix, c.rowid`)
	if err != nil {
		return nil, nil, gen, err
	}
	defer rows.Close()
	by := map[string][]Client{}
	names := map[string][]string{}
	seen := map[string]bool{}
	for rows.Next() {
		var tag string
		var c Client
		if err := rows.Scan(&tag, &c.Email, &c.UUID, &c.Secret); err != nil {
			return nil, nil, gen, err
		}
		names[tag] = append(names[tag], c.Email)
		// Xray refuses a whole config that holds one name twice in other
		// letter case ("Ali" and "ali"), which would stop every change on
		// the node. Older panels allowed such pairs; the newer one is left
		// out here and CaseClashes reports it so it can be renamed.
		k := tag + "\x00" + strings.ToLower(c.Email)
		if seen[k] {
			continue
		}
		seen[k] = true
		by[tag] = append(by[tag], c)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, gen, err
	}
	// The config keeps its usual order, so its hash only changes with its content.
	for tag := range by {
		list := by[tag]
		sort.Slice(list, func(i, j int) bool { return list[i].Email < list[j].Email })
	}
	h.mu.Lock()
	if h.byTag == nil || !now.Before(h.tagsAt) {
		h.tagsGen, h.tagsAt, h.byTag, h.namesBy, h.nodeNames = gen, now, by, names, nil
	}
	h.mu.Unlock()
	return by, names, gen, nil
}

// nodeTags lists the inbounds routed to a node.
func (s *Store) nodeTags(ctx context.Context, nodeID string) ([]string, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT DISTINCT tag FROM inbound_routes WHERE node_id=? ORDER BY tag`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// clientsByInbound is a node's inbounds and their clients for its config.
func (s *Store) clientsByInbound(ctx context.Context, nodeID string) (map[string][]Client, error) {
	tags, err := s.nodeTags(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	by, _, _, err := s.clientTags(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]Client{}
	for _, t := range tags {
		if l := by[t]; len(l) > 0 {
			out[t] = append([]Client(nil), l...)
		}
	}
	return out, nil
}

// nodeClientNames is the set of client names a node serves.
func (s *Store) nodeClientNames(ctx context.Context, nodeID string) (map[string]bool, error) {
	tags, err := s.nodeTags(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	_, names, gen, err := s.clientTags(ctx)
	if err != nil {
		return nil, err
	}
	h := &s.hot
	key := nodeID + "\x00" + strings.Join(tags, "\x1f")
	h.mu.Lock()
	if h.tagsGen == gen && h.nodeNames != nil {
		if set, ok := h.nodeNames[key]; ok {
			h.mu.Unlock()
			return set, nil
		}
	}
	h.mu.Unlock()
	set := map[string]bool{}
	for _, t := range tags {
		for _, e := range names[t] {
			set[e] = true
		}
	}
	h.mu.Lock()
	if h.tagsGen == gen {
		if h.nodeNames == nil {
			h.nodeNames = map[string]map[string]bool{}
		}
		h.nodeNames[key] = set
	}
	h.mu.Unlock()
	return set, nil
}

// routeEndpoints turns an inbound's enabled hosts (all nodes) into
// subscription endpoints, kept while the config is unchanged. Callers get
// their own copy.
func (s *Store) routeEndpoints(ctx context.Context, tag string) ([]sub.Endpoint, error) {
	gen := s.configGen(ctx)
	now := s.now()
	h := &s.hot
	h.mu.Lock()
	if e, ok := h.eps[tag]; ok && gen >= 0 && e.gen == gen && !now.Before(e.at) && now.Sub(e.at) < hotMaxAge {
		h.mu.Unlock()
		return append([]sub.Endpoint(nil), e.eps...), nil
	}
	h.mu.Unlock()
	eps, err := s.readRouteEndpoints(ctx, tag)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.eps == nil {
		h.eps = map[string]epsEntry{}
	}
	h.eps[tag] = epsEntry{gen: gen, at: now, eps: eps}
	h.mu.Unlock()
	return append([]sub.Endpoint(nil), eps...), nil
}

// nodeScores rates every node for ranking addresses, kept a few seconds.
func (s *Store) nodeScores(ctx context.Context) map[string]int {
	now := s.now()
	h := &s.hot
	h.mu.Lock()
	if h.scores != nil && !now.Before(h.scoresAt) && now.Sub(h.scoresAt) < scoresMaxAge {
		m := h.scores
		h.mu.Unlock()
		return m
	}
	h.mu.Unlock()
	out := map[string]int{}
	nodes, err := s.Nodes(ctx)
	if err != nil {
		return out
	}
	for _, n := range nodes {
		out[n.ID] = nodeScore(n, now)
	}
	h.mu.Lock()
	h.scores, h.scoresAt = out, now
	h.mu.Unlock()
	return out
}

// panelCache keeps the owner dashboard's heavy answers a while: every open
// panel asks for them on a timer, and they are the same for everyone who
// may see them. One answer is worked out at a time: a second request for
// the same thing waits for the first and takes its answer (two open panels,
// or a timer that fires while the last answer is still being read, used to
// pay for it twice).
type panelCache struct {
	mu     sync.Mutex
	m      map[string]panelEntry
	flight map[string]chan struct{} // key -> closed when the read in progress ends
	reads  atomic.Int64             // answers worked out (tests)
}

type panelEntry struct {
	at time.Time
	v  any
}

// overviewAge is how long the dashboard keeps its summary. It reads every
// client (who is active, who is online) and an open dashboard asks every
// five seconds.
const overviewAge = 20 * time.Second

// cachedPanel keeps an answer for maxAge, and no longer than the config
// stays as it is: anything that changes a config (clients, inbounds, nodes)
// is seen at once.
func (s *Store) cachedPanel(ctx context.Context, key string, maxAge time.Duration, read func(context.Context) (any, error)) (any, error) {
	return s.cachedValue(ctx, key+"@"+strconv.FormatInt(s.configGen(ctx), 10), maxAge, read)
}

// cachedSlow keeps an answer for maxAge whatever changes meanwhile: for
// figures a new client does not make wrong, and that cost too much to work
// out again each time one is made (days of traffic read from every usage
// row).
func (s *Store) cachedSlow(ctx context.Context, key string, maxAge time.Duration, read func(context.Context) (any, error)) (any, error) {
	return s.cachedValue(ctx, key, maxAge, read)
}

func (s *Store) cachedValue(ctx context.Context, key string, maxAge time.Duration, read func(context.Context) (any, error)) (any, error) {
	c := &s.panelC
	for waited := false; ; waited = true {
		now := s.now()
		c.mu.Lock()
		if e, ok := c.m[key]; ok && !now.Before(e.at) && now.Sub(e.at) < maxAge {
			c.mu.Unlock()
			return e.v, nil
		}
		f := c.flight[key]
		if f != nil && !waited {
			// Someone is working this out: wait, then look again. (Once: if
			// their read failed, this request reads for itself.)
			c.mu.Unlock()
			select {
			case <-f:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			continue
		}
		var mine chan struct{}
		if f == nil {
			mine = make(chan struct{})
			if c.flight == nil {
				c.flight = map[string]chan struct{}{}
			}
			c.flight[key] = mine
		}
		c.mu.Unlock()
		return func() (any, error) {
			if mine != nil {
				defer func() {
					c.mu.Lock()
					delete(c.flight, key)
					c.mu.Unlock()
					close(mine)
				}()
			}
			v, err := read(ctx)
			if err != nil {
				return nil, err
			}
			c.reads.Add(1)
			c.mu.Lock()
			if c.m == nil || len(c.m) > 64 {
				c.m = map[string]panelEntry{}
			}
			c.m[key] = panelEntry{at: now, v: v}
			c.mu.Unlock()
			return v, nil
		}()
	}
}
