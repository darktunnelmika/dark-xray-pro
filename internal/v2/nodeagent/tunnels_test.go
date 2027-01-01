package nodeagent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

func TestParsePing(t *testing.T) {
	rtt, loss, err := parsePing("3 packets transmitted, 3 received, 0% packet loss, time 602ms\nrtt min/avg/max/mdev = 41.2/42.75/44.1/1.2 ms\n")
	if err != nil || rtt != 42.75 || loss != 0 {
		t.Fatal(rtt, loss, err)
	}
	if _, loss, err := parsePing("3 packets transmitted, 0 received, 100% packet loss, time 2050ms\n"); err != nil || loss != 100 {
		t.Fatal(loss, err)
	}
	if _, _, err := parsePing("ping: SO_BINDTODEVICE: No such device"); err == nil {
		t.Fatal("no summary = error")
	}
}

func TestP2PPeer(t *testing.T) {
	cases := map[string]string{"10.77.10.2/30": "10.77.10.1", "10.77.10.1/30": "10.77.10.2", "172.20.0.0/31": "172.20.0.1", "172.20.0.1/31": "172.20.0.0",
		"100.64.3.6/30": "100.64.3.5", "172.16.0.2/32": "", "10.0.0.5/24": "", "82.47.63.165/30": ""}
	for in, want := range cases {
		ip, n, _ := net.ParseCIDR(in)
		n.IP = ip
		if got := p2pPeer(n); got != want {
			t.Errorf("%s: %q want %q", in, got, want)
		}
	}
}

func TestTunPeer(t *testing.T) {
	cases := map[string]string{"10.10.66.2/24": "10.10.66.1", "10.10.66.1/24": "10.10.66.2", "172.16.0.2/32": "", "8.8.8.2/24": ""}
	for in, want := range cases {
		ip, n, _ := net.ParseCIDR(in)
		n.IP = ip
		if got := tunPeer(n); got != want {
			t.Errorf("%s: %q want %q", in, got, want)
		}
	}
}

func TestTunnelMonitorDownAfterTwoMisses(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "poland"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "poland", "meta.conf"), []byte("NAME=poland\nIFNAME=dgr1\nREMOTE_TUN=10.77.10.1\nREMOTE_PUBLIC=\"5.6.7.8\"\n"), 0o600)
	answer := true
	m := &TunnelMonitor{GREDir: dir, state: map[string]*tunState{}, Ping: func(ctx context.Context, iface, peer string) (float64, float64, error) {
		if iface != "dgr1" || peer != "10.77.10.1" {
			return 0, 0, nil // other interfaces of the test machine
		}
		if answer {
			return 40, 0, nil
		}
		return 0, 100, errors.New("timeout")
	}}
	get := func() (out struct {
		up   bool
		rtt  float64
		seen bool
	}) {
		for _, x := range m.Snapshot() {
			if x.Name == "poland" {
				out.up, out.rtt, out.seen = x.Up, x.RTTms, true
				if x.Remote != "5.6.7.8" || x.Iface != "dgr1" {
					t.Fatalf("meta: %+v", x)
				}
			}
		}
		return
	}
	m.Probe(context.Background())
	if g := get(); !g.seen || !g.up || g.rtt != 40 {
		t.Fatalf("first: %+v", g)
	}
	answer = false
	m.Probe(context.Background())
	if g := get(); !g.up {
		t.Fatal("one miss is not down")
	}
	m.Probe(context.Background())
	if g := get(); g.up {
		t.Fatal("two misses = down")
	}
	answer = true
	m.Probe(context.Background())
	if g := get(); !g.up || g.rtt != 40 {
		t.Fatalf("back: %+v", g)
	}
}

