package hubcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
)

func TestAppLookRules(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	// Nothing saved: automatic bar, every home section in its first order.
	l := s.AppLookFor(ctx, "ali")
	if l.Mode != "auto" || len(l.Tabs) != 0 || len(l.Home) != len(lookHome) || l.Home[0].ID != "sky" {
		t.Fatalf("default %+v", l)
	}
	bad := []AppLook{
		{Mode: "neon"},
		{Accent: "#ff0000"},
		{Tabs: []string{"services", "wallet"}}, // no shop
		{Tabs: []string{"services", "shop", "wallet", "guide", "status", "panel"}}, // six
		{Tabs: []string{"services", "shop", "casino"}},
		{Home: []LookSection{{ID: "ads", On: true}}},
		{Links: []LookLink{{Title: "x", URL: "javascript:alert(1)"}}},
		{Links: []LookLink{{Title: "x", URL: "http://example.com"}}},
		{Links: []LookLink{{Title: "", URL: "https://example.com"}}},
		{Links: []LookLink{{"a", "https://a.io"}, {"b", "https://b.io"}, {"c", "https://c.io"}, {"d", "https://d.io"}, {"e", "https://e.io"}}},
	}
	for i, b := range bad {
		var le LookError
		if _, err := s.PutAppLook(ctx, "ali", b); !errors.As(err, &le) || le.Fa == "" || !errors.Is(err, ErrInvalid) {
			t.Fatalf("bad %d accepted: %v", i, err)
		}
	}
	got, err := s.PutAppLook(ctx, "ali", AppLook{Mode: "light", Accent: "violet",
		Tabs: []string{"shop", "services", "status", "shop"}, Mid: "wallet",
		Home:  []LookSection{{"links", true}, {"services", false}, {"sky", false}},
		Links: []LookLink{{" کانال ما ", "@dark_channel"}, {"", ""}, {"سایت", "https://darkvpn.info"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tabs) != 3 || got.Tabs[0] != "shop" || got.Mid != "" {
		t.Fatalf("tabs: duplicates dropped, a middle button not on the bar dropped: %+v", got)
	}
	if got.Home[0].ID != "links" || got.Home[1].ID != "services" || !got.Home[1].On || got.Home[2].On || len(got.Home) != len(lookHome) {
		t.Fatalf("home: own order first, services always on, the rest after: %+v", got.Home)
	}
	if len(got.Links) != 2 || got.Links[0].Title != "کانال ما" || got.Links[0].URL != "https://t.me/dark_channel" {
		t.Fatalf("links %+v", got.Links)
	}
	if again := s.AppLookFor(ctx, "ali"); again.Mode != "light" || again.Accent != "violet" || len(again.Links) != 2 {
		t.Fatalf("stored %+v", again)
	}
	if other := s.AppLookFor(ctx, "bob"); other.Mode != "auto" || len(other.Links) != 0 {
		t.Fatal("each store its own")
	}
	if !validTheme("aurora") || !validTheme("teal") || validTheme("matrix") {
		t.Fatal("themes")
	}
	if !validThemeFor("", HubTheme) || validThemeFor("moon", HubTheme) || !validThemeFor("moon", "aurora") {
		t.Fatal("the hub's own theme is for the hub's own store only")
	}
}

// The Mini App: a reseller saves its look; its customers get it.
func TestMiniAppLook(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	const mainTok = "111:main-bot-token-main-bot-token-000"
	const aliTok = "222333:ali-bot-token-ali-bot-token-abcdef"
	SetTelegramToken(mainTok)
	defer SetTelegramToken("")
	if err := s.CreateRep(ctx, "owner", RepCreate{ID: "ali", Name: "Ali", Password: "ali-password-1", CreditGB: 100, TgOwners: []int64{600}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepBot(ctx, "ali", RepBot{Token: aliTok, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	h := SubHandler(s)
	call := func(chat, method, path string, body any) (int, map[string]any, string) {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "https://hub.example"+path, bytes.NewReader(b))
		req.Header.Set("X-Init-Data", signInitData(aliTok, `{"id":`+chat+`,"first_name":"A"}`, *now))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}
	if code, r, body := call("600", "GET", "/app/api/m/look", nil); code != 200 || r["look"] == nil || r["panel"] != false {
		t.Fatalf("get %d %s", code, body)
	}
	if code, _, body := call("600", "POST", "/app/api/m/look", map[string]any{"look": map[string]any{"tabs": []string{"services"}}}); code != 400 || !bytes.Contains([]byte(body), []byte("خرید")) {
		t.Fatalf("bar without the shop: %d %s", code, body)
	}
	if code, _, _ := call("600", "POST", "/app/api/m/look", map[string]any{"theme": "matrix"}); code != 400 {
		t.Fatal("unknown theme")
	}
	look := map[string]any{"mode": "dark", "tabs": []string{"services", "shop", "guide"}, "mid": "shop", "links": []map[string]string{{"title": "کانال", "url": "@ali_vpn"}}}
	if code, _, body := call("600", "POST", "/app/api/m/look", map[string]any{"theme": "royal", "look": look}); code != 200 {
		t.Fatalf("save %d %s", code, body)
	}
	if code, _, _ := call("700", "POST", "/app/api/m/look", map[string]any{"theme": "cyber"}); code == 200 {
		t.Fatal("a customer changed the look")
	}
	_ = s.SetSetting(ctx, "miniapp", "1") // the store is open
	_, r, body := call("700", "GET", "/app/api/me", nil)
	lk, _ := r["look"].(map[string]any)
	if r["theme"] != "royal" || lk == nil || lk["mode"] != "dark" || lk["mid"] != "shop" {
		t.Fatalf("the customer gets the look: %s", body)
	}
	// The bot settings keep working with the new themes.
	if code, _, body := call("600", "POST", "/app/api/m/settings", map[string]any{"theme": "aurora"}); code != 200 || s.Setting(ctx, "theme:ali") != "aurora" {
		t.Fatalf("settings theme %d %s", code, body)
	}
}

func TestRemarkPreview(t *testing.T) {
	for tpl, want := range map[string]string{
		"":                    "🇩🇪 Germany - All Net",
		"{title} | {path}":    "Ali VPN | 🇩🇪 Germany - All Net",
		"NEXOVPN":             "NEXOVPN | 🇩🇪 Germany - All Net",
		"{path} | {days} روز": "🇩🇪 Germany - All Net | 18 روز",
	} {
		if got := RemarkPreview(tpl, "Ali VPN"); got != want {
			t.Fatalf("%q: %q want %q", tpl, got, want)
		}
	}
	if got := RemarkPreview("{title} | {path}", ""); got != "🇩🇪 Germany - All Net" {
		t.Fatalf("no shop name: %q", got)
	}
}
