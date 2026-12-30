package tgbot

import (
	"context"
	"fmt"
	"strings"
)

// A reseller's invitations, set from its own bot's home screen ("R:ref…"):
// on or off, the inviter's toman reward (a share of the purchase and/or a
// fixed sum, once or for every purchase, with a cap), the invited
// customer's discount on their first purchase and a volume bonus charged to
// the reseller's credit (repreferral.go).

func (b *Bot) refScreen(ctx context.Context, chat int64, rep string) {
	if !b.Store.RepReferralAllowed(ctx, rep) {
		b.send(ctx, chat, "دعوت دوستان برای این پنل فعال نیست.", repBackKB)
		return
	}
	p := b.Store.RepReferralPolicy(ctx, rep)
	state, toggle := "🔴 خاموش", repBtn("🟢 روشن کردن", "ref:on")
	if p.Enabled {
		state, toggle = "🟢 روشن", repBtn("🔴 خاموش کردن", "ref:off")
	}
	first := "همهٔ خریدهای دوست"
	if p.FirstOnly {
		first = "فقط اولین خرید دوست"
	}
	opt := func(v int64, unit string) string {
		if v <= 0 {
			return "ندارد"
		}
		return faInt(v) + unit
	}
	money := func(v int64) string {
		if v <= 0 {
			return "ندارد"
		}
		return faMoney(v) + " تومان"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "👥 <b>دعوت دوستان</b>\n%s\nوضعیت: <b>%s</b>\n\n", line, state)
	sb.WriteString("🎁 <b>پاداش دعوت‌کننده</b> (به کیف پول تومانی او در همین ربات)\n")
	fmt.Fprintf(&sb, "• درصد از مبلغ خرید دوست: <b>%s</b>\n", opt(p.Percent, "٪"))
	fmt.Fprintf(&sb, "• مبلغ ثابت برای هر خرید: <b>%s</b>\n", money(p.Fixed))
	fmt.Fprintf(&sb, "• سقف پاداش هر خرید: <b>%s</b>\n", money(p.MaxReward))
	fmt.Fprintf(&sb, "• برای: <b>%s</b>\n", first)
	fmt.Fprintf(&sb, "• گیگ هدیه روی سرویس او (با اولین خرید هر دوست): <b>%s</b>\n\n", opt(p.BonusGB, " گیگ"))
	fmt.Fprintf(&sb, "🎉 <b>تخفیف دوست دعوت‌شده</b> روی اولین خرید: <b>%s</b>\n\n", opt(p.InviteePercent, "٪"))
	sb.WriteString("هزینهٔ پاداش و تخفیف با شماست: گیگ هدیه مثل هر حجم دیگری از اعتبارتان کم می‌شود.")
	if st, err := b.Store.RepReferralStats(ctx, rep, 3); err == nil && st.Invited > 0 {
		fmt.Fprintf(&sb, "\n\n📊 <b>تا امروز</b>\nبا لینک آمده‌اند: <b>%s نفر</b>\nخرید کرده‌اند: <b>%s نفر</b>\nفروش از دعوت‌ها: <b>%s تومان</b>\nپاداش داده‌شده: <b>%s تومان</b>",
			faInt(int64(st.Invited)), faInt(int64(st.Bought)), faMoney(st.Sales), faMoney(st.Toman))
		if st.Bytes > 0 {
			fmt.Fprintf(&sb, " + <b>%s گیگ</b>", faGB(st.Bytes))
		}
		if st.Discounts > 0 {
			fmt.Fprintf(&sb, "\nتخفیف داده‌شده: <b>%s تومان</b>", faMoney(st.Discounts))
		}
	}
	firstBtn := repBtn("🔁 پاداش فقط برای اولین خرید", "ref:first")
	if p.FirstOnly {
		firstBtn = repBtn("🔁 پاداش برای همهٔ خریدها", "ref:first")
	}
	rows := [][]Button{
		{toggle},
		{repBtn("٪ درصد پاداش", "ref:pct"), repBtn("💵 مبلغ ثابت", "ref:fix")},
		{repBtn("⛔️ سقف پاداش", "ref:max"), repBtn("🎉 تخفیف دوست", "ref:inv")},
	}
	if !b.Store.IsSubSeller(ctx, rep) {
		rows = append(rows, []Button{repBtn("📦 گیگ هدیه", "ref:gb"), firstBtn})
	} else {
		rows = append(rows, []Button{firstBtn})
	}
	rows = append(rows, []Button{repBtn("🏠 داشبورد", "home")})
	b.send(ctx, chat, sb.String(), &Keyboard{Rows: rows})
}

