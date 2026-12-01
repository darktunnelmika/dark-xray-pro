package nodeagent

import (
	"context"
	"testing"
	"time"
)

func TestIPTrackerParsesAccessLog(t *testing.T) {
	tr := NewIPTracker()
	now := time.Unix(1_800_000_000, 0)
	tr.now = func() time.Time { return now }
	// Split writes, IPv6, a non-access line and loopback.
	tr.Write([]byte("2026/11/14 07:17:15.104437 from 198.51.100.20:47782 accepted tcp:api.ipify.org:443 [uk-reality >> direct] email: alice\n2026/11/14 from [2001:db8::5]:443 accep"))
	tr.Write([]byte("ted tcp:x.com:443 [r >> direct] email: alice\n[Warning] core: Xray started\nfrom 127.0.0.1:5 accepted tcp:127.0.0.1:10085 [api -> api]\n"))
	tr.Write([]byte("from udp:198.51.100.2:9999 accepted udp:8.8.8.8:53 [hy >> direct] email: bob\n"))
	on := tr.Online()
	if len(on["alice"]) != 2 || on["alice"][0] != "198.51.100.20" || on["alice"][1] != "2001:db8::5" || len(on["bob"]) != 1 {
		t.Fatalf("online %v", on)
	}
	now = now.Add(2 * time.Minute)
	if len(tr.Online()) != 0 {
		t.Fatal("addresses past the window still online")
	}
	ts := &TrackedStats{StatsSource: &fakeStats{}, Tracker: tr}
	tr.Write([]byte("from 203.0.113.7:1 accepted tcp:a:1 [x >> direct] email: carol\n"))
	got, _ := ts.OnlineIPs(context.Background())
	if len(got["carol"]) != 1 {
		t.Fatalf("tracked %v", got)
	}
	if _, ok := unwrapStats(ts).(*fakeStats); !ok {
		t.Fatal("unwrap must reach the inner source")
	}
}

// A tunnel that ends on the node (BackPack, Backhaul…) hands its users to
// Xray from 127.0.0.1: they are online, with no address of their own.
func TestIPTrackerLocalTunnelUsersAreOnlineWithoutAddress(t *testing.T) {
	tr := NewIPTracker()
	now := time.Unix(1_800_000_000, 0)
	tr.now = func() time.Time { return now }
	tr.Write([]byte("from 127.0.0.1:40112 accepted tcp:a.com:443 [fi >> direct] email: tun1\n"))
	tr.Write([]byte("from [::ffff:127.0.0.1]:40113 accepted tcp:b.com:443 [fi >> direct] email: tun2\n"))
	tr.Write([]byte("from [::1]:40114 accepted tcp:c.com:443 [fi >> direct] email: tun3\n"))
	tr.Write([]byte("from 127.0.0.1:40115 accepted tcp:d.com:443 [fi >> direct] email: mixed\nfrom 198.51.100.9:5 accepted tcp:d.com:443 [fi >> direct] email: mixed\n"))
	on := tr.Online()
	for _, e := range []string{"tun1", "tun2", "tun3"} {
		ips, ok := on[e]
		if !ok || ips == nil || len(ips) != 0 {
			t.Fatalf("%s: online %v (present %v), want online with no address", e, ips, ok)
		}
	}
	if got := on["mixed"]; len(got) != 1 || got[0] != "198.51.100.9" {
		t.Fatalf("mixed %v: the tunnel's address must never be listed", got)
	}
	now = now.Add(2 * time.Minute)
	if on := tr.Online(); len(on) != 0 {
		t.Fatalf("tunnel users past the window still online: %v", on)
	}
	// Xray's own online list with only the tunnel's address.
	st := &TrackedStats{StatsSource: &fakeStats{online: map[string][]string{"tun4": {"127.0.0.1"}, "real": {"127.0.0.1", "203.0.113.5"}}}, Tracker: tr}
	got, _ := st.OnlineIPs(context.Background())
	if ips, ok := got["tun4"]; !ok || len(ips) != 0 {
		t.Fatalf("tun4 %v %v", ips, ok)
	}
	if ips := got["real"]; len(ips) != 1 || ips[0] != "203.0.113.5" {
		t.Fatalf("real %v", ips)
	}
}
