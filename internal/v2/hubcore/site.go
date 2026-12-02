package hubcore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// The owner's public sales website (e.g. darkvpn.info), served by the HUB
// itself: the panel answers its domains with the site instead of the panel,
// so it ships and updates with the panel and needs no server of its own.
//
// It sells nothing by itself: every buy button opens the owner's Telegram
// bot on that plan (a "web…" /start code), and the bot does the rest. Plans,
// prices, reseller-panel packages, the free trial and the live server status
// all come from the panel, so the site never needs editing when they change.
// The owner sets the domain, the texts, the FAQ and the articles in the
// panel's settings ("سایت").

type SiteSettings struct {
	Enabled bool     `json:"enabled"`
	Domains []string `json:"domains"` // the first is the main one; www.<main> redirects to it
	// Port > 0 opens the HUB's own HTTPS listener for the site (a stored
	// certificate covering the domain is used). 0: the site is reached through
	// the panel's address or a web server in front (nginx → the HUB).
	Port int `json:"port"`

	Brand   string `json:"brand"`    // "" = the subscription title, else "Dark"
	BrandEN string `json:"brand_en"` // "" = Brand
	Bot     string `json:"bot"`      // "" = the main bot's username
	Channel string `json:"channel"`  // "" = the first required channel of the main bot
	Support string `json:"support"`  // a Telegram username for support ("" = the bot's support)

	Featured  string   `json:"featured"`  // plan picked first ("" = the middle one)
	Operators bool     `json:"operators"` // say it works on every Iranian operator (the owner's claim)
	Hide      []string `json:"hide"`      // sections left out: plans trial connect reseller status faq blog en

	// Texts; "" keeps the built-in one.
	Title       string `json:"title"`       // home page <title>
	Description string `json:"description"` // home page meta description
	Headline    string `json:"headline"`
	Lead        string `json:"lead"`

	FAQ []SiteQA `json:"faq"` // empty = the built-in questions

	AndroidURL string `json:"android_url"` // app links on the "apps" page ("" = the built-in ones)
	IOSURL     string `json:"ios_url"`
	DesktopURL string `json:"desktop_url"`

	Verify string `json:"verify"` // Google Search Console meta tag content (optional)
}

type SiteQA struct {
	Q string `json:"q"`
	A string `json:"a"`
}

// SiteArticle is one post on the site's blog (/blog/<slug>/).
type SiteArticle struct {
	Slug        string `json:"slug"`
	Lang        string `json:"lang"` // fa | en
	Title       string `json:"title"`
	Description string `json:"description"`
	Body        string `json:"body"` // Markdown-like: ## headings, - lists, 1. lists, **bold**, [links](https://…)
	Published   bool   `json:"published"`
	CreatedUnix int64  `json:"created_unix"`
	UpdatedUnix int64  `json:"updated_unix"`
}

const siteSchema = `CREATE TABLE IF NOT EXISTS site_articles (
  slug TEXT PRIMARY KEY,
  lang TEXT NOT NULL DEFAULT 'fa',
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  published INTEGER NOT NULL DEFAULT 1,
  created_unix INTEGER NOT NULL,
  updated_unix INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS site_starts (
  chat_id INTEGER PRIMARY KEY,
  first_unix INTEGER NOT NULL,
  last_unix INTEGER NOT NULL,
  payload TEXT NOT NULL DEFAULT '',
  starts INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS site_views (
  day TEXT PRIMARY KEY,
  views INTEGER NOT NULL DEFAULT 0
);`

func (s *Store) ensureSiteSchema() error {
	_, err := s.db.Exec(siteSchema)
	return err
}

var (
	siteSlugRE   = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	siteDomainRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	siteSections = []string{"plans", "trial", "connect", "reseller", "status", "faq", "blog", "en"}
)

// siteState caches the settings for the request path: every request to the
// panel asks whether its host is the site's.
type siteState struct {
	sync.Mutex
	set   SiteSettings
	at    time.Time
	pages map[string]sitePage // rendered pages (sitehttp.go)
	views map[string]int64    // page views not yet written, by day
}

func (s *Store) SiteSettings(ctx context.Context) SiteSettings {
	var v SiteSettings
	_ = json.Unmarshal([]byte(s.Setting(ctx, "site")), &v)
	if v.Domains == nil {
		v.Domains = []string{}
	}
	if v.Hide == nil {
		v.Hide = []string{}
	}
	if v.FAQ == nil {
		v.FAQ = []SiteQA{}
	}
	return v
}

