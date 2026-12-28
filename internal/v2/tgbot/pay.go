package tgbot

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Card-to-card payment with a receipt, and discount codes.
//
// With a card set in the panel, a bot order becomes an invoice: the amount,
// the card number to copy, and "send the receipt photo here". The photo goes
// to the owners with Approve / Refuse; approving delivers at once. A held
// discount code lowers the price of the next order.

func (b *Bot) cardOn(ctx context.Context) bool { return b.Store.CardFor(ctx, b.Seller).Number != "" }

func groupCard(n string) string {
	if len(n) == 16 {
		return n[0:4] + "-" + n[4:8] + "-" + n[8:12] + "-" + n[12:16]
	}
	return n
}

// invoice shows how to pay one open order: the exact amount when DarkPay
// takes it (darkpay.go), else the card and a receipt.
func (b *Bot) invoice(ctx context.Context, chat, id int64) {
	o, err := b.Store.OrderByID(ctx, id)
	if err != nil {
		return
	}
	s := strconv.FormatInt(id, 10)
	if !b.phoneGate(ctx, chat, "inv:"+s) {
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "🧾 <b>فاکتور #%s</b>\n%s\n📦 %s\n", faInt(o.ID), line, esc(o.ProductName))
	if o.Renew {
		fmt.Fprintf(&sb, "♻️ تمدید <b>%s</b>\n", esc(o.ClientEmail))
	}
	if o.Discount > 0 {
		fmt.Fprintf(&sb, "🎟 تخفیف (%s): <s>%s</s> − %s تومان\n", esc(o.DiscountCode), faMoney(o.Amount+o.Discount), faMoney(o.Discount))
	}
	if box, inv, ok := b.darkpayBox(ctx, chat, hubcore.OrderRef(id), o.ProductName, o.Amount); ok {
		fmt.Fprintf(&sb, "🏷 قیمت: %s تومان\n\n%s", faMoney(o.Amount), box)
		b.setAwait(chat, "receipt:"+s) // a receipt still works (another amount was paid)
		kb := &Keyboard{}
		if inv.State == "open" {
			kb.Rows = append(kb.Rows, darkpayCopyRow(inv))
		}
		kb.Rows = append(kb.Rows, row(cbBtn("📸 مبلغ دیگری زدم، رسید می‌فرستم", "rcpt:"+s)),
			row(cbBtn("🔄 مهلت تمام شد؟ مبلغ تازه", "dpo:"+s)),
			row(cbBtn("✖️ لغو سفارش", "ocx:"+s), cbBtn("💬 پشتیبانی", "support")))
		b.send(ctx, chat, sb.String(), kb)
		return
	}
	c, err := b.Store.CardForPay(ctx, b.Seller, hubcore.OrderRef(id), o.Amount)
	if err != nil {
		b.send(ctx, chat, noCardText, &Keyboard{Rows: [][]Button{row(cbBtn("✖️ لغو سفارش", "ocx:"+s), cbBtn("💬 پشتیبانی", "support"))}})
		return
	}
	fmt.Fprintf(&sb, "💳 مبلغ قابل پرداخت: <b>%s تومان</b>\n\n", faMoney(o.Amount))
	fmt.Fprintf(&sb, "مبلغ را به این کارت واریز کنید (روی شماره بزنید تا کپی شود):\n<code>%s</code>\n", groupCard(c.Number))
	if c.Holder != "" || c.Bank != "" {
		fmt.Fprintf(&sb, "👤 %s %s\n", esc(c.Holder), map[bool]string{true: "· " + esc(c.Bank), false: ""}[c.Bank != ""])
	}
	sb.WriteString("\n📸 بعد از واریز، <b>عکس رسید</b> را همین‌جا بفرستید. بعد از تأیید، سرویس خودکار برایتان ارسال می‌شود.")
	if extra := b.Store.Setting(ctx, "tg_pay_text"); extra != "" {
		sb.WriteString("\n\nℹ️ " + esc(extra))
	}
	b.setAwait(chat, "receipt:"+s)
	b.send(ctx, chat, sb.String(), &Keyboard{Rows: [][]Button{
		row(cbBtn("📸 ارسال رسید", "rcpt:"+s), cbBtn("✖️ لغو سفارش", "ocx:"+s)),
		row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« منو", "home")),
	}})
}

