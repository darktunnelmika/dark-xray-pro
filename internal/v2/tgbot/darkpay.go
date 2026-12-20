package tgbot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// DarkPay in the main bot (hubcore/darkpay.go): when the owner's phone is
// online, a payment shows an exact amount instead of asking for a receipt.
// The deposit's SMS confirms it and the payment is delivered here, with the
// same messages as an approved receipt. A receipt still works as before
// (the customer paid another amount, or the phone is off).

// darkpayCopyRow is the copy buttons of a DarkPay invoice.
func darkpayCopyRow(i hubcore.DarkPayInvoice) []Button {
	return row(copyBtn("📋 کپی مبلغ (ریال)", strconv.FormatInt(i.Rial(), 10)), copyBtn("📋 کپی شماره کارت", i.Card))
}

// darkpayBox is the payment part of an invoice when DarkPay takes the
// payment: the exact amount, the card and the time left. ok=false: the
// caller shows its card and asks for a receipt as before.
func (b *Bot) darkpayBox(ctx context.Context, chat int64, ref, title string, price int64) (string, hubcore.DarkPayInvoice, bool) {
	if b.Seller != "" || !b.Store.DarkPayReady(ctx, "") {
		return "", hubcore.DarkPayInvoice{}, false
	}
	i, err := b.Store.DarkPayInvoiceFor(ctx, ref, chat, title, price)
	if err != nil {
		return "", i, false
	}
	switch i.State {
	case "paid", "applying", "done", "failed":
		return "✅ <b>این پرداخت قبلاً رسیده است.</b>\nاگر سرویس یا شارژ هنوز نرسیده، چند لحظه صبر کنید یا به پشتیبانی پیام بدهید.", i, true
	}
	var sb strings.Builder
	sb.WriteString("⚡️ <b>پرداخت خودکار</b>\n")
	sb.WriteString("دقیقاً همین مبلغ را کارت‌به‌کارت کنید:\n")
	fmt.Fprintf(&sb, "💰 <b>%s تومان</b>\n", faMoney(i.Amount))
	fmt.Fprintf(&sb, "      (به ریال: <code>%d</code>)\n", i.Rial())
	fmt.Fprintf(&sb, "💳 <code>%s</code>\n", groupCard(i.Card))
	if i.Holder != "" || i.Bank != "" {
		fmt.Fprintf(&sb, "👤 %s\n", esc(strings.TrimSpace(i.Holder+" · "+i.Bank)))
	}
	left := time.Unix(i.Expires, 0)
	fmt.Fprintf(&sb, "⏳ مهلت: تا ساعت <b>%s</b>\n\n", clockFa(left))
	sb.WriteString("✅ بعد از واریز، پرداخت ظرف چند ثانیه <b>خودکار تأیید</b> می‌شود؛ رسید لازم نیست.\n")
	if i.Price > i.Amount {
		fmt.Fprintf(&sb, "🎁 %s تومان کمتر از قیمت: هدیهٔ پرداخت خودکار.\n", faMoney(i.Price-i.Amount))
	}
	sb.WriteString("⚠️ مبلغ را <b>گرد نکنید</b>؛ با مبلغ دیگر، رسید را بفرستید تا دستی بررسی شود.")
	return sb.String(), i, true
}

// darkpayRun delivers the payments DarkPay confirmed, tells the owner about
// deposits that need a look, and about the phone going quiet or back.
func (b *Bot) darkpayRun(ctx context.Context) {
	if b.Seller != "" {
		return
	}
	if !b.dpMu.TryLock() {
		b.dpAgain.Store(true) // the run in progress goes round once more
		return
	}
	defer b.dpMu.Unlock()
	for range 3 {
		b.dpAgain.Store(false)
		b.darkpayOnce(ctx)
		if !b.dpAgain.Load() {
			return
		}
	}
}

