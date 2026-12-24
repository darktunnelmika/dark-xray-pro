package tgbot

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// The Dark emoji pack: the hub's own animated custom emoji (dark tiles, red
// glyphs that move),
// made once in the owner's Telegram account and then worn by the hub's bot
// in place of the plain emoji in its messages and buttons. Telegram shows
// custom emoji from a bot only while the bot's owner has Premium; when it
// refuses, the bot falls back to plain emoji by itself (see style.go).

//go:embed emojipack/*
var emojiPackFS embed.FS

// darkPackVersion is part of the pack's name: a redrawn pack gets a new one.
const darkPackVersion = "v2" // v1: still pictures; v2: animated

type packIcon struct {
	File  string   `json:"f"`
	Emoji string   `json:"e"`
	Alias []string `json:"a"`
}

func darkPackIcons() []packIcon {
	var out []packIcon
	raw, _ := emojiPackFS.ReadFile("emojipack/index.json")
	_ = json.Unmarshal(raw, &out)
	return out
}

func darkPackName(botUser string) string {
	return "dark_" + darkPackVersion + "_by_" + strings.TrimPrefix(botUser, "@")
}

// EmojiItem is one custom emoji to upload.
type EmojiItem struct {
	Name  string // file name
	File  []byte // 100×100: WEBM (animated) or WEBP/PNG (still)
	Emoji string // the plain emoji it stands for
}

// SetSticker is one custom emoji of an existing pack.
type SetSticker struct {
	Emoji string `json:"emoji"`
	ID    string `json:"custom_emoji_id"`
}

// EmojiSet lists a custom emoji pack; nil without an error when there is
// no pack of that name.
func (a *HTTPAPI) EmojiSet(ctx context.Context, name string) ([]SetSticker, error) {
	var out struct {
		Stickers []SetSticker `json:"stickers"`
	}
	err := a.callJSON(ctx, "getStickerSet", map[string]any{"name": name}, &out)
	if err != nil && strings.Contains(strings.ToUpper(err.Error()), "STICKERSET_INVALID") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if out.Stickers == nil {
		out.Stickers = []SetSticker{}
	}
	return out.Stickers, nil
}

