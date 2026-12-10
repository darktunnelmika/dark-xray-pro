package tgbot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A credit reseller's account with the owner, in the main bot: what it
// owes, this month's traffic and price, its last payments, and paying by
// card with a receipt the owner approves (books_debt.go). Resellers that
// owe more than the owner's threshold are reminded every few days.

// creditAccount is the reseller's account when it is on credit and has
// something on it: a price per TB, panels it sold on credit, or payments.
func (b *Bot) creditAccount(ctx context.Context, rep string) (hubcore.RepAccount, bool) {
	if b.Seller != "" || b.Store.RepFinMode(ctx, rep) != "credit" {
		return hubcore.RepAccount{}, false
	}
	a, err := b.Store.RepAccountOf(ctx, rep)
	if err != nil || len(a.Prices) == 0 && a.PanelCharged == 0 && a.WrittenCharged == 0 && a.Paid == 0 {
		return a, false
	}
	return a, true
}

// debtLine is the account in one line for the panel's card.
func debtLine(a hubcore.RepAccount) string {
	switch {
	case a.Balance > 0:
		return fmt.Sprintf("\n💰 بدهی شما به دارک: <b>%s تومان</b>", faMoney(a.Balance))
	case a.Balance < 0:
		return fmt.Sprintf("\n💚 بستانکار: <b>%s تومان</b>", faMoney(-a.Balance))
	}
	return "\n✅ حساب شما با دارک تسویه است."
}

// repAccount shows a credit reseller its account.
func (b *Bot) repAccount(ctx context.Context, chat int64, rep, role string) {
	a, ok := b.creditAccount(ctx, rep)
	if !ok {
		b.send(ctx, chat, "حساب اعتباری برای این پنل فعال نیست.", repBackKB)
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "💳 <b>حساب شما با دارک</b> — %s\n%s", esc(a.Name), line)
	sb.WriteString(debtLine(a))
	fmt.Fprintf(&sb, "\n\n📊 <b>این ماه</b>\n• مصرف: %s گیگ\n• مبلغ: %s تومان\n• پرداخت: %s تومان", faGBWhole(a.MonthBytes), faMoney(a.MonthCharged), faMoney(a.MonthPaid))
	if a.MonthPanelCharged > 0 {
		fmt.Fprintf(&sb, "\n• پنل‌های فروخته (قیمت عمده): %s تومان", faMoney(a.MonthPanelCharged))
	}
	if a.MonthWrittenCharged > 0 {
		fmt.Fprintf(&sb, "\n• بدهی ثبت‌شده: %s تومان", faMoney(a.MonthWrittenCharged))
	}
	if len(a.Prices) > 0 {
		fmt.Fprintf(&sb, "\n\n🏷 قیمت هر ترابایت: <b>%s تومان</b> (هر گیگ %s)", faMoney(a.PerTB), faMoney((a.PerTB+500)/1000))
		if len(a.Subs) > 0 {
			sb.WriteString("\nمصرف زیرفروشنده‌های شما هم روی همین حساب است.")
		}
		fmt.Fprintf(&sb, "\n📅 از %s تا امروز: %s گیگ مصرف، %s تومان، پرداخت‌شده %s تومان", faDate(dayUnix(a.Prices[0].From)), faGBWhole(a.Bytes), faMoney(a.Charged), faMoney(a.Paid))
	} else {
		fmt.Fprintf(&sb, "\n\n📅 تا امروز: %s تومان، پرداخت‌شده %s تومان", faMoney(a.Charged), faMoney(a.Paid))
	}
	if ch := b.Store.RepCharges(ctx, rep, 5); len(ch) > 0 {
		sb.WriteString("\n\n🏪 <b>آخرین بدهی‌ها</b>")
		for _, c := range ch {
			if c.Order == 0 && c.Bill == 0 { // written by the owner
				fmt.Fprintf(&sb, "\n• %s — %s تومان", faDate(c.Unix), faMoney(c.Amount))
				if c.Note != "" {
					fmt.Fprintf(&sb, " (%s)", esc(c.Note))
				}
				continue
			}
			fmt.Fprintf(&sb, "\n• %s — %s تومان (پنل، سفارش #%s)", faDate(c.Unix), faMoney(c.Amount), faInt(c.Order))
		}
	}
	if pays := b.Store.RepPayments(ctx, rep, 3); len(pays) > 0 {
		sb.WriteString("\n\n🧾 <b>آخرین پرداخت‌ها</b>")
		for _, p := range pays {
			fmt.Fprintf(&sb, "\n• %s — %s تومان", faDate(p.Unix), faMoney(p.Amount))
		}
	}
	kb := &Keyboard{}
	if role == "owner" && b.cardOn(ctx) {
		if a.Balance > 0 {
			kb.Rows = append(kb.Rows, []Button{{Text: fmt.Sprintf("💳 پرداخت کل بدهی (%s)", faMoney(a.Balance)), Data: "R:dpay:all", Style: "success"}})
		}
		kb.Rows = append(kb.Rows, []Button{repBtn("✍️ پرداخت مبلغ دلخواه", "dpay:ask")})
	}
	kb.Rows = append(kb.Rows, []Button{repBtn("🔄 بروزرسانی", "acct"), repBtn("« پنل من", "home")})
	b.send(ctx, chat, sb.String(), kb)
}