func TestTunnelFirstProbeDecides(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "x"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "x", "meta.conf"), []byte("NAME=x\nIFNAME=dgrx\nREMOTE_TUN=10.77.10.1\n"), 0o600)
	m := &TunnelMonitor{GREDir: dir, state: map[string]*tunState{}, Ping: func(ctx context.Context, iface, peer string) (float64, float64, error) {
		if iface == "dgrx" {
			return 0, 100, errors.New("timeout")
		}
		return 0, 0, nil
	}}
	m.Probe(context.Background())
	for _, x := range m.Snapshot() {
		if x.Name == "x" && x.Up {
			t.Fatalf("a tunnel down from the start shows up: %+v", x)
		}
	}
}

// A Max Dark Tunnel TCP tunnel has no interface: it is listed from its
// status file, up while that says connected, gone once the file goes stale.
func TestTunnelMonitorMDTStatus(t *testing.T) {
	run, conf := t.TempDir(), t.TempDir()
	write := func(name, state, transport string, age int64) {
		_ = os.WriteFile(filepath.Join(run, name+".json"), []byte(fmt.Sprintf(
			`{"loss":-1,"peer":"5.6.7.8","sessions":4,"state":%q,"transport":%q,"updated":%d}`, state, transport, time.Now().Unix()-age)), 0o600)
	}
	_ = os.WriteFile(filepath.Join(conf, "tu.json"), []byte(`{"name":"tu","psk":"x","transport":"tcp"}`), 0o600)
	m := &TunnelMonitor{GREDir: t.TempDir(), MDTRun: run, MDTConf: conf, state: map[string]*tunState{},
		Ping: func(ctx context.Context, iface, peer string) (float64, float64, error) {
			if strings.HasPrefix(iface, "mdt:") {
				t.Fatalf("a tunnel without an interface is never pinged: %s", iface)
			}
			return 1, 0, nil
		}}
	find := func(name string) (wire.Tunnel, bool) {
		for _, x := range m.Snapshot() {
			if x.Name == name {
				return x, true
			}
		}
		return wire.Tunnel{}, false
	}
	write("tu", "connected", "tcp", 2)
	write("old", "connecting", "tun/icmp", 900) // its service was stopped long ago
	m.Probe(context.Background())
	x, ok := find("tu")
	if !ok || !x.Up || x.Remote != "5.6.7.8" || x.Iface != "mdt:tu" || x.Loss != 0 {
		t.Fatalf("%+v %v", x, ok)
	}
	if _, ok := find("old"); ok {
		t.Fatal("a stale status file is not a tunnel")
	}
	write("tu", "connecting", "tcp", 1)
	m.Probe(context.Background())
	m.Probe(context.Background())
	if x, _ := find("tu"); x.Up {
		t.Fatal("not connected twice in a row = down")
	}
	write("tu", "connected", "tcp", 1)
	m.Probe(context.Background())
	if x, _ := find("tu"); !x.Up {
		t.Fatal("back up")
	}
	write("tu", "connected", "tcp", 600)
	m.Probe(context.Background())
	if _, ok := find("tu"); ok {
		t.Fatal("gone once its status stops being written")
	}
}

