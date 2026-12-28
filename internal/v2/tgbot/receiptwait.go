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
//
// A reseller's own bot looks after its payments; the main bot after the
// owner's and those of a reseller whose bot is not running.
const (
	receiptStaffAfter = 30 * 60
	receiptBuyerAfter = 60 * 60
	receiptStaffAgain = 3 * 3600
	receiptOwnerAfter = 6 * 3600
	buyerNoteMaxAge   = 24 * 3600 // the buyer is told only of a payment made within a day
)

func (b *Bot) nudgeReceipts(ctx context.Context) {
	b.mu.Lock()
	due := b.now().Sub(b.lastRcptNudge) >= time.Minute
	if due {
		b.lastRcptNudge = b.now()
	}
	b.mu.Unlock()
	if !due {
		return
	}
	seller := b.Seller
	if seller == "" {
		seller = "*"
	}
	now := b.now().Unix()
	running := map[string]bool{}
	var late []string // resellers' payments the owner now hears of, in one message
	for _, w := range b.Store.ReceiptsWaiting(ctx, seller) {
		age := now - w.Since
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
		if b.Seller == "" && w.Seller != "" && age >= receiptOwnerAfter && w.Level < 4 {
			if b.Store.ReceiptNudged(ctx, w.Kind, w.ID, 4) {
				what := map[string]string{"order": "سفارش مشتری", "panel": "سفارش پنل یا شارژ نماینده", "topup": "شارژ کیف پول مشتری"}[w.Kind]
				late = append(late, "• <code>"+esc(w.Seller)+"</code> · "+what+" #"+faInt(w.ID)+" · "+waitWord(age))
			}
		}
	}
	b.ownerReceiptAlert(ctx, late)
}

// waitWord says how long something has waited.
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

// remindReceipt sends a waiting payment to its staff again.
func (b *Bot) remindReceipt(ctx context.Context, w hubcore.WaitingReceipt, age int64) {
	foreign := w.Seller != b.Seller // the main bot, for a reseller whose bot is not running
	hint := tip("خریدار پول را واریز کرده و منتظر است؛ تأیید یا رد کنید.")
	sid := strconv.FormatInt(w.ID, 10)
	var file, caption string
	var kb *Keyboard
	switch w.Kind {
	case "order":
		o, err := b.Store.OrderByID(ctx, w.ID)
		if err != nil || o.Status != "pending" {
			return
		}
		if o.ReceiptUnix > 0 {
			age = b.now().Unix() - o.ReceiptUnix
		}
		file = o.Receipt
		caption = b.orderCardTitled(ctx, o, "⏰ رسید سفارش #"+faInt(o.ID)+" هنوز منتظر تأیید است", fact("⏱", "انتظار", "<b>"+waitWord(age)+"</b>"), hint)
		kb = receiptButtons(o.ID)
		if !foreign {
			kb = b.withStray(ctx, o.Seller, hubcore.OrderRef(o.ID), kb)
		}
	case "panel":
		o, err := b.Store.RepOrderByID(ctx, w.ID)
		if err != nil || o.Status != "pending" {
			return
		}
		file = o.Receipt
		what := "خرید پنل نمایندگی"
		switch o.Kind {
		case "topup":
			what = "شارژ پنل نمایندگی"
		case "wallet":
			what = "شارژ کیف پول نماینده"
		}
		caption = notice("⏰ رسید "+what+" #"+faInt(o.ID)+" هنوز منتظر تأیید است", fact("👤", "خریدار", person(o.BuyerName, "", o.Chat)),
			fact("🆔", "پنل", "<code>"+esc(o.RepID)+"</code>"), fact("💳", "مبلغ", "<b>"+faMoney(o.Price)+" تومان</b>"),
			fact("⏱", "انتظار", "<b>"+waitWord(age)+"</b>"), hint)
		if !foreign { // these buttons work in the selling bot only
			kb = b.withStray(ctx, o.Seller, hubcore.RepOrderRef(o.ID), &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید و تحویل", "P:ok:"+sid), cbBtn("❌ رد", "P:no:"+sid))}})
		}
	case "topup":
		t, err := b.Store.TopupByID(ctx, w.ID)
		if err != nil || t.Status != "review" {
			return
		}
		file = t.Receipt
		caption = notice("⏰ رسید شارژ کیف پول #"+faInt(t.ID)+" هنوز منتظر تأیید است", fact("👤", "مشتری", person(b.Store.TgName(ctx, t.Chat), "", t.Chat)),
			fact("💳", "مبلغ", "<b>"+faMoney(t.Amount)+" تومان</b>"), fact("⏱", "انتظار", "<b>"+waitWord(age)+"</b>"), hint)
		if !foreign {
			kb = b.withStray(ctx, t.Seller, hubcore.TopupRef(t.ID), &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید شارژ", "tok:"+sid), cbBtn("❌ رد", "tno:"+sid))}})
		}
	default:
		return
	}
	chats := b.staffChats(ctx)
	if foreign {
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

// lateShown is how many waiting payments one alert to the owner lists.
const lateShown = 20

// ownerReceiptAlert tells the panel's owner of resellers' payments left
// waiting for hours: their customers paid and have nothing yet.
func (b *Bot) ownerReceiptAlert(ctx context.Context, late []string) {
	if len(late) == 0 {
		return
	}
	more := ""
	if len(late) > lateShown {
		more = "و " + faInt(int64(len(late)-lateShown)) + " مورد دیگر"
		late = late[:lateShown]
	}
	rows := append(late, more, tip("خریدار پول را واریز کرده و هنوز چیزی نگرفته است. به نماینده یادآوری شده؛ اگر جواب نمی‌دهد خودتان پیگیری کنید."))
	b.notify(ctx, "reps", notice("⚠️ رسید پرداخت پیش نماینده منتظر مانده", rows...), nil)
}
