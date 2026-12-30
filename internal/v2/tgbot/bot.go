package tgbot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Bot serves customers and owners. Customers browse the owner's published
// products, order, receive their subscription after delivery, check usage
// and open support tickets. Owners get new-order cards with Deliver/Cancel,
// node up/down alerts, a daily report, /status, /client, /broadcast and
// answer tickets by replying to the forwarded message.
type Bot struct {
	Store   *hubcore.Store
	API     API
	Owners  map[int64]bool
	SubBase string // public base URL for /sub/<token>
	// Seller is "" for the panel's main bot; a reseller's own bot sells only
	// that reseller's catalog, to its card and toman wallet, and shows only
	// that reseller's clients. It has no owner menu (Owners is empty).
	Seller string
	Logf   func(string, ...any)
	Now    func() time.Time

	mu            sync.Mutex
	awaiting      map[int64]string           // chat -> expected input: "support" | "link" | owner prompts
	rdraft        map[int64]*repDraft        // reseller chat -> client being created or renewed
	mk            map[int64]*mkDraft         // special reseller chat -> panel being made or charged (repmake.go)
	refs          map[string]string          // short reference -> client name (reseller buttons)
	pdraft        map[int64]*hubcore.Product // chat -> product being made with buttons
	draft         map[int64]*bcDraft         // owner chat -> broadcast being prepared
	bcStop        bool
	joined        map[int64]time.Time // chats confirmed in the required channels, until when
	want          map[int64]string    // what a chat was after when the channel gate stopped it
	lastNotify    time.Time
	lastRepAlerts time.Time
	lastRcptNudge time.Time
	nodeState     map[string]bool
	tunState      map[string]bool  // node|tunnel -> up (alerts on change)
	poolLow       map[string]int64 // node|tunnel -> since when its pool is below half (0 = alert sent)
	lastDaily     string
	schedBusy     bool
	menuURL       string // Mini App address the menu button points at
	menuSet       bool
	// lastDebtCheck is when credit resellers' debts were last checked for
	// reminders (repdebt.go).
	lastDebtCheck time.Time
	// SyncSchedule sends scheduled broadcasts inside Tick (tests).
	SyncSchedule bool
	// Manager replaces the main bot's managed-bot calls (tests).
	Manager  managedBotAPI
	canCheck time.Time // when the main bot's manager switch was last read

	annMu     sync.Mutex           // one announceOrders at a time
	dpMu      sync.Mutex           // one DarkPay run at a time (darkpay.go)
	dpAgain   atomic.Bool          // a DarkPay wake-up came during a run
	dpStarted bool                 // interrupted DarkPay deliveries were reported
	dpHow     string               // how the DarkPay payment being delivered was confirmed (logs)
	rcptSeen  map[string]time.Time // receipt already sent to the admins, until when

	// topicMu guards adding a missing topic to a group set up before that
	// topic existed; topicTry is when each was last tried (forum.go).
	topicMu  sync.Mutex
	topicTry map[string]time.Time
}

// receiptOnce tells whether admins should see this receipt: a customer often
// sends the same payment as an album or twice in a row, and each photo used
// to reach the admins again. Within 10 minutes only the first one does.
func (b *Bot) receiptOnce(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if b.rcptSeen == nil {
		b.rcptSeen = map[string]time.Time{}
	}
	for k, until := range b.rcptSeen {
		if now.After(until) {
			delete(b.rcptSeen, k)
		}
	}
	if until, ok := b.rcptSeen[key]; ok && now.Before(until) {
		return false
	}
	b.rcptSeen[key] = now.Add(10 * time.Minute)
	return true
}

func (b *Bot) logf(f string, a ...any) {
	if b.Logf != nil {
		b.Logf(f, a...)
		return
	}
	log.Printf(f, a...)
}

func (b *Bot) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func esc(s string) string { return html.EscapeString(s) }

func gb(n int64) string {
	if n < 0 {
		return "نامحدود"
	}
	g := float64(n) / (1 << 30)
	if g == float64(int64(g)) {
		return faInt(int64(g)) + " گیگ"
	}
	return strings.ReplaceAll(faNum(strings.TrimRight(strings.TrimRight(strconv.FormatFloat(g, 'f', 2, 64), "0"), ".")), ".", "٫") + " گیگ"
}

// money is an amount for people: Persian digits, grouped.
func money(n int64) string { return faMoney(n) }

func groupLatin(n int64) string {
	s := strconv.FormatInt(n, 10)
	var out []byte
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return string(out)
}

func (b *Bot) init() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.awaiting == nil {
		b.awaiting = map[int64]string{}
		// Each shop's bot tells its own inviters (a reseller's bot those
		// of its shop, the main bot the owner's).
		hubcore.SetReferralNotices(b.Seller, func(referrer, stars, toman int64) {
			what := fmt.Sprintf("%d⭐", stars)
			if toman > 0 {
				what = faMoney(toman) + " تومان"
			}
			b.send(context.Background(), referrer, "🎉 یکی از دوستانی که دعوت کردید خرید کرد: "+what+" به کیف پول شما اضافه شد.", nil)
		}, func(chat, bytes int64, email string) {
			if email == "" {
				b.send(context.Background(), chat, "🎁 یکی از دوستانی که دعوت کردید خرید کرد: <b>"+faGB(bytes)+" گیگ</b> هدیه برای شما کنار گذاشته شد و روی خرید یا تمدید بعدی‌تان اضافه می‌شود.", nil)
				return
			}
			b.send(context.Background(), chat, "🎁 <b>"+faGB(bytes)+" گیگ</b> هدیهٔ دعوت به سرویس <code>"+esc(email)+"</code> اضافه شد.", nil)
		})
	}
}

// Run long-polls until ctx ends, and runs the background announcers.
func (b *Bot) Run(ctx context.Context) {
	b.start(ctx)
	// getUpdates refuses to work while a webhook is set (a bot that ran on
	// one before): back to polling.
	if d, ok := b.API.(interface{ DeleteWebhook(context.Context) error }); ok {
		_ = d.DeleteWebhook(ctx)
	}
	var offset int64
	for ctx.Err() == nil {
		ups, err := b.API.Updates(ctx, offset)
		if err != nil {
			if ctx.Err() == nil {
				b.logf("tgbot: %v", err)
				time.Sleep(5 * time.Second)
			}
			continue
		}
		for _, u := range ups {
			offset = u.ID + 1
			b.Handle(ctx, u)
		}
	}
}

// RunHook handles updates a webhook delivers (one at a time, in order)
// until ctx ends, and runs the background announcers.
func (b *Bot) RunHook(ctx context.Context, ups <-chan Update) {
	b.start(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case u := <-ups:
			b.Handle(ctx, u)
		}
	}
}

// longData keeps a button's data that is over Telegram's 64 bytes (a long
// product id and service name) and gives a short stand-in ("Z:…").
func (b *Bot) longData(data string) string {
	h := sha256.Sum256([]byte(data))
	k := hex.EncodeToString(h[:8])
	if b.Store.Setting(context.Background(), "cbz:"+k) != data {
		_ = b.Store.SetSetting(context.Background(), "cbz:"+k, data)
	}
	return "Z:" + k
}

// start prepares the bot and starts its background announcers.
func (b *Bot) start(ctx context.Context) {
	if l, ok := b.API.(interface{ SetLongData(func(string) string) }); ok {
		l.SetLongData(b.longData)
	}
	b.init()
	if b.Seller == "" { // the panel's main bot keeps the shared state
		b.Store.TgFinishInterrupted(ctx)
		if b.Store.Setting(ctx, "tg_started") == "" {
			b.Store.MarkAllOrdersAnnounced(ctx) // first start: do not replay history
			_ = b.Store.SetSetting(ctx, "tg_started", "1")
		}
		if name, err := b.API.Me(ctx); err == nil && name != "" {
			_ = b.Store.SetSetting(ctx, "tg_username", name)
		}
		b.readCanManage(ctx)
		hubcore.SetDarkPayHook(func() { b.darkpayRun(ctx) }) // a payment confirmed: deliver now
	}
	_ = b.API.SetCommands(ctx, 0, [][2]string{{"start", "🏠 منوی اصلی"}, {"my", "📦 سرویس‌های من"}, {"buy", "🛍 خرید اشتراک"}, {"help", "📚 آموزش اتصال"}, {"status", "🌐 وضعیت سرورها"}, {"support", "💬 پشتیبانی"}})
	for id := range b.Owners {
		_ = b.API.SetCommands(ctx, id, [][2]string{{"admin", "پنل مدیریت"}, {"status", "وضعیت هاب و نودها"}, {"orders", "سفارش‌های در انتظار"},
			{"report", "گزارش امروز"}, {"darkpay", "⚡️ DarkPay: گوشی، امروز، فاکتورهای باز"}, {"client", "اطلاعات یک کلاینت"}, {"broadcast", "پیام همگانی"}, {"help", "راهنما"}})
	}
	b.upgradeDarkPack(ctx)
	b.describeBot(ctx)
	go b.background(ctx)
}