// BackPack and BackPack Premium hand users to Xray locally: no interface to
// ping, so each tunnel's own word on being connected is used.
func TestTunnelMonitorBackpack(t *testing.T) {
	bp := t.TempDir()
	writeBP := func(name, peer string, connected bool, age time.Duration) {
		_ = os.WriteFile(filepath.Join(bp, name+".metrics.json"), []byte(fmt.Sprintf(
			`{"name":%q,"transport":"wssmux","role":"client","taken":%q,"uptime":"4h","peer":%q,"connected":%v,"runtime":{},"pool":{}}`,
			name, time.Now().Add(-age).UTC().Format(time.RFC3339Nano), peer, connected)), 0o644)
	}
	writeBP("server-2443-kharej", "192.0.2.30:2443", true, 5*time.Second)
	_ = os.WriteFile(filepath.Join(bp, "server-3054-kharej.metrics.json"), []byte(fmt.Sprintf(
		`{"name":"server-3054-kharej","transport":"wssmux","role":"client","taken":%q,"uptime":"21h11m0s","peer":"192.0.2.67:3054","connected":true,`+
			`"pool":{"live":22,"target":64,"configured":64},"wsmux_data":{"routes":[{"endpoint":"a","failures":3},{"endpoint":"b","failures":2}]},"runtime":{}}`,
		time.Now().UTC().Format(time.RFC3339Nano))), 0o644)
	writeBP("server-9000-kharej", "203.0.113.9:9000", false, 5*time.Second)
	writeBP("gone", "203.0.113.8:1", true, time.Hour) // its service no longer writes
	// A kernel GRE tunnel: its interface is pinged instead, never listed from metrics.
	_ = os.WriteFile(filepath.Join(bp, "bpk-nl85.metrics.json"), []byte(fmt.Sprintf(
		`{"name":"bpk-nl85","transport":"kernel-gre","taken":%q,"uptime":"51m30s"}`, time.Now().UTC().Format(time.RFC3339Nano))), 0o644)
	bpp := `[
 {"name":"fanland","service":"active","enabled":true,"health":"up","live":{"peer":"192.0.2.68:2086","snapshot":{"state":"running","connected":true,"carriers":4},"history":[{"rtt":90},{"rtt":96.9}]}},
 {"name":"broken","service":"active","enabled":true,"live":{"peer":"198.51.100.4:2086","snapshot":{"connected":false,"carriers":0}}},
 {"name":"failed","service":"failed","enabled":true},
 {"name":"stopped","service":"inactive","enabled":false}
]`
	m := &TunnelMonitor{GREDir: t.TempDir(), MDTRun: t.TempDir(), BackpackDir: bp, state: map[string]*tunState{},
		BPPList: func(context.Context) ([]byte, error) { return []byte(bpp), nil },
		Ping: func(ctx context.Context, iface, peer string) (float64, float64, error) {
			t.Fatalf("a BackPack tunnel is never pinged: %s", iface)
			return 0, 0, nil
		},
		Dial: func(ctx context.Context, addr string) float64 {
			if addr == "192.0.2.67:3054" {
				return 31.5
			}
			return 0
		}}
	m.Probe(context.Background())
	got := map[string]wire.Tunnel{}
	for _, x := range m.Snapshot() {
		got[x.Iface] = x
	}
	want := map[string]bool{"bp:server-3054-kharej": true, "bp:server-2443-kharej": true, "bp:server-9000-kharej": false, "bpp:fanland": true, "bpp:broken": false, "bpp:failed": false}
	if len(got) != len(want) {
		t.Fatalf("tunnels %+v", got)
	}
	for k, up := range want {
		if x, ok := got[k]; !ok || x.Up != up {
			t.Errorf("%s: %+v (want up=%v)", k, x, up)
		}
	}
	if x := got["bpp:fanland"]; x.Remote != "192.0.2.68" || x.Name != "fanland" || x.RTTms != 96.9 {
		t.Fatalf("fanland %+v", x)
	}
	if x := got["bp:server-2443-kharej"]; x.Remote != "192.0.2.30" {
		t.Fatalf("backpack %+v", x)
	}
	if x := got["bp:server-3054-kharej"]; x.Transport != "wssmux" || x.Endpoint != "192.0.2.67:3054" || x.PoolLive != 22 || x.PoolTarget != 64 ||
		x.UpSec != 21*3600+11*60 || x.Fails != 5 || x.RTTms != 31.5 {
		t.Fatalf("backpack details %+v", x)
	}
	// fanland drops: still listed under the same far end, down after two misses.
	bpp = `[{"name":"fanland","service":"active","enabled":true,"live":null}]`
	m.Probe(context.Background())
	m.Probe(context.Background())
	var fl wire.Tunnel
	for _, x := range m.Snapshot() {
		if x.Iface == "bpp:fanland" {
			fl = x
		}
	}
	if fl.Iface == "" || fl.Up || fl.Peer != "192.0.2.68" {
		t.Fatalf("fanland down: %+v", fl)
	}
}
