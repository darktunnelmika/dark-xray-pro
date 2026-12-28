package tgbot

import (
	"context"
	"fmt"
	"strconv"
	"unicode/utf8"
)

// Nudges (hubcore/nudges.go): a reminder for a card order with no receipt
// and its cancellation after a day; reminders for tickets left unanswered.

func (b *Bot) nudgeUnpaid(ctx context.Context) {
	for _, o := range b.Store.UnpaidToNudge(ctx, b.Seller) {
		b.Store.OrderNudged(ctx, o.ID)
		s := strconv.FormatInt(o.ID, 10)
		if b.Seller == "" && b.Store.DarkPayReady(ctx, "") {
			// DarkPay: no receipt is expected; offer the payment again.
			b.send(ctx, o.Chat, fmt.Sprintf("⏳ <b>سفارش #%s هنوز پرداخت نشده</b>\n%s\n📦 %s، %s تومان\n\nبا «پرداخت» مبلغ دقیق را ببینید؛ واریز همان مبلغ خودکار تأیید می‌شود. سفارش پرداخت‌نشده ۲۴ ساعت بعد از ثبت خودکار لغو می‌شود.",
				faInt(o.ID), line, esc(o.Product), faMoney(o.Amount)),
				&Keyboard{Rows: [][]Button{row(cbBtn("⚡️ پرداخت", "dpo:"+s), cbBtn("✖️ لغو سفارش", "ocx:"+s)), row(cbBtn("💬 پشتیبانی", "support"))}})
			continue
		}
		b.send(ctx, o.Chat, fmt.Sprintf("⏳ <b>سفارش #%s هنوز رسید ندارد</b>\n%s\n📦 %s، %s تومان\n\nاگر کارت‌به‌کارت کرده‌اید، عکس رسید را بفرستید تا سرویس‌تان فعال شود. سفارش بدون رسید ۲۴ ساعت بعد از ثبت خودکار لغو می‌شود.",
			faInt(o.ID), line, esc(o.Product), faMoney(o.Amount)),
			&Keyboard{Rows: [][]Button{row(cbBtn("📸 ارسال رسید", "rcpt:"+s), cbBtn("✖️ لغو سفارش", "ocx:"+s)), row(cbBtn("💬 پشتیبانی", "support"))}})
	}
	for _, o := range b.Store.CancelUnpaid(ctx, b.Seller) {
		if b.now().Unix()-o.Created > 3*86400 {
			continue // an old forgotten order: cancelled without a message
		}
		b.send(ctx, o.Chat, fmt.Sprintf("سفارش #%s (%s) چون رسیدی برایش نیامد لغو شد. هر وقت خواستید دوباره سفارش دهید؛ اگر مبلغ را واریز کرده‌اید، به پشتیبانی پیام بدهید.", faInt(o.ID), esc(o.Product)),
			&Keyboard{Rows: [][]Button{row(cbBtn("🛍 خرید اشتراک", "shop"), cbBtn("💬 پشتیبانی", "support"))}})
	}
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// nudgeTickets reminds this bot's staff of tickets unanswered for an hour
// and again after a day; the main bot also tells its owners of resellers'
// tickets unanswered for a day.
func (b *Bot) nudgeTickets(ctx context.Context) {
	// A day without an answer: once more, and plainly. (The hour's reminder
	// is not sent on top of it for a ticket this bot only now sees.)
	for _, t := range b.Store.TicketsWaiting(ctx, b.Seller, 86400, 3) {
		b.Store.TicketNudged(ctx, t, 3)
		b.Store.TicketNudged(ctx, t, 1)
		text := notice("⚠️ تیکت #"+faInt(t.ID)+" یک روز است بی‌جواب مانده", fact("👤", "مشتری", esc(clip(t.Name, 40))), said(clip(t.Text, 300)), tip("مشتری هنوز منتظر جواب شماست."))
		b.notify(ctx, "tickets", text, ticketKB(t.ID))
	}
	for _, t := range b.Store.TicketsWaiting(ctx, b.Seller, 3600, 1) {
		b.Store.TicketNudged(ctx, t, 1)
		text := notice("🔔 تیکت #"+faInt(t.ID)+" یک ساعت است بی‌جواب مانده", fact("👤", "مشتری", esc(clip(t.Name, 40))), said(clip(t.Text, 300)), tip("مشتری منتظر جواب شماست."))
		b.notify(ctx, "tickets", text, ticketKB(t.ID))
	}
	if b.Seller != "" {
		return
	}
	for _, t := range b.Store.TicketsWaiting(ctx, "*", 86400, 2) {
		if t.Seller == "" {
			continue
		}
		b.Store.TicketNudged(ctx, t, 2)
		text := notice("⚠️ تیکت #"+faInt(t.ID)+" یک روز است بی‌جواب مانده", fact("💼", "نماینده", "<code>"+esc(t.Seller)+"</code>"), fact("👤", "مشتری", esc(clip(t.Name, 40))), said(clip(t.Text, 300)))
		b.notify(ctx, "reps", text, nil)
	}
}
