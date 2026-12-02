package hubcore

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// NodeHandler serves the Node-facing v2 API only. It shares no route with
// the owner panel, so a Node token can never reach owner data.
func NodeHandler(s *Store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+wire.PathSync, func(w http.ResponseWriter, r *http.Request) {
		id, ok := authNode(s, w, r)
		if !ok {
			return
		}
		var req wire.SyncRequest
		if !decode(w, r, &req) {
			return
		}
		s.NodeAddress(r.Context(), id, r.RemoteAddr)
		resp, err := s.Sync(r.Context(), id, req)
		nodeReply(w, r, resp, err)
	})
	mux.HandleFunc("POST "+wire.PathUsage, func(w http.ResponseWriter, r *http.Request) {
		id, ok := authNode(s, w, r)
		if !ok {
			return
		}
		var b wire.UsageBatch
		if !decode(w, r, &b) {
			return
		}
		ack, err := s.ApplyUsage(r.Context(), id, b)
		nodeReply(w, r, ack, err)
	})
	mux.HandleFunc("GET "+wire.PathDist+"{file}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := authNode(s, w, r); !ok {
			return
		}
		p, ok := s.distFile(r.PathValue("file"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		// Binaries shrink by about half compressed; slow node links finish
		// updates in time. Go's client undoes the encoding transparently.
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			f, err := os.Open(p)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer f.Close()
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Type", "application/octet-stream")
			gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
			_, _ = io.Copy(gz, f)
			_ = gz.Close()
			return
		}
		http.ServeFile(w, r, p)
	})
	return nodeGzipBodies(mux)
}

// nodeGzipBodies tells every Node that this HUB reads gzip request bodies
// (wire.HeaderGzip) and unpacks the ones that come compressed. decode still
// caps what the body grows to once unpacked.
func nodeGzipBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.HeaderGzip, "1")
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
			zr, err := gzip.NewReader(http.MaxBytesReader(w, r.Body, 32<<20))
			if err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			defer zr.Close()
			r.Body = io.NopCloser(zr)
			r.Header.Del("Content-Encoding")
		}
		next.ServeHTTP(w, r)
	})
}

// nodeReply is reply for the Node API, gzipped when the Node accepts it.
// A sync carries every user's limits and, after any change, the whole Xray
// config: a few megabytes of JSON that shrink about 3–4×. Nodes on a slow
// path could not take them in before the agent gave up on the sync (20 s),
// so the HUB kept seeing them come and go and their config fell behind.
// Go's HTTP client asks for gzip and undoes it by itself, so agents that
// predate this need no update.
func nodeReply(w http.ResponseWriter, r *http.Request, v any, err error) {
	if err != nil || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
		reply(w, v, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Add("Vary", "Accept-Encoding")
	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	_ = json.NewEncoder(gz).Encode(v)
	_ = gz.Close()
}

// acceptsGzip reads an Accept-Encoding header: gzip listed and not refused
// with q=0.
func acceptsGzip(h string) bool {
	for _, part := range strings.Split(h, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q := strings.ReplaceAll(strings.ToLower(params), " ", "")
		return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
	}
	return false
}

func authNode(s *Store, w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.Header.Get(wire.HeaderNodeID)
	tok, err := bearer(r.Header.Get("Authorization"))
	if err != nil || s.AuthNode(r.Context(), id, tok) != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return "", false
	}
	return id, true
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 32<<20))
	if err := dec.Decode(v); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any, err error) {
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	case errors.Is(err, ErrCredit):
		http.Error(w, "insufficient credit", http.StatusPaymentRequired)
	case errors.Is(err, ErrPolicy):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, ErrAuth):
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	case errors.Is(err, ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		log.Printf("v2 node api: %v", err)
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	}
}