func (b *Bot) darkpayOnce(ctx context.Context) {
	if !b.dpStarted {
		b.dpStarted = true
		for _, i := range b.Store.DarkPayInterrupted(ctx) {
			b.toStaff(ctx, notice("⚠️ DarkPay · تحویل نیمه‌کاره", fact("🧾", "پرداخت", esc(i.Title)+" · "+esc(i.Ref)), fact("💰", "مبلغ", faMoney(i.PaidToman)+" تومان"),
				fact("👤", "پرداخت‌کننده", person(b.Store.TgName(ctx, i.Chat), "", i.Chat)), tip("هاب وسط تحویل این پرداخت دوباره شروع شد. بررسی کنید تحویل شده یا نه؛ اگر نشده دستی انجام دهید.")), nil)
		}
	}
	for _, i := range b.Store.DarkPayTake(ctx) {
		b.dpHow = i.How
		ok, result := b.darkpayApply(ctx, i)
		b.dpHow = ""
		b.Store.DarkPayDone(ctx, i.ID, ok, result)
	}
	for _, m := range b.Store.DarkPayNotices(ctx) {
		b.darkpayNotice(ctx, m)
	}
	switch alert, bat := b.Store.DarkPayPowerAlert(ctx); alert {
	case "low":
		b.notify(ctx, "system", fmt.Sprintf("🔋 <b>باتری گوشی DarkPay کم است: %s٪</b>\nگوشی را به شارژ بزنید؛ اگر خاموش شود، پرداخت‌ها رسیدی می‌شوند.", faInt(int64(bat))), nil)
	case "unplugged":
		b.notify(ctx, "system", fmt.Sprintf("🔌 <b>گوشی DarkPay از شارژ جدا شد</b> (باتری %s٪).", faInt(int64(bat))), nil)
	}
	if t, ok := b.Store.DarkPaySummaryDue(ctx); ok {
		b.notify(ctx, "reports", b.darkpaySummary(t), nil)
	}
	switch b.Store.DarkPayAlert(ctx) {
	case "down":
		b.notify(ctx, "system", notice("📵 گوشی DarkPay قطع است", fact("⏱", "آخرین ارتباط", b.darkpaySeen(ctx)),
			tip("تا گوشی برگردد، پرداخت‌ها مثل قبل با رسید و تأیید دستی است. اینترنت و شارژ گوشی و باز بودن اپ DarkPay را چک کنید.")), nil)
	case "up":
		b.notify(ctx, "system", "📱 <b>گوشی DarkPay دوباره وصل شد</b>\nپرداخت خودکار دوباره روشن است.", nil)
	}
}

func (b *Bot) darkpaySeen(ctx context.Context) string {
	d, ok := b.Store.DarkPayPhone(ctx)
	if !ok || d.Seen == 0 {
		return "—"
	}
	return clockFa(time.Unix(d.Seen, 0))
}

// darkpayApply delivers one confirmed payment through the same path as an
// approved receipt. ok=false leaves it to the owner.
func (b *Bot) darkpayApply(ctx context.Context, i hubcore.DarkPayInvoice) (bool, string) {
	kind, idText, _ := strings.Cut(i.Ref, ":")
	id, _ := strconv.ParseInt(idText, 10, 64)
	switch kind {
	case "o":
		o, err := b.Store.OrderByID(ctx, id)
		if err != nil {
			return b.darkpayFailed(ctx, i, err)
		}
		if o.Status != "pending" {
			return b.darkpayToWallet(ctx, i, fmt.Sprintf("سفارش #%s دیگر باز نبود", faInt(id)))
		}
		user := "darkpay"
		if i.How != "" && i.How != "auto" {
			user = "darkpay-manual" // the owner confirmed, matched or settled it
		}
		if _, err := b.Store.FulfillOrder(ctx, hubcore.Principal{User: user, Role: "owner"}, id); err != nil {
			return b.darkpayFailed(ctx, i, err)
		}
		b.announceOrders(ctx) // delivers to the buyer and logs the sale
		return true, "delivered"
	case "t":
		t, err := b.Store.TopupByID(ctx, id)
		if err != nil || (t.Status != "awaiting" && t.Status != "review") {
			return b.darkpayToWallet(ctx, i, fmt.Sprintf("شارژ #%s دیگر باز نبود", faInt(id)))
		}
		t, err = b.Store.DecideTopup(ctx, "", id, true, "darkpay")
		if err != nil {
			return b.darkpayFailed(ctx, i, err)
		}
		b.topupDecided(ctx, 0, t, true)
		return true, "delivered"
	case "d":
		d, err := b.Store.DecideDebtPay(ctx, id, true, "darkpay")
		if err != nil {
			return b.darkpayFailed(ctx, i, err)
		}
		b.debtPayDecided(ctx, 0, d, true)
		return true, "delivered"
	case "p":
		if err := b.Store.RepOrderPaidOnline(ctx, id); err != nil {
			return b.darkpayFailed(ctx, i, err)
		}
		if b.repSaleDecide(ctx, 0, id, true) {
			return true, "delivered"
		}
		return b.darkpayFailed(ctx, i, fmt.Errorf("تحویل سفارش پنل #%d ممکن نشد", id))
	}
	return b.darkpayFailed(ctx, i, fmt.Errorf("unknown payment %q", i.Ref))
}

