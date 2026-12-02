package nodeagent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// A HUB that stops reading gzip (a downgrade, or another HUB behind the
// same address) answers 400 to a gzipped body: the agent goes back to plain
// JSON on the next request instead of failing every sync.
func TestHubClientDropsGzipWhenTheHubRefusesIt(t *testing.T) {
	var mu sync.Mutex
	var encodings []string
	advertise := true
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		enc := r.Header.Get("Content-Encoding")
		encodings = append(encodings, enc)
		_, _ = io.Copy(io.Discard, r.Body)
		if enc == "gzip" && !advertise {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if advertise {
			w.Header().Set(wire.HeaderGzip, "1")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"seq":1}`)
	}))
	defer srv.Close()
	h := &HTTPHub{BaseURL: srv.URL, NodeID: "n1", Token: "t", Client: srv.Client()}
	big := wire.UsageBatch{NodeID: "n1", Seq: 1}
	for i := 0; i < 100; i++ {
		big.Traffic = append(big.Traffic, wire.UserTraffic{Email: strings.Repeat("x", 20), Down: int64(i)})
	}
	ctx := context.Background()
	if _, err := h.DeliverUsage(ctx, big); err != nil { // plain; learns the HUB reads gzip
		t.Fatal(err)
	}
	if _, err := h.DeliverUsage(ctx, big); err != nil { // gzipped
		t.Fatal(err)
	}
	mu.Lock()
	advertise = false // the HUB is replaced by one that does not read gzip
	mu.Unlock()
	if _, err := h.DeliverUsage(ctx, big); err == nil { // gzipped, refused
		t.Fatal("a refused gzip body must fail this request")
	}
	if _, err := h.DeliverUsage(ctx, big); err != nil { // plain again
		t.Fatal(err)
	}
	small := wire.UsageBatch{NodeID: "n1", Seq: 2}
	mu.Lock()
	advertise = true
	mu.Unlock()
	_, _ = h.DeliverUsage(ctx, big)   // learns gzip again (sent plain)
	_, _ = h.DeliverUsage(ctx, small) // under gzipMin: stays plain
	mu.Lock()
	defer mu.Unlock()
	want := []string{"", "gzip", "gzip", "", "", ""}
	if strings.Join(encodings, ",") != strings.Join(want, ",") {
		t.Fatalf("encodings %q, want %q", encodings, want)
	}
}