func (b *Bot) background(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		b.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick announces new orders and deliveries, node changes and the daily report.
func (b *Bot) Tick(ctx context.Context) {
	b.init()
	if b.Seller != "" {
		// A reseller's own bot: its orders and its customers' notices only.
		b.syncMenuButton(ctx)
		b.announceOrders(ctx)
		b.notifyClients(ctx)
		b.repAlerts(ctx)
		b.deliverTickets(ctx)
		b.deliverReminders(ctx)
		b.remindTrials(ctx)
		b.remindBills(ctx)
		b.nudgeUnpaid(ctx)
		b.nudgeTickets(ctx)
		b.minuteChores(ctx)
		return
	}
	b.syncMenuButton(ctx)
	b.Store.ExpireStarsInvoices(ctx)
	b.announceOrders(ctx)
	b.darkpayRun(ctx)
	b.watchNodes(ctx)
	b.dailyReport(ctx)
	b.scheduledBackup(ctx)
	b.scheduledDrill(ctx)
	b.notifyClients(ctx)
	b.repAlerts(ctx)
	b.remindDebts(ctx)
	b.runScheduled(ctx)
	b.deliverTickets(ctx)
	b.deliverReminders(ctx)
	b.remindTrials(ctx)
	b.remindBills(ctx)
	b.repTrialPanels(ctx)
	b.nudgeUnpaid(ctx)
	b.nudgeTickets(ctx)
	b.minuteChores(ctx)
	b.healthReport(ctx)
}

func (b *Bot) send(ctx context.Context, chat int64, text string, kb *Keyboard) int64 {
	text = b.skin(ctx).lined(text) // every screen's divider is the skin's
	if id, ok := b.redraw(ctx, chat, text, kb); ok {
		return id
	}
	id, err := b.API.Send(ctx, chat, text, kb, 0)
	if errors.Is(err, ErrBlocked) {
		b.Store.TgSetBlocked(ctx, chat)
	} else if err != nil {
		b.logf("tgbot send: %v", err)
	}
	return id
}

func (b *Bot) toOwners(ctx context.Context, text string, kb *Keyboard) map[int64]int64 {
	out := map[int64]int64{}
	for id := range b.Owners {
		out[id] = b.send(ctx, id, text, kb)
	}
	return out
}

func (b *Bot) owner() hubcore.Principal { return hubcore.Principal{User: "telegram", Role: "owner"} }

// handles reports whether this bot speaks for a seller's orders: a
// reseller's own bot for its orders, the main bot for the owner's and for
// resellers without a running bot of their own.
func (b *Bot) handles(seller string) bool {
	if b.Seller != "" {
		return seller == b.Seller
	}
	return seller == "" || !hubcore.RepBotRunning(seller)
}

// sells reports whether this bot sells a product.
func (b *Bot) sells(p hubcore.Product) bool { return p.Seller == b.Seller }

// clients lists the services a chat sees in this bot.
func (b *Bot) clients(ctx context.Context, chat int64) ([]string, error) {
	if b.Seller == "" {
		return b.Store.TgClients(ctx, chat)
	}
	return b.Store.TgClientsOf(ctx, chat, b.Seller)
}

// Handle processes one update.
func (b *Bot) Handle(ctx context.Context, u Update) {
	b.init()
	switch {
	case u.PreCheckout != nil:
		b.onPreCheckout(ctx, u.PreCheckout)
	case u.ManagedBot != nil:
		if b.Seller == "" {
			b.onManagedBot(ctx, u.ManagedBot)
		}
	case u.Message != nil && u.Message.ManagedCreated != nil:
		// the service note about a new managed bot: managed_bot handles it
	case u.Callback != nil:
		b.onCallback(ctx, u.Callback)
	case u.Message != nil && u.Message.Chat.Type == "private" && u.Message.From != nil:
		b.onMessage(ctx, u.Message)
	case u.Message != nil && (u.Message.Chat.Type == "supergroup" || u.Message.Chat.Type == "group") && u.Message.From != nil:
		b.onGroupMessage(ctx, u.Message)
	}
}

func (b *Bot) onMessage(ctx context.Context, m *Message) {
	chat := m.Chat.ID
	name := strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)
	_ = b.Store.TgTouch(ctx, chat, name, m.From.Username)
	b.Store.TgTouchBot(ctx, b.Seller, chat)
	if b.banned(ctx, chat) {
		b.send(ctx, chat, "⛔️ دسترسی شما به این ربات محدود شده است.", nil)
		return
	}
	if m.Paid != nil {
		b.onPaid(ctx, chat, name, m.Paid)
		return
	}
	if m.Contact != nil && b.onContact(ctx, chat, m) {
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = strings.TrimSpace(m.Caption)
	}
	if b.Owners[chat] && len(m.Photo) > 0 {
		b.mu.Lock()
		what := b.awaiting[chat]
		b.mu.Unlock()
		if what == "broadcast" {
			b.takeAwait(chat)
			b.prepareBroadcast(ctx, chat, text, m.Photo[len(m.Photo)-1].FileID)
			return
		}
	}
	if len(m.Photo) > 0 && b.peekAwait(chat) == "r:broadcast" {
		if rep, role := b.repOf(ctx, chat); rep != "" && rep == b.Seller && repCan(role, "shop") {
			b.takeAwait(chat)
			b.prepareBroadcastFor(ctx, chat, text, m.Photo[len(m.Photo)-1].FileID, "R:")
			return
		}
	}
	if len(m.Photo) > 0 && b.peekAwait(chat) == "support" {
		// A picture for support (a screenshot of an error), not a receipt.
		b.takeAwait(chat)
		b.ticketPhoto(ctx, chat, name, m.From.Username, text, m.Photo[len(m.Photo)-1].FileID)
		return
	}
	if len(m.Photo) > 0 && !(b.Owners[chat] && b.peekAwait(chat) == "broadcast") {
		if w := b.peekAwait(chat); strings.HasPrefix(w, "P:receipt:") {
			if b.repSaleReceipt(ctx, chat, name, photoRef{ID: m.Photo[len(m.Photo)-1].FileID, Uniq: m.Photo[len(m.Photo)-1].UniqueID}, w) {
				return
			}
		} else if p := m.Photo[len(m.Photo)-1]; b.onReceipt(ctx, chat, name, photoRef{ID: p.FileID, Uniq: p.UniqueID}, w) {
			return
		} else if w == "" && b.repSaleReceipt(ctx, chat, name, photoRef{ID: m.Photo[len(m.Photo)-1].FileID, Uniq: m.Photo[len(m.Photo)-1].UniqueID}, "") {
			return
		}
	}
	if b.Owners[chat] && b.peekAwait(chat) == "emoji" {
		if ce := m.CustomEmoji(); len(ce) > 0 {
			n, err := b.Store.AddEmoji(ctx, ce, false)
			if err != nil {
				b.send(ctx, chat, "ذخیره نشد: "+esc(faErr(err)), nil)
				return
			}
			var keys []string
			for k := range ce {
				keys = append(keys, k)
			}
			b.send(ctx, chat, fmt.Sprintf("✨ %d ایموجی ثبت شد (جمعاً %d). از این به بعد این‌ها در پیام‌ها و دکمه‌ها متحرک‌اند:\n%s\n\nایموجی‌های بیشتری بفرستید یا /done بزنید.", len(ce), n, strings.Join(keys, " ")), nil)
			return
		}
	}
	if b.ticketMessage(ctx, m, text) {
		return
	}
	if w := b.peekAwait(chat); strings.HasPrefix(w, "P:") && text != "" && len(m.Photo) == 0 && !strings.HasPrefix(text, "/") && keyboardAction(text) == "" {
		b.takeAwait(chat)
		if b.repSaleInput(ctx, m, w, text) {
			return
		}
	}
	if w := b.peekAwait(chat); strings.HasPrefix(w, "S:") && text != "" && !strings.HasPrefix(text, "/") && keyboardAction(text) == "" {
		b.takeAwait(chat)
		if b.shopInput(ctx, chat, w, text) {
			return
		}
	}
	if b.Owners[chat] {
		if text == "/start" || text == "/admin" || text == "/menu" {
			b.ownerHome(ctx, chat)
			b.ensureKeyboard(ctx, chat)
			return
		}
		if b.ownerMessage(ctx, m, text) {
			return
		}
		b.mu.Lock()
		what := b.awaiting[chat]
		b.mu.Unlock()
		if act := keyboardAction(text); act == "admin" || act == "customer" {
			what = "" // the owner's bottom keyboard always wins over a pending prompt
		}
		if what != "" && what != "support" && what != "link" && !strings.HasPrefix(text, "/") {
			b.takeAwait(chat)
			if b.ownerInput(ctx, chat, what, text) {
				return
			}
		}
	}
	if code, ok := strings.CutPrefix(text, "/start ref_"); ok {
		// Each bot's invitations are its own shop's (repreferral.go).
		if referrer, err := b.Store.AttributeReferralFor(ctx, b.Seller, chat, code); err == nil {
			b.send(ctx, referrer, "👥 "+esc(name)+" با لینک دعوت شما وارد شد. با اولین خریدش پاداش می‌گیرید.", &Keyboard{Rows: [][]Button{row(cbBtn("👥 دعوت‌شده‌های من", "invite"))}})
			if pct := b.Store.InviteGiftFor(ctx, b.Seller, chat); pct > 0 {
				b.send(ctx, chat, fmt.Sprintf("🎁 <b>خوش آمدید!</b>\nچون با لینک دعوت یکی از دوستانتان آمده‌اید، روی <b>اولین خریدتان %s٪ تخفیف</b> دارید. تخفیف خودکار روی قیمت اعمال می‌شود.", faInt(pct)),
					&Keyboard{Rows: [][]Button{row(cbBtn("🛍 خرید اشتراک", "shop"))}})
			}
		}
		b.menu(ctx, chat)
		return
	}
	if code, ok := strings.CutPrefix(text, "/start rsinv_"); ok {
		b.claimInvite(ctx, chat, name, m.From.Username, code)
		return
	}
	if code, ok := strings.CutPrefix(text, "/start rep_"); ok {
		rep, err := b.Store.ClaimTgLinkCode(ctx, strings.TrimSpace(code), chat)
		if err != nil {
			b.send(ctx, chat, "این کد معتبر نیست یا منقضی شده. از پنل یک کد تازه بگیرید.", nil)
			return
		}
		b.send(ctx, chat, "✅ تلگرام شما به نمایندگی <b>"+esc(rep)+"</b> وصل شد. همهٔ کارها با دکمه‌های زیر انجام می‌شود.", nil)
		if r, role := b.repOf(ctx, chat); r != "" {
			b.ensureRepKeyboard(ctx, chat)
			b.repHome(ctx, chat, r, role)
		}
		return
	}
	if code, ok := strings.CutPrefix(text, "/start adm_"); ok {
		rep, role, err := b.Store.ClaimTgAdminInvite(ctx, strings.TrimSpace(code), chat, name)
		if err != nil {
			b.send(ctx, chat, "این دعوت معتبر نیست یا منقضی شده.", nil)
			return
		}
		b.send(ctx, chat, fmt.Sprintf("✅ شما با نقش «%s» ادمین ربات نمایندگی <b>%s</b> شدید.", roleName(role), esc(rep)), nil)
		if r, rl := b.repOf(ctx, chat); r != "" {
			b.ensureRepKeyboard(ctx, chat)
			b.repHome(ctx, chat, r, rl)
		}
		for _, c := range b.Store.TgRepOwners(ctx, rep) {
			b.send(ctx, c, fmt.Sprintf("👤 %s با نقش «%s» به ادمین‌های ربات شما اضافه شد.", esc(name), roleName(role)), nil)
		}
		return
	}
	if rep, role := b.repRole(ctx, chat); rep != "" && b.repInScope(ctx, rep) {
		if w := b.peekAwait(chat); strings.HasPrefix(w, "r:") && !strings.HasPrefix(text, "/") {
			b.takeAwait(chat)
			if b.repInput(ctx, chat, rep, role, w, text) {
				return
			}
		}
		if act := keyboardAction(text); strings.HasPrefix(act, "r") || act == "admin" || act == "repmode" {
			b.repKey(ctx, chat, rep, role, act)
			return
		}
		if text == "/start wallet" {
			b.repWallet(ctx, chat)
			return
		}
		if text == "/start acct" && b.Seller == "" {
			b.repAccount(ctx, chat, rep, role)
			return
		}
		if (text == "/start" || text == "/help" || text == "/admin" || text == "/panel") && b.repMode(ctx, chat) {
			b.repHome(ctx, chat, rep, role)
			if text == "/start" {
				b.refreshRepKeyboard(ctx, chat)
			} else {
				b.ensureRepKeyboard(ctx, chat)
			}
			return
		}
		// In customer mode /start is the customer's menu (with the way back),
		// not the reseller's command help.
		if !(text == "/start" && !b.repMode(ctx, chat)) && b.repMessage(ctx, chat, rep, role, text) {
			return
		}
	}
	// A visitor from the owner's website (site.go): counted before anything
	// else, even if they stop at the channel to join.
	webArg, fromSite := strings.CutPrefix(text, "/start ")
	fromSite = fromSite && isSiteStart(webArg)
	if fromSite && b.Seller == "" && !b.Owners[chat] {
		b.Store.RecordSiteStart(ctx, chat, webArg)
	}
	// Required channels: everything but the customer's own services and
	// support waits until they have joined.
	if act := keyboardAction(text); act != "support" && act != "mine" && b.peekAwait(chat) != "support" &&
		!strings.HasPrefix(text, "/support") && !strings.HasPrefix(text, "/my") && b.joinPrompt(ctx, chat) {
		switch {
		case fromSite:
			b.wantAfterJoin(chat, "web:"+webArg)
		case text == "/start trial":
			b.wantAfterJoin(chat, "trial")
		case act == "shop" || text == "/buy":
			b.wantAfterJoin(chat, "shop")
		}
		return
	}
	// Buttons of the bottom keyboard (ours, or the old panel's, still on
	// some phones) arrive as plain text.
	if act := keyboardAction(text); act != "" {
		b.keyAction(ctx, chat, act)
		return
	}
	cmd, arg, _ := strings.Cut(text, " ")
	cmd = strings.SplitN(cmd, "@", 2)[0]
	switch cmd {
	case "/start", "/menu":
		if isSiteStart(arg) { // from the website: straight to what they picked
			b.siteLink(ctx, chat, name, arg)
			b.ensureKeyboard(ctx, chat)
			return
		}
		if arg == "trial" { // deep link for a channel post: straight to the free trial
			b.trial(ctx, chat)
			b.ensureKeyboard(ctx, chat)
			return
		}
		if arg != "" { // deep link: /start <sub token>
			b.link(ctx, chat, arg)
			return
		}
		b.menu(ctx, chat)
		b.ensureKeyboard(ctx, chat)
		b.refreshRepKeyboard(ctx, chat)
		return
	case "/buy":
		b.shop(ctx, chat)
		return
	case "/my":
		b.mine(ctx, chat)
		return
	case "/help", "/guide":
		b.showGuide(ctx, chat, "")
		return
	case "/status":
		b.showStatus(ctx, chat)
		return
	case "/link":
		if arg == "" {
			b.setAwait(chat, "link")
			b.send(ctx, chat, "لینک ساب سرویس خود را بفرستید تا به این حساب تلگرام وصل شود.", nil)
			return
		}
		b.link(ctx, chat, arg)
		return
	case "/support":
		if arg == "" {
			b.setAwait(chat, "support")
			b.send(ctx, chat, "پیام خود را بنویسید؛ به پشتیبانی ارسال می‌شود.", nil)
			return
		}
		b.ticket(ctx, chat, name, m.From.Username, arg)
		return
	}
	if what := b.peekAwait(chat); strings.HasPrefix(what, "last4:") && text != "" && !strings.HasPrefix(text, "/") {
		b.takeAwait(chat)
		b.takeLast4(ctx, chat, strings.TrimPrefix(what, "last4:"), text)
		return
	}
	if what := b.peekAwait(chat); what == "topamt" && text != "" && !strings.HasPrefix(text, "/") {
		b.takeAwait(chat)
		b.startTopup(ctx, chat, text)
		return
	}
	if what := b.peekAwait(chat); strings.HasPrefix(what, "coupon:") && text != "" && !strings.HasPrefix(text, "/") {
		b.takeAwait(chat)
		b.takeCoupon(ctx, chat, strings.TrimPrefix(what, "coupon:"), text)
		return
	}
	if what := b.peekAwait(chat); strings.HasPrefix(what, "cx:") && text != "" && !strings.HasPrefix(text, "/") {
		b.takeAwait(chat)
		b.customTyped(ctx, chat, strings.TrimPrefix(what, "cx:"), text)
		return
	}
	switch b.takeAwait(chat) {
	case "link":
		b.link(ctx, chat, text)
	case "support":
		b.ticket(ctx, chat, name, m.From.Username, text)
	default:
		if strings.Contains(text, "/sub/") {
			b.link(ctx, chat, text)
			return
		}
		b.menu(ctx, chat)
	}
}