// siteCached is SiteSettings at most a few seconds old.
func (s *Store) siteCached(ctx context.Context) SiteSettings {
	s.site.Lock()
	defer s.site.Unlock()
	if s.site.at.IsZero() || time.Since(s.site.at) > 5*time.Second {
		s.site.set, s.site.at = s.SiteSettings(ctx), time.Now()
	}
	return s.site.set
}

// siteForget drops the cached settings and pages after a change.
func (s *Store) siteForget() {
	s.site.Lock()
	s.site.at, s.site.pages = time.Time{}, nil
	s.site.Unlock()
}

func cleanDomain(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	for _, p := range []string{"https://", "http://"} {
		d = strings.TrimPrefix(d, p)
	}
	d, _, _ = strings.Cut(d, "/")
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	return strings.TrimSuffix(d, ".")
}

func (s *Store) PutSiteSettings(ctx context.Context, v SiteSettings) error {
	var doms []string
	seen := map[string]bool{}
	for _, d := range v.Domains {
		d = cleanDomain(d)
		if d == "" || seen[d] {
			continue
		}
		if !siteDomainRE.MatchString(d) {
			return fmt.Errorf("%w: «%s» is not a domain name such as example.com", ErrInvalid, d)
		}
		seen[d] = true
		doms = append(doms, d)
	}
	if len(doms) > 5 {
		return fmt.Errorf("%w: at most 5 domains", ErrInvalid)
	}
	v.Domains = doms
	if v.Enabled && len(v.Domains) == 0 {
		return fmt.Errorf("%w: add the site's domain first", ErrInvalid)
	}
	if v.Port < 0 || v.Port > 65535 || reservedPort(v.Port) {
		return fmt.Errorf("%w: pick a port between 1 and 65535, or 0", ErrInvalid)
	}
	if v.Port > 0 && v.Port == s.PanelHTTPSSettings(ctx).Port {
		return fmt.Errorf("%w: the panel already uses port %d; set the site's port to 0 and it is served there by its domain", ErrInvalid, v.Port)
	}
	v.Bot = strings.TrimPrefix(strings.TrimSpace(v.Bot), "@")
	for _, p := range []string{"https://t.me/", "http://t.me/", "t.me/"} {
		v.Bot = strings.TrimPrefix(v.Bot, p)
	}
	if v.Bot != "" && !tgUserRE.MatchString(v.Bot) {
		return fmt.Errorf("%w: the bot's username is not valid", ErrInvalid)
	}
	if v.Channel = strings.TrimSpace(v.Channel); v.Channel != "" {
		ch, ok := NormalChannel(v.Channel)
		if !ok {
			return fmt.Errorf("%w: the channel must be a public username such as @mychannel", ErrInvalid)
		}
		v.Channel = ch
	}
	if v.Support = strings.TrimSpace(v.Support); v.Support != "" {
		ch, ok := NormalChannel(v.Support)
		if !ok {
			return fmt.Errorf("%w: support must be a Telegram username such as @mysupport", ErrInvalid)
		}
		v.Support = ch
	}
	var hide []string
	for _, h := range v.Hide {
		for _, k := range siteSections {
			if h == k {
				hide = append(hide, h)
			}
		}
	}
	v.Hide = hide
	var faq []SiteQA
	for _, q := range v.FAQ {
		q.Q, q.A = strings.TrimSpace(q.Q), strings.TrimSpace(q.A)
		if q.Q != "" && q.A != "" {
			faq = append(faq, q)
		}
	}
	if len(faq) > 30 {
		return fmt.Errorf("%w: at most 30 questions", ErrInvalid)
	}
	v.FAQ = faq
	for _, u := range []*string{&v.AndroidURL, &v.IOSURL, &v.DesktopURL} {
		*u = strings.TrimSpace(*u)
		if *u != "" && !strings.HasPrefix(*u, "https://") {
			return fmt.Errorf("%w: app links must start with https://", ErrInvalid)
		}
	}
	v.Verify = strings.TrimSpace(v.Verify)
	if strings.Contains(v.Verify, "content=") { // the whole tag was pasted: keep its content
		if m := regexp.MustCompile(`content="([^"]+)"`).FindStringSubmatch(v.Verify); m != nil {
			v.Verify = m[1]
		}
	}
	if len(v.Verify) > 100 || strings.ContainsAny(v.Verify, `<>"`) {
		return fmt.Errorf("%w: paste only the verification code", ErrInvalid)
	}
	for _, t := range []*string{&v.Brand, &v.BrandEN, &v.Title, &v.Description, &v.Headline, &v.Lead, &v.Featured} {
		*t = strings.TrimSpace(*t)
	}
	if v.FAQ == nil {
		v.FAQ = []SiteQA{}
	}
	b, _ := json.Marshal(v)
	if err := s.SetSetting(ctx, "site", string(b)); err != nil {
		return err
	}
	s.siteForget()
	if v.Enabled {
		s.seedSiteArticles(ctx)
	}
	return nil
}

