package main

import (
	"log"
	"net"
	"net/http"
	"runtime/pprof"
	"strconv"
	"time"
)

// servePprof serves CPU and memory profiles for finding what keeps the HUB
// busy. It is off unless DXP_PPROF names a loopback address (for example
// DXP_PPROF=127.0.0.1:6061 in /etc/dark-hub2/env), and it has a mux of its
// own: nothing is added to the panel's listeners.
//
//	curl -o cpu.pb.gz 'http://127.0.0.1:6061/debug/pprof/profile?seconds=60'
//	go tool pprof -top cpu.pb.gz
func servePprof(addr string) {
	if addr == "" {
		return
	}
	host, _, err := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		log.Printf("pprof: %q is not a loopback address with a port; not serving", addr)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/profile", func(w http.ResponseWriter, r *http.Request) {
		sec, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if sec <= 0 || sec > 300 {
			sec = 30
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		if err := pprof.StartCPUProfile(w); err != nil {
			http.Error(w, err.Error(), http.StatusConflict) // another profile is running
			return
		}
		select {
		case <-time.After(time.Duration(sec) * time.Second):
		case <-r.Context().Done():
		}
		pprof.StopCPUProfile()
	})
	for _, name := range []string{"heap", "allocs", "goroutine"} {
		p := pprof.Lookup(name)
		mux.HandleFunc("/debug/pprof/"+name, func(w http.ResponseWriter, r *http.Request) {
			debug, _ := strconv.Atoi(r.URL.Query().Get("debug"))
			if debug == 0 {
				w.Header().Set("Content-Type", "application/octet-stream")
			}
			_ = p.WriteTo(w, debug)
		})
	}
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { log.Printf("pprof on %s: %v", addr, srv.ListenAndServe()) }()
}
