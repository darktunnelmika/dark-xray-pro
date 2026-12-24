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

// Every icon of the Dark pack is a small animated WEBM with one plain emoji
// of its own; no emoji is claimed twice.
func TestDarkPackFiles(t *testing.T) {
	icons := darkPackIcons()
	if len(icons) < 48 || len(icons) > 200 {
		t.Fatalf("icons: %d", len(icons))
	}
	seen := map[string]string{}
	for _, ic := range icons {
		raw, err := emojiPackFS.ReadFile("emojipack/" + ic.File)
		if err != nil || len(raw) < 200 || len(raw) > 256<<10 || !strings.HasSuffix(ic.File, ".webm") {
			t.Fatalf("%s: %d bytes, %v", ic.File, len(raw), err)
		}
		if string(raw[:4]) != "\x1a\x45\xdf\xa3" || !strings.Contains(string(raw[:64]), "webm") {
			t.Fatalf("%s is not a WEBM file", ic.File)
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
		f.sets[name] = append(f.sets[name], SetSticker{Emoji: it.Emoji, ID: "id-" + strings.TrimSuffix(it.Name, ".webm")})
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
	items := []EmojiItem{{Name: "check.webp", File: []byte("RIFF1234WEBP"), Emoji: "✅"}, {Name: "warn.webm", File: []byte("RIFF12345WEBP"), Emoji: "⚠️"}}
	if err := a.CreateEmojiSet(ctx, 42, "dark_v2_by_x", "Dark VPN", items); err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Sticker string   `json:"sticker"`
		Format  string   `json:"format"`
		Emoji   []string `json:"emoji_list"`
	}
	_ = json.Unmarshal([]byte(got.fields["stickers"]), &list)
	if got.fields["user_id"] != "42" || got.fields["name"] != "dark_v2_by_x" || got.fields["sticker_type"] != "custom_emoji" || got.fields["title"] != "Dark VPN" {
		t.Fatalf("fields: %v", got.fields)
	}
	if len(list) != 2 || list[0].Sticker != "attach://f0" || list[1].Sticker != "attach://f1" || list[0].Format != "static" || list[1].Format != "video" || list[1].Emoji[0] != "⚠️" || got.files["f0"] != 12 || got.files["f1"] != 13 {
		t.Fatalf("stickers: %v files: %v", list, got.files)
	}
	if err := a.AddEmojiToSet(ctx, 42, "dark_v2_by_x", items[1]); err != nil {
		t.Fatal(err)
	}
	var one struct {
		Sticker string   `json:"sticker"`
		Format  string   `json:"format"`
		Emoji   []string `json:"emoji_list"`
	}
	_ = json.Unmarshal([]byte(got.fields["sticker"]), &one)
	if one.Sticker != "attach://f0" || one.Format != "video" || one.Emoji[0] != "⚠️" || got.files["f0"] != 13 || got.fields["sticker_type"] != "" {
		t.Fatalf("add: %v %v", got.fields, got.files)
	}
	if err := a.CreateEmojiSet(ctx, 42, "x", "y", nil); err == nil {
		t.Fatal("an empty pack is refused before asking Telegram")
	}
}

// A hub that wears an older pack moves to this version's by itself when its
// bot starts, and tells the owner; a hub without the pack is left alone.
func TestDarkPackUpgradesAtStart(t *testing.T) {
	defer func(d time.Duration) { darkPackPause = d }(darkPackPause)
	darkPackPause = 0
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	defer func() { _ = s.SetHubEmojiPack(ctx, nil) }()
	_ = s.SetHubEmojiPack(ctx, nil)
	api := &packAPI{&fakeAPI{}, &fakeSets{sets: map[string][]SetSticker{}}}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}

	b.upgradeDarkPack(ctx) // no pack on: nothing happens
	time.Sleep(50 * time.Millisecond)
	if len(api.creates) != 0 || len(s.HubEmojiPack(ctx)) != 0 {
		t.Fatal("a hub without the pack does not get one by itself")
	}

	_ = s.SetHubEmojiPack(ctx, map[string]string{"🛍": "old-id"}) // the still pack of v1
	b.upgradeDarkPack(ctx)
	var told bool
	for i := 0; i < 300 && !told; i++ {
		for _, m := range api.take() {
			told = told || m.chat == ownerID && strings.Contains(m.text, "متحرک") && strings.Contains(m.text, "dark_"+darkPackVersion+"_by_test_bot")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !told {
		t.Fatal("the owner is told about the new pack")
	}
	if p := s.HubEmojiPack(ctx); p["🛍"] != "id-buy" || len(p) < 60 || s.Setting(ctx, "tg_emoji_hub_ver") != darkPackVersion || api.owner != ownerID {
		t.Fatalf("after the upgrade: %v %d %q", p["🛍"], len(p), s.Setting(ctx, "tg_emoji_hub_ver"))
	}
	creates := len(api.creates)
	b.upgradeDarkPack(ctx) // already this version
	time.Sleep(50 * time.Millisecond)
	if len(api.creates) != creates {
		t.Fatal("no second upgrade")
	}
	// A reseller's bot never does this.
	_ = s.SetSetting(ctx, "tg_emoji_hub_ver", "")
	rb := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, Seller: "milo", SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	rb.upgradeDarkPack(ctx)
	time.Sleep(50 * time.Millisecond)
	if len(api.creates) != creates {
		t.Fatal("not from a reseller's bot")
	}
}

// A card uploaded for the first time wears the custom emoji too (caption and
// buttons), and the fingerprint of the emoji changes with them.
func TestUploadedCardWearsEmoji(t *testing.T) {
	var mu sync.Mutex
	var caption, markup string
	refuse := false
	last := func() (string, string) {
		mu.Lock()
		defer mu.Unlock()
		return caption, markup
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = r.ParseMultipartForm(1 << 20)
		mu.Lock()
		caption, markup = r.FormValue("caption"), r.FormValue("reply_markup")
		no := refuse && strings.Contains(caption+markup, "emoji")
		mu.Unlock()
		if no {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: custom emoji are not allowed"}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1,"photo":[{"file_id":"P1"}]}}`)
	}))
	defer srv.Close()
	theme := map[string]string{"📦": "777", "🔄": "888"}
	a := &HTTPAPI{Token: "T", Base: srv.URL, Emoji: func() map[string]string { return theme }}
	kb := &Keyboard{Rows: [][]Button{{{Text: "🔄 تمدید", Data: "renew"}}}}
	id, err := a.UploadPhoto(context.Background(), 5, "card.jpg", []byte("jpg"), "📦 سرویس شما", kb)
	if err != nil || id != "P1" {
		t.Fatalf("upload: %q %v", id, err)
	}
	if c, m := last(); !strings.Contains(c, `<tg-emoji emoji-id="777">📦</tg-emoji>`) || !strings.Contains(m, `"icon_custom_emoji_id":"888"`) {
		t.Fatalf("caption %q markup %q", c, m)
	}
	sig := a.EmojiSig()
	theme = map[string]string{"📦": "999", "🔄": "888"}
	if sig == "" || a.EmojiSig() == sig {
		t.Fatalf("the fingerprint follows the emoji: %q %q", sig, a.EmojiSig())
	}
	if (&HTTPAPI{}).EmojiSig() != "" {
		t.Fatal("no emoji, no fingerprint")
	}
	// Telegram refuses custom emoji: the same card goes out plain.
	mu.Lock()
	refuse = true
	mu.Unlock()
	if id, err := a.UploadPhoto(context.Background(), 5, "card.jpg", []byte("jpg"), "📦 سرویس شما", kb); err != nil || id != "P1" {
		t.Fatalf("plain fallback: %q %v", id, err)
	}
	if c, m := last(); strings.Contains(c, "tg-emoji") || strings.Contains(m, "icon_custom_emoji_id") || !strings.Contains(m, "تمدید") {
		t.Fatalf("plain: caption %q markup %q", c, m)
	}
}

// The hub bot's buttons keep their plain emoji while the texts wear the
// pack; the owner can put the animated or the still pack on the buttons and
// take it off again.
func TestDarkPackButtons(t *testing.T) {
	text := map[string]string{"🔄": "live-renew", "📦": "live-box"}
	var btn map[string]string
	a := &HTTPAPI{Token: "T", Emoji: func() map[string]string { return text }, EmojiButtons: func() map[string]string { return btn }}
	kb := &Keyboard{Rows: [][]Button{{{Text: "🔄 تمدید", Data: "renew"}}}}
	if got := styleKeyboard(kb, a.buttonTheme(a.emojiTheme())); got.Rows[0][0].Icon != "" || got.Rows[0][0].Text != "🔄 تمدید" || a.EmojiSig() != "" {
		t.Fatalf("plain buttons: %+v sig %q", got.Rows[0][0], a.EmojiSig())
	}
	btn = map[string]string{"🔄": "still-renew"}
	if got := styleKeyboard(kb, a.buttonTheme(a.emojiTheme())); got.Rows[0][0].Icon != "still-renew" || got.Rows[0][0].Text != "تمدید" || a.EmojiSig() == "" {
		t.Fatalf("icons on: %+v", got.Rows[0][0])
	}
	// A bot without a set of its own for buttons uses the emoji of its texts.
	plain := &HTTPAPI{Token: "T", Emoji: func() map[string]string { return text }}
	if got := styleKeyboard(kb, plain.buttonTheme(plain.emojiTheme())); got.Rows[0][0].Icon != "live-renew" {
		t.Fatalf("same as texts: %+v", got.Rows[0][0])
	}

	defer func(d time.Duration) { darkPackPause = d }(darkPackPause)
	darkPackPause = 0
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	defer func() {
		_ = s.SetHubEmojiPack(ctx, nil)
		_ = s.SetHubEmojiButtons(ctx, nil)
		_, _ = s.AddEmoji(ctx, nil, true)
	}()
	_ = s.SetHubEmojiPack(ctx, nil)
	_ = s.SetHubEmojiButtons(ctx, nil)
	_, _ = s.AddEmoji(ctx, nil, true)
	sets := &fakeSets{sets: map[string][]SetSticker{"dark_v1_by_test_bot": {{Emoji: "🛍️", ID: "v1-buy"}, {Emoji: "✅", ID: "v1-check"}}}}
	api := &packAPI{&fakeAPI{}, sets}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}

	b.Handle(ctx, msg(ownerID, "/darkemoji_btn_live"))
	find(t, api.take(), ownerID, "اول پک دارک را روشن کنید")
	_ = s.SetHubEmojiPack(ctx, map[string]string{"🛍": "v2-buy", "👛": "v2-wallet"})
	if len(s.HubEmojiButtons(ctx)) != 0 {
		t.Fatal("the pack alone puts nothing on the buttons")
	}
	b.Handle(ctx, msg(ownerID, "/darkemoji_btn_live"))
	find(t, api.take(), ownerID, "آیکون متحرک")
	if m := s.HubEmojiButtons(ctx); m["🛍"] != "v2-buy" || m["👛"] != "v2-wallet" {
		t.Fatalf("live: %v", m)
	}
	b.Handle(ctx, msg(ownerID, "/darkemoji_btn_still"))
	find(t, api.take(), ownerID, "آیکون ثابت")
	if m := s.HubEmojiButtons(ctx); m["🛍"] != "v1-buy" || m["✅"] != "v1-check" || m["☑"] != "v1-check" || m["👛"] != "" {
		t.Fatalf("still: %v", m)
	}
	// The owner's own /emoji choice is on the buttons in every mode.
	_, _ = s.AddEmoji(ctx, map[string]string{"🦄": "mine"}, false)
	b.Handle(ctx, msg(ownerID, "/darkemoji_btn_off"))
	find(t, api.take(), ownerID, "ایموجی معمولی")
	if m := s.HubEmojiButtons(ctx); len(m) != 1 || m["🦄"] != "mine" || s.Setting(ctx, "tg_emoji_hub_btn_mode") != "off" {
		t.Fatalf("off: %v", m)
	}
	// Buttons the owner made plain stay plain when a new pack arrives; live
	// ones (and a hub that never chose) follow it; the pack off clears them.
	b.darkButtonsFollow(ctx, map[string]string{"🛍": "v3-buy"})
	if s.HubEmojiButtons(ctx)["🛍"] != "" {
		t.Fatal("plain buttons do not follow a new pack")
	}
	b.Handle(ctx, msg(ownerID, "/darkemoji_btn_live"))
	api.take()
	b.darkButtonsFollow(ctx, map[string]string{"🛍": "v3-buy"})
	if s.HubEmojiButtons(ctx)["🛍"] != "v3-buy" {
		t.Fatal("live buttons take the new ids")
	}
	b.Handle(ctx, msg(ownerID, "/darkemoji_off"))
	find(t, api.take(), ownerID, "خاموش شد")
	if m := s.HubEmojiButtons(ctx); len(m) != 1 || m["🦄"] != "mine" {
		t.Fatalf("pack off: %v", m)
	}
	if s.Setting(ctx, "tg_emoji_hub_btn_mode") != "" {
		t.Fatal("the pack off forgets the choice")
	}
	b.darkButtonsFollow(ctx, map[string]string{"🛍": "v4-buy"})
	if s.HubEmojiButtons(ctx)["🛍"] != "v4-buy" {
		t.Fatal("a hub that never chose gets the pack on its buttons")
	}
	_ = s.SetHubEmojiButtons(ctx, nil)
	// Not on a reseller's bot.
	rb := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, Seller: "milo", SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	rb.Handle(ctx, msg(ownerID, "/darkemoji_btn_still"))
	api.take()
	if m := s.HubEmojiButtons(ctx); len(m) != 1 {
		t.Fatalf("a reseller's bot changed the hub's buttons: %v", m)
	}
}

