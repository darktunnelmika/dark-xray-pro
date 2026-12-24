package tgbot

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// Customer notifications, sent to every chat linked to a client: first
// connection, volume almost used (90%) or used up, term ending within a day
// or ended. Each fires once per "version" of the plan (its volume and expiry),
// so a renewal re-arms them without repeating old ones.

func (b *Bot) notifyClients(ctx context.Context) {
	b.mu.Lock()
	due := b.now().Sub(b.lastNotify) >= 2*time.Minute
	if due {
		b.lastNotify = b.now()
	}
	b.mu.Unlock()
	if !due {
		return
	}
	links, err := b.Store.TgLinkedChats(ctx)
	if err != nil || len(links) == 0 {
		return
	}
	// Only clients somebody is linked to (a reseller's bot: only its own),
	// not the whole list every two minutes in every bot.
	all, err := b.Store.ClientsLinked(ctx, b.Seller)
	if err != nil {
		return
	}
	now := b.now().Unix()
	// Thresholds set in the panel (Settings → customer notices).
	pct, days := 90, 1
	if v, err := strconv.Atoi(b.Store.Setting(ctx, "notify_percent")); err == nil && v >= 50 && v <= 99 {
		pct = v
	}
	if v, err := strconv.Atoi(b.Store.Setting(ctx, "notify_days")); err == nil && v >= 1 && v <= 14 {
		days = v
	}
	for _, c := range all {
		chats := links[c.Email]
		if len(chats) == 0 || !b.handles(c.RepID) {
			continue // a reseller with its own bot tells its customers there
		}
		version := strconv.FormatInt(c.VolumeBytes, 10) + "/" + strconv.FormatInt(c.EffectiveUntil, 10) + "/" + strconv.FormatInt(c.DurationSeconds, 10)
		used := c.Usage.Up + c.Usage.Down
		var events [][2]string
		if c.Usage.FirstSeen > 0 {
			events = append(events, [2]string{"first", notice("🎉 سرویس شما وصل شد و فعال است", fact("📦", "سرویس", "<code>%s</code>"), tip("استفادهٔ خوبی داشته باشید!"))})
		}
		if c.VolumeBytes > 0 {
			switch {
			case used >= c.VolumeBytes:
				events = append(events, [2]string{"vol100", notice("⛔️ حجم سرویس تمام شد", fact("📦", "سرویس", "<code>%s</code>"), tip("برای ادامه، همین حالا تمدید کنید؛ لینک اشتراک عوض نمی‌شود."))})
			case used*100 >= c.VolumeBytes*int64(pct):
				events = append(events, [2]string{"vol90", notice("⚠️ بیش از "+faNum(strconv.Itoa(pct))+"٪ حجم سرویس مصرف شده", fact("📦", "سرویس", "<code>%s</code>"), tip("قبل از تمام شدن حجم، تمدید کنید تا اتصالتان قطع نشود."))})
			}
		}
		if c.EffectiveUntil > 0 {
			switch {
			case c.EffectiveUntil <= now:
				events = append(events, [2]string{"exp", notice("⛔️ مدت سرویس تمام شد", fact("📦", "سرویس", "<code>%s</code>"), tip("برای ادامه، همین حالا تمدید کنید؛ لینک اشتراک عوض نمی‌شود."))})
			case c.EffectiveUntil-now <= int64(days)*86400:
				left := "یک روز"
				if days > 1 {
					left = faNum(strconv.Itoa(days)) + " روز"
				}
				events = append(events, [2]string{"exp1", notice("⏰ کمتر از "+left+" از سرویس باقی مانده", fact("📦", "سرویس", "<code>%s</code>"), tip("با تمدید زودتر، روزهای باقی‌مانده هم حفظ می‌شود."))})
			}
		}
		for _, e := range events {
			key := "tgn:" + c.Email + ":" + e[0]
			mark := version
			if e[0] == "first" {
				mark = "1" // first connection is announced once per client
			}
			if b.Store.Setting(ctx, key) == mark {
				continue
			}
			_ = b.Store.SetSetting(ctx, key, mark)
			if e[0] == "first" && now-c.Usage.FirstSeen > 3600 {
				continue // old news (bot started later): record only
			}
			for _, chat := range chats {
				kb := &Keyboard{Rows: [][]Button{{{Text: "📊 سرویس‌های من", Data: "mine"}}}}
				if e[0] != "first" {
					kb = &Keyboard{Rows: [][]Button{row(cbBtn("🔄 تمدید", "rnw:"+c.Email), cbBtn("📊 سرویس‌های من", "mine"))}}
				}
				b.send(ctx, chat, fmt.Sprintf(e[1], esc(c.Email)), kb)
			}
		}
	}
}