func (s *Store) siteHidden(v SiteSettings, section string) bool {
	for _, h := range v.Hide {
		if h == section {
			return true
		}
	}
	return false
}

// siteBot is the bot the site sends buyers to (no "@").
func (s *Store) siteBot(ctx context.Context, v SiteSettings) string {
	if v.Bot != "" {
		return v.Bot
	}
	return strings.TrimPrefix(s.Setting(ctx, "tg_username"), "@")
}

func (s *Store) siteChannel(ctx context.Context, v SiteSettings) string {
	if v.Channel != "" {
		return v.Channel
	}
	if p := s.JoinPolicy(ctx, ""); len(p.Channels) > 0 {
		return p.Channels[0]
	}
	return ""
}

// ---- articles ----

func scanArticle(row interface{ Scan(...any) error }) (SiteArticle, error) {
	var a SiteArticle
	var pub int
	err := row.Scan(&a.Slug, &a.Lang, &a.Title, &a.Description, &a.Body, &pub, &a.CreatedUnix, &a.UpdatedUnix)
	a.Published = pub == 1
	return a, err
}

const articleCols = `slug,lang,title,description,body,published,created_unix,updated_unix`

// SiteArticles lists the articles, newest first (publishedOnly for the site).
func (s *Store) SiteArticles(ctx context.Context, publishedOnly bool) ([]SiteArticle, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT `+articleCols+` FROM site_articles WHERE ?=0 OR published=1 ORDER BY created_unix DESC, slug`, publishedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteArticle{}
	for rows.Next() {
		a, err := scanArticle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SiteArticle(ctx context.Context, slug string) (SiteArticle, error) {
	a, err := scanArticle(s.ro.QueryRowContext(ctx, `SELECT `+articleCols+` FROM site_articles WHERE slug=?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// PutSiteArticle creates or updates an article; old is its slug before an
// edit ("" for a new one).
func (s *Store) PutSiteArticle(ctx context.Context, old string, a SiteArticle) (SiteArticle, error) {
	a.Slug = strings.ToLower(strings.TrimSpace(a.Slug))
	a.Title, a.Description = strings.TrimSpace(a.Title), strings.TrimSpace(a.Description)
	a.Body = strings.TrimSpace(strings.ReplaceAll(a.Body, "\r\n", "\n"))
	if a.Lang != "en" {
		a.Lang = "fa"
	}
	switch {
	case !siteSlugRE.MatchString(a.Slug) || len(a.Slug) > 80:
		return a, fmt.Errorf("%w: the address needs lowercase English letters, digits and dashes, e.g. how-to-connect", ErrInvalid)
	case a.Title == "" || len([]rune(a.Title)) > 140:
		return a, fmt.Errorf("%w: the title is required (at most 140 letters)", ErrInvalid)
	case len([]rune(a.Description)) > 300:
		return a, fmt.Errorf("%w: the summary is at most 300 letters", ErrInvalid)
	case a.Body == "" || len(a.Body) > 200_000:
		return a, fmt.Errorf("%w: the text is required", ErrInvalid)
	}
	now := s.now().Unix()
	a.UpdatedUnix = now
	pub := 0
	if a.Published {
		pub = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	if old != "" {
		if err := tx.QueryRowContext(ctx, `SELECT created_unix FROM site_articles WHERE slug=?`, old).Scan(&a.CreatedUnix); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return a, ErrNotFound
			}
			return a, err
		}
		if old != a.Slug {
			var n int
			_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_articles WHERE slug=?`, a.Slug).Scan(&n)
			if n > 0 {
				return a, fmt.Errorf("%w: another article already uses this address", ErrInvalid)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE site_articles SET slug=?,lang=?,title=?,description=?,body=?,published=?,updated_unix=? WHERE slug=?`,
			a.Slug, a.Lang, a.Title, a.Description, a.Body, pub, now, old); err != nil {
			return a, err
		}
	} else {
		a.CreatedUnix = now
		if _, err := tx.ExecContext(ctx, `INSERT INTO site_articles(`+articleCols+`) VALUES(?,?,?,?,?,?,?,?)`,
			a.Slug, a.Lang, a.Title, a.Description, a.Body, pub, now, now); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return a, fmt.Errorf("%w: another article already uses this address", ErrInvalid)
			}
			return a, err
		}
	}
	if err := tx.Commit(); err != nil {
		return a, err
	}
	s.siteForget()
	return a, nil
}

