package hubcore

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The Mini App's user gets its own Telegram photo from the hub's address,
// fetched with the token of the bot the app was opened from.
func TestMiniAppAvatar(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	const mainTok = "111:main-bot-token-main-bot-token-000"
	const aliTok = "222333:ali-bot-token-ali-bot-token-abcdef"
	SetTelegramToken(mainTok)
	defer SetTelegramToken("")
	if err := s.CreateRep(ctx, "owner", RepCreate{ID: "ali", Name: "Ali", Password: "ali-password-1", CreditGB: 100, TgOwners: []int64{600}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepBot(ctx, "ali", RepBot{Token: aliTok, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}, bytes.Repeat([]byte{7}, 600)...)
	var calls atomic.Int32
	var lastTok atomic.Value
	var down atomic.Bool
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if down.Load() {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/getUserProfilePhotos"):
			lastTok.Store(strings.TrimSuffix(strings.TrimPrefix(p, "/bot"), "/getUserProfilePhotos"))
			if r.URL.Query().Get("user_id") != "700" {
				_, _ = w.Write([]byte(`{"ok":true,"result":{"total_count":0,"photos":[]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"total_count":1,"photos":[[{"file_id":"small","width":160},{"file_id":"mid","width":320},{"file_id":"big","width":640}]]}}`))
		case strings.HasSuffix(p, "/getFile"):
			if r.URL.Query().Get("file_id") != "mid" {
				t.Errorf("the 320 px size is asked for, got %q", r.URL.Query().Get("file_id"))
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"photos/a.jpg"}}`))
		case strings.Contains(p, "/file/bot") && strings.HasSuffix(p, "/photos/a.jpg"):
			_, _ = w.Write(jpeg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer tg.Close()
	avatarCache.Lock()
	avatarCache.m = map[string]avatarEntry{}
	avatarCache.Unlock()
	old := tgAPIBase
	tgAPIBase = tg.URL
	defer func() { tgAPIBase = old }()

	h := SubHandler(s)
	get := func(tok, chat string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "https://hub.example/app/api/avatar", nil)
		if tok != "" {
			req.Header.Set("X-Init-Data", signInitData(tok, `{"id":`+chat+`,"first_name":"A"}`, *now))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := get("", "700"); rec.Code != http.StatusUnauthorized || calls.Load() != 0 {
		t.Fatal("only a signed-in user of the app", rec.Code)
	}
	// The photo, as an image the phone may keep for itself.
	rec := get(mainTok, "700")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), jpeg) || rec.Header().Get("Content-Type") != "image/jpeg" || !strings.HasPrefix(rec.Header().Get("Cache-Control"), "private") {
		t.Fatalf("the photo: %d %v %d bytes", rec.Code, rec.Header(), rec.Body.Len())
	}
	if lastTok.Load() != mainTok || calls.Load() != 3 {
		t.Fatalf("asked with the main bot's token, three calls: %v %d", lastTok.Load(), calls.Load())
	}
	// Again: from memory, Telegram is not asked.
	if rec := get(mainTok, "700"); rec.Code != 200 || calls.Load() != 3 {
		t.Fatal("the second time comes from memory", rec.Code, calls.Load())
	}
	// The same person in a reseller's bot: that bot's token.
	if rec := get(aliTok, "700"); rec.Code != 200 || lastTok.Load() != aliTok {
		t.Fatalf("a reseller's bot asks with its own token: %d %v", rec.Code, lastTok.Load())
	}
	// No photo: 404, remembered for an hour, then asked again.
	n := calls.Load()
	if rec := get(mainTok, "701"); rec.Code != http.StatusNotFound || calls.Load() != n+1 {
		t.Fatal("no photo", rec.Code, calls.Load()-n)
	}
	if rec := get(mainTok, "701"); rec.Code != http.StatusNotFound || calls.Load() != n+1 {
		t.Fatal("no photo is remembered", calls.Load()-n)
	}
	*now = now.Add(61 * time.Minute)
	if rec := get(mainTok, "701"); rec.Code != http.StatusNotFound || calls.Load() != n+2 {
		t.Fatal("asked again after an hour", calls.Load()-n)
	}
	// Telegram down: no photo for now, and not hammered.
	down.Store(true)
	n = calls.Load()
	for i := 0; i < 3; i++ {
		if rec := get(mainTok, "702"); rec.Code != http.StatusNotFound {
			t.Fatal("Telegram down", rec.Code)
		}
	}
	if calls.Load() != n+1 {
		t.Fatal("a failure is remembered for a few minutes", calls.Load()-n)
	}
}
