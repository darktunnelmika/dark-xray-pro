package hubcore

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/nodeagent"
	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// seedMany adds n clients on the seeded node's inbound so a sync reply is
// as large as a real one (every user's limits plus the whole config).
func seedMany(t *testing.T, s *Store, n int) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < n; i++ {
		c := Client{Email: fmt.Sprintf("user%05d@shop.example", i), Enabled: true, VolumeBytes: 50 << 30, DurationSeconds: 30 * 86400, MaxIPs: 2, Inbounds: []string{"de-vless"}}
		if err := s.PutClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
}

func rawSync(t *testing.T, srv *httptest.Server, tok string, body []byte, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+wire.PathSync, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set(wire.HeaderNodeID, "de-1")
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	// A transport that does not add Accept-Encoding nor undo gzip, so the
	// test sees exactly what goes over the wire.
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.DisableCompression = true
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestNodeSyncReplyIsGzippedWhenAccepted(t *testing.T) {
	s, _ := newStore(t)
	tok := seed(t, s)
	seedMany(t, s, 3000)
	srv := httptest.NewTLSServer(NodeHandler(s))
	defer srv.Close()
	body, _ := json.Marshal(wire.SyncRequest{NodeID: "de-1", AgentVersion: "test"})

	plain := rawSync(t, srv, tok, body, map[string]string{"Accept-Encoding": "identity"})
	plainBytes, _ := io.ReadAll(plain.Body)
	plain.Body.Close()
	if plain.StatusCode != 200 || plain.Header.Get("Content-Encoding") != "" {
		t.Fatalf("plain reply: %d %q", plain.StatusCode, plain.Header.Get("Content-Encoding"))
	}
	if plain.Header.Get(wire.HeaderGzip) != "1" {
		t.Fatal("the HUB must say it reads gzip bodies")
	}

	zipped := rawSync(t, srv, tok, body, map[string]string{"Accept-Encoding": "gzip"})
	defer zipped.Body.Close()
	if zipped.StatusCode != 200 || zipped.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip reply: %d %q", zipped.StatusCode, zipped.Header.Get("Content-Encoding"))
	}
	wireBytes, _ := io.ReadAll(zipped.Body)
	zr, err := gzip.NewReader(bytes.NewReader(wireBytes))
	if err != nil {
		t.Fatal(err)
	}
	var got wire.SyncResponse
	if err := json.NewDecoder(zr).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Users) != 3002 || len(got.Config) == 0 {
		t.Fatalf("unpacked reply has %d users, config %d bytes", len(got.Users), len(got.Config))
	}
	if len(wireBytes)*3 > len(plainBytes) {
		t.Fatalf("gzip saved too little: %d -> %d bytes", len(plainBytes), len(wireBytes))
	}
	t.Logf("sync reply for 3002 users: %d bytes plain, %d gzipped", len(plainBytes), len(wireBytes))
}

func TestNodeAPIReadsGzipBodies(t *testing.T) {
	s, _ := newStore(t)
	tok := seed(t, s)
	srv := httptest.NewTLSServer(NodeHandler(s))
	defer srv.Close()
	body, _ := json.Marshal(wire.SyncRequest{NodeID: "de-1", AgentVersion: "test", ConfigRevision: 0})
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(body)
	zw.Close()
	resp := rawSync(t, srv, tok, buf.Bytes(), map[string]string{"Content-Encoding": "gzip"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("gzip body: %d", resp.StatusCode)
	}
	if n, _ := s.Nodes(context.Background()); len(n) != 1 || n[0].AgentVersion != "test" {
		t.Fatalf("the gzipped sync did not reach the store: %+v", n)
	}
	bad := rawSync(t, srv, tok, []byte("not gzip"), map[string]string{"Content-Encoding": "gzip"})
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("broken gzip body: %d, want 400", bad.StatusCode)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for h, want := range map[string]bool{
		"gzip": true, "deflate, gzip": true, "gzip;q=0.5": true, "GZIP": true, "br, gzip ; q=1": true,
		"": false, "identity": false, "gzip;q=0": false, "deflate": false, "gzipx": false,
	} {
		if got := acceptsGzip(h); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", h, got, want)
		}
	}
}

// The agent learns from the first reply that the HUB reads gzip and
// compresses what it sends from then on; replies arrive gzipped and are
// unpacked by Go's client.
func TestAgentCompressesBothWays(t *testing.T) {
	s, now := newStore(t)
	tok := seed(t, s)
	seedMany(t, s, 500)
	var mu sync.Mutex
	seen := map[string][]string{}
	h := NodeHandler(s)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = append(seen[r.URL.Path], r.Header.Get("Content-Encoding")+"|"+r.Header.Get("Accept-Encoding"))
		mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx := context.Background()
	hub := &nodeagent.HTTPHub{BaseURL: srv.URL, NodeID: "de-1", Token: tok, Client: srv.Client()}
	st := &scriptedStats{}
	a, err := nodeagent.New(nodeagent.Config{NodeID: "de-1", StateDir: t.TempDir(), Now: func() time.Time { return *now }}, hub, &recordingXray{}, st)
	if err != nil {
		t.Fatal(err)
	}
	a.Exchange(ctx)
	for i := 0; i < 200; i++ {
		st.add(fmt.Sprintf("user%05d@shop.example", i), 1000)
	}
	a.Collect(ctx)
	a.Exchange(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(seen[wire.PathSync]) < 2 || len(seen[wire.PathUsage]) != 1 {
		t.Fatalf("requests seen: %v", seen)
	}
	if first := seen[wire.PathSync][0]; first != "|gzip" {
		t.Fatalf("first sync %q: must go plain and ask for a gzip reply", first)
	}
	if u := seen[wire.PathUsage][0]; u != "gzip|gzip" {
		t.Fatalf("usage batch %q: must go gzipped once the HUB said it reads gzip", u)
	}
	u, _ := s.ClientUsage(ctx, "user00007@shop.example")
	if u.Up+u.Down != 1000 {
		t.Fatalf("usage through gzip: %d, want 1000", u.Up+u.Down)
	}
}