// onReceipt takes a photo from a buyer with an open card order.
func (b *Bot) onReceipt(ctx context.Context, chat int64, name string, ph photoRef, await string) bool {
	fileID := ph.ID
	if b.onDebtReceipt(ctx, chat, name, ph, await) { // a credit reseller's debt payment (repdebt.go)
		return true
	}
	if b.onTopupReceipt(ctx, chat, name, ph, await) {
		return true
	}
	buyer := hubcore.TgBuyer(chat)
	var id int64
	if v, ok := strings.CutPrefix(await, "receipt:"); ok {
		id, _ = strconv.ParseInt(v, 10, 64)
	}
	if id == 0 {
		var err error
		if id, err = b.Store.AwaitingReceipt(ctx, buyer); err != nil {
			return false
		}
	}
	o, err := b.Store.AttachReceipt(ctx, id, buyer, fileID)
	if err != nil {
		return false
	}
	b.takeAwait(chat)
	if !b.receiptOnce("o:" + strconv.FormatInt(o.ID, 10)) {
		return true // the same payment again (an album, a second shot): admins already have it
	}
	b.send(ctx, chat, fmt.Sprintf("✅ رسید سفارش <b>#%s</b> دریافت شد.\nبعد از بررسی (%s) سرویس همین‌جا برایتان ارسال می‌شود.\n<i>لازم نیست دوباره بفرستید؛ اگر طول کشید خودمان پیگیری می‌کنیم و همین‌جا خبر می‌دهیم.</i>", faInt(o.ID), b.usualWait(ctx, o.Seller)), homeKB)
	caption := b.orderCardTitled(ctx, o, "🧾 رسید پرداخت · سفارش #"+faInt(o.ID), fact("📨", "فرستنده", person(name, "", chat)), tip("مبلغ را با حساب خود تطبیق دهید، بعد تأیید یا رد کنید."))
	if notes := b.receiptNotes(ctx, o.Seller, hubcore.OrderRef(o.ID), chat, ph); notes != "" {
		caption += "\n" + notes
	}
	defer b.askLast4(ctx, o.Seller, hubcore.OrderRef(o.ID), chat)
	if o.Seller == b.Seller {
		b.notifyReceipt(ctx, fileID, caption, b.withStray(ctx, o.Seller, hubcore.OrderRef(o.ID), receiptButtons(o.ID)))
	} else {
		for _, c := range b.Store.TgRepChats(ctx, o.Seller) {
			if err := b.API.SendPhotoID(ctx, c, fileID, caption, receiptButtons(o.ID)); err != nil {
				b.logf("tgbot receipt: %v", err)
			}
		}
	}
	b.Store.MarkOrderAnnounced(ctx, o.ID, false)
	return true
}

func receiptButtons(id int64) *Keyboard {
	s := strconv.FormatInt(id, 10)
	return &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید و تحویل", "ok:"+s), cbBtn("❌ رد رسید", "no:"+s))}}
}

// askCoupon waits for a discount code for a product.
func (b *Bot) askCoupon(ctx context.Context, chat int64, productID string) {
	b.setAwait(chat, "coupon:"+productID)
	if productID == "" { // from the main menu: the code is kept for the next purchase
		b.send(ctx, chat, "🎟 <b>کد تخفیف</b>\n"+line+"\nکد تخفیف خود را بفرستید؛ روی خرید بعدی شما اعمال می‌شود.", homeKB)
		return
	}
	b.send(ctx, chat, "🎟 <b>کد تخفیف</b>\n"+line+"\nکد تخفیف خود را بفرستید:", backTo("prod:"+productID, "بسته"))
}

