package hubcore

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Mini App's files come gzipped, with an ETag, and under a fingerprint
// the phone may keep: opening the app again downloads only the small page.
func TestMiniAppStaticIsCompressedAndCached(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := SubHandler(s)
	get := func(path string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "https://hub.example"+path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	gz := map[string]string{"Accept-Encoding": "gzip, br"}
	unzip := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(zr)
		return string(b)
	}
	ver := MiniAppVersion()
	if len(ver) != 10 {
		t.Fatalf("a fingerprint of the files: %q", ver)
	}

	// The page: checked again each time, names its files with the fingerprint.
	page := get("/app/", gz)
	if page.Code != 200 || page.Header().Get("Content-Encoding") != "gzip" || page.Header().Get("Cache-Control") != "no-cache" || page.Header().Get("ETag") == "" ||
		!strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") || page.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("the page: %d %v", page.Code, page.Header())
	}
	html := unzip(page)
	for _, f := range []string{"app.css", "app.js", "splash.js"} {
		if !strings.Contains(html, `"`+f+`?v=`+ver+`"`) {
			t.Fatalf("the page names %s with the fingerprint:\n%s", f, html)
		}
	}
	if again := get("/app/", map[string]string{"If-None-Match": page.Header().Get("ETag")}); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("an unchanged page is not sent again: %d, %d bytes", again.Code, again.Body.Len())
	}

	// A script under the fingerprint: gzipped, much smaller, kept for good.
	plain := get("/app/app.js", nil)
	if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("Cache-Control") != "no-cache" || plain.Body.Len() < 50_000 {
		t.Fatalf("without gzip the file comes whole: %d %v", plain.Code, plain.Header())
	}
	js := get("/app/app.js?v="+ver, gz)
	if js.Code != 200 || js.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(js.Header().Get("Cache-Control"), "immutable") ||
		!strings.Contains(js.Header().Get("Content-Type"), "javascript") || js.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("the script: %d %v", js.Code, js.Header())
	}
	if js.Body.Len()*2 > plain.Body.Len() || unzip(js) != plain.Body.String() {
		t.Fatalf("gzip gives the same file at under half the size: %d of %d", js.Body.Len(), plain.Body.Len())
	}
	// A wrong or old fingerprint is served, but not kept: the next build's
	// page must not be answered from a stale copy.
	if old := get("/app/app.js?v=0000000000", gz); old.Code != 200 || old.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("an old fingerprint: %v", old.Header())
	}

	// The styles name their fonts with the fingerprint; a font is kept too
	// and is not gzipped again (it is already packed).
	css := unzip(get("/app/app.css?v="+ver, gz))
	fonts := regexp.MustCompile(`url\("([a-z-]+\.woff2?)\?v=`+ver+`"\)`).FindAllStringSubmatch(css, -1)
	if len(fonts) < 3 || strings.Contains(css, `.woff2")`) {
		t.Fatalf("fonts carry the fingerprint: %v", fonts)
	}
	font := get("/app/"+fonts[0][1]+"?v="+ver, gz)
	if font.Code != 200 || font.Header().Get("Content-Encoding") != "" || !strings.Contains(font.Header().Get("Cache-Control"), "immutable") || !strings.HasPrefix(font.Header().Get("Content-Type"), "font/") {
		t.Fatalf("a font: %d %v", font.Code, font.Header())
	}
	for _, p := range []string{"/app/nope.js", "/app/../miniapp.go", "/app/fonts/"} {
		if rec := get(p, nil); rec.Code == 200 {
			t.Fatalf("%s is not a file of the app", p)
		}
	}
}
