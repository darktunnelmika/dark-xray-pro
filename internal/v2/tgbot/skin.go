package tgbot

import (
	"context"
	"embed"
	"strings"
)

// A bot's skin goes with its store's theme (theme:<seller>, the same choice
// as the Mini App's): the emoji in front of the buttons, the line under the
// store's name, the squares of the volume bar and a banner over the menu.
// Telegram draws the chat itself, so a skin is made of these, not colours.
// The words of a button never change, so the keyboard still finds its
// action (keyboardAction drops the emoji).

//go:embed banners/*.jpg
var skinBanners embed.FS

type skin struct {
	pre, post string            // around the store's name
	sep       string            // the line under the greeting ("" = the usual one)
	bar       [4]string         // full, low (under a quarter), last (under a tenth), empty
	icons     map[string]string // a button's leading emoji → this skin's
	plain     bool              // no emoji in front of buttons at all
	// A plain skin on a bot that wears custom emoji (the Dark pack): an
	// emoji the bot has an icon for stays, because it is shown as that icon
	// and not as the usual emoji. Filled in by Bot.skin.
	textIcons, btnIcons map[string]string
	banner              string // file under banners/ ("" = none)
}

var skins = map[string]skin{
	"": {pre: "✨ "},
	"blossom": {pre: "🌸 ", post: " 🌸", sep: "· · ୨୧ · · · · ୨୧ · ·", bar: [4]string{"🩷", "💛", "❤️", "🤍"}, banner: "blossom.jpg",
		icons: map[string]string{"🛍": "💖", "🎁": "🎀", "📦": "🌸", "👛": "👛", "🎡": "🎠", "👤": "🦋", "🌐": "🌷", "📚": "💫",
			"💬": "💌", "🤝": "👑", "📱": "🦄", "🔄": "💞", "🎟": "🍬", "👥": "💝", "🔗": "🎐", "➕": "🌼", "💼": "👑"}},
	"cyber": {pre: "🟣 ", post: " 🟣", sep: "━━━━━━━━━━━━━━", bar: [4]string{"🟪", "🟨", "🟥", "⬛"}, banner: "cyber.jpg",
		icons: map[string]string{"🛍": "🚀", "🎁": "🎮", "📦": "🔋", "👤": "👾", "🌐": "🛰", "📚": "💡", "💬": "🎧", "📱": "🕹", "🔄": "♻️", "➕": "⚡️", "👥": "🤖"}},
	"royal": {pre: "👑 ", sep: "◆ ─────────── ◆", bar: [4]string{"🟨", "🟧", "🟥", "⬛"}, banner: "royal.jpg",
		icons: map[string]string{"🛍": "💎", "🎁": "🎩", "📦": "🗂", "👤": "🤵", "🌐": "🏛", "📚": "📜", "💬": "🛎", "📱": "👑", "🔄": "🔁", "🤝": "🏆", "👥": "🥂"}},
	"minimal": {sep: "──────────────", bar: [4]string{"●", "●", "●", "○"}, plain: true},
	"aurora": {pre: "🌌 ", sep: "✦ ･ ｡ ✧ ･ ✦ ･ ｡ ✧ ･ ✦", bar: [4]string{"🟦", "🟨", "🟥", "⬛"}, banner: "aurora.jpg",
		icons: map[string]string{"🛍": "🪐", "🎁": "✨", "📦": "🌠", "👤": "🧑‍🚀", "🌐": "🌍", "📚": "🔭", "💬": "📡", "📱": "🌌", "🔄": "🌀", "👥": "💫"}},
	"sunset": {pre: "🌅 ", sep: "〰〰〰〰〰〰〰〰〰〰", bar: [4]string{"🟧", "🟨", "🟥", "⬜"}, banner: "sunset.jpg",
		icons: map[string]string{"🛍": "🌴", "🎁": "🍹", "📦": "🧳", "👤": "😎", "🌐": "🗺", "📚": "🧭", "💬": "🔥", "📱": "🌞", "🔄": "🔆", "👥": "🏝"}},
	// The hub's own bot: no emoji in front of the buttons, and the menu under
	// the customer's own card (card.go).
	"signature": {sep: "▰▰▰▰▰▰▰▰▰▰▰▰▰▰", bar: [4]string{"🟥", "🟧", "🟨", "⬛"}, plain: true},
	"ocean": {pre: "🌊 ", sep: "〰〰〰〰〰〰〰〰〰〰", bar: [4]string{"🟦", "🟨", "🟥", "⬜"}, banner: "ocean.jpg",
		icons: map[string]string{"🛍": "🐳", "🎁": "🐚", "📦": "💧", "👤": "🐬", "🌐": "🧭", "📚": "⚓️", "💬": "🛟", "📱": "🌊", "👥": "🐠"}},
}