var couponWhy = map[error]string{
	hubcore.ErrCodeUnknown:  "این کد وجود ندارد. املای آن را بررسی کنید.",
	hubcore.ErrCodeExpired:  "مهلت این کد تمام شده است.",
	hubcore.ErrCodeUsedUp:   "ظرفیت این کد تمام شده است.",
	hubcore.ErrCodeUsed:     "شما قبلاً از این کد استفاده کرده‌اید.",
	hubcore.ErrCodeProduct:  "این کد برای بستهٔ دیگری است.",
	hubcore.ErrCodeDisabled: "این کد فعال نیست.",
}

func (b *Bot) takeCoupon(ctx context.Context, chat int64, productID, code string) {
	d, err := b.Store.HoldDiscount(ctx, hubcore.TgBuyer(chat), code, productID)
	if err != nil {
		why := "این کد پذیرفته نشد."
		for e, t := range couponWhy {
			if errors.Is(err, e) {
				why = t
			}
		}
		if productID == "" {
			b.send(ctx, chat, "❌ "+why, &Keyboard{Rows: [][]Button{row(cbBtn("🔁 کد دیگر", "cpn:"), cbBtn("« منوی اصلی", "home"))}})
			return
		}
		b.send(ctx, chat, "❌ "+why, &Keyboard{Rows: [][]Button{row(cbBtn("🔁 کد دیگر", "cpn:"+productID), cbBtn("« بسته", "prod:"+productID))}})
		return
	}
	off := faInt(d.Percent) + "٪"
	if d.Percent == 0 {
		off = faMoney(d.Amount) + " تومان"
	}
	if productID == "" {
		b.send(ctx, chat, "🎉 کد <b>"+esc(d.Code)+"</b> ثبت شد: "+off+" تخفیف روی خرید بعدی شما (تا یک ساعت).", &Keyboard{Rows: [][]Button{row(cbBtn("🛍 خرید اشتراک", "shop")), row(cbBtn("« منوی اصلی", "home"))}})
		return
	}
	b.send(ctx, chat, "🎉 کد <b>"+esc(d.Code)+"</b> اعمال شد: "+off+" تخفیف روی خرید بعدی شما.", nil)
	b.showProduct(ctx, chat, productID)
}

// ---- toman wallet: top-up by receipt ----

func parseToman(s string) int64 {
	var n int64
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			n = n*10 + int64(r-'0')
		case r >= '۰' && r <= '۹':
			n = n*10 + int64(r-'۰')
		case r == ',' || r == '٬' || r == ' ' || r == '،':
		default:
			return 0
		}
		if n > 1e12 {
			return 0
		}
	}
	return n
}

// askTopup asks how much to add to the toman wallet.
func (b *Bot) askTopup(ctx context.Context, chat int64) {
	if !b.cardOn(ctx) {
		b.send(ctx, chat, "شارژ کیف پول فعلاً فعال نیست.", homeKB)
		return
	}
	if !b.phoneGate(ctx, chat, "top") {
		return
	}
	b.setAwait(chat, "topamt")
	b.send(ctx, chat, "➕ <b>شارژ کیف پول</b>\n"+line+"\nمبلغ شارژ را به <b>تومان</b> بفرستید (مثلاً <code>200000</code>):",
		&Keyboard{Rows: [][]Button{row(cbBtn("100,000", "tamt:100000"), cbBtn("200,000", "tamt:200000"), cbBtn("500,000", "tamt:500000")), row(cbBtn("« کیف پول", "wallet"))}})
}

