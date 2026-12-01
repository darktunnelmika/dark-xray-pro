package hubcore

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"
)

// The customers' live server status ("🌐 وضعیت سرورها" in the bots, a live
// page in the Mini App). Customers see two states only:
//
//   - stable: the node is up, whatever its load;
//   - upgrading: the node, its Xray or one of its tunnels has been down for a
//     while (statusGrace) — it comes back by itself when they are.
//
// Never load, counts, addresses or ping. Each customer sees the servers of
// their own services (or, before they buy, the servers the store sells),
// and the least loaded stable one is suggested. One snapshot of every node
// is shared by all viewers and rebuilt at most every statusEvery, so a crowd
// watching the page costs the database almost nothing.

const (
	statusEvery  = 5 * time.Second
	statusGrace  = 60 // seconds down before a node shows as upgrading
	statusSetTTL = 60 * time.Second
)

type statusNode struct {
	id, name, flag string
	up             bool
	score          int
}

type statusCache struct {
	mu    sync.Mutex
	at    time.Time
	nodes []statusNode
	sets  map[string]statusSet // "<seller>|<chat>": the servers a customer sees
}

type statusSet struct {
	at    time.Time
	nodes map[string]bool
	mine  []string // the customer's services
}

// StatusServer is one server as a customer sees it.
type StatusServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Flag string `json:"flag"`
	Up   bool   `json:"up"`             // stable; false = upgrading
	Best bool   `json:"best,omitempty"` // the suggestion right now
}

// StatusService is one of the customer's services on the status page.
type StatusService struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
	Online bool   `json:"online"`
	Server string `json:"server,omitempty"` // the server it is on now (StatusServer.ID)
	Today  int64  `json:"today"`            // bytes today
	Left   int64  `json:"left"`             // bytes left, -1 = unlimited
	Until  int64  `json:"until"`            // 0 = no end yet
}

// CustomerStatus is the status page of one customer.
type CustomerStatus struct {
	Servers  []StatusServer  `json:"servers"`
	Services []StatusService `json:"services"`
	At       int64           `json:"at"`
	Every    int             `json:"every"` // seconds between refreshes
}

// reset drops the snapshot and the customers' server lists.
func (c *statusCache) reset() {
	c.mu.Lock()
	c.nodes, c.sets = nil, nil
	c.mu.Unlock()
}

// statusUp tells whether a customer sees the node as stable.
func statusUp(n NodeStatus, now int64) bool {
	if now-n.LastSeen > statusGrace || !n.XrayRunning {
		return false
	}
	if n.Host != nil {
		for _, t := range n.Host.Tunnels { // the owner's hidden tunnels are already left out (Nodes)
			if !t.Up && (t.Since == 0 || now-t.Since >= statusGrace) {
				return false
			}
		}
	}
	return true
}

// statusNodes is the shared snapshot of every node.
func (s *Store) statusNodes(ctx context.Context) []statusNode {
	c := &s.status
	c.mu.Lock()
	defer c.mu.Unlock()
	now := s.now()
	if c.nodes != nil && now.Sub(c.at) < statusEvery && !now.Before(c.at) {
		return c.nodes
	}
	nodes, err := s.Nodes(ctx)
	if err != nil {
		if c.nodes != nil {
			return c.nodes
		}
		return []statusNode{}
	}
	out := make([]statusNode, 0, len(nodes))
	for _, n := range nodes {
		name := n.Name
		if name == "" {
			name = n.ID
		}
		out = append(out, statusNode{id: n.ID, name: name, flag: nodeFlag(n.ID, n.Name), up: statusUp(n, now.Unix()), score: nodeScore(n, now)})
	}
	c.nodes, c.at = out, now
	return out
}