// skinName is this bot's theme; one with no skin of its own (the first
// colour themes) wears the usual one.
func (b *Bot) skinName(ctx context.Context) string {
	t := b.Store.Setting(ctx, "theme:"+b.Seller)
	if _, ok := skins[t]; !ok {
		return ""
	}
	return t
}

func (b *Bot) skin(ctx context.Context) skin {
	sk := skins[b.skinName(ctx)]
	if sk.plain {
		if es, ok := b.API.(interface {
			EmojiSets() (text, buttons map[string]string)
		}); ok {
			sk.textIcons, sk.btnIcons = es.EmojiSets()
		}
	}
	return sk
}

// How many letters fit beside an icon when two buttons share a row: read
// off a wide iPhone (eleven letters sat well, a Mini App button was cut
// after eight) and kept on the safe side. A Mini App button also carries
// Telegram's own mark in its corner.
const iconRoom, iconRoomApp = 12, 7

// crowded reports whether a button that gets an icon has words too long for
// half a row: Telegram cuts them off instead of shrinking them.
func crowded(btn Button, icons map[string]string) bool {
	if !hasIcon(btn.Text, icons) {
		return false
	}
	words := strings.TrimLeftFunc(btn.Text, func(r rune) bool { return r > 0x2000 || r == ' ' || r == '️' })
	n := 0
	for _, r := range words {
		if r != '\u200c' && r != '\u200d' && r != '\ufe0f' {
			n++
		}
	}
	if btn.WebApp != nil {
		return n > iconRoomApp
	}
	return n > iconRoom
}

// hasIcon reports whether s starts with an emoji the set has an icon for.
func hasIcon(s string, set map[string]string) bool {
	rs := []rune(s)
	if len(set) == 0 || len(rs) == 0 {
		return false
	}
	_, n := matchEmoji(rs, set)
	return n > 0
}

// label puts the skin's emoji in front of a button's words.
func (k skin) label(label string) string {
	if k.plain {
		if hasIcon(label, k.btnIcons) {
			return label // becomes the button's own icon
		}
		if words := strings.TrimLeftFunc(label, func(r rune) bool { return r > 0x2000 || r == ' ' || r == '️' }); words != "" {
			return words
		}
		return label
	}
	for from, to := range k.icons {
		if rest, ok := strings.CutPrefix(label, from); ok {
			return to + strings.TrimPrefix(rest, "️")
		}
	}
	return label
}

// title is the store's name as the first line of the menu.
func (k skin) title(brand string) string { return k.pre + "<b>" + esc(brand) + "</b>" + k.post }

// line is the divider under the greeting.
func (k skin) line() string {
	if k.sep != "" {
		return k.sep
	}
	return line
}

// paint redraws the usual volume bar in the skin's squares.
func (k skin) paint(bar string) string {
	if k.bar[0] == "" {
		return bar
	}
	return strings.NewReplacer("🟩", k.bar[0], "🟨", k.bar[1], "🟥", k.bar[2], "⬜", k.bar[3]).Replace(bar)
}

// skinBanner is the skin's picture for the top of the menu (nil = none).
func (k skin) bannerJPG() []byte {
	if k.banner == "" {
		return nil
	}
	img, _ := skinBanners.ReadFile("banners/" + k.banner)
	return img
}

// dress relabels a customer screen's buttons in the skin.
func (k skin) dress(kb *Keyboard) *Keyboard {
	if kb == nil || (len(k.icons) == 0 && !k.plain) {
		return kb
	}
	out := &Keyboard{}
	for _, r := range kb.Rows {
		// Two to a row with an icon and long words: one under the other.
		if len(r) == 2 && (crowded(r[0], k.btnIcons) || crowded(r[1], k.btnIcons)) {
			for _, btn := range r {
				btn.Text = k.label(btn.Text)
				out.Rows = append(out.Rows, []Button{btn})
			}
			continue
		}
		row := append([]Button(nil), r...)
		for j := range row {
			row[j].Text = k.label(row[j].Text)
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}

// head is the skin's mark in front of a screen's title ("" in the plain one).
func (k skin) head(usual string) string {
	if k.plain {
		if hasIcon(usual, k.textIcons) {
			return usual + " "
		}
		return ""
	}
	if m := strings.TrimSpace(k.pre); m != "" && m != "✨" {
		return m + " "
	}
	return usual + " "
}

// copySub is a one-tap "copy the subscription link" button (nil when the
// address is longer than Telegram lets a button copy).
func copySub(u string) []Button {
	if u == "" || len(u) > 256 {
		return nil
	}
	return row(Button{Text: "📋 کپی لینک اشتراک", Copy: &CopyText{Text: u}, Style: "success"})
}

// lined swaps the usual divider under a screen's title for the skin's.
func (k skin) lined(text string) string {
	if k.sep == "" {
		return text
	}
	return strings.Replace(text, line, k.sep, 1)
}
