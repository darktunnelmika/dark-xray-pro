package hubcore

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// A reseller's own domain for its customers' subscription links, served by
// the subscription server (the "edge": an nginx box in front of the HUB).
//
// The reseller points an A record at the edge and enters the domain here
// (pending). The edge's agent (scripts/v2/subedge.sh) polls the list, checks
// the DNS, gets a Let's Encrypt certificate, adds the nginx site, tests it
// and reports back. Only once it reports the domain working is it active and
// do the reseller's links use it; if it later stops working (DNS moved, the
// certificate not renewed) the links go back to the panel's address on their
// own. A link is the same token on any domain, so customers who keep an old
// link are never cut off either way.

const repDomainSchema = `CREATE TABLE IF NOT EXISTS rep_domains (
  rep TEXT PRIMARY KEY,
  domain TEXT NOT NULL UNIQUE COLLATE NOCASE,
  state TEXT NOT NULL DEFAULT 'pending',
  error TEXT NOT NULL DEFAULT '',
  cert_until INTEGER NOT NULL DEFAULT 0,
  requested INTEGER NOT NULL DEFAULT 0,
  checked INTEGER NOT NULL DEFAULT 0
);`

// Edge port: the edge serves subscriptions on the same port as the panel's
// own subscription address.
const edgePort = "2087"

func (s *Store) ensureRepDomainSchema() error {
	_, err := s.db.Exec(repDomainSchema)
	return err
}

// RepDomain is a reseller's own domain and where it stands.
type RepDomain struct {
	Domain    string `json:"domain"`
	State     string `json:"state"` // pending | active | failed | removing
	Error     string `json:"error,omitempty"`
	CertUntil int64  `json:"cert_until,omitempty"`
	Requested int64  `json:"requested,omitempty"`
	Checked   int64  `json:"checked,omitempty"`
	URL       string `json:"url,omitempty"`     // the address links use once active
	EdgeIP    string `json:"edge_ip,omitempty"` // where the A record must point
	Rep       string `json:"rep,omitempty"`     // in the owner's list
}

var repHostRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// cleanDomain accepts sub.shop.com, https://sub.shop.com/ or sub.shop.com:2087.
func repCleanDomain(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if u, err := url.Parse(v); err == nil && u.Host != "" {
		v = u.Host
	}
	v = strings.TrimSuffix(strings.SplitN(v, "/", 2)[0], ".")
	if h, _, err := net.SplitHostPort(v); err == nil {
		v = h
	}
	return v
}

func domainURL(d string) string { return "https://" + d + ":" + edgePort }

// RepDomainOf is a reseller's own domain (State "" when none).
func (s *Store) RepDomainOf(ctx context.Context, rep string) RepDomain {
	var d RepDomain
	err := s.ro.QueryRowContext(ctx, `SELECT domain, state, error, cert_until, requested, checked FROM rep_domains WHERE rep=?`, rep).
		Scan(&d.Domain, &d.State, &d.Error, &d.CertUntil, &d.Requested, &d.Checked)
	if err != nil {
		d = RepDomain{}
	}
	if d.State == "active" {
		d.URL = domainURL(d.Domain)
	}
	d.EdgeIP = s.Setting(ctx, "subedge_ip")
	return d
}

// activeRepDomain is the address of a reseller's working own domain, "" for none.
func (s *Store) activeRepDomain(ctx context.Context, rep string) string {
	var d string
	if s.ro.QueryRowContext(ctx, `SELECT domain FROM rep_domains WHERE rep=? AND state='active'`, rep).Scan(&d) != nil {
		return ""
	}
	return domainURL(d)
}