var refPrompts = map[string]string{
	"pct": "درصدی از مبلغ خرید دوست که به کیف پول دعوت‌کننده می‌رود را بفرستید (۰ تا ۱۰۰؛ ۰ یعنی ندارد).",
	"fix": "مبلغ ثابت پاداش برای هر خرید را به تومان بفرستید (۰ یعنی ندارد).",
	"max": "سقف پاداش هر خرید را به تومان بفرستید (۰ یعنی بدون سقف).",
	"inv": "درصد تخفیف دوست دعوت‌شده روی اولین خریدش را بفرستید (۰ تا ۹۰؛ ۰ یعنی ندارد).",
	"gb":  "گیگ هدیه‌ای که با اولین خرید هر دوست به سرویس دعوت‌کننده اضافه می‌شود را بفرستید (۰ یعنی ندارد). این حجم از اعتبار شما کم می‌شود.",
}

// refCallback handles R:ref[:on|off|first|pct|fix|max|inv|gb].
func (b *Bot) refCallback(ctx context.Context, chat int64, rep, act string) {
	switch act {
	case "on", "off", "first":
		p := b.Store.RepReferralPolicy(ctx, rep)
		switch act {
		case "first":
			p.FirstOnly = !p.FirstOnly
		default:
			p.Enabled = act == "on"
		}
		if err := b.Store.PutRepReferralPolicy(ctx, rep, p); err != nil {
			b.send(ctx, chat, "ذخیره نشد: "+refErr(err), &Keyboard{Rows: [][]Button{{repBtn("« برگشت", "ref")}}})
			return
		}
	case "pct", "fix", "max", "inv", "gb":
		b.setAwait(chat, "r:ref"+act+":"+rep)
		b.send(ctx, chat, refPrompts[act], &Keyboard{Rows: [][]Button{{repBtn("« برگشت", "ref")}}})
		return
	}
	b.refScreen(ctx, chat, rep)
}

// refInput takes a typed number for one of the rules. It reports whether
// what was one of its prompts.
func (b *Bot) refInput(ctx context.Context, chat int64, rep, what, text string) bool {
	rest, ok := strings.CutPrefix(what, "r:ref")
	if !ok {
		return false
	}
	act, who, ok := strings.Cut(rest, ":")
	if !ok || who != rep || refPrompts[act] == "" {
		return false
	}
	n, okNum := parseNum(text)
	if !okNum || n < 0 {
		b.setAwait(chat, what)
		b.send(ctx, chat, "فقط یک عدد بفرستید.", &Keyboard{Rows: [][]Button{{repBtn("« برگشت", "ref")}}})
		return true
	}
	p := b.Store.RepReferralPolicy(ctx, rep)
	switch act {
	case "pct":
		p.Percent = n
	case "fix":
		p.Fixed = n
	case "max":
		p.MaxReward = n
	case "inv":
		p.InviteePercent = n
	case "gb":
		p.BonusGB = n
	}
	if err := b.Store.PutRepReferralPolicy(ctx, rep, p); err != nil {
		b.setAwait(chat, what)
		b.send(ctx, chat, "ذخیره نشد: "+refErr(err)+"\nدوباره بفرستید:", &Keyboard{Rows: [][]Button{{repBtn("« برگشت", "ref")}}})
		return true
	}
	b.refScreen(ctx, chat, rep)
	return true
}

func refErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "0-100%"):
		return "درصد پاداش باید بین ۰ تا ۱۰۰ و مبلغ‌ها حداکثر ۱۰۰ میلیون تومان باشد."
	case strings.Contains(s, "0-90%"):
		return "تخفیف دوست بین ۰ تا ۹۰٪ و گیگ هدیه بین ۰ تا ۱۰۰۰ است."
	case strings.Contains(s, "sub-sellers"):
		return "زیرفروشنده‌ها گیگ هدیه ندارند."
	case strings.Contains(s, "not allowed"):
		return "دعوت دوستان برای این پنل فعال نیست."
	}
	return esc(s)
}