// darkpayToWallet: the payment it was for closed meanwhile (cancelled, or
// handled by hand), so the money goes to the payer's toman wallet.
func (b *Bot) darkpayToWallet(ctx context.Context, i hubcore.DarkPayInvoice, why string) (bool, string) {
	if i.Chat == 0 || i.PaidToman <= 0 {
		return b.darkpayFailed(ctx, i, fmt.Errorf("%s", why))
	}
	if err := b.Store.DarkPayToWallet(ctx, i.Chat, i.PaidToman, "DarkPay "+i.Ref); err != nil {
		return b.darkpayFailed(ctx, i, err)
	}
	bal := b.Store.TomanBalance(ctx, "", i.Chat)
	b.send(ctx, i.Chat, fmt.Sprintf("💸 <b>واریز شما رسید</b>\n%s\n%s تومان از کارت‌به‌کارت شما رسید، ولی %s؛ مبلغ به <b>کیف پول</b> شما اضافه شد.\n👛 موجودی: <b>%s تومان</b>",
		line, faMoney(i.PaidToman), why, faMoney(bal)), &Keyboard{Rows: [][]Button{row(cbBtn("🛒 خرید سرویس", "shop"), cbBtn("👛 کیف پول", "wallet"))}})
	b.groupLog(ctx, "orders", fmt.Sprintf("💸 DarkPay · %s تومان · %s ← کیف پول %s", faMoney(i.PaidToman), why, person(b.Store.TgName(ctx, i.Chat), "", i.Chat)))
	return true, "wallet"
}

// darkpayFailed: the money came but delivery did not go through; the
// owner finishes it by hand and the payer hears that it is on its way.
func (b *Bot) darkpayFailed(ctx context.Context, i hubcore.DarkPayInvoice, err error) (bool, string) {
	b.toStaff(ctx, notice("⚠️ DarkPay · پرداخت رسید ولی تحویل نشد", fact("🧾", "برای", esc(i.Title)+" <code>"+esc(i.Ref)+"</code>"),
		fact("💰", "مبلغ", faMoney(i.PaidToman)+" تومان"), fact("👤", "پرداخت‌کننده", person(b.Store.TgName(ctx, i.Chat), "", i.Chat)),
		fact("❗️", "خطا", esc(faErr(err))), tip("پول به حساب رسیده؛ تحویل را دستی انجام دهید.")), nil)
	if i.Chat != 0 {
		b.send(ctx, i.Chat, "✅ <b>پرداخت شما رسید.</b>\nتحویل این سفارش کمی طول می‌کشد؛ پشتیبانی پیگیری می‌کند و نتیجه همین‌جا می‌آید.",
			&Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« منو", "home"))}})
	}
	return false, faErr(err)
}

// darkpayNotice tells the owner about a deposit DarkPay could not use alone.
func (b *Bot) darkpayNotice(ctx context.Context, m hubcore.DarkPaySMS) {
	text, kb := b.darkpayNoticeMsg(ctx, m)
	b.toStaff(ctx, text, kb)
}

// darkpayNoticeMsg is the card of a deposit that waits for the owner.
func (b *Bot) darkpayNoticeMsg(ctx context.Context, m hubcore.DarkPaySMS) (string, *Keyboard) {
	id := strconv.FormatInt(m.ID, 10)
	when := clockFa(time.Unix(m.SMSUnix, 0))
	strict := b.Store.DarkPayConfig(ctx).Strict
	if m.State == "held" {
		why := "مبلغ با یک فاکتور جور است، ولی موجودی این پیامک با پیامک‌های قبلی نمی‌خواند: یا پیامکی جا افتاده یا پیامک جعلی است. در اپ بانک نگاه کنید؛ اگر این واریز واقعاً آمده «واقعی است» را بزنید."
		if !strict {
			why = "مبلغ با یک فاکتور جور است، ولی از متن پیامک معلوم نیست واریز است یا برداشت. در اپ بانک نگاه کنید؛ اگر این واریز واقعاً آمده «واقعی است» را بزنید."
		}
		what := ""
		if i, err := b.Store.DarkPayInvoiceByID(ctx, m.Invoice); err == nil {
			what = esc(i.Title) + " · " + person(b.Store.TgName(ctx, i.Chat), "", i.Chat)
		}
		return notice("⚠️ DarkPay · واریز منتظر شما", fact("💰", "مبلغ", "<b>"+faMoney(m.Toman())+" تومان</b> · "+when), fact("🧾", "جور با", what),
				tip(why)),
			&Keyboard{Rows: [][]Button{row(cbBtn("✅ واقعی است، تحویل بده", "dpa:"+id), cbBtn("❌ نیامده / جعلی", "dpr:"+id))}}
	}
	kb := &Keyboard{}
	sug := b.Store.DarkPaySuggest(ctx, m, 3)
	for _, i := range sug {
		kb.Rows = append(kb.Rows, row(cbBtn(fmt.Sprintf("🔗 #%s · %s · %s", faInt(i.ID), dpName(i.Name, i.Chat), faMoney(i.Amount)), fmt.Sprintf("dpl:%s:%d", id, i.ID))))
	}
	if len(sug) > 0 && sug[0].Chat != 0 {
		kb.Rows = append(kb.Rows, row(cbBtn("👛 به کیف پول "+dpName(sug[0].Name, sug[0].Chat), fmt.Sprintf("dpw:%s:%d", id, sug[0].Chat))))
	}
	last := row(cbBtn("✔️ بررسی شد", "dpd:"+id))
	if strict && m.Chain != "ok" {
		last = append(last, cbBtn("✅ پیامک واقعی است", "dpa:"+id))
	}
	kb.Rows = append(kb.Rows, last)
	hint := "با هیچ فاکتوری جور نشد (مبلغ گرد یا دیر)."
	if len(sug) > 0 {
		hint += " فاکتورهایی که احتمالاً همین است دکمه دارند: با «🔗» وصل و تحویل می‌شود."
	} else {
		hint += " اگر مشتری رسید فرستاد، رسیدش را تأیید کنید و بعد «بررسی شد»."
	}
	return notice("💸 DarkPay · واریز بی‌صاحب", fact("💰", "مبلغ", "<b>"+faMoney(m.Toman())+" تومان</b> · "+when), tip(hint)), kb
}

// dpName is a payer's name short enough for a button.
func dpName(name string, chat int64) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return strconv.FormatInt(chat, 10)
	}
	if r := []rune(name); len(r) > 14 {
		return string(r[:13]) + "…"
	}
	return name
}

