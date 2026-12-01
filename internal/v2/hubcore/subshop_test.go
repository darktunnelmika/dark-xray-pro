package hubcore

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSubSellerManagesItsPlansInWeb: a panel a reseller sold or made sets
// its own plans in the web panel when its reseller allows it (the default),
// and not when the reseller turned it off.
func TestSubSellerManagesItsPlansInWeb(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	if err := s.PutRep(ctx, Rep{ID: "arda", Name: "Arda", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSeller(ctx, "arda", Rep{ID: "fardin", Name: "Fardin", Enabled: true}, "fardin", "fardin-password-1"); err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(AdminHandler(s, ""))
	defer h.Close()
	resp, err := http.Post(h.URL+"/api/v2/auth/login", "application/json", strings.NewReader(`{"Username":"fardin","Password":"fardin-password-1"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("login: %v %v", resp.Status, err)
	}
	cookie := resp.Cookies()[0]
	call := func(method, path, body string) (int, map[string]any) {
		req, _ := http.NewRequest(method, h.URL+path, strings.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("X-Dark-Request", "1")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		if r.StatusCode != 200 {
			out["error"] = string(raw)
		}
		return r.StatusCode, out
	}
	if _, me := call("GET", "/api/v2/auth/me", ""); me["manage_products"] != true || me["sub_seller"] != true {
		t.Fatalf("allowed by default: %v", me)
	}
	plan := `{"name":"30 GB","plan":"volume","gb":30,"days":30,"price":50000,"status":"published","inbounds":["de-vless"]}`
	if code, out := call("PUT", "/api/v2/shop/products/f30", plan); code != 200 {
		t.Fatalf("the sub-seller makes its plan: %d %v", code, out)
	}
	if err := s.PutSubPlans(ctx, "arda", SubPlans{Allow: false}); err != nil {
		t.Fatal(err)
	}
	if _, me := call("GET", "/api/v2/auth/me", ""); me["manage_products"] != false {
		t.Fatalf("turned off by its reseller: %v", me)
	}
	if code, _ := call("PUT", "/api/v2/shop/products/f31", strings.Replace(plan, "30 GB", "31 GB", 1)); code == 200 {
		t.Fatal("a sub-seller its reseller turned off must not make plans")
	}
}