func emojiUpload(fields map[string]string, items []EmojiItem, listKey string) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	type in struct {
		Sticker string   `json:"sticker"`
		Format  string   `json:"format"`
		Emoji   []string `json:"emoji_list"`
	}
	list := make([]in, len(items))
	for i, it := range items {
		format := "static"
		if strings.HasSuffix(it.Name, ".webm") {
			format = "video"
		}
		list[i] = in{Sticker: "attach://f" + strconv.Itoa(i), Format: format, Emoji: []string{it.Emoji}}
	}
	var raw []byte
	if listKey == "sticker" {
		raw, _ = json.Marshal(list[0])
	} else {
		raw, _ = json.Marshal(list)
	}
	fields[listKey] = string(raw)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return nil, "", err
		}
	}
	for i, it := range items {
		fw, err := w.CreateFormFile("f"+strconv.Itoa(i), it.Name)
		if err != nil {
			return nil, "", err
		}
		if _, err := fw.Write(it.File); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

// CreateEmojiSet makes a custom emoji pack owned by a user (1 to 50 items).
func (a *HTTPAPI) CreateEmojiSet(ctx context.Context, owner int64, name, title string, items []EmojiItem) error {
	if len(items) == 0 || len(items) > 50 {
		return errors.New("telegram createNewStickerSet: 1 to 50 items")
	}
	body, ctype, err := emojiUpload(map[string]string{"user_id": strconv.FormatInt(owner, 10), "name": name, "title": title, "sticker_type": "custom_emoji"}, items, "stickers")
	if err != nil {
		return err
	}
	return a.call(ctx, "createNewStickerSet", body, ctype, nil)
}

// AddEmojiToSet adds one custom emoji to an existing pack.
func (a *HTTPAPI) AddEmojiToSet(ctx context.Context, owner int64, name string, item EmojiItem) error {
	body, ctype, err := emojiUpload(map[string]string{"user_id": strconv.FormatInt(owner, 10), "name": name}, []EmojiItem{item}, "sticker")
	if err != nil {
		return err
	}
	return a.call(ctx, "addStickerToSet", body, ctype, nil)
}

type emojiSetAPI interface {
	EmojiSet(ctx context.Context, name string) ([]SetSticker, error)
	CreateEmojiSet(ctx context.Context, owner int64, name, title string, items []EmojiItem) error
	AddEmojiToSet(ctx context.Context, owner int64, name string, item EmojiItem) error
}

// darkPackPause is the wait between single uploads (Telegram's flood limit).
var darkPackPause = 350 * time.Millisecond

// installDarkPack makes the pack when it does not exist yet, adds the icons
// it lacks, and returns plain emoji → custom emoji id for every icon the
// pack holds (aliases included), with the pack's name and what was left out.
func installDarkPack(ctx context.Context, api emojiSetAPI, owner int64, botUser string) (map[string]string, string, []string, error) {
	icons := darkPackIcons()
	if len(icons) == 0 || botUser == "" {
		return nil, "", nil, errors.New("pack files or bot name missing")
	}
	name := darkPackName(botUser)
	item := func(ic packIcon) (EmojiItem, bool) {
		raw, err := emojiPackFS.ReadFile("emojipack/" + ic.File)
		return EmojiItem{Name: ic.File, File: raw, Emoji: ic.Emoji}, err == nil && len(raw) > 0
	}
	have, err := api.EmojiSet(ctx, name)
	if err != nil {
		return nil, name, nil, err
	}
	if have == nil { // new: the first fifty in one request
		var first []EmojiItem
		for _, ic := range icons {
			if it, ok := item(ic); ok && len(first) < 50 {
				first = append(first, it)
			}
		}
		if err := api.CreateEmojiSet(ctx, owner, name, "Dark VPN", first); err != nil {
			// One refused emoji fails the whole request: start with one and add the rest singly.
			if err2 := api.CreateEmojiSet(ctx, owner, name, "Dark VPN", first[:1]); err2 != nil {
				return nil, name, nil, err
			}
		}
		if have, err = api.EmojiSet(ctx, name); err != nil {
			return nil, name, nil, err
		}
	}
	in := map[string]bool{}
	for _, s := range have {
		in[emojiKey(s.Emoji)] = true
	}
	var skipped []string
	added := false
	for _, ic := range icons {
		if in[emojiKey(ic.Emoji)] {
			continue
		}
		it, ok := item(ic)
		if !ok {
			continue
		}
		select {
		case <-ctx.Done():
			return nil, name, nil, ctx.Err()
		case <-time.After(darkPackPause):
		}
		if err := api.AddEmojiToSet(ctx, owner, name, it); err != nil {
			skipped = append(skipped, ic.Emoji)
			continue
		}
		added = true
	}
	if added {
		if have, err = api.EmojiSet(ctx, name); err != nil {
			return nil, name, nil, err
		}
	}
	out := darkPackMap(icons, have)
	if len(out) == 0 {
		return nil, name, skipped, errors.New("the pack came back empty")
	}
	return out, name, skipped, nil
}

// darkPackMap turns a pack's emoji into plain emoji → custom emoji id, the
// icons' other emoji (aliases) included.
func darkPackMap(icons []packIcon, have []SetSticker) map[string]string {
	ids := map[string]string{}
	for _, s := range have {
		if s.ID != "" {
			ids[emojiKey(s.Emoji)] = s.ID
		}
	}
	out := map[string]string{}
	for _, ic := range icons {
		id := ids[emojiKey(ic.Emoji)]
		if id == "" {
			continue
		}
		out[emojiKey(ic.Emoji)] = id
		for _, a := range ic.Alias {
			if k := emojiKey(a); k != "" {
				out[k] = id
			}
		}
	}
	return out
}

var darkPackBusy atomic.Bool

// darkButtons is the owner's choice for the buttons of the hub's bot: the
// animated pack (live, what a new pack gets), the still pack of v1 (still)
// or the plain emoji (off).
func (b *Bot) darkButtons(ctx context.Context, chat int64, mode string) {
	var pack map[string]string
	switch mode {
	case "live":
		pack = b.Store.HubEmojiPack(ctx)
		if len(pack) == 0 {
			b.send(ctx, chat, "اول پک دارک را روشن کنید: /darkemoji", nil)
			return
		}
	case "still":
		api, ok := b.API.(emojiSetAPI)
		user, err := b.API.Me(ctx)
		if !ok || err != nil {
			b.send(ctx, chat, "پک ثابت خوانده نشد.", nil)
			return
		}
		have, err := api.EmojiSet(ctx, "dark_v1_by_"+strings.TrimPrefix(user, "@"))
		if pack = darkPackMap(darkPackIcons(), have); err != nil || len(pack) == 0 {
			b.send(ctx, chat, "پک ثابت دارک در این حساب پیدا نشد.", nil)
			return
		}
	default:
		mode = "off"
	}
	if err := b.Store.SetHubEmojiButtons(ctx, pack); err != nil {
		b.send(ctx, chat, "ذخیره نشد: "+esc(faErr(err)), nil)
		return
	}
	_ = b.Store.SetSetting(ctx, "tg_emoji_hub_btn_mode", mode)
	text := map[string]string{"off": "دکمه‌ها دوباره ایموجی معمولی دارند.", "live": "دکمه‌ها آیکون متحرک دارک گرفتند.", "still": "دکمه‌ها آیکون ثابت دارک گرفتند."}[mode]
	b.send(ctx, chat, "✅ "+text+"\n\nاگر کنار دکمه‌های زیر آیکون نمی‌بینید، تلگرام شما آیکون دکمه را نشان نمی‌دهد: /darkemoji_btn_off\n\nحالت‌ها: /darkemoji_btn_live · /darkemoji_btn_still · /darkemoji_btn_off",
		&Keyboard{Rows: [][]Button{{{Text: "🛒 خرید سرویس", Data: "shop"}, {Text: "📊 سرویس‌های من", Data: "mine"}}}})
}

// darkEmoji is the owner's /darkemoji on the hub's own bot: build or
// refresh the Dark pack and put it on, or (off) take it off again.
func (b *Bot) darkEmoji(ctx context.Context, chat int64, off bool) {
	if off {
		if err := b.Store.SetHubEmojiPack(ctx, nil); err != nil {
			b.send(ctx, chat, "خاموش نشد: "+esc(faErr(err)), nil)
			return
		}
		_ = b.Store.SetHubEmojiButtons(ctx, nil)
		_ = b.Store.SetSetting(ctx, "tg_emoji_hub_btn_mode", "")
		b.send(ctx, chat, "پک ایموجی دارک خاموش شد؛ ربات دوباره ایموجی معمولی نشان می‌دهد.\nبرای روشن‌کردن دوباره: /darkemoji", nil)
		return
	}
	api, ok := b.API.(emojiSetAPI)
	if !ok {
		b.send(ctx, chat, "این ربات نمی‌تواند پک ایموجی بسازد.", nil)
		return
	}
	if !darkPackBusy.CompareAndSwap(false, true) {
		b.send(ctx, chat, "⏳ پک دارک در حال ساخت است؛ چند لحظه صبر کنید.", nil)
		return
	}
	b.send(ctx, chat, "⏳ در حال ساخت پک ایموجی دارک… تا یک دقیقه طول می‌کشد.", nil)
	go func() {
		defer darkPackBusy.Store(false)
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		user, err := b.API.Me(wctx)
		var pack map[string]string
		var name string
		var skipped []string
		if err == nil {
			pack, name, skipped, err = installDarkPack(wctx, api, chat, user)
		}
		if err == nil {
			err = b.Store.SetHubEmojiPack(wctx, pack)
		}
		if err == nil {
			_ = b.Store.SetSetting(wctx, "tg_emoji_hub_ver", darkPackVersion)
			b.darkButtonsFollow(wctx, pack)
		}
		if err != nil {
			b.send(wctx, chat, "❌ پک دارک ساخته نشد: "+esc(faErr(err))+"\n\nاگر حساب صاحب ربات تلگرام پریمیوم ندارد، ربات نمی‌تواند ایموجی اختصاصی نشان دهد.", nil)
			return
		}
		note := ""
		if len(skipped) > 0 {
			note = "\n" + fmt.Sprintf("⚠️ %d آیکون اضافه نشد: %s", len(skipped), strings.Join(skipped, " "))
		}
		b.send(wctx, chat, fmt.Sprintf("✅ پک ایموجی دارک روشن شد (%d ایموجی).%s\n\nنمونه: 🛍 خرید · 📦 سرویس‌ها · 👛 کیف پول · 🌐 سرورها · 💬 پشتیبانی · 🎁 هدیه\n\nپک: https://t.me/addemoji/%s\nخاموش‌کردن: /darkemoji_off\nآیکون دکمه‌ها: /darkemoji_btn_live · /darkemoji_btn_still · /darkemoji_btn_off", len(pack), note, name),
			&Keyboard{Rows: [][]Button{{{Text: "🛒 خرید سرویس", Data: "shop"}, {Text: "📊 سرویس‌های من", Data: "mine"}}}})
	}()
}

// upgradeDarkPack runs when the hub's bot starts: a hub that already wears
// the pack moves to this version's pack by itself (new files, a new pack in
// the owner's account); a failure leaves the pack it has on.
func (b *Bot) upgradeDarkPack(ctx context.Context) {
	if b.Seller != "" || len(b.Store.HubEmojiPack(ctx)) == 0 || b.Store.Setting(ctx, "tg_emoji_hub_ver") == darkPackVersion {
		return
	}
	api, ok := b.API.(emojiSetAPI)
	var owner int64
	for id := range b.Owners {
		if owner == 0 || id < owner {
			owner = id
		}
	}
	if !ok || owner == 0 || !darkPackBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer darkPackBusy.Store(false)
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Minute)
		defer cancel()
		user, err := b.API.Me(wctx)
		if err != nil {
			b.logf("tgbot dark emoji: %v", err)
			return
		}
		pack, name, skipped, err := installDarkPack(wctx, api, owner, user)
		if err == nil {
			err = b.Store.SetHubEmojiPack(wctx, pack)
		}
		if err != nil {
			b.logf("tgbot dark emoji: the new pack was not made (the old one stays on): %v", err)
			return
		}
		_ = b.Store.SetSetting(wctx, "tg_emoji_hub_ver", darkPackVersion)
		b.darkButtonsFollow(wctx, pack)
		note := ""
		if len(skipped) > 0 {
			note = "\n" + fmt.Sprintf("⚠️ %d آیکون اضافه نشد: %s", len(skipped), strings.Join(skipped, " "))
		}
		b.send(wctx, owner, fmt.Sprintf("✨ پک ایموجی دارک به‌روز شد: آیکون‌ها حالا متحرک‌اند (%d ایموجی).%s\n\nنمونه: 🛍 خرید · 📦 سرویس‌ها · 👛 کیف پول · 🔄 تمدید · 🔔 اعلان · ⚡ سرعت\n\nپک: https://t.me/addemoji/%s", len(pack), note, name), nil)
	}()
}

// darkButtonsFollow puts a new pack on the buttons too, unless the owner
// chose the still pack or plain emoji for them.
func (b *Bot) darkButtonsFollow(ctx context.Context, pack map[string]string) {
	if m := b.Store.Setting(ctx, "tg_emoji_hub_btn_mode"); m == "live" || m == "" {
		_ = b.Store.SetHubEmojiButtons(ctx, pack)
	}
}
