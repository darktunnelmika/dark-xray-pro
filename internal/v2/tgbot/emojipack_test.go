package tgbot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Every icon of the Dark pack is a small WEBP with one plain emoji of its
// own; no emoji is claimed twice.
func TestDarkPackFiles(t *testing.T) {
	icons := darkPackIcons()
	if len(icons) < 48 || len(icons) > 200 {
		t.Fatalf("icons: %d", len(icons))
	}
	seen := map[string]string{}
	for _, ic := range icons {
		raw, err := emojiPackFS.ReadFile("emojipack/" + ic.File)
		if err != nil || len(raw) < 200 || len(raw) > 64<<10 {
			t.Fatalf("%s: %d bytes, %v", ic.File, len(raw), err)
		}
		if string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WEBP" {
			t.Fatalf("%s is not a WEBP file", ic.File)
		}
		for _, e := range append([]string{ic.Emoji}, ic.Alias...) {
			k := emojiKey(e)
			if k == "" || seen[k] != "" {
				t.Fatalf("%q of %s is empty or already used by %s", e, ic.File, seen[k])
			}
			seen[k] = ic.File
		}
	}
	if n := darkPackName("@Dark_bot"); n != "dark_"+darkPackVersion+"_by_Dark_bot" {
		t.Fatalf("name: %s", n)
	}
}

type fakeSets struct {
	mu      sync.Mutex
	sets    map[string][]SetSticker
	refuse  string // an emoji Telegram will not take
	creates []int
	adds    int
	owner   int64
}

func (f *fakeSets) EmojiSet(_ context.Context, name string) ([]SetSticker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sets[name]
	if !ok {
		return nil, nil
	}
	return append([]SetSticker{}, s...), nil
}

func (f *fakeSets) put(name string, items []EmojiItem) error {
	for _, it := range items {
		if f.refuse != "" && emojiKey(it.Emoji) == emojiKey(f.refuse) {
			return errors.New("telegram: 400 Bad Request: STICKER_EMOJI_INVALID")
		}
		if len(it.File) == 0 {
			return errors.New("empty file")
		}
	}
	for _, it := range items {
		f.sets[name] = append(f.sets[name], SetSticker{Emoji: it.Emoji, ID: "id-" + strings.TrimSuffix(it.Name, ".webp")})
	}
	return nil
}

func (f *fakeSets) CreateEmojiSet(_ context.Context, owner int64, name, _ string, items []EmojiItem) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, len(items))
	if _, ok := f.sets[name]; ok {
		return errors.New("telegram: 400 Bad Request: sticker set name is already occupied")
	}
	if err := f.put(name, items); err != nil {
		return err
	}
	f.owner = owner
	return nil
}

func (f *fakeSets) AddEmojiToSet(_ context.Context, _ int64, name string, item EmojiItem) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adds++
	if _, ok := f.sets[name]; !ok {
		return errors.New("telegram: 400 Bad Request: STICKERSET_INVALID")
	}
	return f.put(name, []EmojiItem{item})
}

// The pack is made once (fifty in one request, the rest singly), an emoji
// Telegram refuses costs only that one icon, and a second run uploads nothing.
func TestInstallDarkPack(t *testing.T) {
	defer func(d time.Duration) { darkPackPause = d }(darkPackPause)
	darkPackPause = 0
	ctx := context.Background()
	icons := darkPackIcons()
	aliases := 0
	for _, ic := range icons {
		aliases += len(ic.Alias)
	}

	f := &fakeSets{sets: map[string][]SetSticker{}}
	pack, name, skipped, err := installDarkPack(ctx, f, 42, "Dark_bot")
	if err != nil || len(skipped) != 0 || name != darkPackName("Dark_bot") {
		t.Fatalf("install: %v %v %s", err, skipped, name)
	}
	if len(pack) != len(icons)+aliases || len(f.creates) != 1 || f.creates[0] != 50 || f.adds != len(icons)-50 || f.owner != 42 {
		t.Fatalf("pack %d of %d, creates %v, adds %d, owner %d", len(pack), len(icons)+aliases, f.creates, f.adds, f.owner)
	}
	if pack["✅"] != "id-check" || pack["☑"] != "id-check" || pack[emojiKey("⚠️")] != "id-warn" || pack["🛍"] != "id-buy" {
		t.Fatalf("ids: %v %v %v %v", pack["✅"], pack["☑"], pack[emojiKey("⚠️")], pack["🛍"])
	}
	// Again: nothing is uploaded.
	if p2, _, _, err := installDarkPack(ctx, f, 42, "Dark_bot"); err != nil || len(p2) != len(pack) || len(f.creates) != 1 || f.adds != len(icons)-50 {
		t.Fatalf("second run: %v %d creates %v adds %d", err, len(p2), f.creates, f.adds)
	}

	// One emoji is refused: the rest still arrives.
	g := &fakeSets{sets: map[string][]SetSticker{}, refuse: "📦"}
	pack, _, skipped, err = installDarkPack(ctx, g, 42, "Dark_bot")
	if err != nil || len(skipped) != 1 || emojiKey(skipped[0]) != "📦" {
		t.Fatalf("with a refusal: %v %v", err, skipped)
	}
	if pack["📦"] != "" || pack["✅"] != "id-check" || len(pack) != len(icons)+aliases-1 || len(g.creates) != 2 || g.creates[1] != 1 {
		t.Fatalf("pack %d, creates %v", len(pack), g.creates)
	}

	// Telegram down: an error, nothing stored by the caller.
	if _, _, _, err := installDarkPack(ctx, f, 42, ""); err == nil {
		t.Fatal("no bot name is an error")
	}
}