func (b *Bot) setAwait(chat int64, what string) {
	b.mu.Lock()
	b.awaiting[chat] = what
	b.mu.Unlock()
}

func (b *Bot) peekAwait(chat int64) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.awaiting[chat]
}

func (b *Bot) takeAwait(chat int64) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.awaiting[chat]
	delete(b.awaiting, chat)
	return w
}

var mainMenu = &Keyboard{Rows: [][]Button{
	{{Text: "🛍 خرید اشتراک", Data: "shop"}, {Text: "📦 سرویس‌های من", Data: "mine"}},
	{{Text: "« منوی اصلی", Data: "home"}},
}}

const defaultGuide = `📲 <b>آموزش اتصال</b>

۱. یکی از برنامه‌ها را نصب کنید:
• اندروید: v2rayNG یا Hiddify
• آیفون: Streisand یا V2Box
• ویندوز/مک: Hiddify یا v2rayN

۲. در «سرویس‌های من» دکمهٔ «لینک و QR» را بزنید.
۳. لینک را کپی کنید و در برنامه «Import from clipboard» را بزنید (یا QR را اسکن کنید).
۴. سرور را انتخاب و اتصال را بزنید. برای به‌روزرسانی سرورها، Update subscription را بزنید.`

func isBlocked(err error) bool { return errors.Is(err, ErrBlocked) }

// syncMenuButton keeps the chat menu button in step with the Mini App setting.
// miniURL is this bot's Mini App address ("" = off): a reseller's bot opens
// the same app, which shows that reseller's store.
func (b *Bot) miniURL(ctx context.Context) string {
	if b.Seller != "" {
		return b.Store.RepMiniAppURL(ctx, b.Seller, b.SubBase)
	}
	return hubMark(b.Store.MiniAppURL(ctx, b.SubBase))
}

// hubMark marks an address as opened by the hub's own bot (h=1), so the
// Mini App shows the hub's opening screen there and nowhere else: a
// reseller's bot opens the same app without it (miniapp/splash.js).
func hubMark(u string) string {
	if u == "" || strings.Contains(u, "h=1") {
		return u
	}
	frag := ""
	if i := strings.IndexByte(u, '#'); i >= 0 {
		u, frag = u[:i], u[i:]
	}
	if strings.Contains(u, "?") {
		return u + "&h=1" + frag
	}
	return u + "?h=1" + frag
}

func (b *Bot) syncMenuButton(ctx context.Context) {
	setter, ok := b.API.(interface {
		SetMenuButton(ctx context.Context, url, text string) error
	})
	if !ok {
		return
	}
	u := b.miniURL(ctx)
	if u == b.menuURL && b.menuSet {
		return
	}
	if err := setter.SetMenuButton(ctx, u, "فروشگاه"); err != nil {
		b.logf("tgbot menu button: %v", err)
		return
	}
	b.menuURL, b.menuSet = u, true
}

func (b *Bot) shop(ctx context.Context, chat int64) { b.shopIn(ctx, chat, "") }

// shopIn lists the catalog; with categories, it first lists those.
func (b *Bot) shopIn(ctx context.Context, chat int64, cat string) {
	all, err := b.Store.Products(ctx, b.owner(), true)
	if err != nil {
		b.logf("tgbot products: %v", err)
		return
	}
	cats, seen, uncategorised := []string{}, map[string]bool{}, false
	for _, p := range all {
		if !b.sells(p) {
			continue
		}
		if p.Category == "" {
			uncategorised = true
		} else if !seen[p.Category] {
			seen[p.Category] = true
			cats = append(cats, p.Category)
		}
	}
	if cat == "" && len(cats) > 0 && (len(cats) > 1 || uncategorised) {
		kb := &Keyboard{}
		// The seller's own order and emojis (Shop → categories in the panel).
		emoji, ordered := map[string]string{}, []string{}
		for _, c := range b.Store.ShopCategories(ctx, b.Seller) {
			if seen[c.Name] {
				emoji[c.Name] = c.Emoji
				ordered = append(ordered, c.Name)
				delete(seen, c.Name)
			}
		}
		for _, c := range cats {
			if seen[c] {
				ordered = append(ordered, c)
			}
		}
		for _, c := range ordered {
			e := emoji[c]
			if e == "" {
				e = "📂"
			}
			kb.Rows = append(kb.Rows, row(cbBtn(e+" "+c, "cat:"+c)))
		}
		if uncategorised {
			kb.Rows = append(kb.Rows, row(cbBtn("📦 سایر بسته‌ها", "cat:-")))
		}
		if _, ok := b.customPlan(ctx); ok {
			kb.Rows = append(kb.Rows, row(cbBtn("🎛 حجم و روز دلخواه", "cx:")))
		}
		kb.Rows = append(kb.Rows, row(cbBtn("« منوی اصلی", "home")))
		sk := b.skin(ctx)
		b.send(ctx, chat, sk.head("🛍")+"<b>خرید سرویس</b>\n"+sk.line()+"\nیک دسته را انتخاب کنید:", sk.dress(kb))
		return
	}
	kb := &Keyboard{}
	var lines []string
	for _, p := range all {
		if !b.sells(p) {
			continue // each bot sells its own seller's catalog
		}
		if (cat == "-" && p.Category != "") || (cat != "" && cat != "-" && p.Category != cat) {
			continue
		}
		size := "نامحدود"
		if p.Plan == "volume" {
			size = fmt.Sprintf("%d گیگ", p.GB)
		}
		price := []string{}
		if p.Price > 0 {
			price = append(price, money(p.Price)+" تومان")
		}
		if p.PriceStars > 0 {
			price = append(price, fmt.Sprintf("%d ⭐", p.PriceStars))
		}
		if len(price) == 0 {
			price = append(price, "رایگان")
		}
		_ = size
		lines = append(lines, p.ID)
		kb.Rows = append(kb.Rows, row(cbBtn("📦 "+p.Name+" — "+productPrice(p), "prod:"+p.ID)))
	}
	_, custom := b.customPlan(ctx)
	if len(lines) == 0 && !custom {
		b.send(ctx, chat, "🛍 فعلاً بسته‌ای برای فروش نیست. کمی بعد سر بزنید.", homeKB)
		return
	}
	if custom {
		kb.Rows = append(kb.Rows, row(cbBtn("🎛 حجم و روز دلخواه", "cx:")))
	}
	kb.Rows = append(kb.Rows, row(cbBtn("« منوی اصلی", "home")))
	intro := "همهٔ بسته‌ها روی همهٔ سرورها کار می‌کنند و با یک لینک تحویل می‌شوند.\nیک بسته را انتخاب کنید:"
	if t := b.Store.ShopText(ctx, b.Seller); t != "" {
		intro = esc(t) // the seller's own text above its plans
	}
	sk := b.skin(ctx)
	b.send(ctx, chat, sk.head("🛍")+"<b>بسته‌ها</b>\n"+sk.line()+"\n"+intro, sk.dress(kb))
}

