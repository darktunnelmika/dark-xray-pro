package tgbot

import (
	"context"
	"fmt"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// repAlerts sends resellers their low-credit warning and daily summary
// (through their own bot when it runs, otherwise through the main bot) and
// tells the owners when a reseller runs low.
func (b *Bot) repAlerts(ctx context.Context) {
	// Once a minute is plenty for credit warnings; every tick of every bot
	// read all resellers twice per reseller.
	b.mu.Lock()
	due := b.now().Sub(b.lastRepAlerts) >= time.Minute
	if due {
		b.lastRepAlerts = b.now()
	}
	b.mu.Unlock()
	if !due {
		return
	}
	if b.Seller != "" {
		b.repAlertsFor(ctx, b.Seller)
		return
	}
	reps, err := b.Store.Reps(ctx)
	if err != nil {
		return
	}
	for _, r := range reps {
		if r.Enabled && !hubcore.RepBotRunning(r.ID) {
			b.repAlertsFor(ctx, r.ID)
		}
	}
	if drops := b.Store.DueGrowthDrops(ctx); len(drops) > 0 {
		b.notify(ctx, "reps", growthDropText(drops), nil)
	}
	for _, l := range b.Store.DueLowCredit(ctx, "owner", "") {
		b.notify(ctx, "reps", notice("⚠️ اعتبار نماینده کم شده", fact("💼", "نماینده", "<b>"+esc(firstNonEmpty(l.Name, l.RepID))+"</b>"),
			fact("📦", "مانده", "<b>"+sizeShort(l.Credit)+"</b>"), fact("🔔", "حد هشدار", sizeShort(l.Limit))), nil)
	}
}

func (b *Bot) repAlertsFor(ctx context.Context, rep string) {
	chats := b.Store.TgRepChats(ctx, rep)
	if len(chats) == 0 {
		return
	}
	warned := false
	usage := b.Store.RepUsageBilling(ctx, rep)
	for _, l := range b.Store.DueLowCredit(ctx, "rep", rep) {
		msg := notice("⚠️ اعتبار حجمی شما رو به اتمام است", fact("📦", "مانده", "<b>"+sizeShort(l.Credit)+"</b>"), tip("برای ادامهٔ فروش و تمدید، اعتبار را شارژ کنید."))
		if usage {
			msg = notice("⚠️ اعتبار مصرفی شما رو به اتمام است", fact("📦", "مانده", "<b>"+sizeShort(l.Credit)+"</b>"), tip("با تمام شدن آن، فروش بسته و کاربرهای شما قطع می‌شوند؛ اعتبار را شارژ کنید."))
		}
		msg += forecastText(b.Store.RepForecast(ctx, rep, l.Credit))
		b.repNotice(ctx, rep, chats, msg)
		warned = true
	}
	// Above the GB threshold but spending fast: warn by days left too.
	if o, ok := b.Store.DueRunningOut(ctx, rep); ok && !warned {
		pace := "فروش"
		if usage {
			pace = "مصرف"
		}
		msg := fmt.Sprintf("⏳ با سرعت %s فعلی، اعتبار شما (<b>%s</b>) فقط برای حدود <b>%s روز</b> دیگر کافی است.", pace, hubcore.GBText(o.Credit), faDays(o.Forecast.DaysLeft))
		msg += forecastText(o.Forecast)
		b.repNotice(ctx, rep, chats, msg)
	}
	if s, ok := b.Store.DueRepSummary(ctx, rep); ok {
		msg := fmt.Sprintf("📋 خلاصهٔ ۲۴ ساعت گذشته\n\n🛒 فروش: <b>%s</b> (%s مورد)\n♻️ برگشتی به اعتبار: <b>%s</b>\n💾 اعتبار فعلی: <b>%s</b>\n\n👥 کلاینت فعال: %s\n⏳ رو به اتمام: <b>%s</b>\n⛔ تمام‌شده: %s",
			hubcore.GBText(s.Sold), faInt(int64(s.Sales)), hubcore.GBText(s.Back), hubcore.GBText(s.Credit), faInt(int64(s.Active)), faInt(int64(s.Expiring)), faInt(int64(s.Ended)))
		if s.Usage {
			msg = fmt.Sprintf("📋 خلاصهٔ ۲۴ ساعت گذشته\n\n📶 مصرف ترافیک کاربرها: <b>%s</b>\n💾 اعتبار مصرفی فعلی: <b>%s</b>\n\n👥 کلاینت فعال: %s\n⏳ رو به اتمام: <b>%s</b>\n⛔ تمام‌شده: %s",
				hubcore.GBText(s.Used), hubcore.GBText(s.Credit), faInt(int64(s.Active)), faInt(int64(s.Expiring)), faInt(int64(s.Ended)))
		}
		msg += forecastText(b.Store.RepForecast(ctx, rep, s.Credit))
		b.repNotice(ctx, rep, chats, msg)
	}
}

// faDays is a day count for messages: "کمتر از یک" under one day.
func faDays(d float64) string {
	if d < 1 {
		return "کمتر از یک"
	}
	return faInt(int64(d))
}

// forecastText is the pace line (and the package that covers a month) for
// the reseller's messages; "" when it is not selling.
func forecastText(f hubcore.CreditForecast) string {
	if f.DaysLeft < 0 || f.DailyBytes <= 0 {
		return ""
	}
	what := "فروش"
	if f.Usage {
		what = "مصرف ترافیک"
	}
	t := fmt.Sprintf("\n\n📈 میانگین %s ۷ روز اخیر: <b>%s</b> در روز؛ اعتبار فعلی حدود <b>%s روز</b> کافی است.", what, hubcore.GBText(f.DailyBytes), faDays(f.DaysLeft))
	if f.Package != nil {
		name := f.Package.Name
		if name == "" {
			name = hubcore.GBText(f.Package.GB << 30)
		}
		t += fmt.Sprintf("\n💡 بستهٔ پیشنهادی برای حدود یک ماه: <b>%s</b> (%s)", esc(name), hubcore.GBText(f.Package.GB<<30))
		if f.Package.Price > 0 {
			t += fmt.Sprintf(" — %s تومان", faMoney(f.Package.Price))
		}
	}
	return t
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// repNotice: in the reseller's own bot, its group topic when it has one;
// otherwise its chats.
func (b *Bot) repNotice(ctx context.Context, rep string, chats []int64, msg string) {
	if b.Seller == rep {
		b.notify(ctx, "reports", msg, nil)
		return
	}
	for _, c := range chats {
		b.send(ctx, c, msg, nil)
	}
}

// growthDropText tells the owner which resellers made far fewer new clients
// this week than the week before (hubcore.DueGrowthDrops).
func growthDropText(drops []hubcore.GrowthDrop) string {
	t := "📉 <b>افت کاربر جدید نماینده‌ها</b>\n<i>۷ روز اخیر در برابر ۷ روز قبلش</i>\n"
	for _, d := range drops {
		pct := 100 - d.Last7*100/d.Prev7
		t += fmt.Sprintf("\n• <b>%s</b>: %s کاربر جدید (هفتهٔ قبل %s؛ <b>%s٪ کمتر</b>)", esc(firstNonEmpty(d.Name, d.Rep)), faInt(int64(d.Last7)), faInt(int64(d.Prev7)), faInt(int64(pct)))
	}
	return t + "\n\nجزئیات در پنل: نماینده‌ها ← آمار ← رشد کاربر."
}
