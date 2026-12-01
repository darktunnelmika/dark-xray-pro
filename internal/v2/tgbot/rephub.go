package tgbot

import (
	"context"
	"fmt"
)

// A panel is run in its own bot. In the bot above it (the main bot, or the
// special reseller's bot for a panel it sold) it only shows its volume, a
// way to buy more and a link to its own bot. Until it connects a bot of its
// own, its management stays in this bot's Mini App.

// managedHere reports whether this bot runs rep's management: its own bot,
// or the bot above it while it has no bot of its own running.
func (b *Bot) managedHere(ctx context.Context, rep string) bool {
	return rep == b.Seller || !b.Store.RepBotOf(ctx, rep).Running
}

// mayTopupHere reports whether rep buys volume in this bot: from the main
// store, or from the special reseller that sold it.
func (b *Bot) mayTopupHere(ctx context.Context, rep string) bool {
	if rep == b.Seller {
		return false
	}
	return b.Store.SellerOfPanel(ctx, rep) == b.Seller
}

// repHubHome is the panel's card in a bot above it.
func (b *Bot) repHubHome(ctx context.Context, chat int64, rep, role string) {
	name, credit, units, usage := rep, int64(0), int64(0), false
	if reps, err := b.Store.Reps(ctx); err == nil {
		for _, r := range reps {
			if r.ID == rep {
				name, credit, units, usage = firstNonEmpty(r.Name, r.ID), r.VolumeCredit, r.UnlimitedUnits, r.UsageBilling
			}
		}
	}
	bot := b.Store.RepBotOf(ctx, rep)
	label := "حجم باقی‌مانده"
	if usage {
		label = "اعتبار مصرفی باقی‌مانده (فقط ترافیک واقعی کم می‌شود)"
	}
	text := fmt.Sprintf("🧑‍💼 <b>%s</b> (<code>%s</code>)\n%s\n💳 %s: <b>%s</b>", esc(name), esc(rep), line, label, gb(credit))
	if units > 0 && !usage {
		text += fmt.Sprintf("، %s واحد نامحدود", faInt(units))
	}
	text += forecastText(b.Store.RepForecast(ctx, rep, credit))
	acct, onCredit := b.creditAccount(ctx, rep)
	if onCredit {
		text += debtLine(acct)
	}
	kb := &Keyboard{}
	if onCredit && role == "owner" {
		kb.Rows = append(kb.Rows, []Button{{Text: "💳 حساب من و پرداخت بدهی", Data: "R:acct", Style: "success"}})
	}
	if bot.Running && bot.Username != "" {
		text += fmt.Sprintf("\n🤖 ربات شما: @%s\n\nهمهٔ کارهای پنل (کاربرها، پلن‌ها، سفارش‌ها و تنظیمات) داخل ربات خودتان است.", esc(bot.Username))
		kb.Rows = append(kb.Rows, []Button{{Text: "🤖 رفتن به ربات من", URL: "https://t.me/" + bot.Username, Style: "primary"}})
	} else if role == "owner" {
		text += "\n\n🤖 هنوز ربات خودتان را وصل نکرده‌اید. با ساخت ربات، همهٔ کارهای پنل با برند خودتان در همان ربات انجام می‌شود. تا آن موقع پنل را از «📱 پنل مدیریت» بگردانید."
		kb.Rows = append(kb.Rows, []Button{{Text: "🤖 ساخت ربات من", Data: "R:bot", Style: "success"}})
		if r := b.panelAppRow(); r != nil {
			kb.Rows = append(kb.Rows, r)
		}
	} else if r := b.panelAppRow(); r != nil {
		kb.Rows = append(kb.Rows, r)
	}
	if role == "owner" && b.mayTopupHere(ctx, rep) && b.repSaleOn(ctx) {
		kb.Rows = append(kb.Rows, []Button{{Text: "💳 خرید حجم", Data: "P:tp:" + rep, Style: "success"}})
	} else if role == "owner" && b.Seller == "" && b.Store.SellerOfPanel(ctx, rep) != "" {
		text += "\n\nحجم این پنل را از ربات نماینده‌ای بخرید که پنل را از او گرفته‌اید."
	}
	if ps := b.scopePanels(ctx, chat); len(ps) > 1 {
		kb.Rows = append(kb.Rows, []Button{repBtn(fmt.Sprintf("🔁 پنل‌های من (%s)", faInt(int64(len(ps)))), "sw")})
	}
	kb.Rows = append(kb.Rows, []Button{repBtn("🛍 حالت مشتری", "cust")})
	b.send(ctx, chat, text, kb)
}