func (s *Store) DeleteSiteArticle(ctx context.Context, slug string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM site_articles WHERE slug=?`, slug)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.siteForget()
	return nil
}

// seedSiteArticles adds each starter article once, the first time the site
// is on with a panel that ships it; one the owner deleted never comes back.
func (s *Store) seedSiteArticles(ctx context.Context) {
	raw := s.Setting(ctx, "site_seeded")
	done := map[string]bool{}
	if raw == "1" { // the first release seeded its first four
		for _, a := range starterArticles[:min(4, len(starterArticles))] {
			done[a.Slug] = true
		}
	} else if raw != "" {
		var list []string
		_ = json.Unmarshal([]byte(raw), &list)
		for _, sl := range list {
			done[sl] = true
		}
	}
	now := s.now().Unix()
	added := 0
	for _, a := range starterArticles {
		if done[a.Slug] {
			continue
		}
		at := now - int64(added)*3600
		_, _ = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO site_articles(`+articleCols+`) VALUES(?,?,?,?,?,1,?,?)`,
			a.Slug, a.Lang, a.Title, a.Description, a.Body, at, at)
		done[a.Slug] = true
		added++
	}
	if added == 0 && raw != "" && raw != "1" {
		return
	}
	var list []string
	for sl := range done {
		list = append(list, sl)
	}
	sort.Strings(list)
	b, _ := json.Marshal(list)
	_ = s.SetSetting(ctx, "site_seeded", string(b))
	if added > 0 {
		s.siteForget()
	}
}

// ---- where buyers come from ----

// RecordSiteStart notes that a Telegram user opened the main bot from the
// site (a "web…" /start code).
func (s *Store) RecordSiteStart(ctx context.Context, chat int64, payload string) {
	if chat == 0 {
		return
	}
	now := s.now().Unix()
	_, _ = s.db.ExecContext(ctx, `INSERT INTO site_starts(chat_id,first_unix,last_unix,payload) VALUES(?,?,?,?)
ON CONFLICT(chat_id) DO UPDATE SET last_unix=excluded.last_unix, payload=excluded.payload, starts=starts+1`, chat, now, now, payload)
}

// SiteStats is how the site is doing over the last days.
type SiteStats struct {
	Days      int   `json:"days"`
	Views     int64 `json:"views"`      // page views
	Visitors  int64 `json:"visitors"`   // Telegram users who opened the bot from the site
	Orders    int64 `json:"orders"`     // their paid plans (after they came from the site)
	Amount    int64 `json:"amount"`     // toman
	Panels    int64 `json:"panels"`     // reseller panels and top-ups they bought
	PanelsAmt int64 `json:"panels_amt"` // toman
	ByDay     []struct {
		Day   string `json:"day"`
		Views int64  `json:"views"`
	} `json:"by_day"`
}