// SetRepDomain asks for a reseller's own domain ("" takes it away). A new
// or changed domain starts pending; the same domain again is checked again.
func (s *Store) SetRepDomain(ctx context.Context, rep, domain string) (RepDomain, error) {
	if _, err := s.repExists(ctx, rep); err != nil {
		return RepDomain{}, err
	}
	domain = repCleanDomain(domain)
	now := s.now().Unix()
	if domain == "" {
		// The edge removes the site and certificate, then the row goes.
		_, err := s.db.ExecContext(ctx, `UPDATE rep_domains SET state='removing', error='' WHERE rep=?`, rep)
		return s.RepDomainOf(ctx, rep), err
	}
	if len(domain) > 253 || !repHostRE.MatchString(domain) || net.ParseIP(domain) != nil {
		return RepDomain{}, fmt.Errorf("%w: the domain looks like sub.myshop.com", ErrInvalid)
	}
	for _, d := range s.SubDomains(ctx) {
		if u, err := url.Parse(d.URL); err == nil && strings.EqualFold(u.Hostname(), domain) {
			return RepDomain{}, fmt.Errorf("%w: that is one of the panel's own addresses", ErrInvalid)
		}
	}
	var other string
	if s.ro.QueryRowContext(ctx, `SELECT rep FROM rep_domains WHERE domain=? COLLATE NOCASE`, domain).Scan(&other) == nil && other != rep {
		return RepDomain{}, fmt.Errorf("%w: another reseller uses this domain", ErrInvalid)
	}
	cur := s.RepDomainOf(ctx, rep)
	if cur.State == "removing" && !strings.EqualFold(cur.Domain, domain) {
		return RepDomain{}, fmt.Errorf("%w: the previous domain is still being removed; try again in a few minutes", ErrInvalid)
	}
	if strings.EqualFold(cur.Domain, domain) && cur.State == "active" {
		return cur, nil // already working
	}
	if cur.Domain != "" && !strings.EqualFold(cur.Domain, domain) {
		// A different domain: the old one is taken down first. Simplest and
		// safe: refuse until the reseller removes it.
		return RepDomain{}, fmt.Errorf("%w: remove %s first", ErrInvalid, cur.Domain)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO rep_domains(rep, domain, state, error, requested) VALUES(?,?,'pending','',?)
ON CONFLICT(rep) DO UPDATE SET domain=excluded.domain, state='pending', error='', requested=excluded.requested`, rep, domain, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return RepDomain{}, fmt.Errorf("%w: another reseller uses this domain", ErrInvalid)
		}
		return RepDomain{}, err
	}
	return s.RepDomainOf(ctx, rep), nil
}

// repExists reports a reseller's id (ErrNotFound when none).
func (s *Store) repExists(ctx context.Context, rep string) (string, error) {
	var id string
	if err := s.ro.QueryRowContext(ctx, `SELECT id FROM reps WHERE id=?`, rep).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: reseller", ErrNotFound)
		}
		return "", err
	}
	return id, nil
}

// RepDomains lists every reseller's own domain (the owner's view).
func (s *Store) RepDomains(ctx context.Context) ([]RepDomain, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT rep, domain, state, error, cert_until, requested, checked FROM rep_domains ORDER BY rep`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ip := s.Setting(ctx, "subedge_ip")
	out := []RepDomain{}
	for rows.Next() {
		var d RepDomain
		if rows.Scan(&d.Rep, &d.Domain, &d.State, &d.Error, &d.CertUntil, &d.Requested, &d.Checked) == nil {
			if d.State == "active" {
				d.URL = domainURL(d.Domain)
			}
			d.EdgeIP = ip
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

// EdgeDomain is what the edge's agent is told to look after.
type EdgeDomain struct {
	Domain string `json:"domain"`
	State  string `json:"state"`
}

// EdgeDomains are the domains the edge has work on: new ones to set up,
// working ones to keep checking, removed ones to take down. Failed ones wait
// for the reseller to try again.
func (s *Store) EdgeDomains(ctx context.Context) ([]EdgeDomain, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT domain, state FROM rep_domains WHERE state IN ('pending','active','removing') ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeDomain{}
	for rows.Next() {
		var d EdgeDomain
		if rows.Scan(&d.Domain, &d.State) == nil {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

// EdgeReport is the edge's word on one domain.
type EdgeReport struct {
	Domain    string `json:"domain"`
	OK        bool   `json:"ok"`
	Error     string `json:"error"`
	CertUntil int64  `json:"cert_until"`
	Removed   bool   `json:"removed"`
}

// EdgeReportIn records what the edge found: a removed domain's row goes, a
// working one is active, a broken one failed (its links fall back on their
// own, since only an active domain is used).
func (s *Store) EdgeReportIn(ctx context.Context, r EdgeReport) error {
	r.Domain = repCleanDomain(r.Domain)
	now := s.now().Unix()
	if len(r.Error) > 300 {
		r.Error = r.Error[:300]
	}
	if r.Removed {
		_, err := s.db.ExecContext(ctx, `DELETE FROM rep_domains WHERE domain=? COLLATE NOCASE AND state='removing'`, r.Domain)
		return err
	}
	var err error
	if r.OK {
		_, err = s.db.ExecContext(ctx, `UPDATE rep_domains SET state='active', error='', cert_until=?, checked=? WHERE domain=? COLLATE NOCASE AND state IN ('pending','active')`,
			r.CertUntil, now, r.Domain)
	} else {
		if r.Error == "" {
			r.Error = "the subscription server could not serve this domain"
		}
		_, err = s.db.ExecContext(ctx, `UPDATE rep_domains SET state='failed', error=?, checked=? WHERE domain=? COLLATE NOCASE AND state IN ('pending','active')`,
			r.Error, now, r.Domain)
	}
	return err
}

// edgeToken is the edge agent's key (made on first use).
func (s *Store) edgeToken(ctx context.Context) string {
	t := s.Setting(ctx, "subedge_token")
	if t == "" {
		b := make([]byte, 24)
		_, _ = rand.Read(b)
		t = hex.EncodeToString(b)
		_ = s.SetSetting(ctx, "subedge_token", t)
	}
	return t
}

func (s *Store) edgeAuth(r *http.Request) bool {
	want := s.Setting(r.Context(), "subedge_token")
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (s *Store) repDomainRoutes(mux routeMux, guard, repOnly func(http.HandlerFunc) http.HandlerFunc, repOf func(*http.Request) string) {
	type in struct {
		Domain string `json:"domain"`
	}
	// The reseller's own.
	mux.HandleFunc("GET /api/v2/rep/domain", repOnly(func(w http.ResponseWriter, r *http.Request) {
		reply(w, s.RepDomainOf(r.Context(), repOf(r)), nil)
	}))
	mux.HandleFunc("PUT /api/v2/rep/domain", repOnly(func(w http.ResponseWriter, r *http.Request) {
		var v in
		if !decode(w, r, &v) {
			return
		}
		d, err := s.SetRepDomain(r.Context(), repOf(r), v.Domain)
		reply(w, d, err)
	}))
	// The owner, for any reseller.
	mux.HandleFunc("GET /api/v2/admin/reps/{id}/domain", guard(func(w http.ResponseWriter, r *http.Request) {
		reply(w, s.RepDomainOf(r.Context(), r.PathValue("id")), nil)
	}))
	mux.HandleFunc("PUT /api/v2/admin/reps/{id}/domain", guard(func(w http.ResponseWriter, r *http.Request) {
		var v in
		if !decode(w, r, &v) {
			return
		}
		d, err := s.SetRepDomain(r.Context(), r.PathValue("id"), v.Domain)
		reply(w, d, err)
	}))
	mux.HandleFunc("GET /api/v2/admin/rep-domains", guard(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.RepDomains(r.Context())
		reply(w, v, err)
	}))
	// The edge's key, for installing its agent.
	mux.HandleFunc("GET /api/v2/admin/subedge/token", guard(func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{"token": s.edgeToken(r.Context())}, nil)
	}))
	// The edge's agent.
	mux.HandleFunc("GET /api/v2/edge/domains", func(w http.ResponseWriter, r *http.Request) {
		if !s.edgeAuth(r) {
			reply(w, nil, ErrAuth)
			return
		}
		if ip := net.ParseIP(strings.TrimSpace(r.URL.Query().Get("ip"))); ip != nil && ip.To4() != nil && s.Setting(r.Context(), "subedge_ip") != ip.String() {
			_ = s.SetSetting(r.Context(), "subedge_ip", ip.String())
		}
		v, err := s.EdgeDomains(r.Context())
		reply(w, v, err)
	})
	mux.HandleFunc("POST /api/v2/edge/report", func(w http.ResponseWriter, r *http.Request) {
		if !s.edgeAuth(r) {
			reply(w, nil, ErrAuth)
			return
		}
		var v EdgeReport
		if !decode(w, r, &v) {
			return
		}
		reply(w, map[string]bool{"ok": true}, s.EdgeReportIn(r.Context(), v))
	})
}
