package tgbot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// /darkpay: DarkPay for the owner in Telegram — the phone, today's numbers,
// the deposits that wait, and the open invoices with "paid" and "cancel".
// Callbacks are dpk:<what>[:<invoice>].

// darkpayStatus is the /darkpay card.
func (b *Bot) darkpayStatus(ctx context.Context, chat int64) {
	c := b.Store.DarkPayConfig(ctx)
	ph, paired := b.Store.DarkPayPhone(ctx)
	now := b.now().Unix()
	state := "⏸ خاموش: پرداخت‌ها با رسید و تأیید دستی"
	switch {
	case c.On && b.Store.DarkPayReady(ctx, ""):
		state = "🟢 فعال: پرداخت‌ها خودکار تأیید می‌شوند"
	case c.On && !paired:
		state = "⏳ روشن، ولی گوشی‌ای وصل نیست"
	case c.On:
		state = "📵 گوشی قطع است: تا برگردد پرداخت‌ها با رسید است"
	}
	rows := []string{state}
	if paired {
		on := "🔴 قطع"
		if ph.Online {
			on = "🟢 آنلاین"
		}
		rows = append(rows, fact("📱", "گوشی", esc(ph.Model)+" · "+on+" · "+agoFa(now-ph.Seen)))
		if ph.Battery >= 0 {
			bat := faInt(int64(ph.Battery)) + "٪"
			switch {
			case ph.Charging:
				bat += " ⚡️ در شارژ"
			case ph.Battery <= 20:
				bat = "<b>" + bat + " کم است؛ به شارژ بزنید</b>"
			default:
				bat += " بدون شارژر"
			}
			rows = append(rows, fact("🔋", "باتری", bat))
		}
		if v := hubcore.DarkPayAppVersion(); v != "" && ph.App != "" && ph.App != v {
			rows = append(rows, fact("⬆️", "اپ", esc(ph.App)+" → نسخهٔ "+v+" آماده است (پنل ← DarkPay)"))
		}
		for _, w := range ph.Warnings {
			rows = append(rows, "⚠️ "+esc(w))
		}
	}
	t := b.Store.DarkPayTodayStats(ctx)
	rows = append(rows, "", fact("📊", "امروز", faInt(t.Count)+" پرداخت · <b>"+faMoney(t.Toman)+" تومان</b>"))
	if t.Count > 0 {
		auto := fmt.Sprintf("خودکار %s · دستی %s", faInt(t.Auto), faInt(t.Manual))
		if t.AvgSecs > 0 {
			auto += " · میانگین " + faInt(int64(t.AvgSecs+0.5)) + " ثانیه"
		}
		rows = append(rows, fact("⚡️", "تأیید", auto))
	}
	var wc, wt int64
	for _, d := range b.Store.DarkPayWeek(ctx) {
		wc, wt = wc+d.Count, wt+d.Toman
	}
	rows = append(rows, fact("📅", "۷ روز", faInt(wc)+" پرداخت · "+faMoney(wt)+" تومان"))
	open := b.darkpayOpen(ctx)
	rows = append(rows, fact("🧾", "فاکتور باز", faInt(int64(len(open)))))
	if t.Waiting > 0 {
		rows = append(rows, fact("⚠️", "منتظر شما", "<b>"+faInt(t.Waiting)+" واریز</b>"))
	}
	kb := &Keyboard{}
	if t.Waiting > 0 {
		kb.Rows = append(kb.Rows, row(cbBtn("⚠️ واریزهای منتظر شما ("+faInt(t.Waiting)+")", "dpk:wait")))
	}
	if len(open) > 0 {
		kb.Rows = append(kb.Rows, row(cbBtn("🧾 فاکتورهای باز ("+faInt(int64(len(open)))+")", "dpk:open")))
	}
	kb.Rows = append(kb.Rows, row(cbBtn("🔄 تازه کن", "dpk:show")))
	b.send(ctx, chat, notice("⚡️ DarkPay", rows...), kb)
}

// darkpayOpen are the invoices still waiting for a payment, newest first.
func (b *Bot) darkpayOpen(ctx context.Context) []hubcore.DarkPayInvoice {
	all, _ := b.Store.DarkPayRecent(ctx, 200)
	var out []hubcore.DarkPayInvoice
	for _, i := range all {
		if i.State == "open" || i.State == "expired" {
			out = append(out, i)
		}
	}
	return out
}

