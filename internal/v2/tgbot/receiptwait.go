package tgbot

import (
	"context"
	"strconv"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Payments that wait for their seller (hubcore/receiptwait.go). The staff
// got the receipt once, when it came; from here on:
//
//	30 minutes  the staff get it again, with the same buttons
//	1 hour      the buyer is told it is still being looked at
//	3 hours     the staff get it once more
//	6 hours     the main bot tells the panel's owner of a reseller's payment
//	22 hours    the staff's last call
//	24 hours    it is closed unconfirmed: the buyer is told to take it up
//	            with support, the staff that it is gone, and the owner of a
//	            reseller's
//
// Every reminder says when the payment closes by itself. A reseller's own
// bot looks after its payments; the main bot after the owner's and those of
// a reseller whose bot is not running.
const (
	receiptStaffAfter  = 30 * 60
	receiptBuyerAfter  = 60 * 60
	receiptStaffAgain  = 3 * 3600
	receiptOwnerAfter  = 6 * 3600
	receiptLastCall    = 22 * 3600
	receiptCancelAfter = 24 * 3600
	buyerNoteMaxAge    = 24 * 3600 // "still being looked at" is said only of a payment made within a day
)

// minuteChores runs once a minute in every bot: payments left waiting,
// tickets to close, and the word about both to a seller with a backlog.
func (b *Bot) minuteChores(ctx context.Context) {
	b.mu.Lock()
	due := b.now().Sub(b.lastRcptNudge) >= time.Minute
	if due {
		b.lastRcptNudge = b.now()
	}
	b.mu.Unlock()
	if !due {
		return
	}
	b.tellAutoRules(ctx)
	b.nudgeReceipts(ctx)
	b.autoCloseTickets(ctx)
}

func (b *Bot) nudgeReceipts(ctx context.Context) {
	seller := b.Seller
	if seller == "" {
		seller = "*"
	}
	now := b.now().Unix()
	running := map[string]bool{}
	var late, gone []string // resellers' payments the owner hears of, in one message each
	for _, w := range b.Store.ReceiptsWaiting(ctx, seller) {
		age := now - w.Since
		if w.Gone {
			if b.Store.ReceiptTold(ctx, w.Kind, w.ID, 2) {
				gone = append(gone, receiptLine(w, ""))
			}
			continue
		}
		mine := w.Seller == b.Seller
		if !mine && b.Seller == "" {
			r, ok := running[w.Seller]
			if !ok {
				r = b.Store.RepBotOf(ctx, w.Seller).Running
				running[w.Seller] = r
			}
			mine = !r
		}
		if mine {
			switch {
			case age >= receiptCancelAfter:
				if b.Store.ExpireReceipt(ctx, w) {
					b.receiptExpired(ctx, w)
				}
			case age >= receiptLastCall && w.Level < 4:
				if b.Store.ReceiptNudged(ctx, w.Kind, w.ID, 4) {
					b.remindReceipt(ctx, w, age)
				}
			case age >= receiptStaffAgain && w.Level < 3:
				if b.Store.ReceiptNudged(ctx, w.Kind, w.ID, 3) {
					b.remindReceipt(ctx, w, age)
				}
			case age >= receiptBuyerAfter && w.Level < 2:
				if b.Store.ReceiptNudged(ctx, w.Kind, w.ID, 2) {
					b.tellBuyerWaiting(ctx, w)
				}
			case age >= receiptStaffAfter && w.Level < 1:
				if b.Store.ReceiptNudged(ctx, w.Kind, w.ID, 1) {
					b.remindReceipt(ctx, w, age)
				}
			}
		}
		if b.Seller == "" && w.Seller != "" && age >= receiptOwnerAfter && age < receiptCancelAfter && w.Told < 1 {
			if b.Store.ReceiptTold(ctx, w.Kind, w.ID, 1) {
				late = append(late, receiptLine(w, waitWord(age)))
			}
		}
	}
	b.ownerReceiptAlert(ctx, "⚠️ رسید پرداخت پیش نماینده منتظر مانده", late,
		"خریدار پول را واریز کرده و هنوز چیزی نگرفته است. به نماینده یادآوری شده؛ رسیدی که ۲۴ ساعت تأیید یا رد نشود خودکار لغو می‌شود.")
	b.ownerReceiptAlert(ctx, "🗑 رسیدهایی که نماینده تأیید نکرد خودکار لغو شد", gone,
		"۲۴ ساعت تأیید یا رد نشدند. به خریدارها گفته شد با پشتیبانی پیگیری کنند.")
}

// receiptLine is one payment in a notice to the owner.
func receiptLine(w hubcore.WaitingReceipt, wait string) string {
	what := map[string]string{"order": "سفارش مشتری", "panel": "سفارش پنل یا شارژ نماینده", "topup": "شارژ کیف پول مشتری"}[w.Kind]
	t := "• <code>" + esc(w.Seller) + "</code> · " + what + " #" + faInt(w.ID)
	if wait != "" {
		t += " · " + wait
	}
	return t
}

// waitWord says how long something has waited, or is left.
func waitWord(sec int64) string {
	switch {
	case sec < 90*60:
		return faInt(max(sec/60, 1)) + " دقیقه"
	case sec < 48*3600:
		return faInt((sec+1800)/3600) + " ساعت"
	}
	return faInt(sec/86400) + " روز"
}

// usualWait is what a buyer is told to expect after sending a receipt: how
// long this seller's receipts usually take.
func (b *Bot) usualWait(ctx context.Context, seller string) string {
	t := b.Store.TypicalApproval(ctx, seller)
	switch {
	case t <= 5*60:
		return "معمولاً چند دقیقه"
	case t < 90*60:
		return "معمولاً حدود " + faInt((t+30)/60) + " دقیقه"
	}
	return "معمولاً حدود " + faInt((t+1800)/3600) + " ساعت"
}

// receiptCard is a payment as its staff see it: the receipt's file, the
// card under a title, the buttons that decide it (none for a payment only
// its own bot can decide) and the buyer's chat.
func (b *Bot) receiptCard(ctx context.Context, w hubcore.WaitingReceipt, title string, more ...string) (file, caption string, kb *Keyboard, buyer int64, ok bool) {
	foreign := w.Seller != b.Seller // the main bot, for a reseller whose bot is not running
	sid := strconv.FormatInt(w.ID, 10)
	switch w.Kind {
	case "order":
		o, err := b.Store.OrderByID(ctx, w.ID)
		if err != nil {
			return "", "", nil, 0, false
		}
		buyer, _ = hubcore.TgChatOfBuyer(o.Buyer)
		caption = b.orderCardTitled(ctx, o, title+" سفارش #"+faInt(o.ID), more...)
		kb = receiptButtons(o.ID)
		if !foreign {
			kb = b.withStray(ctx, o.Seller, hubcore.OrderRef(o.ID), kb)
		}
		return o.Receipt, caption, kb, buyer, true
	case "panel":
		o, err := b.Store.RepOrderByID(ctx, w.ID)
		if err != nil {
			return "", "", nil, 0, false
		}
		what := "خرید پنل نمایندگی"
		switch o.Kind {
		case "topup":
			what = "شارژ پنل نمایندگی"
		case "wallet":
			what = "شارژ کیف پول نماینده"
		}
		rows := append([]string{fact("👤", "خریدار", person(o.BuyerName, "", o.Chat)), fact("🆔", "پنل", "<code>"+esc(o.RepID)+"</code>"),
			fact("💳", "مبلغ", "<b>"+faMoney(o.Price)+" تومان</b>")}, more...)
		if !foreign { // these buttons work in the selling bot only
			kb = b.withStray(ctx, o.Seller, hubcore.RepOrderRef(o.ID), &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید و تحویل", "P:ok:"+sid), cbBtn("❌ رد", "P:no:"+sid))}})
		}
		return o.Receipt, notice(title+" "+what+" #"+faInt(o.ID), rows...), kb, o.Chat, true
	case "topup":
		t, err := b.Store.TopupByID(ctx, w.ID)
		if err != nil {
			return "", "", nil, 0, false
		}
		rows := append([]string{fact("👤", "مشتری", person(b.Store.TgName(ctx, t.Chat), "", t.Chat)), fact("💳", "مبلغ", "<b>"+faMoney(t.Amount)+" تومان</b>")}, more...)
		if !foreign {
			kb = b.withStray(ctx, t.Seller, hubcore.TopupRef(t.ID), &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید شارژ", "tok:"+sid), cbBtn("❌ رد", "tno:"+sid))}})
		}
		return t.Receipt, notice(title+" شارژ کیف پول #"+faInt(t.ID), rows...), kb, t.Chat, true
	}
	return "", "", nil, 0, false
}

// toReceiptStaff sends a payment's card to the staff who decide it, with
// the receipt's photo when this bot can send it.
func (b *Bot) toReceiptStaff(ctx context.Context, w hubcore.WaitingReceipt, file, caption string, kb *Keyboard) {
	chats := b.staffChats(ctx)
	if w.Seller != b.Seller {
		chats = b.Store.TgRepChats(ctx, w.Seller)
	}
	for _, c := range chats {
		if file != "" {
			// The photo again, so it can be checked where the buttons are; a
			// receipt another bot took cannot be sent by this one.
			if err := b.API.SendPhotoID(ctx, c, file, caption, kb); err == nil {
				continue
			}
		}
		b.send(ctx, c, caption, kb)
	}
}

// remindReceipt sends a waiting payment to its staff again, and says when
// it closes by itself.
func (b *Bot) remindReceipt(ctx context.Context, w hubcore.WaitingReceipt, age int64) {
	who := "خریدار"
	if w.Seller != "" {
		who = "خریدار و مدیر پنل"
	}
	warn := "⚠️ اگر تا " + waitWord(max(receiptCancelAfter-age, 60)) + " دیگر تأیید یا رد نشود، خودکار لغو می‌شود و به " + who + " خبر داده می‌شود."
	file, caption, kb, _, ok := b.receiptCard(ctx, w, "⏰ هنوز منتظر تأیید است:", fact("⏱", "انتظار", "<b>"+waitWord(age)+"</b>"),
		tip("خریدار پول را واریز کرده و منتظر است؛ تأیید یا رد کنید.\n"+warn))
	if !ok {
		return
	}
	b.toReceiptStaff(ctx, w, file, caption, kb)
}

// tellBuyerWaiting tells the buyer the payment is still being looked at, so
// they neither send it again nor wonder whether it arrived.
func (b *Bot) tellBuyerWaiting(ctx context.Context, w hubcore.WaitingReceipt) {
	var chat, born int64
	what, then := "سفارش", "به‌محض تأیید، سرویس همین‌جا برایتان می‌آید."
	switch w.Kind {
	case "order":
		o, err := b.Store.OrderByID(ctx, w.ID)
		if err != nil || o.Status != "pending" {
			return
		}
		chat, _ = hubcore.TgChatOfBuyer(o.Buyer)
		if born = o.ReceiptUnix; born == 0 {
			born = o.CreatedUnix
		}
	case "panel":
		o, err := b.Store.RepOrderByID(ctx, w.ID)
		if err != nil || o.Status != "pending" {
			return
		}
		chat, born, then = o.Chat, o.Unix, "به‌محض تأیید، نتیجه همین‌جا برایتان می‌آید."
	case "topup":
		t, err := b.Store.TopupByID(ctx, w.ID)
		if err != nil || t.Status != "review" {
			return
		}
		chat, born, what, then = t.Chat, t.Created, "شارژ", "به‌محض تأیید، موجودی کیف پول شما زیاد می‌شود."
	}
	// An old payment the bots only now see (one from before this reminder
	// existed) is the staff's to sort out; its buyer is not written to.
	if chat == 0 || b.now().Unix()-born > buyerNoteMaxAge {
		return
	}
	b.send(ctx, chat, "⏳ <b>رسید "+what+" #"+faInt(w.ID)+" هنوز در حال بررسی است</b>\n"+line+
		"\nرسید شما رسیده و برای تأیید دوباره یادآوری شد؛ لازم نیست آن را دوباره بفرستید.\n"+then,
		&Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support"))}})
}

// receiptExpired tells of a payment closed unconfirmed: the staff who let
// it go, and the buyer, who paid and must not be left guessing.
func (b *Bot) receiptExpired(ctx context.Context, w hubcore.WaitingReceipt) {
	_, caption, _, buyer, ok := b.receiptCard(ctx, w, "🗑 خودکار لغو شد:",
		tip("۲۴ ساعت تأیید یا رد نشد. به خریدار گفته شد با پشتیبانی پیگیری کند؛ اگر مبلغ را گرفته‌اید، سفارش را دستی انجام دهید یا مبلغ را برگردانید."))
	if !ok {
		return
	}
	b.toReceiptStaff(ctx, w, "", caption, nil)
	if buyer == 0 {
		return
	}
	what := "سفارش"
	if w.Kind == "topup" {
		what = "شارژ"
	}
	b.send(ctx, buyer, "❌ <b>"+what+" #"+faInt(w.ID)+" لغو شد</b>\n"+line+
		"\nرسید شما در ۲۴ ساعت تأیید نشد و "+what+" خودکار بسته شد.\nاگر مبلغ را واریز کرده‌اید، با «پشتیبانی» پیگیری کنید تا دوباره ثبت شود یا مبلغ برگردد.",
		&Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support")), row(cbBtn("« منوی اصلی", "home"))}})
}

// lateShown is how many payments one notice to the owner lists.
const lateShown = 20

// ownerReceiptAlert tells the panel's owner of resellers' payments, in one
// message.
func (b *Bot) ownerReceiptAlert(ctx context.Context, title string, lines []string, hint string) {
	if len(lines) == 0 {
		return
	}
	more := ""
	if len(lines) > lateShown {
		more = "و " + faInt(int64(len(lines)-lateShown)) + " مورد دیگر"
		lines = lines[:lateShown]
	}
	rows := append(append([]string{}, lines...), more, tip(hint))
	b.notify(ctx, "reps", notice(title, rows...), nil)
}

// autoCloseTickets closes this bot's tickets untouched for a day
// (hubcore/autoclose.go). One left unanswered tells its customer so, and
// the staff that it is gone; an answered one closes quietly.
func (b *Bot) autoCloseTickets(ctx context.Context) {
	for _, t := range b.Store.AutoCloseTickets(ctx, b.Seller) {
		if !t.Unanswered {
			continue
		}
		b.send(ctx, t.Chat, "⏳ <b>تیکت #"+faInt(t.ID)+" بدون پاسخ بسته شد</b>\n"+line+
			"\nدر ۲۴ ساعت پاسخی برای این تیکت ثبت نشد و خودکار بسته شد. اگر هنوز کمک می‌خواهید، دوباره به «پشتیبانی» پیام بدهید.",
			&Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support")), row(cbBtn("« منوی اصلی", "home"))}})
		b.notify(ctx, "tickets", notice("🗑 تیکت #"+faInt(t.ID)+" بی‌جواب ماند و خودکار بسته شد", fact("👤", "مشتری", esc(clip(t.Name, 40))),
			tip("۲۴ ساعت پاسخی نگرفت. به مشتری گفته شد پاسخی نیامد.")), nil)
	}
}

// autoRulesBacklog: a seller is told of the closing rules when they already
// have something this old waiting.
const autoRulesBacklog = 3600

// tellAutoRules tells a seller's staff, once, that payments and tickets now
// close by themselves, when the seller has a backlog the rule will reach: a
// panel upgraded with receipts and tickets left for days gives their
// sellers a day's notice.
func (b *Bot) tellAutoRules(ctx context.Context) {
	key := "tg_autorules_told:" + b.Seller
	if b.Store.Setting(ctx, key) != "" {
		return
	}
	_ = b.Store.SetSetting(ctx, key, "1")
	receipts, tickets := b.Store.Backlog(ctx, b.Seller, autoRulesBacklog)
	if receipts == 0 && tickets == 0 {
		return
	}
	var have []string
	if receipts > 0 {
		have = append(have, fact("🧾", "رسید منتظر تأیید شما", "<b>"+faInt(int64(receipts))+"</b>"))
	}
	if tickets > 0 {
		have = append(have, fact("💬", "تیکت بی‌جواب شما", "<b>"+faInt(int64(tickets))+"</b>"))
	}
	rows := append(have,
		"• رسیدی که ۲۴ ساعت تأیید یا رد نشود خودکار لغو می‌شود و به خریدار خبر داده می‌شود.",
		"• تیکتی که ۲۴ ساعت بماند خودکار بسته می‌شود؛ اگر بی‌جواب مانده باشد به مشتری گفته می‌شود پاسخی نیامد.",
		tip("برای موردهای بالا این ۲۴ ساعت از همین حالا حساب می‌شود. همین امروز تأیید یا رد کنید و جواب بدهید."))
	b.toStaff(ctx, notice("⚠️ از حالا: لغو و بسته شدن خودکار", rows...), nil)
}