// The Dark skin shows no emoji on buttons — except the ones the bot has an
// icon for: those stay in the label and become the button's icon, and a
// screen's title gets its mark back the same way.
func TestPlainSkinKeepsIconedEmoji(t *testing.T) {
	sk := skins["signature"]
	if !sk.plain || sk.label("🛍 خرید اشتراک") != "خرید اشتراک" || sk.head("🛍") != "" {
		t.Fatalf("without icons the skin is plain: %q %q", sk.label("🛍 خرید اشتراک"), sk.head("🛍"))
	}
	sk.btnIcons = map[string]string{"🛍": "b1", "⚠": "b2"}
	sk.textIcons = map[string]string{"🛍": "t1"}
	if got := sk.label("🛍 خرید اشتراک"); got != "🛍 خرید اشتراک" {
		t.Fatalf("an emoji with an icon stays: %q", got)
	}
	if got := sk.label("⚠️ هشدار"); got != "⚠️ هشدار" {
		t.Fatalf("with a variation selector: %q", got)
	}
	if got := sk.label("🦄 چیز دیگر"); got != "چیز دیگر" {
		t.Fatalf("an emoji without an icon still goes: %q", got)
	}
	if sk.label("بیشتر") != "بیشتر" || sk.label("") != "" {
		t.Fatal("labels without emoji are untouched")
	}
	if sk.head("🛍") != "🛍 " || sk.head("🦄") != "" {
		t.Fatalf("titles: %q %q", sk.head("🛍"), sk.head("🦄"))
	}
	kb := sk.dress(&Keyboard{Rows: [][]Button{{{Text: "🛍 خرید", Data: "shop"}, {Text: "🦄 دیگر", Data: "x"}}}})
	out := styleKeyboard(kb, sk.btnIcons)
	if out.Rows[0][0].Icon != "b1" || out.Rows[0][0].Text != "خرید" || out.Rows[0][1].Icon != "" || out.Rows[0][1].Text != "دیگر" {
		t.Fatalf("dressed and styled: %+v", out.Rows[0])
	}

	// The bot hands the skin what its API can show right now.
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.SetSetting(ctx, "theme:", "signature")
	text := map[string]string{"🛍": "t1"}
	b := &Bot{Store: s, API: &HTTPAPI{Token: "T", Emoji: func() map[string]string { return text }, EmojiButtons: func() map[string]string { return nil }}, Owners: map[int64]bool{}}
	if got := b.skin(ctx); got.label("🛍 خرید") != "خرید" || got.head("🛍") != "🛍 " {
		t.Fatalf("icons in texts only: %q %q", got.label("🛍 خرید"), got.head("🛍"))
	}
	b.API = &HTTPAPI{Token: "T", Emoji: func() map[string]string { return text }}
	if got := b.skin(ctx); got.label("🛍 خرید") != "🛍 خرید" {
		t.Fatalf("icons on buttons: %q", got.label("🛍 خرید"))
	}
	b.API = &fakeAPI{}
	if got := b.skin(ctx); got.label("🛍 خرید") != "خرید" || got.head("🛍") != "" {
		t.Fatal("a bot without custom emoji keeps the skin plain")
	}
}