// darkpayStray is, for a payment that just got a receipt, a deposit with no
// invoice that likely is that payment: a line for the receipt and a button
// that links the two (the payment is delivered, the receipt is done).
func (b *Bot) darkpayStray(ctx context.Context, seller, ref string) (string, []Button) {
	if seller != "" || b.Seller != "" {
		return "", nil
	}
	i, err := b.Store.DarkPayLatest(ctx, ref)
	if err != nil || (i.State != "open" && i.State != "expired") {
		return "", nil
	}
	m, ok := b.Store.DarkPayStrayFor(ctx, i)
	if !ok {
		return "", nil
	}
	return fmt.Sprintf("💸 یک واریز <b>%s تومان</b> ساعت %s آمده که با هیچ فاکتوری جور نشده؛ احتمالاً همین است. «🔗 وصل به همین واریز» هر دو را با هم می‌بندد.", faMoney(m.Toman()), clockFa(time.Unix(m.SMSUnix, 0))),
		row(cbBtn("🔗 وصل به همین واریز و تحویل", fmt.Sprintf("dpl:%d:%d", m.ID, i.ID)))
}

// withStray puts the link button of darkpayStray above a receipt's buttons.
func (b *Bot) withStray(ctx context.Context, seller, ref string, kb *Keyboard) *Keyboard {
	if _, r := b.darkpayStray(ctx, seller, ref); r != nil {
		return &Keyboard{Rows: append([][]Button{r}, kb.Rows...)}
	}
	return kb
}

