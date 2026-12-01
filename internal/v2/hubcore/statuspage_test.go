package hubcore

import (
	"context"
	"strconv"
	"testing"
)

// Customers see stable or upgrading only, the servers of their own
// services (or the store's before they buy), and the least loaded stable
// one suggested.
func TestCustomerStatus(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	for _, n := range [][2]string{{"de-1", "Germany"}, {"nl-1", "Netherlands"}} {
		if _, err := s.CreateNode(ctx, n[0], n[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutInboundMeta(ctx, "de-vless", "de-1", []byte(vlessTemplate), []byte(`{"public_key":"PUB","endpoints":[{"name":"DE","address":"203.0.113.10","port":18580}]}`), true); err != nil {
		t.Fatal(err)
	}
	nlTpl := []byte(`{"protocol":"vless","port":18581,"listen":"0.0.0.0","settings":{"flow":"xtls-rprx-vision"},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"dest":"example.com:443","serverNames":["example.com"],"privateKey":"test","shortIds":[""]}}}`)
	if err := s.PutInboundMeta(ctx, "nl-vless", "nl-1", nlTpl, []byte(`{"public_key":"PUB","endpoints":[{"name":"NL","address":"203.0.113.20","port":18581}]}`), true); err != nil {
		t.Fatal(err)
	}
	if err := s.PutClient(ctx, Client{Email: "alice", UUID: "u-1", Enabled: true, VolumeBytes: 10 << 30, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.TgLink(ctx, 42, "alice"); err != nil {
		t.Fatal(err)
	}
	report := func(id string, ago int64, host string) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE nodes SET last_seen_unix=?, xray_running=1, host_json=? WHERE id=?`, now.Unix()-ago, host, id); err != nil {
			t.Fatal(err)
		}
		s.status.reset()
	}
	servers := func(st CustomerStatus) map[string]StatusServer {
		out := map[string]StatusServer{}
		for _, x := range st.Servers {
			out[x.ID] = x
		}
		return out
	}

	// Nodes that never reported: upgrading.
	st := s.StatusFor(ctx, "", 99)
	if got := servers(st); len(got) != 2 || got["de-1"].Up || got["nl-1"].Up || got["de-1"].Flag != "🇩🇪" || st.Every != 5 {
		t.Fatalf("before any report: %+v", st)
	}
	// Reporting: stable, however loaded; the lighter one is suggested.
	report("de-1", 5, `{"cpu_percent":99,"online_users":900}`)
	report("nl-1", 5, `{"cpu_percent":10,"online_users":3}`)
	got := servers(s.StatusFor(ctx, "", 99))
	if !got["de-1"].Up || !got["nl-1"].Up || !got["nl-1"].Best || got["de-1"].Best {
		t.Fatalf("both up: %+v", got)
	}
	// A short hiccup stays stable; a minute without a report is upgrading.
	report("nl-1", 30, `{}`)
	if got = servers(s.StatusFor(ctx, "", 99)); !got["nl-1"].Up {
		t.Fatalf("30 s: %+v", got)
	}
	report("nl-1", statusGrace+5, `{}`)
	if got = servers(s.StatusFor(ctx, "", 99)); got["nl-1"].Up || !got["de-1"].Best {
		t.Fatalf("a minute: %+v", got)
	}
	// A tunnel down for a minute makes its node upgrading; just down does not.
	report("nl-1", 5, `{"tunnels":[{"name":"ir1","iface":"gre1","up":false,"since":`+strconv.FormatInt(now.Unix()-10, 10)+`}]}`)
	if got = servers(s.StatusFor(ctx, "", 99)); !got["nl-1"].Up {
		t.Fatalf("tunnel just down: %+v", got)
	}
	report("nl-1", 5, `{"tunnels":[{"name":"ir1","iface":"gre1","up":false,"since":`+strconv.FormatInt(now.Unix()-statusGrace-1, 10)+`}]}`)
	if got = servers(s.StatusFor(ctx, "", 99)); got["nl-1"].Up {
		t.Fatalf("tunnel down a minute: %+v", got)
	}
	// ... unless the owner hid that tunnel (another panel's).
	if err := s.HideTunnel(ctx, "nl-1", "gre1", true); err != nil {
		t.Fatal(err)
	}
	s.status.reset()
	if got = servers(s.StatusFor(ctx, "", 99)); !got["nl-1"].Up {
		t.Fatalf("hidden tunnel: %+v", got)
	}
	// The same for a tunnel without an interface (Max Dark Tunnel, BackPack).
	report("nl-1", 5, `{"tunnels":[{"name":"tu","iface":"mdt:tu","up":false,"since":`+strconv.FormatInt(now.Unix()-statusGrace-1, 10)+`}]}`)
	if got = servers(s.StatusFor(ctx, "", 99)); got["nl-1"].Up {
		t.Fatalf("mdt tunnel down: %+v", got)
	}
	if err := s.HideTunnel(ctx, "nl-1", "mdt:tu", true); err != nil {
		t.Fatal(err)
	}
	s.status.reset()
	if got = servers(s.StatusFor(ctx, "", 99)); !got["nl-1"].Up {
		t.Fatalf("hidden mdt tunnel: %+v", got)
	}
	if err := s.HideTunnel(ctx, "nl-1", "a,b", true); err == nil {
		t.Fatal("a comma would break the list")
	}

	// A customer sees only their services' servers, and their service.
	_, _ = s.db.Exec(`INSERT INTO online(email,node_id,ips,seen_unix) VALUES('alice','de-1','[]',?)`, now.Unix())
	_, _ = s.db.Exec(`INSERT INTO usage_daily(email,node_id,day,up,down) VALUES('alice','de-1',?,100,900)`, s.usageDay())
	mine := s.StatusFor(ctx, "", 42)
	if len(mine.Servers) != 1 || mine.Servers[0].ID != "de-1" || mine.Servers[0].Best {
		t.Fatalf("alice's servers: %+v", mine.Servers)
	}
	if len(mine.Services) != 1 || mine.Services[0].Name != "alice" || !mine.Services[0].Online || mine.Services[0].Server != "de-1" ||
		mine.Services[0].Today != 1000 || !mine.Services[0].Active || mine.Services[0].Left != 10<<30 {
		t.Fatalf("alice's service: %+v", mine.Services)
	}
	if other := s.StatusFor(ctx, "", 99); len(other.Services) != 0 {
		t.Fatalf("a stranger sees no service: %+v", other.Services)
	}
}
