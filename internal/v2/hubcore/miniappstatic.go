package hubcore

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The Mini App's own files (page, styles, scripts, fonts) are in the binary
// and never change while it runs, so they are prepared once: each with an
// ETag, the text ones gzipped, and every file named by another carrying the
// build's fingerprint (?v=…) so a phone keeps it and asks again only for the
// small page itself. Before this every opening of the app downloaded all of
// them whole and uncompressed (no ETag, no gzip, "no-cache"): several
// hundred KB on a mobile line before anything showed.

type miniAsset struct {
	body, gz []byte // gz is nil for files that do not shrink (fonts)
	etag     string
	ctype    string
}

var miniStatic = sync.OnceValues(func() (map[string]*miniAsset, string) {
	static, err := fs.Sub(miniappFS, "miniapp")
	if err != nil {
		return nil, ""
	}
	raw := map[string][]byte{}
	sum := sha256.New()
	_ = fs.WalkDir(static, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if b, err := fs.ReadFile(static, p); err == nil {
			raw[p] = b
		}
		return nil
	})
	names := make([]string, 0, len(raw))
	for n := range raw {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		sum.Write([]byte(n))
		sum.Write(raw[n])
	}
	ver := hex.EncodeToString(sum.Sum(nil))[:10]
	out := map[string]*miniAsset{}
	for _, n := range names {
		b := raw[n]
		switch path.Ext(n) {
		case ".html":
			// The page names its styles and scripts with the fingerprint.
			for _, f := range []string{"app.css", "app.js", "splash.js"} {
				b = bytes.ReplaceAll(b, []byte(`"`+f+`"`), []byte(`"`+f+`?v=`+ver+`"`))
			}
		case ".css":
			// So do the styles for their fonts.
			for _, ext := range []string{".woff2", ".woff"} {
				b = bytes.ReplaceAll(b, []byte(ext+`")`), []byte(ext+`?v=`+ver+`")`))
			}
		}
		a := &miniAsset{body: b, ctype: mime.TypeByExtension(path.Ext(n))}
		h := sha256.Sum256(b)
		a.etag = `"` + hex.EncodeToString(h[:8]) + `"`
		switch path.Ext(n) {
		case ".html", ".css", ".js", ".svg", ".json", ".webmanifest":
			var buf bytes.Buffer
			if zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression); err == nil {
				_, _ = zw.Write(b)
				if zw.Close() == nil && buf.Len() < len(b) {
					a.gz = buf.Bytes()
				}
			}
		}
		out[n] = a
	}
	return out, ver
})

// MiniAppVersion is the fingerprint of the Mini App's files in this build.
func MiniAppVersion() string {
	_, v := miniStatic()
	return v
}

// serveMiniStatic serves one of the Mini App's files (name is the path under
// /app/, "" for the page). A request that carries this build's fingerprint
// may be kept for good; anything else is checked again each time, cheaply,
// by its ETag.
func serveMiniStatic(w http.ResponseWriter, r *http.Request, name string) {
	files, ver := miniStatic()
	if name == "" {
		name = "index.html"
	}
	a := files[name]
	if a == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	if a.ctype != "" {
		h.Set("Content-Type", a.ctype)
	}
	h.Set("ETag", a.etag)
	h.Set("Vary", "Accept-Encoding")
	if v := r.URL.Query().Get("v"); v != "" && v == ver && name != "index.html" {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	for _, m := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		if m = strings.TrimPrefix(strings.TrimSpace(m), "W/"); m == a.etag || m == "*" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	body := a.body
	if a.gz != nil && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		h.Set("Content-Encoding", "gzip")
		body = a.gz
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}