// startTopup opens a top-up and shows the card to pay to.
func (b *Bot) startTopup(ctx context.Context, chat int64, text string) {
	amount := parseToman(text)
	if amount > 0 && !b.phoneGate(ctx, chat, "tamt:"+strconv.FormatInt(amount, 10)) {
		return
	}
	id, err := b.Store.CreateTopup(ctx, b.Seller, chat, amount)
	if err != nil {
		b.send(ctx, chat, "❌ مبلغ معتبر نیست. یک عدد بین ۱٬۰۰۰ تا ۲۰۰٬۰۰۰٬۰۰۰ تومان بفرستید.", &Keyboard{Rows: [][]Button{row(cbBtn("🔁 دوباره", "topup"), cbBtn("« منو", "home"))}})
		return
	}
	if box, inv, ok := b.darkpayBox(ctx, chat, hubcore.TopupRef(id), "شارژ کیف پول", amount); ok {
		kb := &Keyboard{}
		if inv.State == "open" {
			kb.Rows = append(kb.Rows, darkpayCopyRow(inv))
		}
		kb.Rows = append(kb.Rows, row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« منو", "home")))
		b.setAwait(chat, "topup:"+strconv.FormatInt(id, 10))
		b.send(ctx, chat, fmt.Sprintf("➕ <b>شارژ کیف پول #%s</b>\n%s\n👛 شارژ: <b>%s تومان</b>\n\n%s\n<i>با این واریز، کیف پول شما کامل %s تومان شارژ می‌شود.</i>",
			faInt(id), line, faMoney(amount), box, faMoney(amount)), kb)
		return
	}
	c, err := b.Store.CardForPay(ctx, b.Seller, hubcore.TopupRef(id), amount)
	if err != nil {
		_, _ = b.Store.DecideTopup(ctx, b.Seller, id, false, "no card")
		b.send(ctx, chat, noCardText, &Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« منو", "home"))}})
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "➕ <b>شارژ کیف پول #%s</b>\n%s\n💳 مبلغ: <b>%s تومان</b>\n\n", faInt(id), line, faMoney(amount))
	fmt.Fprintf(&sb, "مبلغ را به این کارت واریز کنید (روی شماره بزنید تا کپی شود):\n<code>%s</code>\n", groupCard(c.Number))
	if c.Holder != "" || c.Bank != "" {
		fmt.Fprintf(&sb, "👤 %s %s\n", esc(c.Holder), map[bool]string{true: "· " + esc(c.Bank), false: ""}[c.Bank != ""])
	}
	sb.WriteString("\n📸 بعد از واریز، <b>عکس رسید</b> را همین‌جا بفرستید. بعد از تأیید، موجودی کیف پول شما زیاد می‌شود.")
	b.setAwait(chat, "topup:"+strconv.FormatInt(id, 10))
	b.send(ctx, chat, sb.String(), &Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« منو", "home"))}})
}

// onTopupReceipt takes a receipt photo for an open top-up.
func (b *Bot) onTopupReceipt(ctx context.Context, chat int64, name string, ph photoRef, await string) bool {
	fileID := ph.ID
	var id int64
	if v, ok := strings.CutPrefix(await, "topup:"); ok {
		id, _ = strconv.ParseInt(v, 10, 64)
	} else if strings.HasPrefix(await, "receipt:") {
		return false // an order is waiting for its receipt
	} else if _, err := b.Store.AwaitingReceipt(ctx, hubcore.TgBuyer(chat)); err == nil {
		return false
	} else if id, err = b.Store.AwaitingTopup(ctx, b.Seller, chat); err != nil {
		return false
	}
	t, err := b.Store.AttachTopupReceipt(ctx, id, chat, fileID)
	if err != nil || t.Seller != b.Seller {
		return false
	}
	b.takeAwait(chat)
	if !b.receiptOnce("t:" + strconv.FormatInt(t.ID, 10)) {
		return true
	}
	b.send(ctx, chat, fmt.Sprintf("✅ رسید شارژ <b>#%s</b> دریافت شد. بعد از بررسی، موجودی کیف پول شما زیاد می‌شود.", faInt(t.ID)), homeKB)
	caption := notice("➕ رسید شارژ کیف پول · #"+faInt(t.ID), fact("👤", "مشتری", person(name, "", chat)), fact("💳", "مبلغ", "<b>"+faMoney(t.Amount)+" تومان</b>"), tip("مبلغ را با حساب خود تطبیق دهید، بعد تأیید یا رد کنید."))
	if notes := b.receiptNotes(ctx, t.Seller, hubcore.TopupRef(t.ID), chat, ph); notes != "" {
		caption += "\n" + notes
	}
	defer b.askLast4(ctx, t.Seller, hubcore.TopupRef(t.ID), chat)
	kb := &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید شارژ", "tok:"+strconv.FormatInt(t.ID, 10)), cbBtn("❌ رد", "tno:"+strconv.FormatInt(t.ID, 10)))}}
	b.notifyReceipt(ctx, fileID, caption, b.withStray(ctx, t.Seller, hubcore.TopupRef(t.ID), kb))
	return true
}

// sellerAdmins are the chats that approve this bot's payments.
func (b *Bot) sellerAdmins(ctx context.Context) map[int64]bool {
	out := map[int64]bool{}
	if b.Seller == "" {
		for c := range b.Owners {
			out[c] = true
		}
		return out
	}
	for _, c := range b.Store.TgRepChats(ctx, b.Seller) {
		out[c] = true
	}
	return out
}

// decideTopup is the approve/reject button on a top-up receipt.
func (b *Bot) decideTopup(ctx context.Context, chat int64, idText string, approve bool) {
	if !b.sellerAdmins(ctx)[chat] {
		if role := b.roleOn(ctx, chat, b.Seller); role == "" || role == "support" {
			return
		}
	}
	id, _ := strconv.ParseInt(idText, 10, 64)
	t, err := b.Store.DecideTopup(ctx, b.Seller, id, approve, "tg:"+strconv.FormatInt(chat, 10))
	if err != nil {
		b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), nil)
		return
	}
	b.topupDecided(ctx, chat, t, approve)
}

// topupDecided tells the group, the approver (0 = DarkPay, nobody) and the
// customer how a top-up ended.
func (b *Bot) topupDecided(ctx context.Context, by int64, t hubcore.Topup, approve bool) {
	b.logPaid(ctx, "orders", by, approve, "شارژ کیف پول #"+faInt(t.ID), t.Amount)
	if approve {
		b.tellApprover(ctx, by, fmt.Sprintf("✅ شارژ #%s تأیید شد (%s تومان).", faInt(t.ID), faMoney(t.Amount)), nil)
		b.celebrate(ctx, t.Chat, fmt.Sprintf("✅ کیف پول شما %s تومان شارژ شد.\n👛 موجودی: <b>%s تومان</b>", faMoney(t.Amount), faMoney(t.Balance)), &Keyboard{Rows: [][]Button{row(cbBtn("🛒 خرید سرویس", "shop"), cbBtn("👛 کیف پول", "wallet"))}}, EffectParty)
	} else {
		b.tellApprover(ctx, by, fmt.Sprintf("شارژ #%s رد شد.", faInt(t.ID)), nil)
		b.send(ctx, t.Chat, "❌ رسید شارژ کیف پول تأیید نشد. اگر مبلغ را واریز کرده‌اید، با پشتیبانی در تماس باشید.", &Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« منو", "home"))}})
	}
}

// payToman pays a product from the toman wallet.
func (b *Bot) payToman(ctx context.Context, chat int64, productID, renew string) {
	email, left, err := b.Store.TomanPay(ctx, chat, productID, renew)
	if err != nil {
		b.send(ctx, chat, fmt.Sprintf("پرداخت از کیف پول ممکن نشد (موجودی: %s تومان).", faMoney(left)), &Keyboard{Rows: [][]Button{row(cbBtn("➕ شارژ کیف پول", "topup"), cbBtn("« منو", "home"))}})
		return
	}
	b.announceOrders(ctx)
	b.celebrate(ctx, chat, fmt.Sprintf("✅ از کیف پول پرداخت شد: <code>%s</code>\nموجودی باقی‌مانده: %s تومان", esc(email), faMoney(left)), nil, EffectLike)
}