func (s *Store) SiteStats(ctx context.Context, days int) (SiteStats, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	s.flushSiteViews(ctx)
	st := SiteStats{Days: days}
	since := s.now().Add(-time.Duration(days) * 24 * time.Hour)
	fromDay := since.UTC().Format("2006-01-02")
	rows, err := s.ro.QueryContext(ctx, `SELECT day,views FROM site_views WHERE day>=? ORDER BY day`, fromDay)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var d struct {
			Day   string `json:"day"`
			Views int64  `json:"views"`
		}
		if rows.Scan(&d.Day, &d.Views) == nil {
			st.Views += d.Views
			st.ByDay = append(st.ByDay, d)
		}
	}
	rows.Close()
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_starts WHERE last_unix>=?`, since.Unix()).Scan(&st.Visitors)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(o.amount),0) FROM orders o JOIN site_starts w ON o.buyer='tg:'||w.chat_id
WHERE o.seller='' AND o.status='fulfilled' AND o.created_unix>=w.first_unix AND o.created_unix>=?`, since.Unix()).Scan(&st.Orders, &st.Amount)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(r.price),0) FROM rep_orders r JOIN site_starts w ON r.chat_id=w.chat_id
WHERE r.status='approved' AND r.unix>=w.first_unix AND r.unix>=?`, since.Unix()).Scan(&st.Panels, &st.PanelsAmt)
	return st, nil
}

// countSiteView adds one page view (written to the database every minute).
func (s *Store) countSiteView() {
	day := s.now().UTC().Format("2006-01-02")
	s.site.Lock()
	if s.site.views == nil {
		s.site.views = map[string]int64{}
	}
	s.site.views[day]++
	s.site.Unlock()
}

func (s *Store) flushSiteViews(ctx context.Context) {
	s.site.Lock()
	v := s.site.views
	s.site.views = nil
	s.site.Unlock()
	for day, n := range v {
		_, _ = s.db.ExecContext(ctx, `INSERT INTO site_views(day,views) VALUES(?,?) ON CONFLICT(day) DO UPDATE SET views=views+excluded.views`, day, n)
	}
}

// ---- owner API ----

func siteAdminRoutes(s *Store, mux *docMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	type siteOut struct {
		SiteSettings
		MainURL  string   `json:"main_url"`
		CertID   string   `json:"cert_id"`   // certificate covering the main domain
		DaysLeft int64    `json:"days_left"` // of that certificate
		Bot      string   `json:"bot_used"`  // the bot buyers are sent to
		Channel  string   `json:"channel_used"`
		Sections []string `json:"sections"`
		Running  int      `json:"running"` // port the site's own listener runs on (0 = none)
		Plans    []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Price int64  `json:"price"`
		} `json:"plans"`
	}
	out := func(ctx context.Context) siteOut {
		v := s.SiteSettings(ctx)
		o := siteOut{SiteSettings: v, Bot: s.siteBot(ctx, v), Channel: s.siteChannel(ctx, v), Sections: siteSections, Running: siteRunning()}
		if len(v.Domains) > 0 {
			o.MainURL = "https://" + v.Domains[0] + "/"
			if id, na, ok := s.certFor(ctx, v.Domains[0]); ok {
				o.CertID, o.DaysLeft = id, (na-s.now().Unix())/86400
			}
		}
		for _, p := range s.sitePlans(ctx) {
			o.Plans = append(o.Plans, struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Price int64  `json:"price"`
			}{p.ID, p.Name, p.Price})
		}
		return o
	}
	mux.HandleFunc("GET /api/v2/admin/site", guard(func(w http.ResponseWriter, r *http.Request) {
		reply(w, out(r.Context()), nil)
	}))
	mux.HandleFunc("PUT /api/v2/admin/site", guard(func(w http.ResponseWriter, r *http.Request) {
		var in SiteSettings
		if !decode(w, r, &in) {
			return
		}
		if err := s.PutSiteSettings(r.Context(), in); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, out(r.Context()), nil)
	}))
	mux.HandleFunc("GET /api/v2/admin/site/stats", guard(func(w http.ResponseWriter, r *http.Request) {
		days := 30
		_, _ = fmt.Sscan(r.URL.Query().Get("days"), &days)
		st, err := s.SiteStats(r.Context(), days)
		reply(w, st, err)
	}))
	mux.HandleFunc("GET /api/v2/admin/site/articles", guard(func(w http.ResponseWriter, r *http.Request) {
		list, err := s.SiteArticles(r.Context(), false)
		reply(w, list, err)
	}))
	mux.HandleFunc("POST /api/v2/admin/site/articles", guard(func(w http.ResponseWriter, r *http.Request) {
		var in SiteArticle
		if !decode(w, r, &in) {
			return
		}
		a, err := s.PutSiteArticle(r.Context(), "", in)
		reply(w, a, err)
	}))
	mux.HandleFunc("PUT /api/v2/admin/site/articles/{slug}", guard(func(w http.ResponseWriter, r *http.Request) {
		var in SiteArticle
		if !decode(w, r, &in) {
			return
		}
		a, err := s.PutSiteArticle(r.Context(), r.PathValue("slug"), in)
		reply(w, a, err)
	}))
	mux.HandleFunc("DELETE /api/v2/admin/site/articles/{slug}", guard(func(w http.ResponseWriter, r *http.Request) {
		err := s.DeleteSiteArticle(r.Context(), r.PathValue("slug"))
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("GET /api/v2/admin/site/asset/{name}", guard(func(w http.ResponseWriter, r *http.Request) {
		s.siteAsset(w, r, r.PathValue("name"))
	}))
	// The page as visitors would see it (for the preview in the panel).
	mux.HandleFunc("GET /api/v2/admin/site/preview", guard(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		if p == "" || !strings.HasPrefix(p, "/") {
			p = "/"
		}
		s.serveSitePath(w, r, p, true)
	}))
}