// repDebtPay starts a payment: "all" the whole debt, "ask" an amount typed next.
func (b *Bot) repDebtPay(ctx context.Context, chat int64, rep, role, how string) {
	if role != "owner" {
		b.send(ctx, chat, "پرداخت بدهی فقط با خود نماینده است.", repBackKB)
		return
	}
	a, ok := b.creditAccount(ctx, rep)
	if !ok {
		b.send(ctx, chat, "حساب اعتباری برای این پنل فعال نیست.", repBackKB)
		return
	}
	if how == "ask" {
		b.setAwait(chat, "r:dpamt")
		b.send(ctx, chat, "✍️ مبلغی را که می‌خواهید بپردازید به <b>تومان</b> بفرستید (مثلاً <code>5000000</code>):", &Keyboard{Rows: [][]Button{{repBtn("« حساب من", "acct")}}})
		return
	}
	b.startDebtPay(ctx, chat, rep, a.Balance)
}

// startDebtPay opens a payment and shows the card to pay to.
func (b *Bot) startDebtPay(ctx context.Context, chat int64, rep string, amount int64) {
	id, err := b.Store.CreateDebtPay(ctx, rep, chat, amount)
	if err != nil {
		b.send(ctx, chat, "❌ مبلغ معتبر نیست؛ یک عدد از ۱٬۰۰۰ تومان به بالا بفرستید.", &Keyboard{Rows: [][]Button{{repBtn("🔁 دوباره", "dpay:ask"), repBtn("« حساب من", "acct")}}})
		return
	}
	if box, inv, ok := b.darkpayBox(ctx, chat, hubcore.DebtPayRef(id), "پرداخت بدهی "+rep, amount); ok {
		kb := &Keyboard{}
		if inv.State == "open" {
			kb.Rows = append(kb.Rows, darkpayCopyRow(inv))
		}
		kb.Rows = append(kb.Rows, []Button{repBtn("« حساب من", "acct")})
		b.setAwait(chat, "dpay:"+strconv.FormatInt(id, 10))
		b.send(ctx, chat, fmt.Sprintf("💳 <b>پرداخت بدهی #%s</b>\n%s\n💰 بدهی: <b>%s تومان</b>\n\n%s\n<i>با این واریز، کل %s تومان در حساب شما ثبت می‌شود.</i>",
			faInt(id), line, faMoney(amount), box, faMoney(amount)), kb)
		return
	}
	c, err := b.Store.CardForPay(ctx, "", hubcore.DebtPayRef(id), amount)
	if err != nil {
		_, _ = b.Store.DecideDebtPay(ctx, id, false, "no card")
		b.send(ctx, chat, noCardText, &Keyboard{Rows: [][]Button{{repBtn("« حساب من", "acct")}}})
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "💳 <b>پرداخت بدهی #%s</b>\n%s\n💰 مبلغ: <b>%s تومان</b>\n\n", faInt(id), line, faMoney(amount))
	fmt.Fprintf(&sb, "مبلغ را به این کارت واریز کنید (روی شماره بزنید تا کپی شود):\n<code>%s</code>\n", groupCard(c.Number))
	if c.Holder != "" || c.Bank != "" {
		fmt.Fprintf(&sb, "👤 %s %s\n", esc(c.Holder), map[bool]string{true: "· " + esc(c.Bank), false: ""}[c.Bank != ""])
	}
	sb.WriteString("\n📸 بعد از واریز، <b>عکس رسید</b> را همین‌جا بفرستید. بعد از تأیید، پرداخت در حساب شما ثبت می‌شود.")
	b.setAwait(chat, "dpay:"+strconv.FormatInt(id, 10))
	b.send(ctx, chat, sb.String(), &Keyboard{Rows: [][]Button{{repBtn("« حساب من", "acct")}}})
}

