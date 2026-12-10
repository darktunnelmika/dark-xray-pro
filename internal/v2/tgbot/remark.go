package tgbot

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A reseller's config names (the remark template of its brand), from its
// home screen: "R:rmk" shows them, "R:rmk:<n>" picks a ready one,
// "R:rmk:c" asks for its own. The server's name always stays (hubcore).

func (b *Bot) remarkScreen(ctx context.Context, chat int64, rep string) {
	br := b.Store.RepBrand(ctx, rep)
	cur := strings.TrimSpace(br.RemarkTemplate)
	now := "پیش‌فرض (فقط اسم سرور)"
	if cur != "" {
		now = "<code>" + esc(cur) + "</code>"
	}
	// The sample: its first server, as it names it.
	sample := ""
	locs := b.Store.SellerLocations(ctx, rep)
	if len(locs) > 0 {
		sample = locs[0]
		if n := br.Locations[sample]; n != "" {
			sample = n
		}
	}
	text := fmt.Sprintf("🏷 <b>اسم کانفیگ‌ها</b>\n%s\nاسمی که مشتری‌های شما کنار هر کانفیگ در v2rayNG، Hiddify و بقیهٔ اپ‌ها می‌بینند.\n\nالان: %s\nنمونه: <b>%s</b>\n\n"+
		"یکی را انتخاب کنید یا اسم دلخواه بفرستید. اسم هر سرور را هم می‌توانید جدا عوض کنید («📍 اسم هر لوکیشن»). مشتری‌ها بعد از به‌روزرسانی ساب در اپشان اسم تازه را می‌بینند.",
		line, now, esc(hubcore.RemarkPreviewAt(cur, br.Title, sample)))
	kb := &Keyboard{}
	for i, p := range hubcore.RemarkPresets {
		label := p.Fa
		if p.Tpl == cur {
			label = "✅ " + label
		}
		kb.Rows = append(kb.Rows, []Button{repBtn(label, "rmk:"+strconv.Itoa(i))})
	}
	custom := "✍️ اسم دلخواه"
	if cur != "" && !isRemarkPreset(cur) {
		custom = "✅ " + custom
	}
	kb.Rows = append(kb.Rows, []Button{repBtn(custom, "rmk:c")})
	if len(locs) > 0 {
		kb.Rows = append(kb.Rows, []Button{repBtn(fmt.Sprintf("📍 اسم هر لوکیشن (%s)", faInt(int64(len(locs)))), "rmk:l")})
	}
	kb.Rows = append(kb.Rows, []Button{repBtn("🏠 داشبورد", "home")})
	b.send(ctx, chat, text, kb)
}

// locationsScreen lists the reseller's servers, each with its own name.
func (b *Bot) locationsScreen(ctx context.Context, chat int64, rep string) {
	own := b.Store.RepBrand(ctx, rep).Locations
	locs := b.Store.SellerLocations(ctx, rep)
	var sb strings.Builder
	sb.WriteString("📍 <b>اسم هر لوکیشن</b>\n" + line + "\nروی هر سرور بزنید و اسمی که مشتری‌هایتان ببینند را بفرستید. این اسم جای اسم سرور در اسم کانفیگ می‌نشیند.\n")
	kb := &Keyboard{}
	for i, n := range locs {
		label := n
		if c := own[n]; c != "" {
			label = c
			fmt.Fprintf(&sb, "\n%s ← <b>%s</b>", esc(n), esc(c))
		} else {
			fmt.Fprintf(&sb, "\n%s", esc(n))
		}
		kb.Rows = append(kb.Rows, []Button{repBtn("✏️ "+trimLabel(label, 40), "rmk:L:"+strconv.Itoa(i))})
	}
	if len(locs) == 0 {
		sb.WriteString("\nفعلاً سروری برای شما تعریف نشده.")
	}
	kb.Rows = append(kb.Rows, []Button{repBtn("« اسم کانفیگ‌ها", "rmk"), repBtn("🏠 داشبورد", "home")})
	b.send(ctx, chat, sb.String(), kb)
}

