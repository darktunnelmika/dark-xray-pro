package hubcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
)

// A partner key picks pay-by-traffic per panel: on create, and on or off
// later as the owner's billing switch does (unused prepaid volume comes back
// as credit, which the key cannot take back); lists show it and the debt.
func TestPartnerUsageBilling(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	h := httptest.NewServer(AdminHandlerWith(s, "admintok", "", nil))
	defer h.Close()
	call := func(method, path, key string, body any) apiResp {
		t.Helper()
		return apiCall(t, h.URL, method, path, key, body)
	}
	all := append([]string{}, partnerScopes...)
	k, err := s.CreatePartnerKey(ctx, PartnerKeyIn{Name: "bot", MaxGB: 100, Scopes: &all})
	if err != nil {
		t.Fatal(err)
	}
	if r := call("GET", "/api/v2/partner", k.Key, nil); !slices.Contains(r.JSON["features"].([]any), any("usage_billing")) {
		t.Fatalf("features %s", r.Raw)
	}
	// Made pay-by-traffic, or not (left out: as the template, here prepaid).
	u := call("POST", "/api/v2/partner/reps", k.Key, map[string]any{"id": "pu", "name": "Usage", "username": "pu-login", "credit_gb": 10, "usage_billing": true, "low_credit_gb": 7})
	if u.Code != 200 || u.JSON["usage_billing"] != true || u.num("usage_debt_gb") != 0 || !s.RepUsageBilling(ctx, "pu") {
		t.Fatalf("create usage %d %s", u.Code, u.Raw)
	}
	p := call("POST", "/api/v2/partner/reps", k.Key, map[string]any{"id": "pp", "name": "Prepaid", "credit_gb": 10})
	if p.Code != 200 || p.JSON["usage_billing"] != false || s.RepUsageBilling(ctx, "pp") {
		t.Fatalf("create prepaid %d %s", p.Code, p.Raw)
	}
	if r := call("GET", "/api/v2/partner/reps/pu", k.Key, nil); r.JSON["usage_billing"] != true {
		t.Fatalf("get %s", r.Raw)
	}
	// A prepaid client of 4 GB, then switched on: the 4 GB come back.
	if err := s.RepPutClient(ctx, "pp", "pp", Client{Email: "pp-c1", Enabled: true, VolumeBytes: 4 << 30, DurationSeconds: 86400, Inbounds: []string{"de-vless"}}, "volume"); err != nil {
		t.Fatal(err)
	}
	if got := s.RepCredit(ctx, "pp"); got != 6<<30 {
		t.Fatalf("credit after sale %d", got>>30)
	}
	r := call("PATCH", "/api/v2/partner/reps/pp", k.Key, map[string]any{"usage_billing": true})
	if r.Code != 200 || r.JSON["usage_billing"] != true || r.num("credit_gb") != 10 || !s.RepUsageBilling(ctx, "pp") {
		t.Fatalf("switch on %d %s", r.Code, r.Raw)
	}
	if gb, _ := s.partnerGivenTo(ctx, k.ID, "pp"); gb != 10<<30 {
		t.Fatalf("credit given back counted as the key's: %d", gb>>30)
	}
	// The same value again changes nothing; off goes back to prepaid.
	if r := call("PATCH", "/api/v2/partner/reps/pp", k.Key, map[string]any{"usage_billing": true}); r.Code != 200 || r.num("credit_gb") != 10 {
		t.Fatalf("again %d %s", r.Code, r.Raw)
	}
	if r := call("PATCH", "/api/v2/partner/reps/pp", k.Key, map[string]any{"usage_billing": false}); r.Code != 200 || r.JSON["usage_billing"] != false || s.RepUsageBilling(ctx, "pp") {
		t.Fatalf("switch off %d %s", r.Code, r.Raw)
	}
	// The list carries both fields.
	l := call("GET", "/api/v2/partner/reps", k.Key, nil)
	items := l.List
	if l.Code != 200 || len(items) != 2 {
		t.Fatalf("list %d %s", l.Code, l.Raw)
	}
	for _, it := range items {
		m := it.(map[string]any)
		if _, ok := m["usage_billing"]; !ok {
			t.Fatalf("list item without usage_billing: %v", m)
		}
		if _, ok := m["usage_debt_gb"]; !ok {
			t.Fatalf("list item without usage_debt_gb: %v", m)
		}
	}
	// An attached panel can be switched by the key too.
	if err := s.PutRep(ctx, Rep{ID: "hand", Name: "By hand", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if a := call("POST", "/api/v2/admin/partner-keys/"+k.ID+"/reps", "admintok", map[string]any{"rep_id": "hand"}); a.Code != 200 {
		t.Fatalf("attach %d %s", a.Code, a.Raw)
	}
	if r := call("PATCH", "/api/v2/partner/reps/hand", k.Key, map[string]any{"usage_billing": true}); r.Code != 200 || !s.RepUsageBilling(ctx, "hand") {
		t.Fatalf("attached switch %d %s", r.Code, r.Raw)
	}
	// The owner's switch tells the key.
	if r := call("PUT", "/api/v2/admin/reps/hand/billing", "admintok", map[string]any{"usage": false}); r.Code != 200 || s.RepUsageBilling(ctx, "hand") {
		t.Fatalf("owner switch %d %s", r.Code, r.Raw)
	}
	// Events: none for a panel born pay-by-traffic, one per real switch,
	// whoever made it (the key, the owner, the panel itself in the bot).
	if _, err := s.SetRepUsageBilling(ctx, "tg:1", "pu", false); err != nil {
		t.Fatal(err)
	}
	ev := call("GET", "/api/v2/partner/events?types=panel.billing_changed&limit=100", k.Key, nil)
	var on []any
	for _, e := range ev.JSON["items"].([]any) {
		m := e.(map[string]any)
		d, _ := m["data"].(map[string]any)
		on = append(on, d["id"], d["usage_billing"])
	}
	// pp on (key), pp off (key), hand on (key), hand off (owner), pu off (bot)
	if fmt.Sprint(on) != "[pp true pp false hand true hand false pu false]" {
		t.Fatalf("billing events %v\n%s", on, ev.Raw)
	}

	// A refused switch changes nothing else of the same request: a
	// pay-by-traffic panel with a 50 GB client and 10 GB of credit cannot go
	// back to prepaid (the unused volume would be paid again).
	if r := call("PATCH", "/api/v2/partner/reps/pp", k.Key, map[string]any{"usage_billing": true}); r.Code != 200 {
		t.Fatalf("on again %d %s", r.Code, r.Raw)
	}
	if err := s.RepPutClient(ctx, "pp", "pp", Client{Email: "pp-big", Enabled: true, VolumeBytes: 50 << 30, DurationSeconds: 86400, Inbounds: []string{"de-vless"}}, "volume"); err != nil {
		t.Fatal(err)
	}
	r = call("PATCH", "/api/v2/partner/reps/pp", k.Key, map[string]any{"usage_billing": false, "name": "Renamed", "note": "n2"})
	if r.Code < 400 {
		t.Fatalf("off with too little credit was allowed: %d %s", r.Code, r.Raw)
	}
	if g := call("GET", "/api/v2/partner/reps/pp", k.Key, nil); g.str("name") != "Prepaid" || g.str("note") == "n2" || g.JSON["usage_billing"] != true {
		t.Fatalf("a refused switch still changed the panel: %s", g.Raw)
	}

	// Admin list: sign-in names and the alert level, without a call per reseller.
	a := call("GET", "/api/v2/admin/reps", "admintok", nil)
	var reps []map[string]any
	if err := json.Unmarshal(a.Raw, &reps); err != nil || a.Code != 200 {
		t.Fatalf("admin reps %d %s", a.Code, a.Raw)
	}
	found := false
	for _, rp := range reps {
		names, ok := rp["Usernames"].([]any)
		if !ok {
			t.Fatalf("Usernames missing or null: %v", rp)
		}
		if _, ok := rp["LowCreditGB"]; !ok {
			t.Fatalf("LowCreditGB missing: %v", rp)
		}
		if rp["ID"] == "pu" {
			found = true
			if !slices.Contains(names, any("pu-login")) || rp["LowCreditGB"] != float64(7) {
				t.Fatalf("pu: %v", rp)
			}
		}
		if rp["ID"] == "pp" && rp["LowCreditGB"] != float64(defaultLowCreditGB) {
			t.Fatalf("pp default alert: %v", rp)
		}
	}
	if !found {
		t.Fatal("pu not listed")
	}
	if one := call("GET", "/api/v2/admin/reps/pu", "admintok", nil); one.Code != 200 || one.JSON["LowCreditGB"] != float64(7) {
		t.Fatalf("admin rep %d %s", one.Code, one.Raw)
	}
}