// statusSetFor is which servers a customer sees, and their services: the
// servers their services list (without the ones they hid), or before they
// buy, the servers of the store's plans.
func (s *Store) statusSetFor(ctx context.Context, seller string, chat int64) statusSet {
	key := seller + "|" + strconv.FormatInt(chat, 10)
	now := s.now()
	c := &s.status
	c.mu.Lock()
	if st, ok := c.sets[key]; ok && now.Sub(st.at) < statusSetTTL && !now.Before(st.at) {
		c.mu.Unlock()
		return st
	}
	c.mu.Unlock()

	var mine []string
	if seller != "" {
		mine, _ = s.TgClientsOf(ctx, chat, seller)
	} else {
		mine, _ = s.TgClients(ctx, chat)
	}
	set := map[string]bool{}
	for _, e := range mine {
		list, _ := s.SubNodes(ctx, e)
		for _, n := range list {
			if !n.Hidden {
				set[n.ID] = true
			}
		}
	}
	if len(set) == 0 {
		// Not a customer yet (or nothing to list): what the store sells.
		tags := s.SellerInbounds(ctx, seller)
		if all, err := s.Products(ctx, Principal{User: "status", Role: "owner"}, true); err == nil {
			for _, p := range all {
				if p.Seller == seller {
					for _, t := range p.Inbounds {
						if !slices.Contains(tags, t) {
							tags = append(tags, t)
						}
					}
				}
			}
		}
		for _, t := range tags {
			eps, _ := s.routeEndpoints(ctx, t)
			extra, _ := s.swapEndpoints(ctx, t)
			for _, e := range append(eps, extra...) {
				if e.Node != "" {
					set[e.Node] = true
				}
			}
		}
	}
	st := statusSet{at: now, nodes: set, mine: mine}
	c.mu.Lock()
	if c.sets == nil || len(c.sets) > 20000 {
		c.sets = map[string]statusSet{}
	}
	c.sets[key] = st
	c.mu.Unlock()
	return st
}

// StatusFor is a customer's status page in a store ("" = the main bot).
func (s *Store) StatusFor(ctx context.Context, seller string, chat int64) CustomerStatus {
	set := s.statusSetFor(ctx, seller, chat)
	out := CustomerStatus{Servers: []StatusServer{}, Services: []StatusService{}, At: s.now().Unix(), Every: int(statusEvery / time.Second)}
	best, bestScore := -1, 0
	for _, n := range s.statusNodes(ctx) {
		if !set.nodes[n.id] {
			continue
		}
		out.Servers = append(out.Servers, StatusServer{ID: n.id, Name: n.name, Flag: n.flag, Up: n.up})
		if n.up && (best < 0 || n.score < bestScore) {
			best, bestScore = len(out.Servers)-1, n.score
		}
	}
	if best >= 0 && len(out.Servers) > 1 {
		out.Servers[best].Best = true
	}
	// Stable first, then by name; the order does not jump with load.
	sort.SliceStable(out.Servers, func(i, j int) bool {
		if out.Servers[i].Up != out.Servers[j].Up {
			return out.Servers[i].Up
		}
		return out.Servers[i].Name < out.Servers[j].Name
	})
	now := s.now().Unix()
	day := s.usageDay()
	for i, e := range set.mine {
		if i >= 10 {
			break
		}
		c, err := s.ClientByEmail(ctx, e)
		if err != nil {
			continue
		}
		sv := StatusService{Name: s.publicName(ctx, c.Email), Online: c.Online, Left: c.Remaining, Until: c.EffectiveUntil,
			Active: c.Enabled && c.Remaining != 0 && (c.EffectiveUntil == 0 || c.EffectiveUntil > now)}
		if c.VolumeBytes < 0 {
			sv.Left = -1
		}
		if c.Online {
			_ = s.ro.QueryRowContext(ctx, `SELECT node_id FROM online WHERE email=? AND seen_unix>=? ORDER BY seen_unix DESC LIMIT 1`, c.Email, now-OnlineWindow).Scan(&sv.Server)
		}
		_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(up+down),0) FROM usage_daily WHERE email=? AND day=?`, c.Email, day).Scan(&sv.Today)
		out.Services = append(out.Services, sv)
	}
	return out
}
