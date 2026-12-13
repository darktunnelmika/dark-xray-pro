package hubcore

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"
)

// The owner gives a partner key a panel made by hand: only what the key adds
// later counts in its limit, the panel's rules are its ceiling, the key
// cannot delete it or take back the owner's credit, and only the owner
// attaches and detaches.
func TestPartnerAttach(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	h := httptest.NewServer(AdminHandlerWith(s, "admintok", "", nil))
	defer h.Close()
	call := func(method, path, key string, body any) apiResp {
		t.Helper()
		return apiCall(t, h.URL, method, path, key, body)
	}
	// A reseller made by hand, with 100 GB from the owner and rules of its own.
	if err := s.PutRep(ctx, Rep{ID: "hand", Name: "By hand", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepPolicy(ctx, "hand", RepPolicy{MaxClients: 50, MaxDays: 30, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AdjustCredit(ctx, "owner", "hand", 100<<30, 0, "by hand"); err != nil {
		t.Fatal(err)
	}
	all := append([]string{}, partnerScopes...)
	k, err := s.CreatePartnerKey(ctx, PartnerKeyIn{Name: "bot", MaxGB: 50, Scopes: &all})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreatePartnerKey(ctx, PartnerKeyIn{Name: "other", MaxGB: 50, Scopes: &all})
	if err != nil {
		t.Fatal(err)
	}
	attach := func(keyID, rep, ref string) apiResp {
		t.Helper()
		return call("POST", "/api/v2/admin/partner-keys/"+keyID+"/reps", "admintok", map[string]any{"rep_id": rep, "external_ref": ref, "note": "old customer"})
	}

	// Not the key's yet, and the key cannot take it: admin routes refuse it.
	if r := call("GET", "/api/v2/partner/reps/hand", k.Key, nil); r.Code != 404 {
		t.Fatalf("before: %d %s", r.Code, r.Raw)
	}
	if r := call("POST", "/api/v2/admin/partner-keys/"+k.ID+"/reps", k.Key, map[string]any{"rep_id": "hand"}); r.Code != 401 && r.Code != 403 {
		t.Fatalf("a key attached a panel itself: %d %s", r.Code, r.Raw)
	}
	if r := call("GET", "/api/v2/partner", k.Key, nil); !slices.Contains(r.JSON["features"].([]any), any("attached")) {
		t.Fatalf("features %s", r.Raw)
	}

	a := attach(k.ID, "hand", "order-7")
	if a.Code != 200 || a.str("id") != "hand" || a.JSON["attached"] != true || a.str("external_ref") != "order-7" || a.str("note") != "old customer" || a.num("credit_gb") != 100 {
		t.Fatalf("attach %d %s", a.Code, a.Raw)
	}
	// Refusals.
	if err := s.PutSeller(ctx, "hand", Rep{ID: "kid", Name: "Kid", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRep(ctx, Rep{ID: "boss", Name: "Boss", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutResaleOwner(ctx, "boss", true, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRep(ctx, Rep{ID: "sold", Name: "Sold", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPanelSeller(ctx, "sold", "boss"); err != nil {
		t.Fatal(err)
	}
	if r := call("POST", "/api/v2/partner/reps", k.Key, map[string]any{"name": "Made", "external_ref": "order-8"}); r.Code != 200 {
		t.Fatalf("make %d %s", r.Code, r.Raw)
	}
	for _, c := range []struct {
		key, rep, ref string
		code          int
	}{
		{k.ID, "hand", "", 409},        // already this key's
		{other.ID, "hand", "", 409},    // another key's
		{"nokey", "boss", "", 404},     // no such key
		{k.ID, "ghost", "", 404},       // no such reseller
		{k.ID, "kid", "", 422},         // a sub-seller
		{k.ID, "sold", "", 422},        // a panel another reseller sold
		{k.ID, "boss", "order-8", 409}, // the key's ref for another panel
		{other.ID, "", "", 404},        // no reseller named
	} {
		if r := attach(c.key, c.rep, c.ref); r.Code != c.code {
			t.Fatalf("attach %s to %s: %d %s, want %d", c.rep, c.key, r.Code, r.Raw, c.code)
		}
	}

	// The owner's 100 GB are not counted in the key's limit; what it adds is.
	if r := call("GET", "/api/v2/partner", k.Key, nil); r.num("given_gb") != 0 {
		t.Fatalf("given after attach %s", r.Raw)
	}
	if r := call("POST", "/api/v2/partner/reps/hand/credit", k.Key, map[string]any{"credit_gb": 20}); r.Code != 200 || r.num("credit_gb") != 120 {
		t.Fatalf("credit %d %s", r.Code, r.Raw)
	}
	if r := call("GET", "/api/v2/partner", k.Key, nil); r.num("given_gb") != 20 {
		t.Fatalf("given after credit %s", r.Raw)
	}
	// It takes back only what it added.
	if r := call("POST", "/api/v2/partner/reps/hand/credit/revoke", k.Key, map[string]any{"credit_gb": 30}); r.Code != 403 {
		t.Fatalf("took back the owner's credit: %d %s", r.Code, r.Raw)
	}
	if r := call("POST", "/api/v2/partner/reps/hand/credit/revoke", k.Key, map[string]any{"credit_gb": 20}); r.Code != 200 || r.num("credit_gb") != 100 {
		t.Fatalf("revoke %d %s", r.Code, r.Raw)
	}
	if r := call("GET", "/api/v2/partner", k.Key, nil); r.num("given_gb") != 0 {
		t.Fatalf("given after revoke %s", r.Raw)
	}
	// Its rules now are the ceiling: tighter is fine, looser is held at them.
	pol := func(r apiResp) float64 { v, _ := r.JSON["policy"].(map[string]any)["max_clients"].(float64); return v }
	if r := call("PATCH", "/api/v2/partner/reps/hand", k.Key, map[string]any{"policy": map[string]any{"max_clients": 80}}); r.Code != 200 || pol(r) != 50 {
		t.Fatalf("looser %d %s", r.Code, r.Raw)
	}
	if r := call("PATCH", "/api/v2/partner/reps/hand", k.Key, map[string]any{"policy": map[string]any{"max_clients": 40}}); r.Code != 200 || pol(r) != 40 {
		t.Fatalf("tighter %d %s", r.Code, r.Raw)
	}
	// It cannot delete it; renewing works.
	if r := call("DELETE", "/api/v2/partner/reps/hand?clients=1", k.Key, nil); r.Code != 403 {
		t.Fatalf("deleted an attached panel: %d %s", r.Code, r.Raw)
	}
	if r := call("POST", "/api/v2/partner/reps/hand/renew", k.Key, map[string]any{"days": 30}); r.Code != 200 {
		t.Fatalf("renew %d %s", r.Code, r.Raw)
	}
	// The owner turning it off tells the key.
	if r := call("POST", "/api/v2/admin/reps/hand/disable", "admintok", nil); r.Code != 200 || r.JSON["enabled"] != false {
		t.Fatalf("disable %d %s", r.Code, r.Raw)
	}
	ev := call("GET", "/api/v2/partner/events?limit=500", k.Key, nil)
	var kinds []string
	for _, e := range ev.JSON["items"].([]any) {
		kinds = append(kinds, e.(map[string]any)["event"].(string))
	}
	if !slices.Contains(kinds, "panel.attached") || !slices.Contains(kinds, "panel.disabled") {
		t.Fatalf("events %v", kinds)
	}

	// The owner sees whose it is.
	if l := call("GET", "/api/v2/admin/partner-keys/"+k.ID+"/reps", "admintok", nil); l.Code != 200 || len(l.List) != 2 {
		t.Fatalf("list %d %s", l.Code, l.Raw)
	}
	rg := call("GET", "/api/v2/admin/rep-groups", "admintok", nil)
	found := false
	for _, x := range rg.JSON["reps"].([]any) {
		m := x.(map[string]any)
		if m["id"] == "hand" {
			found = m["pkey"] == k.ID && m["group"] == RepGroupAPI
		}
	}
	if !found {
		t.Fatalf("rep-groups %s", rg.Raw)
	}

	// Detaching: the panel and its credit stay, the key loses it.
	if r := call("DELETE", "/api/v2/admin/partner-keys/"+other.ID+"/reps/hand", "admintok", nil); r.Code != 404 {
		t.Fatalf("detach from the wrong key: %d %s", r.Code, r.Raw)
	}
	if r := call("DELETE", "/api/v2/admin/partner-keys/"+k.ID+"/reps/hand", "admintok", nil); r.Code != 200 {
		t.Fatalf("detach %d %s", r.Code, r.Raw)
	}
	if r := call("GET", "/api/v2/partner/reps/hand", k.Key, nil); r.Code != 404 {
		t.Fatalf("still the key's: %d", r.Code)
	}
	if rep, err := s.RepByID(ctx, "hand"); err != nil || rep.VolumeCredit != 100<<30 {
		t.Fatalf("after detach %+v %v", rep, err)
	}
	if r := attach(other.ID, "hand", "order-7"); r.Code != 200 {
		t.Fatalf("attach to the other key: %d %s", r.Code, r.Raw)
	}
}

// The admin reseller routes: one reseller, a change that never makes one,
// on/off on their own, and credit added once per Idempotency-Key.
func TestAdminRepsAPIFixes(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	h := httptest.NewServer(AdminHandlerWith(s, "admintok", "", nil))
	defer h.Close()
	call := func(method, path string, body any, extra ...string) apiResp {
		t.Helper()
		return apiCall(t, h.URL, method, path, "admintok", body, extra...)
	}
	if err := s.PutRep(ctx, Rep{ID: "shop", Name: "Shop", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if r := call("GET", "/api/v2/admin/reps/shop", nil); r.Code != 200 || r.str("Name") != "Shop" || r.JSON["Enabled"] != true {
		t.Fatalf("one %d %s", r.Code, r.Raw)
	}
	if r := call("GET", "/api/v2/admin/reps/ghost", nil); r.Code != 404 {
		t.Fatalf("one missing %d", r.Code)
	}
	if r := call("GET", "/api/v2/admin/reps/overview", nil); r.Code != 200 {
		t.Fatalf("overview %d", r.Code)
	}

	// PUT never makes a reseller, and keeps what was not sent.
	if r := call("PUT", "/api/v2/admin/reps/ghost", map[string]any{"Name": "Ghost", "Enabled": true}); r.Code != 404 {
		t.Fatalf("put missing %d", r.Code)
	}
	if _, err := s.RepByID(ctx, "ghost"); err == nil {
		t.Fatal("PUT made a reseller")
	}
	if r := call("PUT", "/api/v2/admin/reps/shop", map[string]any{"Enabled": false}); r.Code != 200 {
		t.Fatalf("put %d %s", r.Code, r.Raw)
	}
	if rep, _ := s.RepByID(ctx, "shop"); rep.Name != "Shop" || rep.Enabled {
		t.Fatalf("after off %+v", rep)
	}
	if r := call("PUT", "/api/v2/admin/reps/shop", map[string]any{"Name": "Shop 2"}); r.Code != 200 {
		t.Fatalf("put name %d", r.Code)
	}
	if rep, _ := s.RepByID(ctx, "shop"); rep.Name != "Shop 2" || rep.Enabled {
		t.Fatalf("after rename %+v", rep)
	}

	// On and off without the rest.
	if r := call("POST", "/api/v2/admin/reps/shop/enable", nil); r.Code != 200 || r.JSON["enabled"] != true {
		t.Fatalf("enable %d %s", r.Code, r.Raw)
	}
	if rep, _ := s.RepByID(ctx, "shop"); rep.Name != "Shop 2" || !rep.Enabled {
		t.Fatalf("after enable %+v", rep)
	}
	if r := call("POST", "/api/v2/admin/reps/ghost/disable", nil); r.Code != 404 {
		t.Fatalf("disable missing %d", r.Code)
	}

	// Credit: the same Idempotency-Key adds once and answers the same.
	credit := func(ik string, gb float64) apiResp {
		t.Helper()
		if ik == "" {
			return call("POST", "/api/v2/admin/reps/shop/credit", map[string]any{"VolumeGB": gb})
		}
		return call("POST", "/api/v2/admin/reps/shop/credit", map[string]any{"VolumeGB": gb}, "Idempotency-Key", ik)
	}
	gb := func() int64 { rep, _ := s.RepByID(ctx, "shop"); return rep.VolumeCredit >> 30 }
	if r := credit("order-1", 5); r.Code != 200 || gb() != 5 {
		t.Fatalf("credit %d %s %d", r.Code, r.Raw, gb())
	}
	if r := credit("order-1", 5); r.Code != 200 || r.Header.Get("Idempotent-Replayed") != "true" || gb() != 5 {
		t.Fatalf("sent again %d %s %d", r.Code, r.Raw, gb())
	}
	if r := credit("order-1", 7); r.Code != 422 || gb() != 5 {
		t.Fatalf("same key, other body %d %d", r.Code, gb())
	}
	if r := credit("", 5); r.Code != 200 || gb() != 10 {
		t.Fatalf("no key %d %d", r.Code, gb())
	}
	if r := call("POST", "/api/v2/admin/reps/ghost/credit", map[string]any{"VolumeGB": 1}, "Idempotency-Key", "x1"); r.Code != 404 {
		t.Fatalf("credit missing %d", r.Code)
	}
}
