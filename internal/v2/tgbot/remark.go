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
	text := fmt.Sprintf("🏷 <b>اسم کانفیگ‌ها</b>\n%s\nاسمی که مشتری‌های شما کنار هر کانفیگ در v2rayNG، Hiddify و بقیهٔ اپ‌ها می‌بینند.\n\nالان: %s\nنمونه: <b>%s</b>\n\n"+
		"یکی را انتخاب کنید یا اسم دلخواه بفرستید. اسم سرور همیشه در اسم می‌ماند. مشتری‌ها بعد از به‌روزرسانی ساب در اپشان اسم تازه را می‌بینند.",
		line, now, esc(hubcore.RemarkPreview(cur, br.Title)))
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
	kb.Rows = append(kb.Rows, []Button{repBtn(custom, "rmk:c")}, []Button{repBtn("🏠 داشبورد", "home")})
	b.send(ctx, chat, text, kb)
}

func isRemarkPreset(tpl string) bool {
	for _, p := range hubcore.RemarkPresets {
		if p.Tpl == tpl {
			return true
		}
	}
	return false
}

// remarkCallback handles "R:rmk[:<n>|c]".
func (b *Bot) remarkCallback(ctx context.Context, chat int64, rep, act string) {
	switch {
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

// remarkInput takes a typed template; it reports whether what was its prompt.
func (b *Bot) remarkInput(ctx context.Context, chat int64, rep, what, text string) bool {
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