// darkpayInvoiceCard is one open invoice with what the owner can do.
func (b *Bot) darkpayInvoiceCard(ctx context.Context, i hubcore.DarkPayInvoice) (string, *Keyboard) {
	now := b.now().Unix()
	left := "⏳ " + minsFa(i.Expires-now) + " مانده"
	if i.State == "expired" {
		until := time.Unix(i.Expires+86400, 0)
		day := ""
		if until.In(tehran).YearDay() != b.now().In(tehran).YearDay() {
			day = " فردا"
		}
		left = "⌛️ مهلت گذشته؛ واریز دقیق تا ساعت " + clockFa(until) + day + " هم پذیرفته می‌شود"
	}
	price := ""
	if i.Price != i.Amount {
		price = " (قیمت " + faMoney(i.Price) + ")"
	}
	text := notice("🧾 فاکتور #"+faInt(i.ID),
		fact("👤", "مشتری", person(b.Store.TgName(ctx, i.Chat), "", i.Chat)),
		fact("📦", "برای", esc(i.Title)),
		fact("💳", "مبلغ دقیق", "<b>"+faMoney(i.Amount)+" تومان</b>"+price),
		left)
	id := strconv.FormatInt(i.ID, 10)
	return text, &Keyboard{Rows: [][]Button{row(cbBtn("✅ پرداخت شد", "dpk:paid:"+id), cbBtn("❌ لغو", "dpk:cancel:"+id))}}
}

// darkpayCmd answers the /darkpay buttons.
func (b *Bot) darkpayCmd(ctx context.Context, chat int64, rest string) {
	if b.Seller != "" || !b.Owners[chat] {
		return
	}
	what, idText, _ := strings.Cut(rest, ":")
	id, _ := strconv.ParseInt(idText, 10, 64)
	switch what {
	case "show":
		b.darkpayStatus(ctx, chat)
	case "wait":
		list, _ := b.Store.DarkPayMessages(ctx, "attention", 10)
		if len(list) == 0 {
			b.send(ctx, chat, "✅ واریزی منتظر شما نیست.", nil)
		}
		for _, m := range list {
			text, kb := b.darkpayNoticeMsg(ctx, m)
			b.send(ctx, chat, text, kb)
		}
	case "open":
		open := b.darkpayOpen(ctx)
		if len(open) == 0 {
			b.send(ctx, chat, "فاکتور بازی نیست.", nil)
		}
		if len(open) > 10 {
			b.send(ctx, chat, fmt.Sprintf("%s فاکتور باز است؛ ۱۰ تای تازه‌تر:", faInt(int64(len(open)))), nil)
			open = open[:10]
		}
		for _, i := range open {
			text, kb := b.darkpayInvoiceCard(ctx, i)
			b.send(ctx, chat, text, kb)
		}
		if len(open) > 0 {
			b.send(ctx, chat, "<i>«پرداخت شد» برای وقتی است که واریز را خودتان در اپ بانک دیدید ولی خودکار جور نشد؛ «لغو» فاکتور و سفارش مشتری را می‌بندد.</i>", nil)
		}
	case "paid", "cancel":
		i, err := b.Store.DarkPayInvoiceByID(ctx, id)
		if err != nil || (i.State != "open" && i.State != "expired") {
			b.send(ctx, chat, "این فاکتور دیگر باز نیست.", nil)
			return
		}
		who := person(b.Store.TgName(ctx, i.Chat), "", i.Chat)
		q := fmt.Sprintf("مطمئنید <b>%s تومان</b> برای فاکتور #%s (%s · %s) به کارت رسیده؟ همین الان تحویل می‌شود.", faMoney(i.Amount), faInt(i.ID), who, esc(i.Title))
		yes := "✅ بله، رسیده؛ تحویل بده"
		if what == "cancel" {
			q = fmt.Sprintf("فاکتور #%s (%s · %s) لغو شود؟ سفارش یا شارژ مشتری هم لغو می‌شود و دیگر واریزی به آن وصل نمی‌شود.", faInt(i.ID), who, esc(i.Title))
			yes = "❌ بله، لغو کن"
		}
		b.send(ctx, chat, q, &Keyboard{Rows: [][]Button{row(cbBtn(yes, "dpk:"+what+"ok:"+idText), cbBtn("↩️ نه", "dpk:no"))}})
	case "paidok":
		i, err := b.Store.DarkPayMarkPaid(ctx, id)
		if err != nil {
			b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), nil)
			return
		}
		b.send(ctx, chat, fmt.Sprintf("✅ فاکتور #%s پرداخت‌شده ثبت شد؛ همین الان تحویل می‌شود.", faInt(i.ID)), nil)
		b.darkpayRun(ctx)
	case "cancelok":
		i, err := b.Store.DarkPayCancel(ctx, id, hubcore.Principal{User: "tg:" + strconv.FormatInt(chat, 10), Role: "owner"})
		if err != nil {
			b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), nil)
			return
		}
		b.send(ctx, chat, fmt.Sprintf("❌ فاکتور #%s لغو شد.", faInt(i.ID)), nil)
		b.announceOrders(ctx)
	case "no":
		b.send(ctx, chat, "باشد، کاری انجام نشد.", nil)
	}
}

// agoFa is "how long ago" for a few seconds to hours.
func agoFa(secs int64) string {
	switch {
	case secs < 60:
		return "همین حالا"
	case secs < 3600:
		return faInt(secs/60) + " دقیقه پیش"
	case secs < 86400:
		return faInt(secs/3600) + " ساعت پیش"
	}
	return faInt(secs/86400) + " روز پیش"
}

// minsFa is a time left in minutes.
func minsFa(secs int64) string {
	if secs < 60 {
		return "کمتر از یک دقیقه"
	}
	return faInt(secs/60) + " دقیقه"
}