// onDebtReceipt takes the receipt of an open debt payment.
func (b *Bot) onDebtReceipt(ctx context.Context, chat int64, name string, ph photoRef, await string) bool {
	if b.Seller != "" {
		return false
	}
	var id int64
	if v, ok := strings.CutPrefix(await, "dpay:"); ok {
		id, _ = strconv.ParseInt(v, 10, 64)
	} else if await != "" {
		return false // another flow is waiting for this photo
	} else if v, err := b.Store.AwaitingDebtPay(ctx, chat); err == nil {
		id = v
	} else {
		return false
	}
	d, err := b.Store.AttachDebtReceipt(ctx, id, chat, ph.ID)
	if err != nil {
		return false
	}
	b.takeAwait(chat)
	if !b.receiptOnce(hubcore.DebtPayRef(d.ID)) {
		return true
	}
	b.send(ctx, chat, fmt.Sprintf("✅ رسید پرداخت <b>#%s</b> دریافت شد. بعد از بررسی، در حساب شما ثبت می‌شود.", faInt(d.ID)), &Keyboard{Rows: [][]Button{{repBtn("💳 حساب من", "acct")}}})
	debt := ""
	if a, err := b.Store.RepAccountOf(ctx, d.Rep); err == nil {
		debt = fact("📒", "بدهی فعلی", faMoney(a.Balance)+" تومان")
	}
	caption := notice("💳 رسید پرداخت بدهی نماینده · #"+faInt(d.ID), fact("🧑‍💼", "نماینده", esc(firstNonEmpty(d.Name, d.Rep))+" · <code>"+esc(d.Rep)+"</code>"),
		fact("👤", "پرداخت‌کننده", person(name, "", chat)), fact("💰", "مبلغ", "<b>"+faMoney(d.Amount)+" تومان</b>"), debt, tip("مبلغ را با حساب خود تطبیق دهید، بعد تأیید یا رد کنید."))
	if notes := b.receiptNotes(ctx, "", hubcore.DebtPayRef(d.ID), chat, ph); notes != "" {
		caption += "\n" + notes
	}
	kb := &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید پرداخت", "dok:"+strconv.FormatInt(d.ID, 10)), cbBtn("❌ رد", "dno:"+strconv.FormatInt(d.ID, 10)))}}
	b.notifyReceipt(ctx, ph.ID, caption, b.withStray(ctx, "", hubcore.DebtPayRef(d.ID), kb))
	return true
}

// decideDebtPay is the owner's approve/reject button on a debt payment.
func (b *Bot) decideDebtPay(ctx context.Context, chat int64, idText string, approve bool) {
	if b.Seller != "" || !b.Owners[chat] {
		return
	}
	id, _ := strconv.ParseInt(idText, 10, 64)
	d, err := b.Store.DecideDebtPay(ctx, id, approve, "tg:"+strconv.FormatInt(chat, 10))
	if err != nil {
		b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), nil)
		return
	}
	b.debtPayDecided(ctx, chat, d, approve)
}

// debtPayDecided tells the group, the approver (0 = DarkPay) and the
// reseller how a debt payment ended.
func (b *Bot) debtPayDecided(ctx context.Context, by int64, d hubcore.DebtPay, approve bool) {
	b.logPaid(ctx, "reps", by, approve, "پرداخت بدهی #"+faInt(d.ID)+" ("+esc(firstNonEmpty(d.Name, d.Rep))+")", d.Amount)
	if approve {
		b.tellApprover(ctx, by, fmt.Sprintf("✅ پرداخت #%s از %s تأیید شد (%s تومان). بدهی فعلی: %s تومان", faInt(d.ID), esc(firstNonEmpty(d.Name, d.Rep)), faMoney(d.Amount), faMoney(d.Balance)), nil)
		b.celebrate(ctx, d.Chat, hubcore.DebtPayDecidedText(d), &Keyboard{Rows: [][]Button{{repBtn("💳 حساب من", "acct")}}}, EffectParty)
		return
	}
	b.tellApprover(ctx, by, fmt.Sprintf("پرداخت #%s رد شد.", faInt(d.ID)), nil)
	b.send(ctx, d.Chat, hubcore.DebtPayDecidedText(d), &Keyboard{Rows: [][]Button{{repBtn("💳 حساب من", "acct")}, row(cbBtn("💬 پشتیبانی", "support"))}})
}

// remindDebts reminds credit resellers that owe more than the threshold
// (the check runs every half hour; each reseller every few days).
func (b *Bot) remindDebts(ctx context.Context) {
	if b.Seller != "" {
		return
	}
	b.mu.Lock()
	due := b.now().Sub(b.lastDebtCheck) >= 30*time.Minute
	if due {
		b.lastDebtCheck = b.now()
	}
	b.mu.Unlock()
	if !due {
		return
	}
	for _, a := range b.Store.DebtsToRemind(ctx) {
		text := fmt.Sprintf("🔔 <b>یادآوری حساب</b>\n%s\nبدهی شما به دارک: <b>%s تومان</b>\nمصرف این ماه: %s گیگ (%s تومان)\n\nلطفاً بدهی را تسویه کنید؛ می‌توانید همین‌جا کارت‌به‌کارت بپردازید و رسید را بفرستید.",
			line, faMoney(a.Balance), faGBWhole(a.MonthBytes), faMoney(a.MonthCharged))
		kb := &Keyboard{Rows: [][]Button{{{Text: "💳 پرداخت بدهی", Data: "R:acct", Style: "success"}}}}
		for _, c := range b.Store.TgRepOwners(ctx, a.ID) {
			b.send(ctx, c, text, kb)
		}
	}
}

// dayUnix is noon UTC of a Gregorian date (2006-01-02).
func dayUnix(day string) int64 {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return 0
	}
	return t.Add(12 * time.Hour).Unix()
}

// faGBWhole is bytes as whole GB (1024 MB).
func faGBWhole(n int64) string { return faMoney((n + 1<<29) >> 30) }
