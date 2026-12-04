package hubcore

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"
)

// max_clients when making a panel: only the client cap changes, it may go past
// the template's, and it becomes the panel's ceiling for later changes.
func TestPartnerMaxClients(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	h := httptest.NewServer(AdminHandlerWith(s, "admintok", "", nil))
	defer h.Close()
	call := func(method, path, key string, body any) apiResp {
		t.Helper()
		return apiCall(t, h.URL, method, path, key, body)
	}
	if err := s.PutRep(ctx, Rep{ID: "tpl", Name: "Template", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepPolicy(ctx, "tpl", RepPolicy{MaxClients: 100, MaxDays: 30, MaxClientGB: 50, Inbounds: []string{"de-vless"},
		CanDelete: true, DenyRenew: true, PriceGB: 900}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepSale(ctx, RepSale{Packages: []RepPackage{
		{ID: "gold", Name: "Gold", GB: 500, Price: 5_000_000, AllowUnlimited: true, Units: 10, MaxClients: 200, CanDelete: true},
	}}); err != nil {
		t.Fatal(err)
	}
	all := append([]string{}, partnerScopes...)
	k, err := s.CreatePartnerKey(ctx, PartnerKeyIn{Name: "bot", MaxGB: 5000, Template: "tpl", Scopes: &all})
	if err != nil {
		t.Fatal(err)
	}

	// A program can tell the panel supports it.
	me := call("GET", "/api/v2/partner", k.Key, nil)
	feats, _ := me.JSON["features"].([]any)
	if me.Code != 200 || !slices.Contains(feats, any("max_clients")) || me.str("id") != k.ID || me.num("remaining_gb") != 5000 {
		t.Fatalf("features %d %s", me.Code, me.Raw)
	}

	capOf := func(r apiResp) (top, pol float64) {
		t.Helper()
		p, _ := r.JSON["policy"].(map[string]any)
		v, _ := p["max_clients"].(float64)
		return r.num("max_clients"), v
	}
	mk := func(id string, body map[string]any) apiResp {
		t.Helper()
		body["id"], body["name"] = id, id
		if _, ok := body["package"]; !ok {
			body["credit_gb"] = 1
		}
		return call("POST", "/api/v2/partner/reps", k.Key, body)
	}

	// Left out or 0: the template's cap.
	for i, body := range []map[string]any{{}, {"max_clients": 0}} {
		r := mk("tpl-cap-"+string(rune('a'+i)), body)
		if top, pol := capOf(r); r.Code != 200 || top != 100 || pol != 100 {
			t.Fatalf("the template's cap %d %s", r.Code, r.Raw)
		}
	}

	// Above the template: only the cap changes, every other rule is the template's.
	big := mk("big", map[string]any{"max_clients": 500})
	if top, pol := capOf(big); big.Code != 200 || top != 500 || pol != 500 {
		t.Fatalf("above the template %d %s", big.Code, big.Raw)
	}
	bp := big.JSON["policy"].(map[string]any)
	if bp["max_days"].(float64) != 30 || bp["max_client_gb"].(float64) != 50 || bp["can_delete"] != true || bp["deny_renew"] != true ||
		bp["allow_unlimited"] != false || len(bp["inbounds"].([]any)) != 1 || bp["inbounds"].([]any)[0] != "de-vless" {
		t.Fatalf("the template's other rules %v", bp)
	}
	if rp, _ := s.RepPolicyOf(ctx, "big"); rp.MaxClients != 500 || rp.PriceGB != 900 {
		t.Fatalf("stored policy %+v", rp)
	}
	if tp, _ := s.RepPolicyOf(ctx, "tpl"); tp.MaxClients != 100 {
		t.Fatalf("the template itself is untouched: %+v", tp)
	}

	// Below the template.
	if r := mk("small", map[string]any{"max_clients": 20}); r.Code != 200 || r.num("max_clients") != 20 {
		t.Fatalf("below the template %d %s", r.Code, r.Raw)
	}

	// Refused: out of range, or both ways at once.
	for _, body := range []map[string]any{{"max_clients": -1}, {"max_clients": 1_000_001}, {"max_clients": 300, "policy": map[string]any{"max_clients": 10}}} {
		if r := mk("bad", body); r.Code != 422 || r.str("code") != codeValidation {
			t.Fatalf("%v: %d %s", body, r.Code, r.Raw)
		}
	}
	if _, err := s.RepPolicyOf(ctx, "bad"); err == nil {
		t.Fatal("a refused request made a panel")
	}
	// The old way still works: policy.max_clients alone, only tighter.
	if r := mk("old", map[string]any{"max_clients": 0, "policy": map[string]any{"max_clients": 10}}); r.Code != 200 || r.num("max_clients") != 10 {
		t.Fatalf("policy.max_clients %d %s", r.Code, r.Raw)
	}
	if r := mk("old2", map[string]any{"policy": map[string]any{"max_clients": 900}}); r.Code != 200 || r.num("max_clients") != 100 {
		t.Fatalf("policy.max_clients stays under the template: %d %s", r.Code, r.Raw)
	}

	// The panel's ceiling is now 500: PATCH moves the cap under it, never past it.
	for _, c := range []struct{ send, want float64 }{{800, 500}, {200, 200}, {500, 500}, {0, 500}} {
		r := call("PATCH", "/api/v2/partner/reps/big", k.Key, map[string]any{"policy": map[string]any{"max_clients": c.send}})
		if top, pol := capOf(r); r.Code != 200 || top != c.want || pol != c.want {
			t.Fatalf("patch %v: %d %s", c.send, r.Code, r.Raw)
		}
	}

	// Read back: one panel and the list.
	if r := call("GET", "/api/v2/partner/reps/big", k.Key, nil); r.Code != 200 || r.num("max_clients") != 500 {
		t.Fatalf("get %d %s", r.Code, r.Raw)
	}
	l := call("GET", "/api/v2/partner/reps", k.Key, nil)
	found := false
	for _, x := range l.List {
		m := x.(map[string]any)
		if _, ok := m["max_clients"]; !ok {
			t.Fatalf("every panel has max_clients: %v", m)
		}
		if m["id"] == "small" {
			found = m["max_clients"].(float64) == 20
		}
	}
	if !found {
		t.Fatalf("list %s", l.Raw)
	}

	// With a package: 0 keeps the package's cap, a number replaces only it.
	if r := mk("pkg-a", map[string]any{"package": "gold"}); r.Code != 200 || r.num("max_clients") != 200 {
		t.Fatalf("the package's cap %d %s", r.Code, r.Raw)
	}
	pk := mk("pkg-b", map[string]any{"package": "gold", "max_clients": 1000})
	if pk.Code != 200 || pk.num("max_clients") != 1000 || pk.JSON["policy"].(map[string]any)["allow_unlimited"] != true || pk.num("units") != 10 {
		t.Fatalf("package with max_clients %d %s", pk.Code, pk.Raw)
	}
}