func (b *Bot) buy(ctx context.Context, chat int64, productID, renew string) {
	note := ""
	id, err := b.Store.CreateOrder(ctx, b.owner(), productID, hubcore.TgBuyer(chat), renew, note)
	if err != nil {
		b.send(ctx, chat, "ثبت سفارش ممکن نشد. لطفاً دوباره تلاش کنید یا با پشتیبانی در تماس باشید.", mainMenu)
		return
	}
	if o, err := b.Store.OrderByID(ctx, id); err == nil && o.Amount > 0 && b.cardOn(ctx) {
		b.invoice(ctx, chat, id)
		return
	} else if err == nil && o.Amount == 0 && o.Discount > 0 {
		// A 100% code: nothing to pay, deliver now.
		if _, err := b.Store.FulfillOrder(ctx, b.owner(), id); err == nil {
			b.announceOrders(ctx)
			return
		}
	}
	pay := b.Store.Setting(ctx, "tg_pay_text")
	if pay == "" {
		pay = "پشتیبانی برای پرداخت با شما تماس می‌گیرد."
	} else {
		pay = esc(pay)
	}
	b.send(ctx, chat, fmt.Sprintf("سفارش <b>#%d</b> ثبت شد.\n\n%s\n\nپس از تأیید، لینک اتصال همین‌جا برایتان ارسال می‌شود.", id, pay), nil)
	b.announceOrders(ctx)
}

func (b *Bot) mine(ctx context.Context, chat int64) {
	emails, err := b.clients(ctx, chat)
	if err != nil || len(emails) == 0 {
		b.send(ctx, chat, "📦 <b>سرویس‌های من</b>\n"+line+"\nهنوز سرویسی به این حساب وصل نیست.\n\n• برای خرید، «🛍 خرید اشتراک» را بزنید.\n• اگر سرویس دارید، «🔗 افزودن با لینک» را بزنید و لینک اشتراک را بفرستید.", &Keyboard{Rows: [][]Button{
			row(cbBtn("🛍 خرید اشتراک", "shop"), cbBtn("🔗 افزودن با لینک", "link")), row(cbBtn("« منوی اصلی", "home"))}})
		return
	}
	if len(emails) == 1 {
		b.showService(ctx, chat, emails[0])
		return
	}
	kb := &Keyboard{}
	for _, e := range emails {
		c, err := b.Store.ClientByEmail(ctx, e)
		if err != nil {
			continue
		}
		st := b.state(c)
		label := st.icon + " " + b.planTitle(ctx, c)
		if c.VolumeBytes > 0 && st.active {
			label += " · " + sizeShort(max(c.VolumeBytes-c.Usage.Up-c.Usage.Down, 0)) + " مانده"
		}
		if len([]rune(label)) > 40 {
			label = string([]rune(label)[:39]) + "…"
		}
		kb.Rows = append(kb.Rows, row(cbBtn(label, "svc:"+e)))
	}
	kb.Rows = append(kb.Rows, row(cbBtn("« منوی اصلی", "home")))
	b.send(ctx, chat, "📦 <b>سرویس‌های شما</b>\n"+line+"\nیک سرویس را برای دیدن جزئیات انتخاب کنید:", kb)
}

func (b *Bot) renewButtons(ctx context.Context, chat int64, email string) [][]Button {
	all, _ := b.Store.Products(ctx, b.owner(), true)
	var rows [][]Button
	n := 0
	for _, p := range all {
		if b.sells(p) && n < 3 {
			rows = append(rows, b.buyButtons(ctx, chat, p, email)...)
			n++
		}
	}
	return rows
}

func (b *Bot) clientCard(c hubcore.ClientView) string { return b.serviceCard(c) }

func (b *Bot) clientCardOld(c hubcore.ClientView) string {
	used := c.Usage.Up + c.Usage.Down
	status := "فعال ✅"
	now := b.now().Unix()
	switch {
	case !c.Enabled:
		status = "غیرفعال ⛔"
	case c.Remaining == 0:
		status = "حجم تمام شده ⛔"
	case c.EffectiveUntil > 0 && c.EffectiveUntil <= now:
		status = "منقضی ⛔"
	}
	days := "بدون انقضا"
	switch {
	case c.EffectiveUntil > now:
		days = fmt.Sprintf("%d روز", (c.EffectiveUntil-now+86399)/86400)
	case c.EffectiveUntil == 0 && c.DurationSeconds > 0:
		days = fmt.Sprintf("%d روز (از اولین اتصال)", c.DurationSeconds/86400)
	case c.EffectiveUntil > 0:
		days = "۰"
	}
	total := "نامحدود"
	if c.VolumeBytes >= 0 {
		total = gb(c.VolumeBytes)
	}
	return fmt.Sprintf("👤 <b>%s</b>\nوضعیت: %s\nمصرف: %s از %s\nزمان باقی‌مانده: %s", esc(c.Email), status, gb(used), total, days)
}

func (b *Bot) sendSub(ctx context.Context, chat int64, email string) {
	b.sendSubKB(ctx, chat, email, nil)
}

// sendSubToCustomer is the delivery a customer gets: the link, and where to
// go next (how to connect, the service, the menu), so nobody is left at a
// message without buttons.
func (b *Bot) sendSubToCustomer(ctx context.Context, chat int64, email string) {
	kb := &Keyboard{}
	if c, err := b.Store.ClientByEmail(ctx, email); err == nil {
		if r := copySub(b.subURL(c)); r != nil {
			kb.Rows = append(kb.Rows, r)
		}
	}
	kb.Rows = append(kb.Rows,
		row(cbBtn("📚 آموزش اتصال", "guide"), cbBtn("📦 مشاهدهٔ سرویس", "svc:"+email)),
		row(cbBtn("« منوی اصلی", "home")))
	b.sendSubKB(ctx, chat, email, b.skin(ctx).dress(kb))
}

func (b *Bot) sendSubKB(ctx context.Context, chat int64, email string, kb *Keyboard) {
	c, err := b.Store.ClientByEmail(ctx, email)
	if err != nil {
		return
	}
	url := strings.TrimRight(b.Store.SubBaseFor(ctx, c.Email, b.SubBase), "/") + "/sub/" + c.SubToken
	if png, err := qrcode.Encode(url, qrcode.Medium, 512); err == nil {
		if err := b.API.SendPhoto(ctx, chat, png, "<b>"+esc(email)+"</b>"); err != nil {
			b.logf("tgbot photo: %v", err)
		}
	}
	sk := b.skin(ctx)
	b.send(ctx, chat, sk.head("🔗")+"<b>لینک اشتراک شما</b>\n"+sk.line()+"\nدر v2rayNG، Hiddify یا Streisand وارد کنید:\n<code>"+esc(url)+"</code>", kb)
}

func (b *Bot) link(ctx context.Context, chat int64, tokenOrURL string) {
	email, err := b.Store.TgLinkByToken(ctx, chat, tokenOrURL)
	if err != nil {
		b.send(ctx, chat, "این لینک پیدا نشد. لینک کامل ساب را بفرستید.", mainMenu)
		return
	}
	b.celebrate(ctx, chat, "✅ سرویس <b>"+esc(email)+"</b> به حساب شما وصل شد.\nاز این به بعد هشدار حجم و انقضا همین‌جا می‌آید.", &Keyboard{Rows: [][]Button{row(cbBtn("📦 مشاهدهٔ سرویس", "svc:"+email), cbBtn("« منو", "home"))}}, EffectHeart)
}