func trimLabel(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func isRemarkPreset(tpl string) bool {
	for _, p := range hubcore.RemarkPresets {
		if p.Tpl == tpl {
			return true
		}
	}
	return false
}

// remarkCallback handles "R:rmk[:<n>|c|l|L:<i>]".
func (b *Bot) remarkCallback(ctx context.Context, chat int64, rep, act, idx string) {
	switch {
	case act == "l":
		b.locationsScreen(ctx, chat, rep)
		return
	case act == "L":
		locs := b.Store.SellerLocations(ctx, rep)
		i, err := strconv.Atoi(idx)
		if err != nil || i < 0 || i >= len(locs) {
			b.locationsScreen(ctx, chat, rep)
			return
		}
		b.setAwait(chat, "r:rmkl:"+rep+"|"+locs[i])
		msg := "اسم تازه برای <b>" + esc(locs[i]) + "</b> را بفرستید، مثلاً <code>🇩🇪 آلمان پرسرعت</code>"
		if c := b.Store.RepBrand(ctx, rep).Locations[locs[i]]; c != "" {
			msg += "\nالان: <b>" + esc(c) + "</b>\nبرای برگشت به اسم اصلی <code>-</code> بفرستید."
		}
		b.send(ctx, chat, msg, &Keyboard{Rows: [][]Button{{repBtn("« انصراف", "rmk:l")}}})
		return
	case act == "c":
		b.setAwait(chat, "r:rmk:"+rep)
		b.send(ctx, chat, "اسم کانفیگ‌ها را بفرستید، مثلاً:\n<code>Ali VPN</code>\n<code>{title} - {path}</code>\n\n"+
			"متغیرها: <code>{path}</code> اسم سرور، <code>{title}</code> اسم فروشگاه، <code>{left}</code> حجم باقی‌مانده، <code>{days}</code> روز باقی‌مانده، <code>{total}</code> کل حجم.\n"+
			"اگر <code>{path}</code> نگذارید، اسم سرور خودش آخرش می‌آید.", &Keyboard{Rows: [][]Button{{repBtn("« انصراف", "rmk")}}})
		return
	case act != "":
		i, err := strconv.Atoi(act)
		if err != nil || i < 0 || i >= len(hubcore.RemarkPresets) {
			break
		}
		if err := b.saveRemark(ctx, rep, hubcore.RemarkPresets[i].Tpl); err != nil {
			b.send(ctx, chat, "ذخیره نشد: "+esc(err.Error()), repBackKB)
			return
		}
	}
	b.remarkScreen(ctx, chat, rep)
}

// remarkInput takes a typed template or a server's name; it reports whether
// what was one of its prompts.
func (b *Bot) remarkInput(ctx context.Context, chat int64, rep, what, text string) bool {
	if loc, ok := strings.CutPrefix(what, "r:rmkl:"+rep+"|"); ok {
		t := strings.TrimSpace(text)
		if t == "" || len([]rune(t)) > 40 || strings.ContainsAny(t, "\n\r") {
			b.setAwait(chat, what)
			b.send(ctx, chat, "یک اسم کوتاه (۱ تا ۴۰ حرف) بفرستید:", &Keyboard{Rows: [][]Button{{repBtn("« انصراف", "rmk:l")}}})
			return true
		}
		br := b.Store.RepBrand(ctx, rep)
		if br.Locations == nil {
			br.Locations = map[string]string{}
		}
		if t == "-" || t == loc {
			delete(br.Locations, loc)
		} else {
			br.Locations[loc] = t
		}
		if err := b.Store.PutRepBrand(ctx, rep, br); err != nil {
			b.setAwait(chat, what)
			b.send(ctx, chat, "ذخیره نشد: "+esc(err.Error())+"\nدوباره بفرستید:", &Keyboard{Rows: [][]Button{{repBtn("« انصراف", "rmk:l")}}})
			return true
		}
		b.locationsScreen(ctx, chat, rep)
		return true
	}
	if what != "r:rmk:"+rep {
		return false
	}
	t := strings.TrimSpace(text)
	if t == "" || len(t) > 200 || strings.ContainsAny(t, "\n\r") {
		b.setAwait(chat, what)
		b.send(ctx, chat, "یک خط کوتاه (تا حدود ۶۰ حرف) بفرستید:", &Keyboard{Rows: [][]Button{{repBtn("« انصراف", "rmk")}}})
		return true
	}
	if err := b.saveRemark(ctx, rep, t); err != nil {
		b.setAwait(chat, what)
		b.send(ctx, chat, "ذخیره نشد: "+esc(err.Error())+"\nدوباره بفرستید:", &Keyboard{Rows: [][]Button{{repBtn("« انصراف", "rmk")}}})
		return true
	}
	b.remarkScreen(ctx, chat, rep)
	return true
}

func (b *Bot) saveRemark(ctx context.Context, rep, tpl string) error {
	br := b.Store.RepBrand(ctx, rep)
	br.RemarkTemplate = tpl
	return b.Store.PutRepBrand(ctx, rep, br)
}
