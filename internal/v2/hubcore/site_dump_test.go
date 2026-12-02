package hubcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestZZSiteDump writes the site's pages, drawn from a store set up like a
// real one, to $DARK_SITE_DUMP (a review aid; skipped otherwise).
func TestZZSiteDump(t *testing.T) {
	dir := os.Getenv("DARK_SITE_DUMP")
	if dir == "" {
		t.Skip("DARK_SITE_DUMP not set")
	}
	s, now := newStore(t)
	ctx := context.Background()
	nodes := [][2]string{{"fi-1", "Finland"}, {"fr-1", "France"}, {"pl-1", "Poland"}, {"az-1", "Azerbaijan"}, {"ger5", "Germany 2"},
		{"turkey2", "Turkey"}, {"bg-1", "Bulgaria"}, {"nl-1", "Netherlands"}, {"de1", "Germany 1"}}
	var tags []string
	for i, n := range nodes {
		if _, err := s.CreateNode(ctx, n[0], n[1]); err != nil {
			t.Fatal(err)
		}
		tag := n[0] + "-in"
		tpl := fmt.Sprintf(`{"protocol":"vless","port":%d,"listen":"0.0.0.0","settings":{"flow":"xtls-rprx-vision"},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"dest":"example.com:443","serverNames":["example.com"],"privateKey":"test","shortIds":[""]}}}`, 18600+i)
		if err := s.PutInboundMeta(ctx, tag, n[0], []byte(tpl), []byte(fmt.Sprintf(`{"public_key":"PUB","endpoints":[{"name":"x","address":"203.0.113.%d","port":%d}]}`, 10+i, 18600+i)), true); err != nil {
			t.Fatal(err)
		}
		tags = append(tags, tag)
		up := 1
		if os.Getenv("DARK_SITE_DOWN") == n[0] {
			up = 0
		}
		if _, err := s.db.Exec(`UPDATE nodes SET last_seen_unix=?, xray_running=?, host_json='{}' WHERE id=?`, now.Unix()-5, up, n[0]); err != nil {
			t.Fatal(err)
		}
	}
	owner := Principal{User: "boss", Role: "owner"}
	for i, gb := range []int64{60, 80, 100, 150, 200, 300, 500} {
		if err := s.PutProduct(ctx, owner, Product{ID: fmt.Sprintf("dark-%dg-1m", gb), Name: fmt.Sprintf("%d GB", gb), Plan: "volume", GB: gb, Days: 30, Price: gb * 2000, Status: "published", Inbounds: tags, Sort: i}); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.PutCard(ctx, CardInfo{Number: "6037991234567890", Holder: "Owner"})
	var packs []RepPackage
	for _, tb := range []int64{1, 2, 3, 5, 10} {
		packs = append(packs, RepPackage{ID: fmt.Sprintf("tb%d", tb), Name: fmt.Sprintf("%d TB", tb), GB: tb * 1024, Price: tb * 1_600_000})
	}
	if err := s.PutRepSale(ctx, RepSale{Enabled: true, Packages: packs}); err != nil {
		t.Fatal(err)
	}
	_ = s.PutTrialPolicy(ctx, TrialPolicy{Enabled: true, GB: 1, Hours: 24, MaxIPs: 1})
	_ = s.SetSetting(ctx, "tg_username", "Darkvpncore_bot")
	_ = s.PutJoinPolicy(ctx, "", JoinPolicy{Enabled: true, Channels: []string{"@darkcorevip"}})
	_ = s.PutSubSettings(ctx, SubSettings{Title: "Dark VPN"})
	if err := s.PutSiteSettings(ctx, SiteSettings{Enabled: true, Domains: []string{"darkvpn.info"}, Featured: "dark-100g-1m", Brand: "دارک", BrandEN: "Dark VPN", Operators: true}); err != nil {
		t.Fatal(err)
	}
	h := s.siteGate(nil)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"index": "/", "en": "/en/", "reseller": "/reseller-panel/", "apps": "/apps/", "status": "/status/",
		"blog": "/blog/", "article": "/blog/what-is-v2ray-config/", "article2": "/blog/connect-v2ray-android-iphone/", "404": "/nope/", "sitemap": "/sitemap.xml", "og": "/og.png", "config": "/v2ray-config/", "bot": "/telegram-sales-bot/"} {
		w := siteGet(t, h, "darkvpn.info", path)
		ext := ".html"
		if strings.HasSuffix(path, ".xml") || strings.HasSuffix(path, ".png") {
			ext = path[strings.LastIndex(path, "."):]
		}
		if err := os.WriteFile(filepath.Join(dir, name+ext), w.Body.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %d %d bytes", path, w.Code, w.Body.Len())
	}
}
