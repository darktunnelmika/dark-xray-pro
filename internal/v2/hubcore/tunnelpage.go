package hubcore

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// The tunnels page: every tunnel the nodes report, grouped by the server at
// its far end (an Iran relay), with what each one carries (the inbound hosts
// whose tunnel address is that server), its traffic, and the last day of its
// ups and downs. The nodes report their tunnels on every sync (wire.Tunnel);
// a change of state is kept in tunnel_events.

const tunnelEventsSchema = `CREATE TABLE IF NOT EXISTS tunnel_events (
  node TEXT NOT NULL,
  name TEXT NOT NULL,
  unix INTEGER NOT NULL,
  up INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS tunnel_events_key ON tunnel_events(node, name, unix);`

const tunnelEventsKeep = 8 * 86400

type tunnelLast struct {
	mu sync.Mutex
	m  map[string]bool // node|name -> up, as last recorded
	// host names of tunnel addresses -> their addresses
	dns   map[string]dnsEntry
	prune time.Time
}

type dnsEntry struct {
	at  time.Time
	ips []string
}

func (s *Store) ensureTunnelEventsSchema() error {
	_, err := s.db.Exec(tunnelEventsSchema)
	return err
}

// recordTunnelsTx keeps a node's tunnels' changes of state (Sync).
func (s *Store) recordTunnelsTx(ctx context.Context, tx *sql.Tx, nodeID string, tunnels []wire.Tunnel, now int64) error {
	l := &s.tunLast
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]bool{}
	}
	for _, t := range tunnels {
		key := nodeID + "|" + t.Name
		was, known := l.m[key]
		if !known {
			var up sql.NullBool
			err := tx.QueryRowContext(ctx, `SELECT up FROM tunnel_events WHERE node=? AND name=? ORDER BY unix DESC LIMIT 1`, nodeID, t.Name).Scan(&up)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			if up.Valid {
				was, known = up.Bool, true
			}
		}
		l.m[key] = t.Up
		if known && was == t.Up {
			continue
		}
		at := now
		if t.Since > 0 && t.Since <= now && known {
			at = t.Since
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tunnel_events(node,name,unix,up) VALUES(?,?,?,?)`, nodeID, t.Name, at, t.Up); err != nil {
			return err
		}
	}
	if time.Since(l.prune) > time.Hour {
		l.prune = time.Now()
		if _, err := tx.ExecContext(ctx, `DELETE FROM tunnel_events WHERE unix<?`, now-tunnelEventsKeep); err != nil {
			return err
		}
	}
	return nil
}

// resolveHost turns a tunnel address into its addresses, kept 5 minutes.
func (s *Store) resolveHost(ctx context.Context, host string) []string {
	if net.ParseIP(host) != nil {
		return []string{host}
	}
	l := &s.tunLast
	l.mu.Lock()
	if e, ok := l.dns[host]; ok && time.Since(e.at) < 5*time.Minute {
		l.mu.Unlock()
		return e.ips
	}
	l.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	ips, _ := net.DefaultResolver.LookupHost(cctx, host)
	cancel()
	l.mu.Lock()
	if l.dns == nil {
		l.dns = map[string]dnsEntry{}
	}
	l.dns[host] = dnsEntry{at: time.Now(), ips: ips}
	l.mu.Unlock()
	return ips
}

// TunnelUse is an inbound host a tunnel carries.
type TunnelUse struct {
	Inbound string `json:"inbound"`
	Remark  string `json:"remark"`
	Address string `json:"address"`
	Port    int    `json:"port"`    // on the far end, where clients connect
	To      int    `json:"to"`      // the node's port it reaches
	Enabled bool   `json:"enabled"` // in subscriptions
}

// TunnelView is one tunnel on the page.
type TunnelView struct {
	Node       string `json:"node"`
	NodeName   string `json:"node_name"`
	NodeOnline bool   `json:"node_online"`
	wire.Tunnel
	Uses     []TunnelUse `json:"uses"`
	Today    int64       `json:"today"` // bytes through the inbounds it carries
	Total    int64       `json:"total"`
	Flaps24  int         `json:"flaps24"`  // times it went down in the last day
	Timeline []int8      `json:"timeline"` // the last 24 hours in 48 halves: 1 up, 0 down, -1 unknown, 2 both
}

// TunnelGroup is the tunnels whose far end is one server.
type TunnelGroup struct {
	Peer    string       `json:"peer"`
	Names   []string     `json:"names"` // host names clients use for it
	Tunnels []TunnelView `json:"tunnels"`
}

// TunnelsPage is every tunnel, by far end.
func (s *Store) TunnelsPage(ctx context.Context) ([]TunnelGroup, error) {
	nodes, err := s.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	// What each node's routes carry over a tunnel: by node, the tunnel
	// hosts with their addresses resolved, and each route's tunnel traffic.
	type carried struct {
		use          TunnelUse
		ips          []string
		today, total int64
	}
	byNode := map[string][]carried{}
	rows, err := s.ro.QueryContext(ctx, `SELECT tag, COALESCE(json_extract(template,'$.protocol'),'') FROM inbounds WHERE enabled=1 ORDER BY tag`)
	if err != nil {
		return nil, err
	}
	var tags []string
	udpIn := map[string]bool{} // inbounds that run over UDP: only a UDP tunnel carries them
	for rows.Next() {
		var t, proto string
		if rows.Scan(&t, &proto) == nil {
			tags = append(tags, t)
			switch proto {
			case "wireguard", "amneziawg", "hysteria", "hysteria2", "tuic":
				udpIn[t] = true
			}
		}
	}
	rows.Close()
	for _, tag := range tags {
		routes, err := s.Routes(ctx, tag)
		if err != nil {
			return nil, err
		}
		for _, r := range routes {
			first := true
			for _, h := range r.Hosts {
				if h.Path != "tunnel" || h.Address == "" {
					continue
				}
				c := carried{use: TunnelUse{Inbound: tag, Remark: h.Remark, Address: h.Address, Port: h.Port, To: r.TunnelPort, Enabled: h.Enabled},
					ips: s.resolveHost(ctx, h.Address)}
				if first { // a route's traffic once, with its first tunnel host
					c.today, c.total = r.TunnelToday, r.TunnelTotal
					first = false
				}
				byNode[r.NodeID] = append(byNode[r.NodeID], c)
			}
		}
	}
	// The last day of each tunnel's ups and downs.
	from := now.Unix() - 86400
	type ev struct {
		unix int64
		up   bool
	}
	evs := map[string][]ev{}
	before := map[string]int8{} // state just before the day, if known
	erows, err := s.ro.QueryContext(ctx, `SELECT node,name,unix,up FROM tunnel_events WHERE unix>=? ORDER BY unix`, from-tunnelEventsKeep)
	if err != nil {
		return nil, err
	}
	for erows.Next() {
		var node, name string
		var u int64
		var up bool
		if erows.Scan(&node, &name, &u, &up) != nil {
			continue
		}
		k := node + "|" + name
		if u < from {
			before[k] = map[bool]int8{true: 1, false: 0}[up]
			continue
		}
		evs[k] = append(evs[k], ev{u, up})
	}
	erows.Close()

	groups := map[string]*TunnelGroup{}
	for _, n := range nodes {
		if n.Host == nil {
			continue
		}
		online := n.Online(now)
		for _, t := range n.Host.Tunnels {
			v := TunnelView{Node: n.ID, NodeName: n.Name, NodeOnline: online, Tunnel: t, Uses: []TunnelUse{}}
			if !online {
				v.Up = false
			}
			peer := t.Remote
			if peer == "" {
				peer = t.Peer
			}
			seenTag := map[string]bool{}
			udpTun := t.Transport == "udp" || t.Transport == "kcp"
			for _, c := range byNode[n.ID] {
				if t.Transport != "" && udpTun != udpIn[c.use.Inbound] {
					continue
				}
				for _, ip := range c.ips {
					if ip == peer {
						v.Uses = append(v.Uses, c.use)
						if !seenTag[c.use.Inbound] {
							seenTag[c.use.Inbound] = true
							v.Today += c.today
							v.Total += c.total
						}
						break
					}
				}
			}
			// Timeline: 48 half hours, oldest first.
			k := n.ID + "|" + t.Name
			v.Timeline = make([]int8, 48)
			state, ok := before[k]
			if !ok {
				state = -1
			}
			list := evs[k]
			j := 0
			for i := 0; i < 48; i++ {
				end := from + int64(i+1)*1800
				slot := state
				for j < len(list) && list[j].unix < end {
					x := map[bool]int8{true: 1, false: 0}[list[j].up]
					if !list[j].up {
						v.Flaps24++
					}
					if slot != -1 && slot != x {
						slot = 2
					} else if slot == -1 {
						slot = x
					}
					state = x
					j++
				}
				v.Timeline[i] = slot
			}
			if v.Timeline[47] == -1 { // nothing recorded yet: now is known
				v.Timeline[47] = map[bool]int8{true: 1, false: 0}[v.Up]
			}
			g := groups[peer]
			if g == nil {
				g = &TunnelGroup{Peer: peer}
				groups[peer] = g
			}
			for _, u := range v.Uses {
				if net.ParseIP(u.Address) == nil && !contains(g.Names, u.Address) {
					g.Names = append(g.Names, u.Address)
				}
			}
			g.Tunnels = append(g.Tunnels, v)
		}
	}
	out := make([]TunnelGroup, 0, len(groups))
	for _, g := range groups {
		sort.Strings(g.Names)
		sort.Slice(g.Tunnels, func(i, j int) bool {
			a, b := g.Tunnels[i], g.Tunnels[j]
			if (len(a.Uses) > 0) != (len(b.Uses) > 0) {
				return len(a.Uses) > 0
			}
			return a.NodeName+a.Name < b.NodeName+b.Name
		})
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return ipLess(out[i].Peer, out[j].Peer) })
	return out, nil
}

// ipLess sorts addresses numerically when both are IPv4.
func ipLess(a, b string) bool {
	x, y := net.ParseIP(a).To4(), net.ParseIP(b).To4()
	if x != nil && y != nil {
		for i := 0; i < 4; i++ {
			if x[i] != y[i] {
				return x[i] < y[i]
			}
		}
		return false
	}
	return strings.Compare(a, b) < 0
}

func (s *Store) tunnelRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v2/admin/tunnels", guard(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.cachedPanel(r.Context(), "tunnels", 5*time.Second, func(ctx context.Context) (any, error) { return s.TunnelsPage(ctx) })
		reply(w, v, err)
	}))
}
