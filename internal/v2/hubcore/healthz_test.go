package hubcore

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The health check answers "ok" to the server itself and nothing to anyone
// else; a database that gives no answer makes it a 503 in about three
// seconds instead of hanging with everything else.
func TestHealthz(t *testing.T) {
	s, _ := newStore(t)
	h := SubHandler(s)
	get := func(remote string, hdr map[string]string) (int, string) {
		r := httptest.NewRequest("GET", "/app/healthz", nil)
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if code, body := get("127.0.0.1:5000", nil); code != 200 || body != "ok" {
		t.Fatalf("from the server itself: %d %q", code, body)
	}
	if code, body := get("[::1]:5000", nil); code != 200 || body != "ok" {
		t.Fatalf("over IPv6 loopback: %d %q", code, body)
	}
	if code, _ := get("203.0.113.9:5000", nil); code != 404 {
		t.Fatalf("from outside: %d", code)
	}
	if code, _ := get("127.0.0.1:5000", map[string]string{"X-Forwarded-For": "203.0.113.9"}); code != 404 {
		t.Fatalf("through the web server: %d", code)
	}

	// Asked directly (past the web gates, which read the database themselves
	// and would wait with it): the writer is busy and does not come back —
	// a 503 in about three seconds, not a hang.
	direct := func() (int, string, time.Duration) {
		r := httptest.NewRequest("GET", "/app/healthz", nil)
		r.RemoteAddr = "127.0.0.1:5000"
		w := httptest.NewRecorder()
		start := time.Now()
		s.healthz(w, r)
		return w.Code, strings.TrimSpace(w.Body.String()), time.Since(start)
	}
	ctx := context.Background()
	conn, err := s.db.Conn(ctx) // the only write connection
	if err != nil {
		t.Fatal(err)
	}
	code, body, took := direct()
	conn.Close()
	if code != 503 || !strings.HasPrefix(body, "write:") || took > 6*time.Second {
		t.Fatalf("writer stuck: %d %q after %s", code, body, took)
	}
	// Every reader is held: the read is what gets reported.
	s.ro.SetMaxOpenConns(1)
	rc, err := s.ro.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	code, body, took = direct()
	rc.Close()
	s.ro.SetMaxOpenConns(4)
	if code != 503 || !strings.HasPrefix(body, "read:") || took > 6*time.Second {
		t.Fatalf("readers stuck: %d %q after %s", code, body, took)
	}
	if code, body, _ := direct(); code != 200 || body != "ok" {
		t.Fatalf("healthy again: %d %q", code, body)
	}
}
