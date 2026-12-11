package tgbot

import (
	"context"
	"fmt"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Managed bots (hubcore/managedbot.go): a reseller makes its own bot with
// one tap on a t.me/newbot link; Telegram tells the panel's main bot, which
// fetches the token and connects it like a pasted one.

// managedBotAPI is what the manager (the panel's main bot) can do for the
// bots it manages.
type managedBotAPI interface {
	ManagedBotToken(ctx context.Context, botID int64) (string, error)
	ReplaceManagedBotToken(ctx context.Context, botID int64) (string, error)
}

// hubAPI talks to Telegram as the panel's main bot, also from inside a
// reseller's bot (nil in tests or with no main bot).
func (b *Bot) hubAPI() *HTTPAPI {
	cur, ok := b.API.(*HTTPAPI)
	if !ok {
		return nil
	}
	if b.Seller == "" {
		return cur
	}
	tok := hubcore.TelegramToken()
	if tok == "" {
		return nil
	}
	return &HTTPAPI{Token: tok, Base: cur.Base, Client: cur.Client}
}

func (b *Bot) manager() managedBotAPI {
	if b.Manager != nil {
		return b.Manager
	}
	if h := b.hubAPI(); h != nil {
		return h
	}
	return nil
}

// readCanManage stores whether the main bot's @BotFather switch for
// creating bots is on (getMe's can_manage_bots).
func (b *Bot) readCanManage(ctx context.Context) {
	h := b.hubAPI()
	if h == nil {
		return
	}
	b.mu.Lock()
	b.canCheck = time.Now()
	b.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if u, err := h.MeFull(cctx); err == nil {
		v := "0"
		if u.CanManageBots {
			v = "1"
		}
		_ = b.Store.SetSetting(ctx, "tg_can_manage", v)
	}
}

// newBotLink is rep's one-tap link; while the switch reads off it is read
// again now and then (the owner may have just turned it on).
func (b *Bot) newBotLink(ctx context.Context, rep string) string {
	if !b.oneTapFor(ctx, rep) {
		return ""
	}
	if b.Store.Setting(ctx, "tg_can_manage") != "1" {
		b.mu.Lock()
		stale := time.Since(b.canCheck) > 5*time.Minute
		b.mu.Unlock()
		if stale {
			b.readCanManage(ctx)
		}
	}
	return b.Store.NewBotLink(ctx, rep)
}

// oneTapFor reports whether rep may make its bot with one tap: only in the
// panel's main bot, and only the hub's own panels (not panels a special
// reseller sold, nor sub-sellers).
func (b *Bot) oneTapFor(ctx context.Context, rep string) bool {
	return b.Seller == "" && b.Store.SellerOfPanel(ctx, rep) == ""
}

// onManagedBot: a user made a bot managed by this (main) bot, or its token
// or owner changed.
func (b *Bot) onManagedBot(ctx context.Context, mb *ManagedBotUpdated) {
	chat, id := mb.User.ID, mb.Bot.ID
	if chat == 0 || id == 0 {
		return
	}
	b.logf("tgbot: managed bot @%s (%d) for chat %d", mb.Bot.Username, id, chat)
	// A bot a reseller already runs: its token changed, follow it quietly.
	if owner := b.Store.RepOfBotID(ctx, id); owner != "" {
		b.refreshManagedToken(ctx, owner, id, mb.Bot.Username)
		return
	}
	rep, role := b.repOf(ctx, chat)
	if rep == "" || role != "owner" {
		b.send(ctx, chat, "🤖 ربات ساخته شد، ولی وصل کردن ربات با این روش فقط برای نماینده‌های فروش است.\n"+
			"اگر نماینده هستید، از دکمهٔ «ربات من» در پنل نمایندگی اقدام کنید؛ وگرنه ربات را می‌توانید از @BotFather پاک کنید.", nil)
		return
	}
	if !b.oneTapFor(ctx, rep) {
		b.send(ctx, chat, "🤖 ربات ساخته شد، ولی این روش فقط برای پنل‌های اصلی هاب است.\n"+
			"توکن ربات را از @BotFather بگیرید و از «🤖 ربات من» با «🔑 ثبت توکن ربات» وصلش کنید.", nil)
		return
	}
	if !b.Store.RepBotOf(ctx, rep).HasToken {
		b.connectManagedBot(ctx, chat, rep, id, mb.Bot.Username)
		return
	}
	_ = b.Store.SetRepPendingBot(ctx, rep, hubcore.PendingBot{ID: id, Username: mb.Bot.Username})
	cur := b.Store.RepBotOf(ctx, rep).Username
	old := "ربات فعلی"
	if cur != "" {
		old = "@" + esc(cur)
	}
	b.send(ctx, chat, notice("🤖 ربات تازه ساخته شد",
		fact("🆕", "ربات تازه", "@"+esc(mb.Bot.Username)),
		fact("📌", "ربات فعلی", old),
	)+"\n\nربات تازه جای ربات فعلی بنشیند؟ مشتری‌ها، سفارش‌ها، کیف پول‌ها و تنظیمات همه می‌مانند.",
		&Keyboard{Rows: [][]Button{{repBtn("✅ بله، جایگزین کن", "mbok")}, {repBtn("« نه، همان قبلی بماند", "mbno")}}})
}

// connectManagedBot fetches a managed bot's token and makes it rep's bot.
func (b *Bot) connectManagedBot(ctx context.Context, chat int64, rep string, id int64, username string) {
	again := &Keyboard{Rows: [][]Button{{repBtn("🤖 ربات من", "bot")}}}
	mgr := b.manager()
	if mgr == nil {
		b.send(ctx, chat, "❌ ربات اصلی پنل در دسترس نیست؛ کمی بعد دوباره امتحان کنید.", again)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	tok, err := mgr.ManagedBotToken(cctx, id)
	cancel()
	if err != nil || tok == "" {
		b.logf("tgbot: managed bot %d token: %v", id, err)
		b.send(ctx, chat, "❌ گرفتن توکن ربات از تلگرام ممکن نشد؛ چند دقیقهٔ دیگر از «ربات من» دوباره امتحان کنید یا توکن را دستی ثبت کنید.", again)
		return
	}
	if err := b.Store.PutRepBot(ctx, rep, hubcore.RepBot{Token: tok, Enabled: true}); err != nil {
		b.send(ctx, chat, "❌ ثبت نشد: "+esc(faErr(err)), again)
		return
	}
	_ = b.Store.SetRepManagedBot(ctx, rep, id)
	_ = b.Store.SetRepPendingBot(ctx, rep, hubcore.PendingBot{})
	kb := &Keyboard{}
	if username != "" {
		kb.Rows = append(kb.Rows, []Button{{Text: "🚀 باز کردن ربات", URL: "https://t.me/" + username}})
	}
	kb.Rows = append(kb.Rows, []Button{repBtn("🤖 ربات من", "bot"), repBtn("🏠 داشبورد", "home")})
	who := "ربات شما"
	if username != "" {
		who = "ربات @" + esc(username)
	}
	b.send(ctx, chat, "✅ <b>"+who+" ساخته و وصل شد!</b>\n"+
		"تا یک دقیقهٔ دیگر روشن می‌شود؛ بعد در خود ربات /start بزنید.\n\n"+
		"مشتری‌ها از این ربات به اسم و برند شما خرید و تمدید می‌کنند.", kb)
}

// refreshManagedToken follows a managed bot's new token (revoked in
// @BotFather, or replaced from here).
func (b *Bot) refreshManagedToken(ctx context.Context, rep string, id int64, username string) {
	mgr := b.manager()
	if mgr == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	tok, err := mgr.ManagedBotToken(cctx, id)
	cancel()
	if err != nil || tok == "" {
		b.logf("tgbot: managed bot %d token: %v", id, err)
		return
	}
	_ = b.Store.SetRepManagedBot(ctx, rep, id)
	if tok == b.Store.RepBotToken(ctx, rep) {
		return // the change came from here: already stored
	}
	cur := b.Store.RepBotOf(ctx, rep)
	if err := b.Store.PutRepBot(ctx, rep, hubcore.RepBot{Token: tok, Enabled: cur.Enabled}); err != nil {
		b.logf("tgbot: managed bot %d for %s: %v", id, rep, err)
		return
	}
	who := "ربات شما"
	if username != "" {
		who = "ربات @" + esc(username)
	}
	for _, c := range b.Store.TgRepOwners(ctx, rep) {
		b.send(ctx, c, "🔑 توکن "+who+" در تلگرام عوض شد؛ پنل خودش توکن تازه را گرفت و ربات بدون قطعی ادامه می‌دهد.", nil)
	}
}

// managedCallback handles R:mbok, R:mbno (a new managed bot while one is
// already connected) and R:botrot (a fresh token for a managed bot).
func (b *Bot) managedCallback(ctx context.Context, chat int64, rep, verb string) {
	back := &Keyboard{Rows: [][]Button{{repBtn("🤖 ربات من", "bot")}}}
	switch verb {
	case "mbok":
		p := b.Store.RepPendingBot(ctx, rep)
		if p.ID == 0 {
			b.send(ctx, chat, "ربات تازه‌ای در انتظار نیست.", back)
			return
		}
		b.connectManagedBot(ctx, chat, rep, p.ID, p.Username)
	case "mbno":
		p := b.Store.RepPendingBot(ctx, rep)
		_ = b.Store.SetRepPendingBot(ctx, rep, hubcore.PendingBot{})
		extra := ""
		if p.Username != "" {
			extra = fmt.Sprintf("\nاگر @%s را لازم ندارید، از @BotFather پاکش کنید.", esc(p.Username))
		}
		b.send(ctx, chat, "👍 ربات فعلی سر جایش ماند."+extra, back)
	case "botrot":
		if !b.Store.RepManagedBot(ctx, rep) {
			b.send(ctx, chat, "این ربات با روش سریع ساخته نشده؛ توکن تازه را از @BotFather بگیرید و با «🔑 تعویض توکن» ثبت کنید.", back)
			return
		}
		mgr := b.manager()
		if mgr == nil {
			b.send(ctx, chat, "❌ ربات اصلی پنل در دسترس نیست؛ کمی بعد دوباره امتحان کنید.", back)
			return
		}
		id := b.Store.RepBotID(ctx, rep)
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		tok, err := mgr.ReplaceManagedBotToken(cctx, id)
		cancel()
		if err != nil || tok == "" {
			b.logf("tgbot: managed bot %d replace token: %v", id, err)
			b.send(ctx, chat, "❌ تلگرام توکن تازه نداد؛ کمی بعد دوباره امتحان کنید.", back)
			return
		}
		cur := b.Store.RepBotOf(ctx, rep)
		if err := b.Store.PutRepBot(ctx, rep, hubcore.RepBot{Token: tok, Enabled: cur.Enabled}); err != nil {
			b.send(ctx, chat, "❌ ثبت نشد: "+esc(faErr(err)), back)
			return
		}
		msg := "✅ توکن ربات عوض شد. توکن قبلی دیگر کار نمی‌کند و ربات تا یک دقیقهٔ دیگر با توکن تازه برمی‌گردد."
		if b.Seller != "" {
			// this bot's own token just died: answer from the main bot
			if h := b.hubAPI(); h != nil {
				_, _ = h.Send(ctx, chat, msg, nil, 0)
			}
			return
		}
		b.send(ctx, chat, msg, back)
	}
}
