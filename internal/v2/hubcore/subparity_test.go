package hubcore

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// A sub-seller runs its own free trial, charged to its own credit, even
// though it sells only its reseller's plans.
func TestSubSellerRunsItsOwnTrial(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	_ = s.PutRep(ctx, Rep{ID: "boss", Name: "Boss", Enabled: true})
	if err := s.PutSeller(ctx, "boss", Rep{ID: "kid", Name: "Kid", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	_ = s.AdjustCredit(ctx, "owner", "kid", 10<<30, 0, "")
	if err := s.PutTrialPolicyFor(ctx, "kid", TrialPolicy{Enabled: true, GB: 1, Hours: 24, MaxIPs: 1, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal("a sub-seller sets its trial", err)
	}
	email, err := s.ClaimTrial(ctx, "kid", 9001)
	if err != nil {
		t.Fatal("no plan of its reseller's is needed for a trial", err)
	}
	c, err := s.ClientByEmail(ctx, email)
	if err != nil || c.RepID != "kid" || c.VolumeBytes != 1<<30 || s.RepCredit(ctx, "kid") != 9<<30 {
		t.Fatalf("kid's own client from kid's credit: %+v %v credit %d", c, err, s.RepCredit(ctx, "kid")>>30)
	}
	if _, err := s.ClaimTrial(ctx, "kid", 9001); err == nil {
		t.Fatal("one trial per account")
	}
	// A sale is still bound to the reseller's plans.
	if err := s.RepPutClient(ctx, "kid", "kid", Client{Email: "k-sold", Enabled: true, VolumeBytes: 1 << 30, DurationSeconds: 86400, Inbounds: []string{"de-vless"}}, "volume"); err == nil {
		t.Fatal("a sub-seller's sale outside its reseller's plans")
	}
}

// Panels sold as sub-sellers before free-standing sales are made
// free-standing once, keeping their seller; a reseller's team stays.
func TestSoldSubSellersBecomeFreeStanding(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutResaleOwner(ctx, "ali", true, false, 0)
	_ = s.PutRepBrand(ctx, "ali", RepBrand{Title: "Ali VPN", BaseURL: "https://sub.ali.example"})
	for _, id := range []string{"shop", "team"} {
		if err := s.PutSeller(ctx, "ali", Rep{ID: id, Name: id, Enabled: true}, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.AdjustCredit(ctx, "owner", "shop", 100<<30, 0, "")
	if _, err := s.db.ExecContext(ctx, `INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,seller) VALUES(1,77,'new','shop','tb',1024,1,'approved','ali')`); err != nil {
		t.Fatal(err)
	}
	_ = s.SetSetting(ctx, "mig_free_sold_subs", "") // Open ran it on an empty store
	if err := s.freeSoldSubs(ctx); err != nil {
		t.Fatal(err)
	}
	if s.IsSubSeller(ctx, "shop") || s.SellerOfPanel(ctx, "shop") != "ali" || !s.SoldPanelOf(ctx, "ali", "shop") || s.RepCredit(ctx, "shop") != 100<<30 {
		t.Fatal("the sold panel is free-standing, topped up from ali, with its credit")
	}
	if s.RepBrand(ctx, "shop").BaseURL != "https://sub.ali.example" {
		t.Fatal("its links keep ali's address")
	}
	if !s.IsSubSeller(ctx, "team") || !s.SoldPanelOf(ctx, "ali", "team") {
		t.Fatal("a sub-seller ali made for its team stays under it")
	}
	if s.SoldPanelOf(ctx, "bob", "shop") || s.SoldPanelOf(ctx, "ali", "ali") {
		t.Fatal("only its own seller")
	}
	// Once only: a later sub-seller is left alone.
	_ = s.PutSeller(ctx, "ali", Rep{ID: "late", Name: "late", Enabled: true}, "", "")
	_, _ = s.db.ExecContext(ctx, `INSERT INTO rep_orders(unix,chat_id,kind,rep_id,package,gb,price,status,seller) VALUES(1,78,'new','late','tb',1024,1,'approved','ali')`)
	if err := s.freeSoldSubs(ctx); err != nil || !s.IsSubSeller(ctx, "late") {
		t.Fatal("ran twice", err)
	}
}

// A reseller's config names always keep the server's name; the owner's
// own template is used as written.
func TestResellerConfigNamesKeepTheServer(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.AdjustCredit(ctx, "owner", "ali", 10<<30, 0, "")
	if err := s.RepPutClient(ctx, "ali", "ali", Client{Email: "a1", Enabled: true, VolumeBytes: 1 << 30, DurationSeconds: 86400, Inbounds: []string{"de-vless"}}, "volume"); err != nil {
		t.Fatal(err)
	}
	_ = s.PutSubSettings(ctx, SubSettings{RemarkTemplate: "{remark} · {left}"})
	if set, _ := s.brandFor(ctx, "alice"); set.RemarkTemplate != "{remark} · {left}" {
		t.Fatalf("owner's template %q", set.RemarkTemplate)
	}
	for tpl, want := range map[string]string{
		"NEXOVPN|نکسو":     "NEXOVPN|نکسو | {path}",
		"{title} | {path}": "{title} | {path}",
		"":                 "{remark} · {left}", // nothing of its own: the panel's
	} {
		_ = s.PutRepBrand(ctx, "ali", RepBrand{Title: "Ali VPN", RemarkTemplate: tpl})
		if set, _ := s.brandFor(ctx, "a1"); set.RemarkTemplate != want {
			t.Fatalf("%q: got %q want %q", tpl, set.RemarkTemplate, want)
		}
	}
}

// The Mini App renames a client of the panel; the link stays.
func TestMiniAppRename(t *testing.T) {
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
	call := func(chat, path string, body any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "https://hub.example"+path, bytes.NewReader(b))
		req.Header.Set("X-Init-Data", signInitData(aliTok, `{"id":`+chat+`,"first_name":"Ali"}`, *now))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if _, r := call("600", "/app/api/m/create", map[string]any{"name": "cust", "gb": 10, "days": 30}); r["name"] != "cust" {
		t.Fatalf("create %v", r)
	}
	before, _ := s.ClientByEmail(ctx, "cust")
	if code, r := call("600", "/app/api/m/rename", map[string]any{"email": "cust", "name": " Reza.1 "}); code != 200 || r["name"] != "reza.1" {
		t.Fatalf("rename %d %v", code, r)
	}
	after, err := s.ClientByEmail(ctx, "reza.1")
	if err != nil || after.SubToken != before.SubToken || after.UUID != before.UUID || after.RepID != "ali" {
		t.Fatal("same client, same link", err)
	}
	if code, _ := call("600", "/app/api/m/rename", map[string]any{"email": "alice", "name": "mine"}); code != 404 {
		t.Fatal("another seller's client", code)
	}
	if code, _ := call("600", "/app/api/m/rename", map[string]any{"email": "reza.1", "name": "bad name!"}); code != 400 {
		t.Fatal("bad name", code)
	}
	if code, _ := call("600", "/app/api/m/rename", map[string]any{"email": "reza.1", "name": "bob"}); code == 200 {
		t.Fatal("a name in use")
	}
}