type packAPI struct {
	*fakeAPI
	*fakeSets
}

// The owner turns the pack on with /darkemoji on the hub's own bot: only
// that bot wears it, the owner's hand-picked emoji stay on top, and
// /darkemoji_off takes it off. A reseller's bot does not have the command.
func TestDarkEmojiCommand(t *testing.T) {
	defer func(d time.Duration) { darkPackPause = d }(darkPackPause)
	darkPackPause = 0
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	defer func() { _ = s.SetHubEmojiPack(ctx, nil); _, _ = s.AddEmoji(ctx, nil, true) }()
	_, _ = s.AddEmoji(ctx, nil, true)
	_ = s.SetHubEmojiPack(ctx, nil)
	api := &packAPI{&fakeAPI{}, &fakeSets{sets: map[string][]SetSticker{}}}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}

	wait := func(want string) sent {
		t.Helper()
		for i := 0; i < 300; i++ {
			for _, m := range api.take() {
				if m.chat == ownerID && strings.Contains(m.text, want) {
					return m
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("no message with %q", want)
		return sent{}
	}

	// A reseller's bot: not a command there.
	rb := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, Seller: "milo", SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	rb.Handle(ctx, msg(ownerID, "/darkemoji"))
	time.Sleep(50 * time.Millisecond)
	api.take()
	if len(s.HubEmojiPack(ctx)) != 0 || len(api.creates) != 0 {
		t.Fatal("a reseller's bot does not build the pack")
	}

	b.Handle(ctx, msg(ownerID, "/darkemoji"))
	done := wait("پک ایموجی دارک روشن شد")
	if !strings.Contains(done.text, "t.me/addemoji/dark_"+darkPackVersion+"_by_test_bot") || done.kb == nil {
		t.Fatalf("the answer names the pack: %q", done.text)
	}
	if api.owner != ownerID {
		t.Fatalf("the pack belongs to the owner who asked: %d", api.owner)
	}
	pack := s.HubEmojiPack(ctx)
	if pack["🛍"] == "" || pack["👛"] == "" || len(pack) < 60 {
		t.Fatalf("stored pack: %d", len(pack))
	}
	if len(s.EmojiTheme(ctx)) != 0 {
		t.Fatal("resellers' bots keep their own (empty) theme")
	}
	// The owner's own choice wins on the hub's bot.
	_, _ = s.AddEmoji(ctx, map[string]string{"🛍": "mine", "🦄": "extra"}, false)
	hub := s.HubEmojiTheme(ctx)
	if hub["🛍"] != "mine" || hub["🦄"] != "extra" || hub["👛"] != pack["👛"] {
		t.Fatalf("merge: %v %v %v", hub["🛍"], hub["🦄"], hub["👛"])
	}
	if got := decorate("🛍 خرید · 👛 کیف", hub); !strings.Contains(got, `emoji-id="mine"`) || !strings.Contains(got, `emoji-id="`+pack["👛"]+`"`) {
		t.Fatalf("decorate: %s", got)
	}

	b.Handle(ctx, msg(ownerID, "/darkemoji_off"))
	wait("خاموش شد")
	if len(s.HubEmojiPack(ctx)) != 0 || s.HubEmojiTheme(ctx)["🛍"] != "mine" || s.HubEmojiTheme(ctx)["👛"] != "" {
		t.Fatal("off: only the owner's own emoji stay")
	}
	// On again: the existing pack is read, nothing is uploaded twice.
	creates, adds := len(api.creates), api.adds
	b.Handle(ctx, msg(ownerID, "/darkemoji"))
	wait("پک ایموجی دارک روشن شد")
	if len(api.creates) != creates || api.adds != adds || len(s.HubEmojiPack(ctx)) != len(pack) {
		t.Fatalf("second time: creates %d→%d adds %d→%d", creates, len(api.creates), adds, api.adds)
	}
}

// What goes to Telegram: one multipart request with the files attached, a
// custom emoji pack owned by the user; a missing pack is not an error.
func TestEmojiSetRequests(t *testing.T) {
	var got struct {
		sync.Mutex
		fields map[string]string
		files  map[string]int
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getStickerSet"):
			var p struct{ Name string }
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.Name == "none_by_x" {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: STICKERSET_INVALID"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"name":"a","stickers":[{"emoji":"✅","custom_emoji_id":"111"},{"emoji":"⚠️","custom_emoji_id":"222"}]}}`)
		case strings.HasSuffix(r.URL.Path, "/createNewStickerSet"), strings.HasSuffix(r.URL.Path, "/addStickerToSet"):
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart: %v", err)
			}
			got.Lock()
			got.fields, got.files = map[string]string{}, map[string]int{}
			for k, v := range r.MultipartForm.Value {
				got.fields[k] = v[0]
			}
			for k, v := range r.MultipartForm.File {
				got.files[k] = int(v[0].Size)
			}
			got.Unlock()
			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		default:
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":404,"description":"Not Found"}`)
		}
	}))
	defer srv.Close()
	a := &HTTPAPI{Token: "T", Base: srv.URL}
	ctx := context.Background()

	if s, err := a.EmojiSet(ctx, "none_by_x"); err != nil || s != nil {
		t.Fatalf("missing pack: %v %v", s, err)
	}
	s, err := a.EmojiSet(ctx, "a")
	if err != nil || len(s) != 2 || s[1].ID != "222" || emojiKey(s[1].Emoji) != "⚠" {
		t.Fatalf("pack: %v %v", s, err)
	}
	items := []EmojiItem{{Name: "check.webp", File: []byte("RIFF1234WEBP"), Emoji: "✅"}, {Name: "warn.webp", File: []byte("RIFF12345WEBP"), Emoji: "⚠️"}}
	if err := a.CreateEmojiSet(ctx, 42, "dark_v1_by_x", "Dark VPN", items); err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Sticker string   `json:"sticker"`
		Format  string   `json:"format"`
		Emoji   []string `json:"emoji_list"`
	}
	_ = json.Unmarshal([]byte(got.fields["stickers"]), &list)
	if got.fields["user_id"] != "42" || got.fields["name"] != "dark_v1_by_x" || got.fields["sticker_type"] != "custom_emoji" || got.fields["title"] != "Dark VPN" {
		t.Fatalf("fields: %v", got.fields)
	}
	if len(list) != 2 || list[0].Sticker != "attach://f0" || list[1].Sticker != "attach://f1" || list[0].Format != "static" || list[1].Emoji[0] != "⚠️" || got.files["f0"] != 12 || got.files["f1"] != 13 {
		t.Fatalf("stickers: %v files: %v", list, got.files)
	}
	if err := a.AddEmojiToSet(ctx, 42, "dark_v1_by_x", items[1]); err != nil {
		t.Fatal(err)
	}
	var one struct {
		Sticker string   `json:"sticker"`
		Emoji   []string `json:"emoji_list"`
	}
	_ = json.Unmarshal([]byte(got.fields["sticker"]), &one)
	if one.Sticker != "attach://f0" || one.Emoji[0] != "⚠️" || got.files["f0"] != 13 || got.fields["sticker_type"] != "" {
		t.Fatalf("add: %v %v", got.fields, got.files)
	}
	if err := a.CreateEmojiSet(ctx, 42, "x", "y", nil); err == nil {
		t.Fatal("an empty pack is refused before asking Telegram")
	}
}
