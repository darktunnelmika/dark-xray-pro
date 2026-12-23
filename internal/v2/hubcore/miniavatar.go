package hubcore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The Mini App shows its user's own Telegram photo. Telegram hands the app a
// link to it on t.me, which a phone in Iran cannot open without a VPN (the
// app itself opens: it is on the hub's address), so the photo never showed
// there. The hub fetches it with the bot's token instead and serves it from
// its own address: GET /app/api/avatar, the caller's own photo only.

// tgAPIBase is where the Bot API is reached; tests point it at a stand-in.
var tgAPIBase = "https://api.telegram.org"

type avatarEntry struct {
	data  []byte // nil: this user has no photo the bot can see
	ctype string
	until time.Time
}

var avatarCache = struct {
	sync.Mutex
	m map[string]avatarEntry
}{m: map[string]avatarEntry{}}

const (
	avatarKeep     = 12 * time.Hour  // a photo
	avatarNoneKeep = time.Hour       // no photo: ask Telegram again later
	avatarFailKeep = 5 * time.Minute // Telegram did not answer
	avatarMaxUsers = 800
	avatarMaxBytes = 400 << 10
)

// tgUserPhoto is the user's current profile photo as the bot sees it, about
// 320 px wide. ErrNotFound: none (or hidden from bots by the user).
func tgUserPhoto(ctx context.Context, token string, user int64) ([]byte, error) {
	if token == "" || user == 0 {
		return nil, ErrNotFound
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tgAPIBase+"/bot"+token+"/getUserProfilePhotos?limit=1&user_id="+strconv.FormatInt(user, 10), nil)
	if err != nil {
		return nil, err
	}
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, errors.New("telegram: request failed") // never echo the URL: it holds the token
	}
	var r struct {
		OK     bool `json:"ok"`
		Result struct {
			Photos [][]struct {
				FileID string `json:"file_id"`
				Width  int    `json:"width"`
			} `json:"photos"`
		} `json:"result"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&r)
	res.Body.Close()
	if err != nil || !r.OK {
		return nil, errors.New("telegram: no answer")
	}
	if len(r.Result.Photos) == 0 || len(r.Result.Photos[0]) == 0 {
		return nil, ErrNotFound
	}
	sizes := r.Result.Photos[0] // smallest first
	pick := sizes[len(sizes)-1].FileID
	for _, p := range sizes {
		if p.Width >= 300 {
			pick = p.FileID
			break
		}
	}
	return tgFile(ctx, token, pick)
}

// miniAvatar is the photo of a Mini App user, through a short memory so an
// opening of the app does not cost three calls to Telegram each time.
func (s *Store) miniAvatar(ctx context.Context, seller string, user int64) ([]byte, string, bool) {
	key := seller + "|" + strconv.FormatInt(user, 10)
	now := s.now()
	avatarCache.Lock()
	e, ok := avatarCache.m[key]
	avatarCache.Unlock()
	if ok && now.Before(e.until) {
		return e.data, e.ctype, e.data != nil
	}
	data, err := tgUserPhoto(ctx, s.tokenFor(ctx, seller), user)
	e = avatarEntry{until: now.Add(avatarFailKeep)}
	switch {
	case err == nil && len(data) > 0 && len(data) <= avatarMaxBytes && strings.HasPrefix(http.DetectContentType(data), "image/"):
		e = avatarEntry{data: data, ctype: http.DetectContentType(data), until: now.Add(avatarKeep)}
	case err == nil || errors.Is(err, ErrNotFound):
		e.until = now.Add(avatarNoneKeep)
	}
	avatarCache.Lock()
	if len(avatarCache.m) >= avatarMaxUsers {
		for k, v := range avatarCache.m { // the expired go first, then any, until there is room
			if !now.Before(v.until) || len(avatarCache.m) >= avatarMaxUsers {
				delete(avatarCache.m, k)
			}
			if len(avatarCache.m) < avatarMaxUsers*3/4 {
				break
			}
		}
	}
	avatarCache.m[key] = e
	avatarCache.Unlock()
	return e.data, e.ctype, e.data != nil
}

func registerMiniAvatar(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("GET /app/api/avatar", func(w http.ResponseWriter, r *http.Request) {
		u, seller, err := s.verifyMiniUser(r.Context(), r.Header.Get("X-Init-Data"))
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		data, ctype, ok := s.miniAvatar(r.Context(), seller, u.ID)
		if !ok {
			http.Error(w, "no photo", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=43200")
		_, _ = w.Write(data)
	})
}