func (b *Bot) onCallback(ctx context.Context, q *CallbackQuery) {
	chat := q.From.ID
	_ = b.API.Answer(ctx, q.ID, "")
	ctx = onScreen(ctx, q)
	if k, ok := strings.CutPrefix(q.Data, "Z:"); ok { // a long button (longData)
		if q.Data = b.Store.Setting(ctx, "cbz:"+k); q.Data == "" {
			b.send(ctx, chat, "این دکمه قدیمی شده است؛ لطفاً از منو دوباره انتخاب کنید.", homeKB)
			return
		}
	}
	if b.ownerCallback(ctx, chat, q.Data) {
		return
	}
	if b.repCallback(ctx, chat, q.Data) {
		return
	}
	if b.banned(ctx, chat) {
		return
	}
	if b.shopCallback(ctx, chat, q.Data) {
		return
	}
	if b.ticketCallback(ctx, chat, q.Data) {
		return
	}
	verb, rest, _ := strings.Cut(q.Data, ":")
	if verb == "join" { // "عضو شدم": look again, then go on to the menu
		b.mu.Lock()
		delete(b.joined, chat)
		b.mu.Unlock()
		if !b.joinPrompt(ctx, chat) {
			// Go on with what they came for, not back to the start.
			switch want := b.takeWant(chat); want {
			case "trial":
				b.trial(ctx, chat)
			case "shop":
				b.shop(ctx, chat)
			case "P:buy":
				b.repSaleList(ctx, chat)
			default:
				if w, ok := strings.CutPrefix(want, "web:"); ok {
					b.siteLink(ctx, chat, userName(&q.From), w)
				} else {
					b.menu(ctx, chat)
				}
			}
			b.ensureKeyboard(ctx, chat)
		}
		return
	}
	if !joinFree(verb) && b.joinPrompt(ctx, chat) {
		b.wantAfterJoin(chat, q.Data)
		return
	}
	if b.repSaleCallback(ctx, q) {
		return
	}
	if b.customCallback(ctx, chat, q.Data) {
		return
	}
	if b.growCallback(ctx, q) {
		return
	}
	mine := func() bool { return b.ownsClient(ctx, chat, rest) || b.Owners[chat] }
	switch verb {
	case "home":
		b.menu(ctx, chat)
	case "svc":
		if mine() {
			b.showService(ctx, chat, rest)
		}
	case "subl":
		if mine() {
			b.showSubLink(ctx, chat, rest)
		}
	case "qr":
		if mine() {
			b.sendQR(ctx, chat, rest)
		}
	case "cfg":
		if mine() {
			b.showConfigs(ctx, chat, rest)
		}
	case "use":
		if mine() {
			b.showUsage(ctx, chat, rest)
		}
	case "rnw":
		if mine() {
			b.showRenew(ctx, chat, rest)
		}
	case "ar":
		if mine() {
			b.showAutoRenew(ctx, chat, rest)
		}
	case "arp", "arx":
		email, pid, _ := strings.Cut(rest, "|")
		if !b.ownsClient(ctx, chat, email) {
			return
		}
		if verb == "arx" {
			pid = ""
		}
		if err := b.Store.SetAutoRenew(ctx, chat, email, pid); err != nil {
			b.send(ctx, chat, "این تنظیم انجام نشد: "+esc(faErr(err)), homeKB)
			return
		}
		b.showAutoRenew(ctx, chat, email)
	case "prod":
		b.showProduct(ctx, chat, rest)
	case "cpn":
		b.askCoupon(ctx, chat, rest)
	case "me":
		b.account(ctx, chat)
	case "rcpt":
		b.setAwait(chat, "receipt:"+rest)
		b.send(ctx, chat, "📸 عکس رسید واریز را همین‌جا بفرستید (اسکرین‌شات یا عکس).", homeKB)
	case "ocx":
		id, _ := strconv.ParseInt(rest, 10, 64)
		if err := b.Store.CancelOwnOrder(ctx, hubcore.TgBuyer(chat), id); err != nil {
			b.send(ctx, chat, "این سفارش دیگر قابل لغو نیست.", homeKB)
			return
		}
		b.takeAwait(chat)
		b.send(ctx, chat, "سفارش لغو شد.", homeKB)
	case "status":
		b.showStatus(ctx, chat)
	case "shop":
		b.shop(ctx, chat)
	case "mine":
		b.mine(ctx, chat)
	case "link":
		b.setAwait(chat, "link")
		b.send(ctx, chat, "🔗 <b>افزودن سرویس</b>\n"+line+"\nلینک اشتراک سرویس خود را همین‌جا بفرستید تا به این حساب تلگرام وصل شود و هشدارهای حجم و انقضا را بگیرید.", homeKB)
	case "support":
		b.setAwait(chat, "support")
		b.send(ctx, chat, "💬 <b>پشتیبانی</b>\n"+line+"\nپیام خود را بنویسید و بفرستید؛ مستقیم به پشتیبانی می‌رسد و پاسخ همین‌جا می‌آید.", homeKB)
	case "guide":
		b.showGuide(ctx, chat, rest)
	case "buy":
		b.buy(ctx, chat, rest, "")
	case "pay", "wpay":
		pid, email, _ := strings.Cut(rest, ":")
		if email != "" && !b.ownsClient(ctx, chat, email) {
			return
		}
		if verb == "pay" {
			b.payStars(ctx, chat, pid, email)
		} else {
			b.payWallet(ctx, chat, pid, email)
		}
	case "trial":
		b.trial(ctx, chat)
	case "spin":
		b.spin(ctx, chat)
	case "more":
		b.moreMenu(ctx, chat)
	case "pwx": // confirm before turning a service off
		if mine() {
			b.send(ctx, chat, "⏸ <b>خاموش کردن موقت سرویس</b>\n"+line+"\nسرویس <code>"+esc(rest)+"</code> خاموش می‌شود و تا وقتی خودتان روشنش نکنید وصل نمی‌شود.\n\n⚠️ زمان سرویس در این مدت متوقف نمی‌شود؛ حجم مصرف نمی‌شود.",
				&Keyboard{Rows: [][]Button{row(Button{Text: "⏸ بله، خاموش شود", Data: "pwoff:" + rest, Style: "danger"}, cbBtn("« انصراف", "svc:"+rest))}})
		}
	case "pwoff", "pwon":
		if !mine() {
			return
		}
		if err := b.Store.CustomerSetOn(ctx, rest, verb == "pwon"); err != nil {
			b.send(ctx, chat, "این سرویس را پشتیبانی خاموش کرده است؛ برای روشن کردن با پشتیبانی در تماس باشید.", &Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« سرویس", "svc:"+rest))}})
			return
		}
		if verb == "pwon" {
			b.send(ctx, chat, "▶️ سرویس روشن شد و همین حالا وصل می‌شود.", nil)
		} else {
			b.send(ctx, chat, "⏸ سرویس خاموش شد. هر وقت خواستید از همین صفحه روشنش کنید.", nil)
		}
		b.showService(ctx, chat, rest)
	case "invite":
		b.invite(ctx, chat)
	case "wallet":
		b.wallet(ctx, chat)
	case "cat":
		b.shopIn(ctx, chat, rest)
	case "topup":
		b.askTopup(ctx, chat)
	case "tamt":
		b.takeAwait(chat)
		b.startTopup(ctx, chat, rest)
	case "tok", "tno":
		b.decideTopup(ctx, chat, rest, verb == "tok")
	case "dok", "dno": // a credit reseller's debt payment (repdebt.go)
		b.decideDebtPay(ctx, chat, rest, verb == "dok")
	case "dpa", "dpr", "dpd", "dpl", "dpw": // the owner's answer on a DarkPay deposit (darkpay.go)
		b.darkpayCallback(ctx, chat, verb, rest)
	case "dpk": // the owner's /darkpay buttons (darkpaycmd.go)
		b.darkpayCmd(ctx, chat, rest)
	case "dpo": // the buyer's own open order: show how to pay it again
		id, _ := strconv.ParseInt(rest, 10, 64)
		if o, err := b.Store.OrderByID(ctx, id); err == nil && o.Buyer == hubcore.TgBuyer(chat) && o.Status == "pending" {
			b.invoice(ctx, chat, id)
		} else {
			b.send(ctx, chat, "این سفارش دیگر باز نیست.", homeKB)
		}
	case "tpay":
		pid, email, _ := strings.Cut(rest, ":")
		if email == "" || b.ownsClient(ctx, chat, email) {
			b.payToman(ctx, chat, pid, email)
		}
	case "srf":
		if b.Owners[chat] {
			id, _ := strconv.ParseInt(rest, 10, 64)
			b.refundStars(ctx, chat, id)
		}
	case "renew":
		pid, email, _ := strings.Cut(rest, ":")
		if b.ownsClient(ctx, chat, email) {
			b.buy(ctx, chat, pid, email)
		}
	case "sub":
		if mine() {
			b.showSubLink(ctx, chat, rest)
			b.sendQR(ctx, chat, rest)
		}
	case "radm":
		if rep, role := b.repRole(ctx, chat); rep != "" && role == "owner" {
			id, _ := strconv.ParseInt(rest, 10, 64)
			_ = b.Store.RemoveTgRepAdmin(ctx, rep, id)
			b.send(ctx, chat, "حذف شد.", nil)
			b.send(ctx, id, "دسترسی ادمین شما به ربات نمایندگی برداشته شد.", nil)
		}
	case "ok", "no":
		// The owner who pressed it is kept as the order's done_by, so the
		// group's sales log can say who approved.
		by := hubcore.Principal{User: "tg:" + strconv.FormatInt(chat, 10), Role: "owner"}
		if !b.Owners[chat] {
			rep, role := b.repRole(ctx, chat)
			if rep == "" || role == "support" {
				return
			}
			by = hubcore.Principal{User: "tg:" + strconv.FormatInt(chat, 10), Role: "rep", RepID: rep}
		}
		id, _ := strconv.ParseInt(rest, 10, 64)
		if verb == "ok" {
			email, err := b.Store.FulfillOrder(ctx, by, id)
			if err != nil {
				b.send(ctx, chat, fmt.Sprintf("تحویل سفارش #%d ممکن نشد: %s", id, esc(faErr(err))), nil)
				return
			}
			b.send(ctx, chat, fmt.Sprintf("✅ سفارش #%s تحویل شد: <code>%s</code>", faInt(id), esc(email)), &Keyboard{Rows: [][]Button{{{Text: "لینک و QR", Data: "sub:" + email}}}})
		} else {
			if err := b.Store.CancelOrder(ctx, by, id); err != nil {
				b.send(ctx, chat, fmt.Sprintf("لغو سفارش #%d ممکن نشد: %s", id, esc(faErr(err))), nil)
				return
			}
			b.send(ctx, chat, fmt.Sprintf("سفارش #%d لغو شد.", id), nil)
		}
		b.announceOrders(ctx)
	}
}

func (b *Bot) ownsClient(ctx context.Context, chat int64, email string) bool {
	list, _ := b.clients(ctx, chat)
	for _, e := range list {
		if e == email {
			return true
		}
	}
	return false
}

// ownerMessage handles owner commands and ticket replies; false means "not
// an owner action", so the owner can also use the customer menu.
func (b *Bot) ownerMessage(ctx context.Context, m *Message, text string) bool {
	cmd, arg, _ := strings.Cut(text, " ")
	arg = strings.TrimSpace(arg)
	switch strings.SplitN(cmd, "@", 2)[0] {
	case "/help":
		b.send(ctx, m.Chat.ID, ownerHelp, nil)
	case "/status":
		b.send(ctx, m.Chat.ID, b.statusText(ctx), nil)
	case "/orders":
		list, _ := b.Store.Orders(ctx, b.owner(), "pending", 20)
		if len(list) == 0 {
			b.send(ctx, m.Chat.ID, "سفارش در انتظاری نیست.", nil)
		}
		for _, o := range list {
			b.send(ctx, m.Chat.ID, b.orderCard(ctx, o), orderButtons(o.ID))
		}
	case "/client":
		c, err := b.Store.ClientByEmail(ctx, arg)
		if err != nil {
			b.send(ctx, m.Chat.ID, "کلاینت پیدا نشد.", nil)
			return true
		}
		b.send(ctx, m.Chat.ID, b.clientCard(c), &Keyboard{Rows: [][]Button{{{Text: "لینک و QR", Data: "sub:" + c.Email}}}})
	case "/broadcast":
		if arg == "" {
			b.send(ctx, m.Chat.ID, "متن را بعد از /broadcast بنویسید.", nil)
			return true
		}
		b.prepareBroadcast(ctx, m.Chat.ID, arg, "")
	case "/wallet":
		// /wallet <chat id> <+/-stars> [note]
		f := strings.Fields(arg)
		chat, err1 := strconv.ParseInt(firstOr(f, 0), 10, 64)
		delta, err2 := strconv.ParseInt(firstOr(f, 1), 10, 64)
		if err1 != nil || err2 != nil {
			b.send(ctx, m.Chat.ID, "نمونه: <code>/wallet 123456789 +50 هدیه</code>", nil)
			return true
		}
		bal, err := b.Store.WalletAdjust(ctx, chat, delta, strings.Join(f[2:], " "))
		if err != nil {
			b.send(ctx, m.Chat.ID, "انجام نشد: "+esc(faErr(err)), nil)
			return true
		}
		b.send(ctx, m.Chat.ID, fmt.Sprintf("کیف پول %d: %+d⭐ — موجودی %d⭐", chat, delta, bal), nil)
		if delta > 0 {
			b.send(ctx, chat, fmt.Sprintf("🎁 %d⭐ هدیه به کیف پول شما اضافه شد. موجودی: %d⭐", delta, bal), nil)
		}
	case "/paytext":
		_ = b.Store.SetSetting(ctx, "tg_pay_text", arg)
		b.send(ctx, m.Chat.ID, "متن پرداخت ذخیره شد.", nil)
	case "/welcome":
		_ = b.Store.SetSetting(ctx, "tg_welcome", arg)
		b.send(ctx, m.Chat.ID, "متن خوش‌آمد ذخیره شد.", nil)
	case "/report":
		b.send(ctx, m.Chat.ID, b.reportText(ctx), nil)
	case "/darkpay":
		if b.Seller != "" {
			return false
		}
		b.darkpayStatus(ctx, m.Chat.ID)
	case "/darkemoji", "/darkemoji_off":
		if b.Seller != "" {
			return false
		}
		b.darkEmoji(ctx, m.Chat.ID, strings.HasPrefix(cmd, "/darkemoji_off") || arg == "off")
	case "/darkemoji_btn_live", "/darkemoji_btn_still", "/darkemoji_btn_off":
		if b.Seller != "" {
			return false
		}
		b.darkButtons(ctx, m.Chat.ID, strings.TrimPrefix(strings.SplitN(cmd, "@", 2)[0], "/darkemoji_btn_"))
	case "/emoji":
		if arg == "reset" {
			_, _ = b.Store.AddEmoji(ctx, nil, true)
			b.send(ctx, m.Chat.ID, "ایموجی‌های متحرک پاک شدند؛ ربات دوباره ایموجی معمولی نشان می‌دهد.", nil)
			return true
		}
		b.setAwait(m.Chat.ID, "emoji")
		theme := b.Store.EmojiTheme(ctx)
		var keys []string
		for k := range theme {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		cur := "هنوز چیزی ثبت نشده."
		if len(keys) > 0 {
			cur = "ثبت‌شده: " + strings.Join(keys, " ")
		}
		b.send(ctx, m.Chat.ID, "✨ ایموجی متحرک\n\nایموجی‌های پرمیوم دلخواهتان را (از پک‌های متحرک) همین‌جا بفرستید. هر کدام جای ایموجی معمولی هم‌شکلش می‌نشیند — مثلاً یک 🔥 متحرک، همهٔ 🔥های ربات را متحرک می‌کند؛ روی دکمه‌ها هم.\n\nبرای ایموجی‌های رایج ربات: 🛒 📊 💳 👛 🎁 ✅ ❌ ⏳ 🔗 💬 🚀 📦 🌐 ⚡️ 🎉 ❤️\n\nشرط تلگرام: صاحب ربات باید Telegram Premium داشته باشد؛ وگرنه ایموجی معمولی نمایش داده می‌شود.\n\n"+cur+"\n\nپایان: /done — پاک کردن همه: <code>/emoji reset</code>", nil)
	case "/done":
		if b.peekAwait(m.Chat.ID) == "emoji" {
			b.takeAwait(m.Chat.ID)
			b.send(ctx, m.Chat.ID, "✅ تمام. نمونه: 🛒 خرید سرویس · 📊 سرویس‌های من · 👛 کیف پول · 🎉 مبارک باشد", &Keyboard{Rows: [][]Button{{{Text: "🛒 خرید سرویس", Data: "shop"}, {Text: "📊 سرویس‌های من", Data: "mine"}}}})
			return true
		}
		return false
	default:
		return false
	}
	return true
}

const ownerHelp = `دستورهای مدیر:
/status — وضعیت هاب و نودها
/orders — سفارش‌های در انتظار
/client نام — اطلاعات یک کلاینت
/report — گزارش امروز
/darkpay — DarkPay: گوشی، آمار امروز، واریزهای منتظر و فاکتورهای باز (پرداخت شد / لغو)
/broadcast متن — پیام همگانی
/paytext متن — متن راهنمای پرداخت برای خریدار
/welcome متن — متن خوش‌آمد
/wallet شناسه ±استارز — هدیه یا اصلاح کیف پول مشتری
/emoji — ایموجی‌های متحرک پرمیوم برای ربات
/darkemoji — پک ایموجی اختصاصی دارک برای همین ربات (خاموش: /darkemoji_off)
/darkemoji_btn_live · /darkemoji_btn_still · /darkemoji_btn_off — آیکون دارک روی دکمه‌ها (متحرک، ثابت، یا ایموجی معمولی)
برای پاسخ به تیکت، روی پیام تیکت Reply کنید.`

func orderButtons(id int64) *Keyboard {
	s := strconv.FormatInt(id, 10)
	return &Keyboard{Rows: [][]Button{{{Text: "✅ تحویل", Data: "ok:" + s}, {Text: "✖️ لغو", Data: "no:" + s}}}}
}

func (b *Bot) orderCard(ctx context.Context, o hubcore.Order) string {
	return b.orderCardTitled(ctx, o, "🛒 سفارش تازه · #"+faInt(o.ID))
}

// orderCardTitled is an order's notice under a title of the caller's.
func (b *Bot) orderCardTitled(ctx context.Context, o hubcore.Order, title string, more ...string) string {
	buyer := esc(o.Buyer)
	if chat, ok := hubcore.TgChatOfBuyer(o.Buyer); ok {
		buyer = person(b.Store.TgName(ctx, chat), "", chat)
	}
	kind := "خرید تازه"
	if o.Renew {
		kind = "تمدید <code>" + esc(o.ClientEmail) + "</code>"
	}
	disc := ""
	if o.Discount > 0 {
		disc = fact("🎟", "تخفیف", esc(o.DiscountCode)+" · "+faMoney(o.Discount)+" تومان")
	}
	seller := ""
	if o.Seller != "" {
		seller = fact("🏪", "فروشنده", "<code>"+esc(o.Seller)+"</code>")
	}
	rows := []string{fact("📦", "محصول", esc(o.ProductName)), fact("🔖", "نوع", kind), fact("👤", "خریدار", buyer),
		fact("💳", "مبلغ", "<b>"+faMoney(o.Amount)+" تومان</b>"), disc, seller}
	return notice(title, append(rows, more...)...)
}

func (b *Bot) announceOrders(ctx context.Context) {
	// Called from the ticker and right after payments and approvals; two
	// runs at once (or two bots) must not tell the same order twice, so each
	// order is claimed in the database before anything is sent.
	if !b.annMu.TryLock() {
		return
	}
	defer b.annMu.Unlock()
	if news, err := b.Store.OrdersToAnnounce(ctx); err == nil {
		cardOn := b.cardOn(ctx)
		for _, o := range news {
			if !b.handles(o.Seller) {
				continue // another bot (the reseller's own) announces it
			}
			if cardOn && o.Seller == b.Seller && !o.HasReceipt && o.Amount > 0 && strings.HasPrefix(o.Buyer, "tg:") {
				continue // announced with the receipt photo
			}
			if !b.Store.ClaimOrderAnnounce(ctx, o.ID, false) {
				continue // someone else announced it meanwhile
			}
			if o.Seller == b.Seller {
				b.notify(ctx, "orders", b.orderCard(ctx, o), orderButtons(o.ID))
			} else {
				// A reseller without its own bot: its order goes to that
				// reseller, who pays for it.
				for _, chat := range b.Store.TgRepChats(ctx, o.Seller) {
					b.send(ctx, chat, b.orderCard(ctx, o), orderButtons(o.ID))
				}
			}
		}
	}
	if done, err := b.Store.DeliveriesToAnnounce(ctx); err == nil {
		for _, o := range done {
			if !b.handles(o.Seller) {
				continue
			}
			if !b.Store.ClaimOrderAnnounce(ctx, o.ID, true) {
				continue
			}
			if o.Seller == b.Seller {
				b.logSale(ctx, o)
			}
			chat, ok := hubcore.TgChatOfBuyer(o.Buyer)
			if ok {
				if o.Status == "fulfilled" {
					b.typing(ctx, chat, "⏳ در حال آماده‌سازی سرویس شما…")
					b.celebrate(ctx, chat, fmt.Sprintf("🎉 سفارش #%s آماده شد! سرویس شما فعال است.", faInt(o.ID)), nil, EffectParty)
					b.sendSubToCustomer(ctx, chat, o.ClientEmail)
				} else {
					msg := fmt.Sprintf("❌ سفارش <b>#%s</b> لغو شد.", faInt(o.ID))
					if o.HasReceipt {
						msg = fmt.Sprintf("❌ رسید سفارش <b>#%s</b> تأیید نشد و سفارش لغو شد.\nاگر مبلغ را واریز کرده‌اید، با پشتیبانی در تماس باشید.", faInt(o.ID))
					}
					b.send(ctx, chat, msg, &Keyboard{Rows: [][]Button{row(cbBtn("💬 پشتیبانی", "support"), cbBtn("« منو", "home"))}})
				}
			}
		}
	}
}

// logSale records a finished bot order in the group's orders topic: each
// sale (card receipt or wallet) and each rejected receipt. Stars sales have
// their own notice; free orders and orders dropped before any payment are
// left out. Nothing is sent without a group.
func (b *Bot) logSale(ctx context.Context, o hubcore.Order) {
	if o.Amount <= 0 || o.Method == "stars" {
		return
	}
	who := b.doneBy(ctx, o.DoneBy)
	if o.Status != "fulfilled" {
		if o.HasReceipt {
			text := fmt.Sprintf("❌ رسید سفارش #%s رد شد · %s تومان", faInt(o.ID), faMoney(o.Amount))
			if who != "" {
				text += " · " + who
			}
			b.groupLog(ctx, "orders", text)
		}
		return
	}
	kind, how := "خرید", "کارت‌به‌کارت"
	if o.Renew {
		kind = "تمدید"
	}
	if o.Method == "wallet" {
		how = "کیف پول"
	} else if o.DoneBy == "darkpay" {
		how = "⚡️ DarkPay · تأیید خودکار"
	} else if o.DoneBy == "darkpay-manual" {
		how = "⚡️ DarkPay · تأیید دستی"
	} else if who != "" {
		how += " · تأیید: " + who
	}
	buyer := esc(o.Buyer)
	if chat, ok := hubcore.TgChatOfBuyer(o.Buyer); ok {
		name := strings.TrimSpace(b.Store.TgName(ctx, chat))
		if name == "" {
			name = strconv.FormatInt(chat, 10)
		}
		buyer = fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, chat, esc(name))
	}
	text := fmt.Sprintf("🟢 %s #%s · %s · <b>%s تومان</b> · %s\n👤 %s", kind, faInt(o.ID), esc(o.ProductName), faMoney(o.Amount), how, buyer)
	if o.ClientEmail != "" {
		text += " ← <code>" + esc(o.ClientEmail) + "</code>"
	}
	if o.Discount > 0 {
		text += fmt.Sprintf("\n🎟 %s (%s تومان تخفیف)", esc(o.DiscountCode), faMoney(o.Discount))
	}
	b.groupLog(ctx, "orders", text)
}

// doneBy names who decided an order, for a log line ("" when unknown).
func (b *Bot) doneBy(ctx context.Context, by string) string {
	switch {
	case by == "" || by == "telegram":
		return ""
	case by == "darkpay" || by == "darkpay-manual":
		return "DarkPay"
	case strings.HasPrefix(by, "tg:"):
		id, err := strconv.ParseInt(strings.TrimPrefix(by, "tg:"), 10, 64)
		if err != nil {
			return ""
		}
		return esc(b.staffName(ctx, id))
	}
	return "پنل (" + esc(by) + ")"
}

// alertGrace: a node or tunnel must stay down this long before an alert,
// so a short network hiccup (a missed sync, one lost ping) stays quiet.
const alertGrace = 3 * 60

// watchNodes alerts when a node or tunnel has been down for alertGrace,
// and again when it comes back — only if the down alert went out.
func (b *Bot) watchNodes(ctx context.Context) {
	nodes, err := b.Store.Nodes(ctx)
	if err != nil {
		return
	}
	now := b.now().Unix()
	b.mu.Lock()
	first := b.nodeState == nil
	if first {
		b.nodeState = map[string]bool{} // node -> a down alert went out
		b.tunState = map[string]bool{}  // node|tunnel -> a down alert went out
		b.poolLow = map[string]int64{}
	}
	var changes []string
	mins := func(sec int64) string { return faInt((sec + 59) / 60) }
	for _, n := range nodes {
		if n.LastSeen == 0 {
			continue
		}
		down := now - n.LastSeen
		switch {
		case down >= alertGrace && !b.nodeState[n.ID]:
			b.nodeState[n.ID] = true
			if !first {
				changes = append(changes, fmt.Sprintf("🔴 نود <b>%s</b> %s دقیقه است به پنل وصل نیست.\nکاربران روی همین نود با آخرین تنظیمات کار می‌کنند؛ فقط تغییرات تازه و آمار مصرف منتظر می‌مانند.", esc(n.ID), mins(down)))
			}
		case down < alertGrace && b.nodeState[n.ID] && n.Online(b.now()):
			delete(b.nodeState, n.ID)
			changes = append(changes, "🟢 نود <b>"+esc(n.ID)+"</b> دوباره به پنل وصل شد.")
		}
		if !n.Online(b.now()) || n.Host == nil {
			continue
		}
		for _, t := range n.Host.Tunnels {
			key := n.ID + "|" + t.Name
			switch {
			case !t.Up && now-t.Since >= alertGrace && !b.tunState[key]:
				b.tunState[key] = true
				if !first {
					changes = append(changes, fmt.Sprintf("🔴 تونل <b>%s</b> به نود <b>%s</b> %s دقیقه است قطع است.\nکاربرانی که از این تونل وصل می‌شوند الان اتصال ندارند.", esc(t.Name), esc(n.ID), mins(now-t.Since)))
				}
			case t.Up && b.tunState[key]:
				delete(b.tunState, key)
				changes = append(changes, fmt.Sprintf("🟢 تونل <b>%s</b> به نود <b>%s</b> دوباره وصل شد%s.", esc(t.Name), esc(n.ID), tunRTT(" (%.0fms)", t.RTTms)))
			}
			// A BackPack tunnel that is up with less than half of its pooled
			// connections carries users slowly: say so after alertGrace.
			low := t.Up && t.PoolTarget > 0 && t.PoolLive*2 < t.PoolTarget
			switch since, seen := b.poolLow[key]; {
			case low && !seen:
				b.poolLow[key] = now
			case low && since > 0 && now-since >= alertGrace:
				b.poolLow[key] = 0
				if !first {
					changes = append(changes, fmt.Sprintf("🟠 تونل <b>%s</b> به نود <b>%s</b> فقط %s از %s اتصالش برقرار است؛ کاربرانش کند می‌شوند.", esc(t.Name), esc(n.ID), faInt(int64(t.PoolLive)), faInt(int64(t.PoolTarget))))
				}
			case !low && seen:
				delete(b.poolLow, key)
				if since == 0 && t.Up {
					changes = append(changes, fmt.Sprintf("🟢 اتصال‌های تونل <b>%s</b> به نود <b>%s</b> دوباره کامل شد (%s/%s).", esc(t.Name), esc(n.ID), faInt(int64(t.PoolLive)), faInt(int64(t.PoolTarget))))
				}
			}
		}
	}
	b.mu.Unlock()
	for _, c := range changes {
		b.notify(ctx, "nodes", c, nil)
	}
}

func (b *Bot) statusText(ctx context.Context) string {
	o, err := b.Store.Overview(ctx)
	if err != nil {
		return "وضعیت در دسترس نیست."
	}
	nodes, _ := b.Store.Nodes(ctx)
	var lines []string
	now := b.now()
	for _, n := range nodes {
		dot := "🔴"
		if n.Online(now) {
			dot = "🟢"
		}
		extra := ""
		if n.Host != nil {
			extra = fmt.Sprintf(" — CPU %.0f%%، آنلاین %d", n.Host.CPUPercent, n.Host.OnlineUsers)
		}
		lines = append(lines, dot+" "+esc(n.ID)+extra)
		if n.Online(now) && n.Host != nil {
			for _, t := range n.Host.Tunnels {
				if t.Up {
					lines = append(lines, fmt.Sprintf("   ⇄ تونل %s: 🟢%s", esc(t.Name), tunRTT(" %.0fms", t.RTTms)))
				} else {
					lines = append(lines, fmt.Sprintf("   ⇄ تونل %s: 🔴 قطع", esc(t.Name)))
				}
			}
		}
	}
	return fmt.Sprintf("📡 نودها %s/%s آنلاین\n%s\n\n👥 کلاینت فعال %s از %s — آنلاین الان %s\n📶 ترافیک امروز %s",
		faInt(int64(o.NodesOnline)), faInt(int64(o.Nodes)), strings.Join(lines, "\n"), faInt(int64(o.ClientsActive)), faInt(int64(o.Clients)), onlineText(o), gb(o.TrafficToday))
}

// onlineText is everyone online now, with connected shops' share by name:
// "۴۶۷ (tishtar ۴۳۱)".
func onlineText(o hubcore.Overview) string {
	out := faInt(int64(o.OnlineTotal()))
	var parts []string
	for _, x := range o.OnlineShops {
		if x.Online > 0 {
			parts = append(parts, esc(x.Name)+" "+faInt(int64(x.Online)))
		}
	}
	if len(parts) > 0 {
		out += " (" + strings.Join(parts, "، ") + ")"
	}
	return out
}

func (b *Bot) reportText(ctx context.Context) string {
	pending, _ := b.Store.Orders(ctx, b.owner(), "pending", 500)
	done, _ := b.Store.Orders(ctx, b.owner(), "fulfilled", 500)
	dayStart := b.now().Add(-24 * time.Hour).Unix()
	var sold, revenue int64
	for _, o := range done {
		if o.DoneUnix >= dayStart {
			sold++
			revenue += o.Amount
		}
	}
	return fmt.Sprintf("📋 گزارش ۲۴ ساعت اخیر\n\n%s\n\n🛒 تحویل‌شده: %s سفارش — %s تومان\n⏳ در انتظار: %s", b.statusText(ctx), faInt(int64(sold)), money(revenue), faInt(int64(len(pending)))) + b.healthLines(ctx)
}

// dailyReport sends the report once a day at 09:00 Tehran time (05:30 UTC).
func (b *Bot) dailyReport(ctx context.Context) {
	// Every N hours when the owner picked a shorter interval (Settings).
	if h := b.Store.Alerts(ctx).ReportHours; h != 24 {
		last, _ := strconv.ParseInt(b.Store.Setting(ctx, "tg_report_last"), 10, 64)
		if b.now().Unix()-last < int64(h)*3600 {
			return
		}
		_ = b.Store.SetSetting(ctx, "tg_report_last", strconv.FormatInt(b.now().Unix(), 10))
		b.notify(ctx, "reports", b.reportText(ctx), nil)
		return
	}
	now := b.now().UTC()
	if now.Hour() < 5 || now.Hour() == 5 && now.Minute() < 30 {
		return
	}
	day := now.Format("2006-01-02")
	b.mu.Lock()
	if b.lastDaily == "" {
		b.lastDaily = b.Store.Setting(ctx, "tg_daily")
	}
	due := b.lastDaily != day
	if due {
		b.lastDaily = day
	}
	b.mu.Unlock()
	if !due {
		return
	}
	_ = b.Store.SetSetting(ctx, "tg_daily", day)
	b.notify(ctx, "reports", b.reportText(ctx), nil)
}

// scheduledBackup sends the encrypted backup every tg_backup_hours (set in
// the panel; default daily) once a backup password is set.
func (b *Bot) scheduledBackup(ctx context.Context) {
	hrs := b.Store.BackupHours(ctx)
	if hrs <= 0 || b.Store.Setting(ctx, "tg_backup_pass") == "" || len(b.Owners) == 0 {
		return
	}
	last, _ := strconv.ParseInt(b.Store.Setting(ctx, "tg_backup_last"), 10, 64)
	if b.now().Unix()-last < int64(hrs)*3600 {
		return
	}
	// Mark the attempt first: when the HUB is stopped mid-backup (once, killed
	// for memory), a mark set only afterwards made every restart start the
	// backup again, and the HUB went down again and again.
	_ = b.Store.SetSetting(ctx, "tg_backup_last", strconv.FormatInt(b.now().Unix(), 10))
	_ = b.BackupNow(ctx)
}

// BackupNow sends an encrypted backup to every owner and records the result.
func (b *Bot) BackupNow(ctx context.Context) error {
	var first error
	if b.backupToGroup(ctx) {
		_ = b.Store.SetSetting(ctx, "tg_backup_last", strconv.FormatInt(b.now().Unix(), 10))
		_ = b.Store.SetSetting(ctx, "tg_backup_error", "")
		return nil
	}
	for id := range b.Owners {
		if err := b.sendBackup(ctx, id); err != nil && first == nil {
			first = err
		}
	}
	_ = b.Store.SetSetting(ctx, "tg_backup_last", strconv.FormatInt(b.now().Unix(), 10))
	msg := ""
	if first != nil {
		msg = first.Error()
	}
	_ = b.Store.SetSetting(ctx, "tg_backup_error", msg)
	return first
}

// Test sends a short check message to every owner.
func (b *Bot) Test(ctx context.Context) error {
	var first error
	for id := range b.Owners {
		if _, err := b.API.Send(ctx, id, "✅ اتصال ربات به پنل Dark VPN برقرار است.", nil, 0); err != nil && first == nil {
			first = fmt.Errorf("owner %d: %w", id, err)
		}
	}
	return first
}

// Alert tells the owners something from the HUB (a sign-in, a node down, a
// locked-out address): in its topic of the owners' group when there is one,
// else in their private chats. Topic "private" (a secret such as the hidden
// panel address) always goes to the private chats.
func (b *Bot) Alert(ctx context.Context, topic, text string) {
	text = alertCard(text) // plain text from the HUB: title, line, facts
	if topic == "" || topic == hubcore.AlertPrivate {
		b.toOwners(ctx, text, nil)
		return
	}
	b.notify(ctx, topic, text, nil)
}

// Tell sends one customer a message (auto-renew notices and the like).
func (b *Bot) Tell(ctx context.Context, chat int64, text string) {
	_, _ = b.API.Send(ctx, chat, text, &Keyboard{Rows: [][]Button{row(cbBtn("📦 سرویس‌های من", "mine"), cbBtn("👛 کیف پول", "wallet"))}}, 0)
}

const repHelp = `دستورهای نماینده:
/credit — اعتبار و تعداد کلاینت‌ها
/orders — سفارش‌های در انتظار
/client نام — اطلاعات یک کلاینت
/today — کلاینت‌های نیازمند تمدید
/admins — ادمین‌های ربات (فقط خود نماینده)
/invite manager|sales|support — دعوت ادمین جدید`

func roleName(r string) string {
	if strings.HasPrefix(r, "custom:") {
		return "دسترسی سفارشی"
	}
	return map[string]string{"owner": "نماینده", "manager": "مدیر", "sales": "فروش", "support": "پشتیبانی"}[r]
}

func (b *Bot) repMessage(ctx context.Context, chat int64, rep, role, text string) bool {
	cmd, arg, _ := strings.Cut(text, " ")
	arg = strings.TrimSpace(arg)
	p := hubcore.Principal{User: "tg:" + strconv.FormatInt(chat, 10), Role: "rep", RepID: rep}
	can := func(roles ...string) bool {
		for _, r := range roles {
			if r == role {
				return true
			}
		}
		b.send(ctx, chat, "این کار با نقش شما مجاز نیست.", nil)
		return false
	}
	switch strings.SplitN(cmd, "@", 2)[0] {
	case "/help", "/start":
		b.send(ctx, chat, fmt.Sprintf("نقش شما: %s\n\n%s", roleName(role), repHelp), nil)
	case "/credit":
		if !can("owner", "manager", "sales") {
			return true
		}
		reps, _ := b.Store.Reps(ctx)
		for _, r := range reps {
			if r.ID == rep {
				label := "اعتبار حجمی"
				if r.UsageBilling {
					label = "اعتبار مصرفی (فقط ترافیک واقعی کم می‌شود)"
				}
				units := fmt.Sprintf("\nواحد نامحدود: %d", r.UnlimitedUnits)
				if r.UsageBilling {
					units = "" // nothing is charged in units
				}
				b.send(ctx, chat, fmt.Sprintf("💳 <b>%s</b>\n%s: %s%s\nکلاینت‌ها: %d", esc(r.Name), label, gb(r.VolumeCredit), units, r.Clients), nil)
			}
		}
	case "/orders":
		if !can("owner", "manager", "sales") {
			return true
		}
		list, _ := b.Store.Orders(ctx, p, "pending", 20)
		if len(list) == 0 {
			b.send(ctx, chat, "سفارش در انتظاری نیست.", nil)
		}
		for _, o := range list {
			b.send(ctx, chat, b.orderCard(ctx, o), orderButtons(o.ID))
		}
	case "/client":
		c, err := b.Store.ClientByEmail(ctx, arg)
		if err != nil || c.RepID != rep {
			b.send(ctx, chat, "کلاینت پیدا نشد.", nil)
			return true
		}
		b.send(ctx, chat, b.clientCard(c), nil)
	case "/today":
		all, _ := b.Store.Clients(ctx)
		now := b.now().Unix()
		var lines []string
		for _, c := range all {
			if c.RepID != rep || !c.Enabled {
				continue
			}
			used := c.Usage.Up + c.Usage.Down
			if c.EffectiveUntil > now && c.EffectiveUntil-now <= 3*86400 || c.VolumeBytes > 0 && used*10 >= c.VolumeBytes*9 {
				lines = append(lines, "• "+esc(clientLabel(c, now))+" — "+gb(used))
			}
		}
		if len(lines) == 0 {
			b.send(ctx, chat, "✅ امروز کلاینتی نیازمند تمدید نیست.", nil)
			return true
		}
		b.send(ctx, chat, "📋 <b>کارهای امروز</b> — نیازمند تمدید (۳ روز یا ۹۰٪ حجم):\n"+strings.Join(lines, "\n"), nil)
	case "/invite":
		if !can("owner") {
			return true
		}
		code, err := b.Store.NewTgAdminInvite(ctx, rep, arg)
		if err != nil {
			b.send(ctx, chat, "نقش را بنویسید: /invite manager یا sales یا support", nil)
			return true
		}
		bot := b.Store.ManageBotFor(ctx, rep)
		b.send(ctx, chat, fmt.Sprintf("لینک دعوت نقش «%s» (یک‌بار مصرف، ۱ ساعت):\nhttps://t.me/%s?start=adm_%s", roleName(arg), esc(bot), code), nil)
	case "/admins":
		if !can("owner") {
			return true
		}
		list, _ := b.Store.TgRepAdmins(ctx, rep)
		if len(list) == 0 {
			b.send(ctx, chat, "ادمینی ندارید. با /invite دعوت کنید.", nil)
			return true
		}
		kb := &Keyboard{}
		var lines []string
		for _, a := range list {
			lines = append(lines, fmt.Sprintf("• %s — %s", esc(a.Name), roleName(a.Role)))
			kb.Rows = append(kb.Rows, []Button{{Text: "حذف " + a.Name, Data: "radm:" + strconv.FormatInt(a.ChatID, 10)}})
		}
		b.send(ctx, chat, "👥 ادمین‌های ربات:\n"+strings.Join(lines, "\n"), kb)
	default:
		return false
	}
	return true
}

func firstOr(f []string, i int) string {
	if i < len(f) {
		return f[i]
	}
	return ""
}

// scheduledDrill restores the backup into a throwaway copy once a week and
// tells the owner whether it really comes back.
func (b *Bot) scheduledDrill(ctx context.Context) {
	if b.Seller != "" || b.Store.Setting(ctx, "tg_backup_pass") == "" {
		return
	}
	if last := b.Store.LastDrill(ctx); b.now().Unix()-last.Unix < 7*86400 {
		return
	}
	r := b.Store.BackupDrill(ctx, b.Store.Setting(ctx, "tg_backup_pass"))
	b.notify(ctx, "backups", drillText(r), nil)
}

func drillText(r hubcore.DrillResult) string {
	if !r.OK {
		return "🔴 <b>آزمایش بازیابی بکاپ ناموفق بود</b>\n" + esc(r.Error) + "\n\nبکاپ فعلی ممکن است قابل بازیابی نباشد؛ از پنل ← تنظیمات ← بکاپ دوباره امتحان کنید."
	}
	c := r.Counts["clients"]
	return fmt.Sprintf("✅ <b>آزمایش بازیابی بکاپ موفق بود</b>\nبکاپ کامل (%s) روی یک کپی جدا بازیابی شد: %s کاربر، %s نود و %s نماینده سالم برگشتند، کلیدهای هاب هم کامل بود (%s ثانیه).",
		gb(int64(r.Bytes)), faInt(c[1]), faInt(r.Counts["nodes"][1]), faInt(r.Counts["reps"][1]), faInt((r.Millis+999)/1000))
}

// tunRTT formats a tunnel's ping time; a tunnel with no interface to ping
// (Max Dark Tunnel over TCP or SSH) has none to show.
func tunRTT(format string, ms float64) string {
	if ms <= 0 {
		return ""
	}
	return fmt.Sprintf(format, ms)
}