// darkpayCallback is the owner's answer on a DarkPay notice: dpa (real),
// dpr (not real), dpd (handled), dpl:<sms>:<invoice> (this deposit pays
// that invoice), dpw:<sms>:<chat> (to that customer's wallet).
func (b *Bot) darkpayCallback(ctx context.Context, chat int64, verb, rest string) {
	if b.Seller != "" || !b.Owners[chat] {
		return
	}
	idText, arg, _ := strings.Cut(rest, ":")
	id, _ := strconv.ParseInt(idText, 10, 64)
	n, _ := strconv.ParseInt(arg, 10, 64)
	action := map[string]string{"dpa": "approve", "dpr": "reject", "dpd": "dismiss", "dpl": "assign", "dpw": "wallet"}[verb]
	var inv, to int64
	switch verb {
	case "dpl":
		inv = n
	case "dpw":
		to = n
	}
	by := "tg:" + strconv.FormatInt(chat, 10)
	m, err := b.Store.DarkPayDecide(ctx, id, action, inv, to, by)
	if err != nil {
		b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), nil)
		return
	}
	switch action {
	case "approve":
		msg := "✅ ثبت شد؛ این پیامک و پیامک‌های بعدی‌اش که با آن جورند معتبر شدند."
		if m.State == "matched" {
			msg = "✅ تأیید شد؛ پرداخت همین الان تحویل می‌شود."
		}
		b.send(ctx, chat, msg, nil)
		b.darkpayRun(ctx)
	case "assign":
		b.send(ctx, chat, fmt.Sprintf("🔗 واریز %s تومان به فاکتور #%s وصل شد؛ همین الان تحویل می‌شود.", faMoney(m.Toman()), faInt(inv)), nil)
		b.darkpayRun(ctx)
	case "wallet":
		bal := b.Store.TomanBalance(ctx, "", to)
		b.send(ctx, chat, fmt.Sprintf("👛 %s تومان به کیف پول %s اضافه شد.", faMoney(m.Toman()), person(b.Store.TgName(ctx, to), "", to)), nil)
		b.send(ctx, to, fmt.Sprintf("👛 <b>%s تومان</b> از واریز شما به کیف پولتان اضافه شد.\nموجودی: <b>%s تومان</b>", faMoney(m.Toman()), faMoney(bal)),
			&Keyboard{Rows: [][]Button{row(cbBtn("🛒 خرید سرویس", "shop"), cbBtn("👛 کیف پول", "wallet"))}})
		b.groupLog(ctx, "orders", fmt.Sprintf("💸 DarkPay · %s تومان واریز بی‌صاحب ← کیف پول %s", faMoney(m.Toman()), person(b.Store.TgName(ctx, to), "", to)))
	case "reject":
		b.send(ctx, chat, "❌ ثبت شد؛ این واریز چیزی پرداخت نکرد.", nil)
	default:
		b.send(ctx, chat, "✔️ ثبت شد.", nil)
	}
}

// logPaid records a payment's decision in the group: a receipt approved or
// rejected by someone, or (by 0) confirmed by DarkPay.
func (b *Bot) logPaid(ctx context.Context, topic string, by int64, approve bool, what string, amount int64) {
	if by != 0 {
		b.logDecision(ctx, topic, by, approve, what, amount)
		return
	}
	how := "تأیید خودکار"
	if b.dpHow != "" && b.dpHow != "auto" {
		how = "تأیید دستی"
	}
	b.groupLog(ctx, topic, fmt.Sprintf("⚡️ DarkPay · %s · %s تومان · %s", what, faMoney(amount), how))
}

// tellApprover answers the staff member who pressed a button; DarkPay (0)
// has nobody to answer.
func (b *Bot) tellApprover(ctx context.Context, by int64, text string, kb *Keyboard) {
	if by != 0 {
		b.send(ctx, by, text, kb)
	}
}

// darkpaySummary is the day's DarkPay numbers for the group.
func (b *Bot) darkpaySummary(t hubcore.DarkPayToday) string {
	rows := []string{
		fact("💸", "پرداخت‌ها", faInt(t.Count)+" · <b>"+faMoney(t.Toman)+" تومان</b>"),
		fact("⚡️", "خودکار", faInt(t.Auto)),
		fact("✋", "دستی", faInt(t.Manual)),
	}
	if t.AvgSecs > 0 {
		rows = append(rows, fact("⏱", "میانگین تأیید خودکار", faInt(int64(t.AvgSecs+0.5))+" ثانیه"))
	}
	if t.Stray > 0 {
		rows = append(rows, fact("🧩", "واریز بی‌صاحب امروز", faInt(t.Stray)))
	}
	if t.Waiting > 0 {
		rows = append(rows, fact("⚠️", "هنوز منتظر شما", faInt(t.Waiting)), tip("پنل ← تنظیمات ← DarkPay ← «منتظر شما»"))
	}
	return notice("📊 DarkPay امروز", rows...)
}
