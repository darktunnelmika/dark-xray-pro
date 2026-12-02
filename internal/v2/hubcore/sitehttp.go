package hubcore

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed site
var siteFS embed.FS

// sitePage is a rendered response, kept a minute.
type sitePage struct {
	body, gz []byte
	ctype    string
	status   int
	etag     string
	at       time.Time
}

const sitePageTTL = 60 * time.Second

// siteGate sends requests for the site's domains to the site; everything
// else goes on to the panel. The panel never answers on the site's domain.
func (s *Store) siteGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := s.siteCached(r.Context())
		if v.Enabled && len(v.Domains) > 0 {
			host := cleanDomain(r.Host)
			main := v.Domains[0]
			if host == "www."+main {
				http.Redirect(w, r, "https://"+main+r.URL.RequestURI(), http.StatusMovedPermanently)
				return
			}
			for i, d := range v.Domains {
				if host != d {
					continue
				}
				if i > 0 { // one address for search engines: the main one
					http.Redirect(w, r, "https://"+main+r.URL.RequestURI(), http.StatusMovedPermanently)
					return
				}
				s.serveSite(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Store) serveSite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.serveSitePath(w, r, r.URL.Path, false)
}

// serveSitePath answers one path of the site; preview is the panel's own
// look at it (assets come through the owner API, nothing is counted).
func (s *Store) serveSitePath(w http.ResponseWriter, r *http.Request, path string, preview bool) {
	ctx := r.Context()
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	if name, ok := strings.CutPrefix(path, "/assets/"); ok {
		s.siteAsset(w, r, name)
		return
	}
	switch path {
	case "/icon.svg", "/favicon.ico", "/favicon.svg":
		s.siteAsset(w, r, "icon.svg")
		return
	case "/og.png": // the link preview image: the live map
		b := s.siteOGImage(ctx)
		if b == nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "image/png")
		h.Set("Cache-Control", "public, max-age=3600")
		h.Set("Content-Length", strconv.Itoa(len(b)))
		if r.Method != http.MethodHead {
			_, _ = w.Write(b)
		}
		return
	case "/status.json":
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "no-cache")
		d := &sitePageData{Lang: "fa", T: siteText["fa"]}
		if r.URL.Query().Get("lang") == "en" {
			d.Lang, d.T = "en", siteText["en"]
		}
		s.fillStatus(ctx, d)
		_ = json.NewEncoder(w).Encode(map[string]any{"servers": d.Servers, "line": d.LiveLine, "updated": d.Updated, "all_up": d.AllUp})
		return
	}
	// Paths end with "/" (one address per page).
	if path != "/" && !strings.HasSuffix(path, "/") && !strings.Contains(path[strings.LastIndex(path, "/"):], ".") {
		u := path + "/"
		if r.URL.RawQuery != "" {
			u += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, u, http.StatusMovedPermanently)
		return
	}
	key := path
	if preview {
		key = "preview|" + path
	}
	s.site.Lock()
	pg, ok := s.site.pages[key]
	s.site.Unlock()
	if !ok || time.Since(pg.at) > sitePageTTL {
		asset := "/assets/"
		if preview {
			asset = "/api/v2/admin/site/asset/"
		}
		pg = s.buildSitePage(ctx, path, asset)
		s.site.Lock()
		if s.site.pages == nil || len(s.site.pages) > 400 {
			s.site.pages = map[string]sitePage{}
		}
		s.site.pages[key] = pg
		s.site.Unlock()
	}
	if !preview && pg.status == http.StatusOK && strings.HasPrefix(pg.ctype, "text/html") && !siteBotAgent(r.UserAgent()) {
		s.countSiteView()
	}
	h.Set("Content-Type", pg.ctype)
	h.Set("Cache-Control", "public, max-age=60")
	h.Set("ETag", pg.etag)
	h.Add("Vary", "Accept-Encoding")
	if preview {
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex")
	}
	if pg.status == http.StatusOK && r.Header.Get("If-None-Match") == pg.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := pg.body
	if pg.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		body = pg.gz
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(pg.status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func siteBotAgent(ua string) bool {
	ua = strings.ToLower(ua)
	for _, k := range []string{"bot", "crawl", "spider", "slurp", "preview", "curl", "wget", "python", "go-http"} {
		if strings.Contains(ua, k) {
			return true
		}
	}
	return ua == ""
}

func newSitePage(status int, ctype string, body []byte) sitePage {
	sum := sha256.Sum256(body)
	pg := sitePage{body: body, ctype: ctype, status: status, etag: `"` + hex.EncodeToString(sum[:8]) + `"`, at: time.Now()}
	if len(body) > 512 {
		var b bytes.Buffer
		z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
		_, _ = z.Write(body)
		_ = z.Close()
		pg.gz = b.Bytes()
	}
	return pg
}

func (s *Store) buildSitePage(ctx context.Context, path, asset string) sitePage {
	v := s.siteCached(ctx)
	pg, err := s.renderSitePath(ctx, v, path, asset)
	if err != nil {
		log.Printf("site: %v", err)
		return newSitePage(http.StatusInternalServerError, "text/plain; charset=utf-8", []byte("temporarily unavailable"))
	}
	return pg
}

func (s *Store) renderSitePath(ctx context.Context, v SiteSettings, path, asset string) (sitePage, error) {
	html := "text/html; charset=utf-8"
	lang := "fa"
	p := path
	if rest, ok := strings.CutPrefix(path, "/en/"); ok && !siteHiddenIn(v, "en") {
		lang, p = "en", "/"+rest
	}
	page := func(name string, d *sitePageData) (sitePage, error) {
		b, err := renderSite(name, d)
		if err != nil {
			return sitePage{}, err
		}
		return newSitePage(http.StatusOK, html, b), nil
	}
	switch {
	case path == "/robots.txt":
		main := ""
		if len(v.Domains) > 0 {
			main = "https://" + v.Domains[0]
		}
		return newSitePage(http.StatusOK, "text/plain; charset=utf-8", []byte("User-agent: *\nAllow: /\nDisallow: /status.json\n\nSitemap: "+main+"/sitemap.xml\n")), nil
	case path == "/sitemap.xml":
		return newSitePage(http.StatusOK, "application/xml; charset=utf-8", s.siteSitemap(ctx, v)), nil
	case p == "/":
		return page("home", s.siteHome(ctx, v, lang, path, asset))
	case p == "/reseller-panel/" && lang == "fa" && !siteHiddenIn(v, "reseller"):
		d := s.sitePageBase(ctx, v, lang, "reseller", path, asset)
		s.fillShop(ctx, d, v)
		if len(d.Packs) == 0 {
			break
		}
		d.Title, d.Description = tr(d.T["rs_page_title"], "from", d.PackFrom), tr(d.T["rs_page_desc"], "from", d.PackFrom)
		d.Crumbs = []struct{ Name, URL string }{{d.T["crumb_home"], d.Main + "/"}, {d.T["nav_reseller"], d.URL}}
		d.FAQ = s.siteFAQ(d, v)
		d.setLD(d.orgLD(), d.crumbLD())
		return page("reseller", d)
	case p == "/v2ray-config/" && lang == "fa" && !siteHiddenIn(v, "plans"):
		d := s.sitePageBase(ctx, v, lang, "config", path, asset)
		s.fillShop(ctx, d, v)
		if len(d.Plans) == 0 {
			break
		}
		t := d.T
		servers, countries := siteNum(int64(len(d.Servers)), lang), siteNum(int64(siteCountryCount(d.Servers)), lang)
		ops, unl := "", ""
		if d.Ops {
			ops = t["cfg_ops"]
		}
		if len(d.Facts) > 0 && d.Facts[0] == t["fact_unl"] {
			unl = t["cfg_desc_unl"]
		}
		d.Title = tr(t["cfg_title"], "ops", ops)
		d.Description = tr(t["cfg_desc"], "from", d.FromPrice, "servers", servers, "countries", countries, "unl", unl)
		d.Why = []string{tr(t["why_servers"], "servers", servers, "countries", countries)}
		if unl != "" {
			d.Why = append(d.Why, t["fact_unl"])
		}
		d.Why = append(d.Why, t["why_outage"], t["why_status"], t["fact_renew"], t["why_support"])
		d.Crumbs = []struct{ Name, URL string }{{t["crumb_home"], d.Main + "/"}, {t["cfg_h"], d.URL}}
		d.FAQ = s.siteFAQ(d, v)
		ld := []map[string]any{d.orgLD(), d.crumbLD()}
		if o := s.offerLD(ctx, d); o != nil {
			ld = append(ld, o)
		}
		if len(d.FAQ) > 0 {
			ld = append(ld, d.faqLD())
		}
		d.setLD(ld...)
		return page("config", d)
	case p == "/telegram-sales-bot/" && lang == "fa" && !siteHiddenIn(v, "reseller"):
		d := s.sitePageBase(ctx, v, lang, "bot", path, asset)
		s.fillShop(ctx, d, v)
		if len(d.Packs) == 0 {
			break
		}
		d.Title, d.Description = d.T["bot_title"], tr(d.T["bot_desc"], "from", d.PackFrom)
		d.Crumbs = []struct{ Name, URL string }{{d.T["crumb_home"], d.Main + "/"}, {d.T["bot_h"], d.URL}}
		d.setLD(d.orgLD(), d.crumbLD())
		return page("bot", d)
	case p == "/apps/" && lang == "fa":
		d := s.sitePageBase(ctx, v, lang, "apps", path, asset)
		d.Title, d.Description = d.T["apps_title"], d.T["apps_desc"]
		d.Guides = s.siteGuides(ctx, v)
		d.Crumbs = []struct{ Name, URL string }{{d.T["crumb_home"], d.Main + "/"}, {d.T["footer_apps"], d.URL}}
		s.fillTrial(ctx, d)
		d.setLD(d.orgLD(), d.crumbLD())
		return page("apps", d)
	case p == "/status/" && lang == "fa":
		d := s.sitePageBase(ctx, v, lang, "status", path, asset)
		d.Title, d.Description = d.T["status_title"], d.T["status_desc"]
		d.Crumbs = []struct{ Name, URL string }{{d.T["crumb_home"], d.Main + "/"}, {d.T["nav_status"], d.URL}}
		s.fillStatus(ctx, d)
		d.setLD(d.orgLD(), d.crumbLD())
		return page("status", d)
	case p == "/blog/" && lang == "fa" && !siteHiddenIn(v, "blog"):
		d := s.sitePageBase(ctx, v, lang, "blog", path, asset)
		d.Title, d.Description = d.T["blog_title"], d.T["blog_desc"]
		d.Articles = s.siteCards(ctx, lang, 0)
		d.Crumbs = []struct{ Name, URL string }{{d.T["crumb_home"], d.Main + "/"}, {d.T["nav_blog"], d.URL}}
		d.setLD(d.orgLD(), d.crumbLD())
		return page("blog", d)
	case strings.HasPrefix(p, "/blog/") && strings.Count(p, "/") == 3 && !siteHiddenIn(v, "blog"):
		slug := strings.Trim(strings.TrimPrefix(p, "/blog/"), "/")
		a, err := s.SiteArticle(ctx, slug)
		if err != nil || !a.Published || a.Lang != lang {
			break
		}
		d := s.sitePageBase(ctx, v, lang, "article", path, asset)
		c := articleCard(a)
		d.Article = &c
		d.Title, d.Description = a.Title+" | "+d.TitleBrand, a.Description
		d.Body = template.HTML(renderArticle(a.Body, map[string]string{"brand": htmlEsc(d.Brand), "bot": d.Bot}))
		d.Articles = nil
		for _, o := range s.siteCards(ctx, lang, 4) {
			if o.Slug != a.Slug && len(d.Articles) < 3 {
				d.Articles = append(d.Articles, o)
			}
		}
		d.Crumbs = []struct{ Name, URL string }{{d.T["crumb_home"], d.Main + "/"}, {d.T["nav_blog"], d.Main + "/blog/"}, {a.Title, d.URL}}
		s.fillTrial(ctx, d)
		d.setLD(map[string]any{"@context": "https://schema.org", "@type": "Article", "headline": a.Title, "description": a.Description,
			"inLanguage": a.Lang, "mainEntityOfPage": d.URL,
			"datePublished": time.Unix(a.CreatedUnix, 0).UTC().Format(time.RFC3339), "dateModified": time.Unix(a.UpdatedUnix, 0).UTC().Format(time.RFC3339),
			"author": map[string]any{"@type": "Organization", "name": d.Brand}, "publisher": d.orgLD()}, d.crumbLD())
		return page("article", d)
	}
	d := s.sitePageBase(ctx, v, lang, "notfound", path, asset)
	d.Title = d.T["nf_title"] + " | " + d.TitleBrand
	b, err := renderSite("notfound", d)
	if err != nil {
		return sitePage{}, err
	}
	return newSitePage(http.StatusNotFound, html, b), nil
}

func htmlEsc(s string) string { return html.EscapeString(s) }

func siteHiddenIn(v SiteSettings, section string) bool {
	for _, h := range v.Hide {
		if h == section {
			return true
		}
	}
	return false
}

func (s *Store) fillTrial(ctx context.Context, d *sitePageData) {
	if tp := s.TrialPolicy(ctx); tp.Enabled && tp.Hours > 0 && !d.Hide["trial"] {
		size := siteSize(tp.GB, d.Lang)
		if tp.MB > 0 {
			size = siteNum(tp.MB, d.Lang) + " " + d.T["mb"]
		}
		d.Trial = true
		d.TrialText = tr(d.T["trial_p"], "size", size, "hours", siteNum(tp.Hours, d.Lang))
		d.TrialLink = tr(d.T["trial_link"], "size", size, "hours", siteNum(tp.Hours, d.Lang))
	}
}

func (s *Store) siteHome(ctx context.Context, v SiteSettings, lang, path, asset string) *sitePageData {
	d := s.sitePageBase(ctx, v, lang, "home", path, asset)
	s.fillShop(ctx, d, v)
	t := d.T
	servers := siteNum(int64(len(d.Servers)), lang)
	countries := siteNum(int64(siteCountryCount(d.Servers)), lang)
	from := d.FromPrice
	d.Headline = tr(t["headline"], "servers", servers, "countries", countries)
	if len(d.Facts) > 0 && d.Facts[0] == t["fact_unl"] {
		d.Lead = t["lead_unl"]
	} else {
		d.Lead = t["lead"]
	}
	d.Title = tr(t["home_title"], "servers", servers, "countries", countries)
	d.Description = tr(t["home_desc"], "servers", servers, "countries", countries, "from", from)
	if lang == "fa" {
		if v.Headline != "" {
			d.Headline = v.Headline
		}
		if v.Lead != "" {
			d.Lead = v.Lead
		}
		if v.Title != "" {
			d.Title = v.Title
		}
		if v.Description != "" {
			d.Description = v.Description
		}
	}
	if len(d.Servers) == 0 { // no status yet: no counts in the words
		d.Headline = strings.TrimSpace(strings.SplitN(d.Headline, " با ", 2)[0])
	}
	d.T["path_connect_sub"] = tr(t["path_connect_sub"], "from", from)
	if !d.Hide["faq"] {
		d.FAQ = s.siteFAQ(d, v)
	}
	if !d.Hide["blog"] {
		d.Articles = s.siteCards(ctx, lang, 3)
	}
	ld := []map[string]any{d.orgLD(), {"@context": "https://schema.org", "@type": "WebSite", "name": d.Brand, "url": d.Main + "/", "inLanguage": lang}}
	if o := s.offerLD(ctx, d); o != nil && !d.Hide["plans"] {
		ld = append(ld, o)
	}
	if len(d.FAQ) > 0 {
		ld = append(ld, d.faqLD())
	}
	d.setLD(ld...)
	return d
}

func (s *Store) siteSitemap(ctx context.Context, v SiteSettings) []byte {
	main := ""
	if len(v.Domains) > 0 {
		main = "https://" + v.Domains[0]
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	add := func(path, mod string) {
		fmt.Fprintf(&b, "<url><loc>%s</loc>", htmlEsc(main+path))
		if mod != "" {
			fmt.Fprintf(&b, "<lastmod>%s</lastmod>", mod)
		}
		b.WriteString("</url>\n")
	}
	add("/", "")
	if !siteHiddenIn(v, "en") {
		add("/en/", "")
	}
	if !siteHiddenIn(v, "plans") && len(s.sitePlans(ctx)) > 0 {
		add("/v2ray-config/", "")
	}
	if !siteHiddenIn(v, "reseller") && s.RepSale(ctx).Enabled {
		add("/reseller-panel/", "")
		add("/telegram-sales-bot/", "")
	}
	add("/apps/", "")
	add("/status/", "")
	if !siteHiddenIn(v, "blog") {
		list, _ := s.SiteArticles(ctx, true)
		if len(list) > 0 {
			add("/blog/", "")
		}
		for _, a := range list {
			p := "/blog/" + a.Slug + "/"
			if a.Lang == "en" {
				if siteHiddenIn(v, "en") {
					continue
				}
				p = "/en" + p
			}
			add(p, time.Unix(a.UpdatedUnix, 0).UTC().Format("2006-01-02"))
		}
	}
	b.WriteString("</urlset>\n")
	return b.Bytes()
}

var siteAssets = map[string][2]string{ // name → file, type
	"kufi.woff":      {"miniapp/kufi.woff", "font/woff"},
	"inter-400.woff": {"miniapp/inter-regular.woff", "font/woff"},
	"inter-600.woff": {"miniapp/inter-semibold.woff", "font/woff"},
	"icon.svg":       {"site/icon.svg", "image/svg+xml"},
}

func (s *Store) siteAsset(w http.ResponseWriter, r *http.Request, name string) {
	a, ok := siteAssets[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	fs := siteFS
	var b []byte
	var err error
	if strings.HasPrefix(a[0], "miniapp/") {
		b, err = miniappFS.ReadFile(a[0])
	} else {
		b, err = fs.ReadFile(a[0])
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", a[1])
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_, _ = w.Write(b)
}

// ---- the site's own HTTPS listener (optional) ----

var (
	siteRunMu   sync.Mutex
	siteRunPort int
)

func siteRunning() int {
	siteRunMu.Lock()
	defer siteRunMu.Unlock()
	return siteRunPort
}

// RunSite keeps the site's own HTTPS listener in step with its settings:
// opened on the chosen port when one is set, closed when it is cleared.
// Certificates are the stored ones (uploaded or issued by the ACME client)
// covering the requested name; fallback answers when none does.
func (s *Store) RunSite(ctx context.Context, fallback tls.Certificate) {
	var srv *http.Server
	port := 0
	stop := func() {
		if srv != nil {
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = srv.Shutdown(sctx)
			cancel()
			srv = nil
		}
		siteRunMu.Lock()
		siteRunPort = 0
		siteRunMu.Unlock()
		port = 0
	}
	if v := s.SiteSettings(ctx); v.Enabled { // articles a newer panel ships
		s.seedSiteArticles(ctx)
	}
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		s.flushSiteViews(ctx)
		v := s.SiteSettings(ctx)
		want := 0
		if v.Enabled && len(v.Domains) > 0 {
			want = v.Port
		}
		if want != port {
			stop()
			if want > 0 {
				h := s.siteGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
				srv = &http.Server{Addr: ":" + strconv.Itoa(want), Handler: h, ReadHeaderTimeout: 10 * time.Second,
					IdleTimeout: 90 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.PanelCertificate(fallback)}}
				port = want
				siteRunMu.Lock()
				siteRunPort = want
				siteRunMu.Unlock()
				go func(sv *http.Server, p int) {
					log.Printf("site HTTPS on :%d", p)
					if err := sv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
						log.Printf("site HTTPS on :%d: %v", p, err)
						siteRunMu.Lock()
						if siteRunPort == p {
							siteRunPort = 0
						}
						siteRunMu.Unlock()
					}
				}(srv, want)
			}
		}
		select {
		case <-ctx.Done():
			stop()
			s.flushSiteViews(context.Background())
			return
		case <-tick.C:
		}
	}
}

// siteGuides finds the published app guides among the articles, by device.
func (s *Store) siteGuides(ctx context.Context, v SiteSettings) map[string][]siteCard {
	if siteHiddenIn(v, "blog") {
		return nil
	}
	devices := map[string][]string{"android": {"happ-guide", "v2rayng-guide"}, "ios": {"v2box-guide", "happ-guide"}, "desktop": {"hiddify-guide"}}
	out := map[string][]siteCard{}
	for dev, slugs := range devices {
		for _, sl := range slugs {
			if a, err := s.SiteArticle(ctx, sl); err == nil && a.Published && a.Lang == "fa" {
				out[dev] = append(out[dev], articleCard(a))
			}
		}
	}
	return out
}
