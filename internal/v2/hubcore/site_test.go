package hubcore

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// siteStore is a store selling three plans and reseller panels, with two
// servers reporting and the site on example.com.
func siteStore(t *testing.T) (*Store, http.Handler) {
	t.Helper()
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	if _, err := s.CreateNode(ctx, "fi-1", "Finland"); err != nil {
		t.Fatal(err)
	}
	fiTpl := `{"protocol":"vless","port":18581,"listen":"0.0.0.0","settings":{"flow":"xtls-rprx-vision"},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"dest":"example.com:443","serverNames":["example.com"],"privateKey":"test","shortIds":[""]}}}`
	if err := s.PutInboundMeta(ctx, "fi-vless", "fi-1", []byte(fiTpl), []byte(`{"public_key":"PUB","endpoints":[{"name":"FI","address":"203.0.113.20","port":18581}]}`), true); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"de-1", "fi-1"} {
		if _, err := s.db.Exec(`UPDATE nodes SET last_seen_unix=?, xray_running=1, host_json='{}' WHERE id=?`, now.Unix()-5, id); err != nil {
			t.Fatal(err)
		}
	}
	owner := Principal{User: "boss", Role: "owner"}
	for _, p := range []Product{
		{ID: "g60", Name: "60 GB", Plan: "volume", GB: 60, Days: 30, Price: 120000, Status: "published", Inbounds: []string{"de-vless", "fi-vless"}},
		{ID: "g100", Name: "100 GB", Plan: "volume", GB: 100, Days: 30, Price: 200000, Status: "published", Inbounds: []string{"de-vless", "fi-vless"}},
		{ID: "g500", Name: "500 GB", Plan: "volume", GB: 500, Days: 30, Price: 1000000, Status: "published", Inbounds: []string{"de-vless", "fi-vless"}},
		{ID: "hidden", Name: "draft", Plan: "volume", GB: 5, Days: 30, Price: 1000, Status: "draft"},
	} {
		if err := s.PutProduct(ctx, owner, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutCard(ctx, CardInfo{Number: "6037991234567890", Holder: "Owner"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepSale(ctx, RepSale{Enabled: true, Packages: []RepPackage{{ID: "tb1", Name: "1 TB", GB: 1024, Price: 1600000}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTrialPolicy(ctx, TrialPolicy{Enabled: true, GB: 1, Hours: 24}); err != nil {
		t.Fatal(err)
	}
	_ = s.SetSetting(ctx, "tg_username", "ShopBot")
	if err := s.PutSiteSettings(ctx, SiteSettings{Enabled: true, Domains: []string{"Example.com", "shop.example.net"}, Brand: "Dark"}); err != nil {
		t.Fatal(err)
	}
	panel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "PANEL") })
	return s, s.siteGate(panel)
}

func siteGet(t *testing.T, h http.Handler, host, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = host
	r.Header.Set("User-Agent", "Mozilla/5.0")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSiteRouting(t *testing.T) {
	_, h := siteStore(t)
	// Other hosts get the panel; the site's domain never does.
	if w := siteGet(t, h, "panel.example.org:2087", "/"); w.Body.String() != "PANEL" {
		t.Fatalf("panel host: %q", w.Body.String())
	}
	if w := siteGet(t, h, "example.com", "/api/v2/admin/clients/"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "PANEL") {
		t.Fatalf("panel API on the site's domain: %d %q", w.Code, w.Body.String())
	}
	// www and the other domains move to the main one.
	for _, host := range []string{"www.example.com", "shop.example.net"} {
		w := siteGet(t, h, host, "/blog/?x=1")
		if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "https://example.com/blog/?x=1" {
			t.Fatalf("%s: %d %s", host, w.Code, w.Header().Get("Location"))
		}
	}
	// One address per page.
	if w := siteGet(t, h, "example.com", "/apps"); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/apps/" {
		t.Fatalf("slash: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := siteGet(t, h, "example.com", "/nothing-here/"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "پیدا نشد") {
		t.Fatalf("404: %d", w.Code)
	}
}

func TestSiteHome(t *testing.T) {
	_, h := siteStore(t)
	w := siteGet(t, h, "example.com", "/")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("home: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		`<html lang="fa" dir="rtl">`,
		`<link rel="canonical" href="https://example.com/">`,
		`https://t.me/ShopBot?start=web_buy_g100`, // each plan opens the bot on itself
		`https://t.me/ShopBot?start=web_trial`,
		`https://t.me/ShopBot?start=web_rs_tb1`,
		`۲۰۰ هزار`, `۱ میلیون`, `۱٫۶ میلیون`, // prices as people say them
		`۱۲۰ هزار`,           // "from" price
		`هر گیگ ۲٬۰۰۰ تومان`, // same price per GB
		`id="p1" checked`,    // the middle plan is picked first
		`"@type":"FAQPage"`, `"@type":"AggregateOffer"`,
		`فنلاند`, // servers by their Persian names
		`<svg class="map"`, `پایدار`,
		`/blog/what-is-v2ray-config/`, // starter articles
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	if strings.Contains(body, "web_buy_hidden") {
		t.Error("a draft plan is on the site")
	}
	if strings.Contains(body, "جنگی") {
		t.Error("public text must not say جنگی")
	}
	// Gzip and a cache validator.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "example.com"
	r.Header.Set("Accept-Encoding", "gzip")
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	zr, err := gzip.NewReader(bytes.NewReader(rw.Body.Bytes()))
	if err != nil || rw.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip: %v %s", err, rw.Header().Get("Content-Encoding"))
	}
	if plain, _ := io.ReadAll(zr); string(plain) != body {
		t.Fatal("gzip body differs")
	}
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "example.com"
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusNotModified {
		t.Fatalf("etag: %d", rw.Code)
	}
	// English.
	en := siteGet(t, h, "example.com", "/en/").Body.String()
	if !strings.Contains(en, `<html lang="en" dir="ltr">`) || !strings.Contains(en, "200,000") || !strings.Contains(en, "Finland") {
		t.Fatal("english home")
	}
}

func TestSitePages(t *testing.T) {
	s, h := siteStore(t)
	for path, want := range map[string]string{
		"/reseller-panel/":            "پنل نمایندگی V2Ray",
		"/apps/":                      "Happ",
		"/status/":                    "وضعیت زندهٔ سرورها",
		"/blog/":                      "کانفیگ V2Ray چیست",
		"/blog/what-is-v2ray-config/": `"@type":"Article"`,
		"/robots.txt":                 "Sitemap: https://example.com/sitemap.xml",
		"/sitemap.xml":                "<loc>https://example.com/blog/v2ray-reseller-panel/</loc>",
		"/status.json":                `"servers"`,
		"/assets/kufi.woff":           "",
		"/icon.svg":                   "<svg",
	} {
		w := siteGet(t, h, "example.com", path)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d, lacks %q", path, w.Code, want)
		}
	}
	// An article's text is the owner's words, never HTML of their own.
	ctx := context.Background()
	_, err := s.PutSiteArticle(ctx, "", SiteArticle{Slug: "x-test", Title: "<b>t</b>", Body: "## Hi\n\n<script>alert(1)</script> **bold** [a](javascript:alert(1)) [b](/apps/)", Published: true})
	if err != nil {
		t.Fatal(err)
	}
	body := siteGet(t, h, "example.com", "/blog/x-test/").Body.String()
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "javascript:") || strings.Contains(body, "<b>t</b>") {
		t.Fatal("article HTML was not escaped")
	}
	if !strings.Contains(body, "<strong>bold</strong>") || !strings.Contains(body, `<a href="/apps/">b</a>`) || !strings.Contains(body, "<h2>Hi</h2>") {
		t.Fatal("article markup")
	}
	// Unpublished: not found.
	_, _ = s.PutSiteArticle(ctx, "x-test", SiteArticle{Slug: "x-test", Title: "t", Body: "b", Published: false})
	if w := siteGet(t, h, "example.com", "/blog/x-test/"); w.Code != http.StatusNotFound {
		t.Fatalf("unpublished: %d", w.Code)
	}
	if _, err := s.PutSiteArticle(ctx, "", SiteArticle{Slug: "Bad Slug", Title: "t", Body: "b"}); err == nil {
		t.Fatal("bad slug accepted")
	}
}

func TestSiteSettingsAndStats(t *testing.T) {
	s, h := siteStore(t)
	ctx := context.Background()
	for _, bad := range []SiteSettings{
		{Enabled: true},
		{Domains: []string{"not a domain"}},
		{Domains: []string{"ok.com"}, Bot: "@x"},
		{Domains: []string{"ok.com"}, AndroidURL: "http://x"},
	} {
		if err := s.PutSiteSettings(ctx, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if err := s.PutSiteSettings(ctx, SiteSettings{Enabled: true, Domains: []string{"https://Example.com/"}, Verify: `<meta name="google-site-verification" content="abc123" />`, Hide: []string{"reseller", "bogus"}}); err != nil {
		t.Fatal(err)
	}
	v := s.SiteSettings(ctx)
	if v.Domains[0] != "example.com" || v.Verify != "abc123" || len(v.Hide) != 1 {
		t.Fatalf("cleaned %+v", v)
	}
	body := siteGet(t, h, "example.com", "/").Body.String()
	if strings.Contains(body, "web_rs") || !strings.Contains(body, `content="abc123"`) {
		t.Fatal("hidden reseller section or verification tag")
	}
	// Switched off: the domain goes to the panel again.
	_ = s.PutSiteSettings(ctx, SiteSettings{Domains: []string{"example.com"}})
	if w := siteGet(t, h, "example.com", "/"); w.Body.String() != "PANEL" {
		t.Fatal("site off but still served")
	}
	// Visitors from the site and what they bought.
	_ = s.PutSiteSettings(ctx, SiteSettings{Enabled: true, Domains: []string{"example.com"}})
	siteGet(t, h, "example.com", "/")
	siteGet(t, h, "example.com", "/blog/")
	s.RecordSiteStart(ctx, 777, "web_buy_g100")
	s.RecordSiteStart(ctx, 777, "web_plans")
	owner := Principal{User: "boss", Role: "owner"}
	id, err := s.CreateOrder(ctx, Principal{User: "tg:777", Role: "owner"}, "g100", "tg:777", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FulfillOrder(ctx, owner, id); err != nil {
		t.Fatal(err)
	}
	other, _ := s.CreateOrder(ctx, Principal{User: "tg:5", Role: "owner"}, "g60", "tg:5", "", "")
	_, _ = s.FulfillOrder(ctx, owner, other)
	st, err := s.SiteStats(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if st.Visitors != 1 || st.Orders != 1 || st.Amount != 200000 || st.Views < 2 {
		t.Fatalf("stats %+v", st)
	}
}

func TestSiteMapLayout(t *testing.T) {
	svg := siteMapSVG([]StatusServer{{ID: "de1", Name: "Germany 1", Flag: "🇩🇪", Up: true}, {ID: "de2", Name: "Germany 2", Flag: "🇩🇪", Up: false}, {ID: "us", Name: "USA", Flag: "🇺🇸", Up: true}}, "fa", "t")
	if !strings.Contains(svg, "آلمان ۱") || !strings.Contains(svg, "آلمان ۲") || !strings.Contains(svg, `class="node upg"`) {
		t.Fatal("names or states")
	}
	if siteMapSVG(nil, "fa", "t") != "" {
		t.Fatal("empty map")
	}
	if got := siteServerName("Netherlands", "🇳🇱", "fa"); got != "هلند" {
		t.Fatal(got)
	}
	if got := siteMoney(4_800_000, "fa"); got != "۴٫۸ میلیون" {
		t.Fatal(got)
	}
}

func TestSiteSEO(t *testing.T) {
	s, h := siteStore(t)
	ctx := context.Background()
	if err := s.PutSiteSettings(ctx, SiteSettings{Enabled: true, Domains: []string{"example.com"}, Brand: "دارک", BrandEN: "Dark VPN", Operators: true}); err != nil {
		t.Fatal(err)
	}
	home := siteGet(t, h, "example.com", "/").Body.String()
	for _, want := range []string{"| دارک (Dark VPN)</title>", `"alternateName":"Dark VPN"`, "روی کدام اپراتورها کار می‌کند؟", "ایرانسل", `content="https://example.com/og.png"`, `href="/v2ray-config/"`} {
		if !strings.Contains(home, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	cfg := siteGet(t, h, "example.com", "/v2ray-config/").Body.String()
	if !strings.Contains(cfg, "برای همهٔ اپراتورها | دارک (Dark VPN)") {
		t.Error("config page title")
	}
	apps := siteGet(t, h, "example.com", "/apps/").Body.String()
	if !strings.Contains(apps, `/blog/happ-guide/`) || !strings.Contains(apps, `/blog/hiddify-guide/`) {
		t.Error("apps page links to the guides")
	}
	sm := siteGet(t, h, "example.com", "/sitemap.xml").Body.String()
	for _, p := range []string{"/v2ray-config/", "/telegram-sales-bot/", "/blog/v2box-guide/"} {
		if !strings.Contains(sm, "https://example.com"+p) {
			t.Errorf("sitemap lacks %s", p)
		}
	}
	// Each starter article once: a deleted one stays deleted, a new one arrives.
	list, _ := s.SiteArticles(ctx, false)
	if len(list) != len(starterArticles) {
		t.Fatalf("seeded %d of %d", len(list), len(starterArticles))
	}
	_ = s.DeleteSiteArticle(ctx, "happ-guide")
	s.seedSiteArticles(ctx)
	if _, err := s.SiteArticle(ctx, "happ-guide"); err != ErrNotFound {
		t.Fatal("a deleted starter article came back")
	}
	// An install seeded by the first release ("1") gets only the new ones.
	_, _ = s.db.Exec(`DELETE FROM site_articles`)
	_ = s.SetSetting(ctx, "site_seeded", "1")
	s.seedSiteArticles(ctx)
	if _, err := s.SiteArticle(ctx, "what-is-v2ray-config"); err != ErrNotFound {
		t.Fatal("first-release article seeded twice")
	}
	if _, err := s.SiteArticle(ctx, "v2box-guide"); err != nil {
		t.Fatal("new article not seeded", err)
	}
}