// Beside an icon, words too long for half a row get a row of their own (a
// Mini App button sooner), and the buttons after them pair up again.
func TestIconedLongButtonsTakeARow(t *testing.T) {
	icons := map[string]string{"🌐": "i1", "🤝": "i2", "📦": "i3", "💬": "i4", "👤": "i5", "➕": "i6"}
	app := &WebApp{URL: "https://x.example/app/"}
	status := Button{Text: "🌐 وضعیت سرورها", WebApp: app}
	panel := Button{Text: "🤝 پنل نمایندگی (خرید)", Data: "panel"}
	mine := Button{Text: "📦 سرویس‌های من", Data: "mine"}
	for _, c := range []struct {
		btn  Button
		want bool
	}{
		{status, true}, {panel, true}, {mine, false},
		{Button{Text: "🌐 سرورها", WebApp: app}, false},
		{Button{Text: "🌐 وضعیت سرورها", Data: "status"}, false},       // not a Mini App button: twelve letters fit
		{Button{Text: "🦄 یک دکمهٔ خیلی خیلی بلند", Data: "x"}, false}, // no icon for it: left alone
		{Button{Text: "وضعیت سرورهای ما در جهان", Data: "x"}, false},
	} {
		if got := crowded(c.btn, icons); got != c.want {
			t.Fatalf("%q: crowded = %v", c.btn.Text, got)
		}
	}
	if crowded(status, nil) {
		t.Fatal("no icons, nothing is crowded")
	}
	list := []menuButton{{"mine", mine, false}, {"status", status, false}, {"support", Button{Text: "💬 پشتیبانی", Data: "support"}, false},
		{"me", Button{Text: "👤 حساب من", Data: "me"}, false}, {"panel", panel, false}, {"more", Button{Text: "➕ بیشتر", Data: "more"}, false}}
	shape := func(rows [][]Button) string {
		var out []string
		for _, r := range rows {
			var keys []string
			for _, b := range r {
				keys = append(keys, strings.Fields(b.Text)[1])
			}
			out = append(out, strings.Join(keys, "+"))
		}
		return strings.Join(out, " | ")
	}
	long := func(b Button) bool { return crowded(b, icons) }
	if got := shape(layoutMenu(list, hubcore.BotLook{}, long)); got != "سرویس‌های | وضعیت | پشتیبانی+حساب | پنل | بیشتر" {
		t.Fatalf("with icons: %s", got)
	}
	if got := shape(layoutMenu(list, hubcore.BotLook{})); got != "سرویس‌های+وضعیت | پشتیبانی+حساب | پنل+بیشتر" {
		t.Fatalf("without icons the layout is the old one: %s", got)
	}
	// Other screens of the Dark skin: a crowded pair goes one under the other.
	sk := skins["signature"]
	sk.btnIcons = icons
	kb := sk.dress(&Keyboard{Rows: [][]Button{{mine, panel}, {Button{Text: "💬 پشتیبانی", Data: "s"}, Button{Text: "👤 حساب من", Data: "me"}}}})
	if len(kb.Rows) != 3 || len(kb.Rows[0]) != 1 || len(kb.Rows[1]) != 1 || len(kb.Rows[2]) != 2 || kb.Rows[1][0].Text != "🤝 پنل نمایندگی (خرید)" {
		t.Fatalf("dressed rows: %+v", kb.Rows)
	}
	sk.btnIcons = nil
	if kb := sk.dress(&Keyboard{Rows: [][]Button{{mine, panel}}}); len(kb.Rows) != 1 || kb.Rows[0][1].Text != "پنل نمایندگی (خرید)" {
		t.Fatalf("no icons: %+v", kb.Rows)
	}
}
