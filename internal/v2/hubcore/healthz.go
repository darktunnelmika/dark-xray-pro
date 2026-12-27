package hubcore

import (
	"context"
	"net"
	"net/http"
	"time"
)

// healthz is what the watchdog on the hub's own server asks once a minute
// (ops/hub-watchdog): "ok" when a read and a write both get through the
// database within three seconds, 503 otherwise. On 26 Dec 2026 every read
// hung for 14 minutes while the process looked alive, so being up is not
// the question; getting an answer is. Only for the server itself: a
// request that came through the web server, or from elsewhere, gets a 404.
func (s *Store) healthz(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var one int
	if err := s.ro.QueryRowContext(ctx, `SELECT 1 FROM settings LIMIT 1`).Scan(&one); err != nil && ctx.Err() != nil {
		http.Error(w, "read: no answer in 3s", http.StatusServiceUnavailable)
		return
	}
	// A write that changes nothing: it only has to get the writer's turn.
	if _, err := s.db.ExecContext(ctx, `UPDATE settings SET value=value WHERE key='~healthz~'`); err != nil {
		http.Error(w, "write: no turn in 3s", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok"))
}
