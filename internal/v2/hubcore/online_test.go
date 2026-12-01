package hubcore

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// One window for every online view: a client the node reported within it is
// online everywhere (dashboard, list, online page), and not after it.
func TestOnlineWindowIsTheSameEverywhere(t *testing.T) {
	s, ctx := tenantStore(t)
	now := s.now().Unix()
	_, _ = s.db.Exec(`INSERT INTO online(email,node_id,ips,seen_unix) VALUES('alice','de-1','[]',?),('bob','de-1','["2.2.2.2"]',?)`,
		now-(OnlineWindow-20), now-(OnlineWindow+20))
	on, err := s.Online(ctx)
	if err != nil || len(on) != 1 || on[0].Email != "alice" || on[0].IPs == nil || len(on[0].IPs) != 0 {
		t.Fatalf("online page %+v %v", on, err)
	}
	list, _ := s.Clients(ctx)
	for _, c := range list {
		if c.Online != (c.Email == "alice") {
			t.Fatalf("client list: %s online=%v", c.Email, c.Online)
		}
	}
	o, err := s.Overview(ctx)
	if err != nil || o.OnlineUsers != 1 {
		t.Fatalf("overview %+v %v", o, err)
	}
}

// Connected shops' clients: counted per shop on the dashboard whatever the
// shop allows; listed (marked with the shop, their own name) on the owner's
// online page only when the shop lets the owner see its clients.
func TestOnlineShops(t *testing.T) {
	s, ctx := tenantStore(t)
	now := s.now().Unix()
	_, _ = s.db.Exec(`INSERT INTO online(email,node_id,ips,seen_unix) VALUES('tish+u1','de-1','[]',?),('alice','de-1','["2.2.2.2"]',?),('r1c','de-1','["3.3.3.3"]',?)`, now, now, now)

	o, err := s.Overview(ctx)
	if err != nil || o.OnlineUsers != 2 || len(o.OnlineShops) != 1 || o.OnlineShops[0].Name != "Tishtar" || o.OnlineShops[0].Online != 1 || o.OnlineTotal() != 3 {
		t.Fatalf("overview %+v %v", o, err)
	}
	if on, _ := s.Online(ctx); len(on) != 2 {
		t.Fatalf("the panel's own online list must leave shops out: %+v", on)
	}

	h := httptest.NewServer(AdminHandler(s, "admintok"))
	defer h.Close()
	get := func() []OnlineClient {
		t.Helper()
		req, _ := http.NewRequest("GET", h.URL+"/api/v2/admin/online", nil)
		req.Header.Set("Authorization", "Bearer admintok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out []OnlineClient
		if resp.StatusCode != 200 || json.Unmarshal(b, &out) != nil {
			t.Fatalf("online %d %s", resp.StatusCode, b)
		}
		return out
	}
	// Default owner_access is "summary": counted, not listed.
	for _, x := range get() {
		if x.Shop != "" || x.Email == "tish+u1" {
			t.Fatalf("a summary-only shop's client was listed: %+v", x)
		}
	}
	ten, err := s.TenantByID(ctx, "tish")
	if err != nil {
		t.Fatal(err)
	}
	ten.OwnerAccess = "read"
	if err := s.PutTenant(ctx, ten); err != nil {
		t.Fatal(err)
	}
	var shop *OnlineClient
	all := get()
	for i := range all {
		if all[i].Email == "tish+u1" {
			shop = &all[i]
		}
	}
	if len(all) != 3 || shop == nil || shop.Shop != "Tishtar" || shop.Name != "u1" || shop.IPs == nil {
		t.Fatalf("owner online page %+v", all)
	}
	// The dashboard counts are the same either way.
	if o2, _ := s.Overview(ctx); o2.OnlineTotal() != 3 {
		t.Fatalf("overview %+v", o2)
	}
}
