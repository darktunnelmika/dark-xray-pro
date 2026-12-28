package tgbot

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Selling reseller panels and panel top-ups from the owner's main bot.
// Buttons start with "P:"; typed answers are awaited under "P:…".
//
//	customer:  P:buy → P:pk:<pkg> → username → card + receipt photo
//	reseller:  P:buy → P:pk:<pkg> → card + receipt photo
//	owner:     P:ok:<id> / P:no:<id> on the receipt, P:cfg… for the settings

var panelNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,23}$`)

// repSaleOn reports whether this bot sells panels: the main bot when the
// owner turned the sale on, a reseller's bot when the owner allowed it the
// resale (resale.go) and the reseller has it on.
func (b *Bot) repSaleOn(ctx context.Context) bool {
	if b.Seller != "" {
		return b.Store.ResaleOn(ctx, b.Seller)
	}
	return b.Store.RepSale(ctx).Enabled
}

// salePackages are the packages on sale in this bot, at its prices (with
// the seller's banner discount, if one runs).
func (b *Bot) salePackages(ctx context.Context) []hubcore.RepPackage {
	out := []hubcore.RepPackage{}
	for _, p := range b.Store.PackagesFor(ctx, b.Seller) {
		p.Price, _ = b.Store.PanelPrice(ctx, b.Seller, p)
		out = append(out, p)
	}
	return out
}

// newPanelPackages are the ones a new panel can be bought with: not those
// that only charge a panel (hubcore/pkgmarks.go).
func (b *Bot) newPanelPackages(ctx context.Context) []hubcore.RepPackage {
	return b.Store.ForNewPanel(ctx, b.salePackages(ctx))
}

// smallTopupLine tells a buyer of a new panel that charging it later does
// not take a package as large as the first one, when that is so.
func (b *Bot) smallTopupLine(ctx context.Context) string {
	only := b.Store.TopupOnlyPackages(ctx)
	var least int64
	for _, p := range b.salePackages(ctx) {
		if only[p.ID] && (least == 0 || p.GB < least) {
			least = p.GB
		}
	}
	if least == 0 {
		return ""
	}
	return fmt.Sprintf("• شارژهای بعدی با بسته‌های کوچک‌تر هم ممکن است (از %s).\n", gbWord(least))
}

// promoLine is the seller's panel-sale banner as one line of the bot's text.
func (b *Bot) promoLine(ctx context.Context) string {
	p := b.Store.PanelPromoFor(ctx, b.Seller)
	if !p.Live(b.now().Unix()) || (p.Title == "" && p.Percent == 0) {
		return ""
	}
	t := "🎉 <b>" + esc(p.Title) + "</b>"
	if p.Title == "" {
		t = "🎉"
	}
	if p.Percent > 0 {
		t += fmt.Sprintf(" — %s٪ تخفیف روی همهٔ بسته‌ها", faInt(p.Percent))
	}
	return t + "\n\n"
}

// saleApprover reports whether the chat approves this bot's panel orders.
func (b *Bot) saleApprover(ctx context.Context, chat int64) bool {
	if b.Seller == "" {
		return b.Owners[chat]
	}
	role := b.roleOn(ctx, chat, b.Seller)
	return role != "" && repCan(role, "orders")
}

// repSaleBuyer is the reseller this chat buys a top-up for ("" = a customer
// buying a new panel). Bot admins of a reseller and sub-sellers buy nothing.
func (b *Bot) repSaleBuyer(ctx context.Context, chat int64) (rep string, ok bool) {
	rep = b.Store.TgRep(ctx, chat)
	r, _ := b.Store.TgRepRole(ctx, chat)
	if b.Seller != "" {
		// A reseller's bot: the reseller and its bot admins buy nothing here.
		if b.roleOn(ctx, chat, b.Seller) != "" {
			return rep, false
		}
		return rep, true
	}
	// The main bot: a chat that only helps run someone else's panel buys nothing.
	if rep == "" && r != "" {
		return "", false
	}
	return rep, true
}

// salePanels are the chat's panels this bot can top up: in a reseller's bot
// the ones it sold or was named the seller of, in the main bot the rest.
func (b *Bot) salePanels(ctx context.Context, chat int64) []string {
	var out []string
	for _, p := range b.Store.ChatPanels(ctx, chat) {
		if b.Store.SellerOfPanel(ctx, p) == b.Seller {
			out = append(out, p)
		}
	}
	return out
}

// repSaleButton is the menu button for this chat, if the sale is on.
func (b *Bot) repSaleButton(ctx context.Context, chat int64) (Button, bool) {
	if !b.repSaleOn(ctx) {
		return Button{}, false
	}
	rep, ok := b.repSaleBuyer(ctx, chat)
	if !ok {
		return Button{}, false
	}
	if rep != "" && len(b.salePanels(ctx, chat)) > 0 {
		return cbBtn("🤝 پنل نمایندگی (خرید / شارژ)", "P:buy"), true
	}
	return cbBtn("🤝 پنل نمایندگی", "P:buy"), true
}

func (b *Bot) repSaleCallback(ctx context.Context, q *CallbackQuery) bool {
	if !strings.HasPrefix(q.Data, "P:") {
		return false
	}
	chat := q.From.ID
	parts := strings.Split(strings.TrimPrefix(q.Data, "P:"), ":")
	arg := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	switch parts[0] {
	case "cfg":
		if !b.Owners[chat] || b.Seller != "" {
			return true
		}
	case "ok", "no":
		if !b.saleApprover(ctx, chat) {
			return true
		}
	}
	switch parts[0] {
	case "bill": // P:bill:<order>:<u|v>: the type of the panel being bought
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		if err := b.Store.SetRepOrderBilling(ctx, id, chat, arg(2) == "u"); err != nil {
			b.send(ctx, chat, "این سفارش دیگر قابل تغییر نیست.", nil)
			return true
		}
		if o, err := b.Store.RepOrderByID(ctx, id); err == nil {
			text, kb := b.repSaleCard(ctx, o)
			b.send(ctx, chat, text, kb)
		}
	case "buy":
		b.takeAwait(chat)
		b.repSaleList(ctx, chat)
	case "new":
		b.takeAwait(chat)
		b.repSalePackages(ctx, chat, "")
	case "tp":
		b.takeAwait(chat)
		b.repSalePackages(ctx, chat, arg(1))
	case "pk":
		b.repSalePick(ctx, chat, userName(&q.From), arg(1))
	case "tk":
		b.repSaleTopup(ctx, chat, userName(&q.From), arg(1), arg(2))
	case "ok", "no":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		b.repSaleDecide(ctx, chat, id, parts[0] == "ok")
	case "cfg":
		b.takeAwait(chat)
		b.repSaleConfig(ctx, chat, parts[1:])
	case "mk", "mp", "mc", "mcp", "ml", "mt", "mtp", "mtc", "mgo":
		b.repMake(ctx, chat, parts) // a special reseller's own panels (repmake.go)
	case "w":
		b.takeAwait(chat)
		b.repWallet(ctx, chat)
	case "wt":
		b.repWalletAsk(ctx, chat)
	case "wp":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		b.repBillPay(ctx, chat, id)
	}
	return true
}

func userName(u *User) string {
	if u == nil {
		return ""
	}
	return strings.TrimSpace(u.FirstName)
}

func pkgLine(p hubcore.RepPackage) string {
	return fmt.Sprintf("%s — %s تومان", gbWord(p.GB), faMoney(p.Price))
}

func gbWord(n int64) string {
	if n >= 1024 && n%1024 == 0 {
		return fmt.Sprintf("%s ترابایت", faInt(n/1024))
	}
	return fmt.Sprintf("%s گیگ", faInt(n))
}

func (b *Bot) repSaleList(ctx context.Context, chat int64) {
	if !b.repSaleOn(ctx) {
		b.send(ctx, chat, "فروش پنل نمایندگی فعلاً فعال نیست.", homeKB)
		return
	}
	if _, ok := b.repSaleBuyer(ctx, chat); !ok {
		b.send(ctx, chat, "خرید پنل از این ربات برای حساب‌های مدیریت همین ربات نیست.", homeKB)
		return
	}
	panels := b.salePanels(ctx, chat)
	if len(panels) == 0 {
		b.repSalePackages(ctx, chat, "")
		return
	}
	var sb strings.Builder
	sb.WriteString("🤝 <b>پنل‌های نمایندگی شما</b>\n" + line + "\n")
	kb := &Keyboard{Rows: [][]Button{row(cbBtn("➕ خرید پنل جدید", "P:new"))}}
	for _, p := range panels {
		fmt.Fprintf(&sb, "• <code>%s</code> — اعتبار: <b>%s</b>\n", esc(p), gb(b.Store.RepCredit(ctx, p)))
		kb.Rows = append(kb.Rows, row(cbBtn("💳 شارژ "+p, "P:tp:"+p)))
	}
	sb.WriteString("\nیک پنل تازه بخرید یا یکی از پنل‌هایتان را شارژ کنید.")
	kb.Rows = append(kb.Rows, row(cbBtn("« منوی اصلی", "home")))
	b.send(ctx, chat, sb.String(), kb)
}

// repSalePackages lists the packages: for a new panel when rep is "",
// otherwise to top up that panel of the chat's.
func (b *Bot) repSalePackages(ctx context.Context, chat int64, rep string) {
	if !b.repSaleOn(ctx) {
		b.send(ctx, chat, "فروش پنل نمایندگی فعلاً فعال نیست.", homeKB)
		return
	}
	if _, ok := b.repSaleBuyer(ctx, chat); !ok {
		return
	}
	back := "home"
	if len(b.salePanels(ctx, chat)) > 0 {
		back = "P:buy"
	}
	var text string
	kb := &Keyboard{}
	if rep != "" {
		if !b.ownsPanel(ctx, chat, rep) {
			b.repSaleList(ctx, chat)
			return
		}
		text = fmt.Sprintf("💳 <b>شارژ پنل نمایندگی</b>\n%s\nپنل: <code>%s</code>\nاعتبار فعلی: <b>%s</b>\n\nیک بسته را انتخاب کنید:", line, esc(rep), gb(b.Store.RepCredit(ctx, rep)))
		for _, p := range b.salePackages(ctx) {
			kb.Rows = append(kb.Rows, row(cbBtn(pkgLine(p), "P:tk:"+rep+":"+p.ID)))
		}
	} else {
		text = "🤝 <b>خرید پنل نمایندگی</b>\n" + line + "\n" + b.promoLine(ctx) + "با پنل نمایندگی برای مشتری‌های خودتان سرویس می‌سازید و تمدید می‌کنید؛ هر سرویس از اعتبار حجمی پنل شما کم می‌شود.\n" +
			panelFacts(b.newPanelPackages(ctx), b.Seller == "") + b.smallTopupLine(ctx) + "\nیک بسته را انتخاب کنید:"
		for _, p := range b.newPanelPackages(ctx) {
			kb.Rows = append(kb.Rows, row(cbBtn(pkgLine(p), "P:pk:"+p.ID)))
		}
		kb.Rows = append(kb.Rows, row(cbBtn("💬 سؤال قبل از خرید", "support")))
	}
	kb.Rows = append(kb.Rows, row(cbBtn("« بازگشت", back)))
	b.send(ctx, chat, text, kb)
}

// panelFacts answers what people ask before they buy a panel (the main
// bot's tickets: "what are the terms?", "is the number of users
// unlimited?"). Only what holds for every package on sale is said; ownBot
// is the main bot, whose panels come with a sales bot of their own.
func panelFacts(pkgs []hubcore.RepPackage, ownBot bool) string {
	if len(pkgs) == 0 {
		return ""
	}
	every := func(ok func(hubcore.RepPackage) bool) bool {
		for _, p := range pkgs {
			if !ok(p) {
				return false
			}
		}
		return true
	}
	var sb strings.Builder
	add := func(t string) { sb.WriteString("\n• " + t) }
	if every(func(p hubcore.RepPackage) bool { return p.MaxClients == 0 }) {
		add("تعداد کاربر نامحدود است؛ فقط حجم حساب می‌شود.")
	}
	add("دو نوع پنل دارید: «حجمی» (حجم هر سرویس همان لحظهٔ ساخت کم می‌شود) و «مصرفی» (فقط ترافیکی که مشتری‌ها واقعاً مصرف می‌کنند کم می‌شود). بعد از انتخاب بسته یکی را برمی‌دارید و بعداً هم عوض می‌شود.")
	if every(func(p hubcore.RepPackage) bool { return p.RefundUnused && p.CanDelete }) {
		add("سرویسی را که حذف کنید، حجم مصرف‌نشده‌اش به اعتبارتان برمی‌گردد.")
	}
	if every(func(p hubcore.RepPackage) bool { return p.Days == 0 }) {
		add("اعتبار پنل تاریخ انقضا ندارد.")
	}
	if ownBot {
		add("ربات فروش با اسم و برند خودتان، و مدیریت پنل داخل همین تلگرام.")
	}
	add("هر وقت بخواهید از همین ربات دوباره شارژ می‌کنید.")
	return sb.String() + "\n"
}

func (b *Bot) ownsPanel(ctx context.Context, chat int64, rep string) bool {
	for _, p := range b.salePanels(ctx, chat) {
		if p == rep {
			return true
		}
	}
	return false
}

// repSalePick starts the order for a new panel: the username comes next.
func (b *Bot) repSalePick(ctx context.Context, chat int64, name, pkg string) {
	if !b.repSaleOn(ctx) {
		b.send(ctx, chat, "فروش پنل نمایندگی فعلاً فعال نیست.", homeKB)
		return
	}
	if _, ok := b.repSaleBuyer(ctx, chat); !ok {
		return
	}
	if err := b.Store.CheckPanelCaps(ctx, b.Seller, chat); err != nil { // before asking for a name
		b.send(ctx, chat, panelCapText(err), &Keyboard{Rows: [][]Button{row(cbBtn("« بازگشت", "P:buy"))}})
		return
	}
	if b.Store.TopupOnlyPackages(ctx)[pkg] { // an old button or a link: before asking for a name
		b.send(ctx, chat, "این بسته فقط برای شارژ پنل است؛ برای پنل تازه یکی از بسته‌های خرید پنل را انتخاب کنید.", &Keyboard{Rows: [][]Button{row(cbBtn("« بسته‌های خرید پنل", "P:new"))}})
		return
	}
	b.setAwait(chat, "P:name:"+pkg)
	b.send(ctx, chat, "✍️ یک <b>نام کاربری</b> برای پنل تازه بفرستید.\nحروف کوچک انگلیسی و عدد، ۳ تا ۲۴ حرف (مثلاً <code>ali-shop</code>).", &Keyboard{Rows: [][]Button{row(cbBtn("« بازگشت", "P:new"))}})
}

// repSaleTopup starts the order that tops up one of the chat's panels.
func (b *Bot) repSaleTopup(ctx context.Context, chat int64, name, rep, pkg string) {
	if !b.repSaleOn(ctx) {
		b.send(ctx, chat, "فروش پنل نمایندگی فعلاً فعال نیست.", homeKB)
		return
	}
	if _, ok := b.repSaleBuyer(ctx, chat); !ok || !b.ownsPanel(ctx, chat, rep) {
		return
	}
	b.repSaleOpen(ctx, chat, name, rep, "", pkg)
}

// repSaleOpen creates the order and shows the card to pay to.
func (b *Bot) repSaleOpen(ctx context.Context, chat int64, buyer, rep, name, pkg string) {
	o, err := b.Store.CreateRepOrder(ctx, b.Seller, chat, buyer, rep, name, pkg)
	if err != nil {
		msg := "ثبت سفارش ممکن نشد. دوباره تلاش کنید."
		if strings.Contains(err.Error(), "username is taken") {
			b.setAwait(chat, "P:name:"+pkg)
			msg = "این نام کاربری گرفته شده یا معتبر نیست. نام دیگری بفرستید:"
		} else if t := panelCapText(err); t != "" {
			msg = t
		}
		b.send(ctx, chat, msg, &Keyboard{Rows: [][]Button{row(cbBtn("« بازگشت", "P:buy"))}})
		return
	}
	b.setAwait(chat, "P:receipt:"+strconv.FormatInt(o.ID, 10))
	text, kb := b.repSaleCard(ctx, o)
	b.send(ctx, chat, text, kb)
}

// billingWord names how a panel pays for what it sells.
func billingWord(usage bool) string {
	if usage {
		return "📊 مصرفی"
	}
	return "📦 حجمی"
}

// repSaleCard is an order's card: what to pay, where, and (a new panel)
// the panel type the buyer picks.
func (b *Bot) repSaleCard(ctx context.Context, o hubcore.RepOrder) (string, *Keyboard) {
	c := b.Store.CardFor(ctx, b.Seller)
	var sb strings.Builder
	title := "🤝 <b>خرید پنل نمایندگی"
	if o.Kind == "topup" {
		title = "💳 <b>شارژ پنل نمایندگی"
	}
	fmt.Fprintf(&sb, "%s #%s</b>\n%s\nپنل: <code>%s</code>\nبسته: <b>%s</b>\n💳 مبلغ: <b>%s تومان</b>\n\n", title, faInt(o.ID), line, esc(o.RepID), gbWord(o.GB), faMoney(o.Price))
	kb := &Keyboard{}
	box, inv, dp := b.darkpayBox(ctx, o.Chat, hubcore.RepOrderRef(o.ID), hubcore.RepOrderTitle(o), o.Price)
	if dp {
		sb.WriteString(box + "\n")
		if inv.State == "open" {
			kb.Rows = append(kb.Rows, darkpayCopyRow(inv))
		}
	} else {
		fmt.Fprintf(&sb, "مبلغ را به این کارت واریز کنید (روی شماره بزنید تا کپی شود):\n<code>%s</code>\n", groupCard(c.Number))
		if c.Holder != "" || c.Bank != "" {
			fmt.Fprintf(&sb, "%s\n", esc(strings.TrimSpace(c.Holder+" "+c.Bank)))
		}
	}
	if o.Kind == "new" {
		usage := o.Billing == "usage"
		fmt.Fprintf(&sb, "\n<b>نوع پنل: %s</b>\n", billingWord(usage))
		if usage {
			sb.WriteString("ساختن کاربر چیزی کم نمی‌کند؛ فقط ترافیکی که کاربرهایتان واقعاً مصرف می‌کنند از اعتبار کم می‌شود. با تمام شدن اعتبار، فروش بسته و کاربرها قطع می‌شوند تا شارژ کنید.\n")
		} else {
			sb.WriteString("هر کاربری که می‌سازید، کل حجمش همان لحظه از اعتبار کم می‌شود.\n")
		}
		if o.Terms.AllowUnlimited {
			sb.WriteString("فروش نامحدود هم دارد.\n")
		}
		sb.WriteString("<i>بعداً هم می‌توانید نوع پنل را عوض کنید.</i>\n")
		id := strconv.FormatInt(o.ID, 10)
		vol, use := "📦 حجمی", "📊 مصرفی"
		if usage {
			use = "✅ " + use
		} else {
			vol = "✅ " + vol
		}
		kb.Rows = append(kb.Rows, row(cbBtn(vol, "P:bill:"+id+":v"), cbBtn(use, "P:bill:"+id+":u")))
	}
	if dp {
		sb.WriteString("\n📸 اگر مبلغ دیگری زدید، <b>عکس رسید</b> را همین‌جا بفرستید.")
	} else {
		sb.WriteString("\n📸 سپس <b>عکس رسید</b> را همین‌جا بفرستید. بعد از تأیید، پنل شما آماده می‌شود.")
	}
	kb.Rows = append(kb.Rows, row(cbBtn("« منوی اصلی", "home")))
	return sb.String(), kb
}

// repSaleInput takes a typed answer awaited under "P:…". It reports whether
// it used the text.
func (b *Bot) repSaleInput(ctx context.Context, m *Message, what, text string) bool {
	chat := m.Chat.ID
	if b.mkInput(ctx, chat, what, text) {
		return true
	}
	rest := strings.TrimPrefix(what, "P:")
	switch {
	case strings.HasPrefix(rest, "name:"):
		pkg := strings.TrimPrefix(rest, "name:")
		name := strings.ToLower(strings.TrimSpace(text))
		if !panelNameRE.MatchString(name) {
			b.setAwait(chat, what)
			b.send(ctx, chat, "نام کاربری باید ۳ تا ۲۴ حرف از حروف کوچک انگلیسی، عدد، خط تیره یا نقطه باشد. دوباره بفرستید:", &Keyboard{Rows: [][]Button{row(cbBtn("« بازگشت", "P:buy"))}})
			return true
		}
		b.repSaleOpen(ctx, chat, userName(m.From), "", name, pkg)
		return true
	case rest == "wamt":
		b.repWalletOpen(ctx, chat, userName(m.From), text)
		return true
	case strings.HasPrefix(rest, "receipt:"):
		b.setAwait(chat, what)
		b.send(ctx, chat, "📸 لطفاً <b>عکس رسید</b> را بفرستید (نه متن).", nil)
		return true
	case rest == "pkg":
		if !b.Owners[chat] {
			return false
		}
		b.repSaleAddPackage(ctx, chat, text)
		return true
	case rest == "wtb":
		if !b.Owners[chat] || b.Seller != "" {
			return false
		}
		n, ok := parseNum(text)
		sale := b.Store.RepSale(ctx)
		if !ok || n < 0 {
			b.setAwait(chat, what)
			b.send(ctx, chat, "فقط یک عدد به تومان بفرستید (۰ = فروش پنل نماینده‌ها خاموش).", &Keyboard{Rows: [][]Button{back("P:cfg")}})
			return true
		}
		sale.WholesaleTB = n
		if err := b.Store.PutRepSale(ctx, sale); err != nil {
			b.send(ctx, chat, "ذخیره نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("P:cfg")}})
			return true
		}
		b.repSaleConfig(ctx, chat, nil)
		return true
	case strings.HasPrefix(rest, "pv:"):
		if !b.Owners[chat] {
			return false
		}
		f := strings.SplitN(strings.TrimPrefix(rest, "pv:"), ":", 2)
		if len(f) != 2 {
			return false
		}
		b.repSaleSetValue(ctx, chat, what, f[0], f[1], text)
		return true
	}
	return false
}

// repSaleReceipt takes the receipt photo of a panel order.
func (b *Bot) repSaleReceipt(ctx context.Context, chat int64, name string, ph photoRef, await string) bool {
	fileID := ph.ID
	var id int64
	if v, ok := strings.CutPrefix(await, "P:receipt:"); ok {
		id, _ = strconv.ParseInt(v, 10, 64)
	} else if await != "" {
		return false // another flow is waiting for its own photo
	} else if id, _ = b.Store.AwaitingRepReceipt(ctx, b.Seller, chat); id == 0 {
		return false
	}
	if o, err := b.Store.RepOrderByID(ctx, id); err != nil || o.Seller != b.Seller {
		return false
	}
	o, err := b.Store.AttachRepReceipt(ctx, id, chat, fileID)
	if err != nil {
		return false
	}
	b.takeAwait(chat)
	if !b.receiptOnce("p:" + strconv.FormatInt(o.ID, 10)) {
		return true
	}
	b.send(ctx, chat, fmt.Sprintf("✅ رسید سفارش <b>#%s</b> دریافت شد.\nبعد از بررسی، نتیجه همین‌جا برایتان می‌آید.", faInt(o.ID)), homeKB)
	sid := strconv.FormatInt(o.ID, 10)
	kb := b.withStray(ctx, o.Seller, hubcore.RepOrderRef(o.ID), &Keyboard{Rows: [][]Button{row(cbBtn("✅ تأیید و تحویل", "P:ok:"+sid), cbBtn("❌ رد", "P:no:"+sid))}})
	if o.Kind == "wallet" {
		caption := notice("💼 رسید شارژ کیف پول نماینده · #"+faInt(o.ID), fact("👤", "نماینده", person(name, "", chat)), fact("🆔", "پنل", "<code>"+esc(o.RepID)+"</code>"),
			fact("💳", "مبلغ", "<b>"+faMoney(o.Price)+" تومان</b>"), tip("مبلغ را با حساب خود تطبیق دهید، بعد تأیید یا رد کنید."))
		if notes := b.receiptNotes(ctx, o.Seller, "p:"+sid, chat, ph); notes != "" {
			caption += "\n\n" + notes
		}
		b.notifyReceipt(ctx, fileID, caption, kb)
		return true
	}
	kind := "🤝 رسید خرید پنل نمایندگی · #"
	if o.Kind == "topup" {
		kind = "💳 رسید شارژ پنل نمایندگی · #"
	}
	cost, check := "", tip("مبلغ را با حساب خود تطبیق دهید، بعد تأیید یا رد کنید.")
	if o.Seller != "" {
		cost = fact("🏷", "قیمت عمدهٔ شما", "<b>"+faMoney(o.Cost)+"</b> · سود: <b>"+faMoney(o.Price-o.Cost)+" تومان</b>")
		check = tip("با تأیید، قیمت عمده از کیف پولتان در پنل اصلی کم می‌شود. مبلغ را با حساب خود تطبیق دهید.")
	}
	caption := notice(kind+faInt(o.ID), fact("👤", "خریدار", person(name, "", chat)), fact("🆔", "پنل", "<code>"+esc(o.RepID)+"</code>"),
		fact("📦", "بسته", "<b>"+gbWord(o.GB)+"</b>"), panelTypeFact(o), fact("💳", "مبلغ", "<b>"+faMoney(o.Price)+" تومان</b>"), cost, check)
	if notes := b.receiptNotes(ctx, o.Seller, "p:"+sid, chat, ph); notes != "" {
		caption += "\n\n" + notes // a receipt sent before for another payment
	}
	b.notifyReceipt(ctx, fileID, caption, kb)
	return true
}

// repSaleTopic: reseller-panel payments are logged with the resellers in
// the main bot's group, with the orders in a reseller's own group.
func (b *Bot) repSaleTopic() string {
	if b.Seller == "" {
		return "reps"
	}
	return "orders"
}

// repOrderWhat names a reseller-panel payment for a log line.
func repOrderWhat(o hubcore.RepOrder) string {
	switch o.Kind {
	case "wallet":
		return "شارژ کیف پول نماینده #" + faInt(o.ID) + " (" + esc(o.RepID) + ")"
	case "topup":
		return "شارژ پنل #" + faInt(o.ID) + " (" + esc(o.RepID) + "، " + gbWord(o.GB) + ")"
	}
	return "خرید پنل نمایندگی #" + faInt(o.ID) + " (" + esc(o.RepID) + "، " + gbWord(o.GB) + ")"
}

// repSaleDecide approves or rejects a reseller-panel order. chat is the
// staff member who pressed the button, 0 for DarkPay (nobody to answer). It
// reports whether the order was delivered.
func (b *Bot) repSaleDecide(ctx context.Context, chat, id int64, approve bool) bool {
	if o, err := b.Store.RepOrderByID(ctx, id); err != nil || o.Seller != b.Seller {
		b.tellApprover(ctx, chat, "این سفارش پیدا نشد.", nil)
		return false
	}
	if !approve {
		o, err := b.Store.RejectRepOrder(ctx, "telegram", id)
		if err != nil {
			b.tellApprover(ctx, chat, "این سفارش قبلاً بررسی شده است.", nil)
			return false
		}
		b.logPaid(ctx, b.repSaleTopic(), chat, false, repOrderWhat(o), o.Price)
		b.tellApprover(ctx, chat, fmt.Sprintf("❌ سفارش #%s رد شد.", faInt(o.ID)), nil)
		b.send(ctx, o.Chat, fmt.Sprintf("❌ رسید سفارش <b>#%s</b> تأیید نشد. اگر اشتباهی شده، با پشتیبانی در تماس باشید.", faInt(o.ID)), homeKB)
		return false
	}
	actor := "telegram"
	if chat == 0 {
		actor = "darkpay"
	}
	res, err := b.Store.ApproveRepOrder(ctx, actor, b.Seller, id)
	if err != nil {
		msg := "تحویل نشد: " + esc(faErr(err))
		var kb *Keyboard
		if errors.Is(err, hubcore.ErrFunds) && strings.Contains(err.Error(), "the account would pass the debt limit") {
			o, _ := b.Store.RepOrderByID(ctx, id)
			msg = fmt.Sprintf("⛔️ <b>سقف بدهی حساب اعتباری شما پر شده است.</b>\nسقف: <b>%s تومان</b>\nقیمت عمدهٔ این سفارش: <b>%s تومان</b>\n\nبخشی از بدهی را بپردازید یا کیف پول را شارژ کنید، بعد دوباره «تأیید» را بزنید. سفارش منتظر می‌ماند.",
				faMoney(b.Store.ResaleOf(ctx, b.Seller).DebtCap), faMoney(o.Cost))
			kb = b.walletLinkKB(ctx)
		} else if errors.Is(err, hubcore.ErrFunds) {
			o, _ := b.Store.RepOrderByID(ctx, id)
			msg = fmt.Sprintf("⛔️ <b>موجودی کیف پول شما در پنل اصلی کافی نیست.</b>\nقیمت عمدهٔ این سفارش: <b>%s تومان</b>\nموجودی شما: <b>%s تومان</b>\n\nاول کیف پول را شارژ کنید، بعد دوباره «تأیید» را بزنید. سفارش منتظر می‌ماند.",
				faMoney(o.Cost), faMoney(b.Store.RepWallet(ctx, b.Seller)))
			if rs := b.Store.ResaleOf(ctx, b.Seller); rs.Credit && rs.DebtCap > 0 && strings.Contains(err.Error(), "debt limit") {
				msg += fmt.Sprintf("\n\nسقف بدهی فروش اعتباری شما <b>%s تومان</b> است و با این سفارش رد می‌شود؛ فاکتورهای باز را بپردازید یا کیف پول را شارژ کنید.", faMoney(rs.DebtCap))
			}
			kb = b.walletLinkKB(ctx)
		} else if strings.Contains(err.Error(), "overdue bill") {
			msg = "⛔️ یک فاکتور شما از مهلتش گذشته و پرداخت نشده است. تا پرداخت آن، فروش پنل و ساخت و تمدید کاربر قفل است."
			kb = b.walletLinkKB(ctx)
		} else if strings.Contains(err.Error(), "already decided") {
			msg = "این سفارش قبلاً بررسی شده است."
		} else if strings.Contains(err.Error(), "is taken now") {
			msg = "نام کاربری این سفارش در این فاصله گرفته شده است. سفارش را رد کنید تا خریدار دوباره با نام دیگری ثبت کند."
		}
		b.tellApprover(ctx, chat, msg, kb)
		return false
	}
	o := res.Order
	b.logPaid(ctx, b.repSaleTopic(), chat, true, repOrderWhat(o), o.Price)
	if o.Kind == "wallet" {
		b.tellApprover(ctx, chat, fmt.Sprintf("✅ کیف پول <code>%s</code> به مبلغ %s تومان شارژ شد. موجودی: %s تومان.", esc(o.RepID), faMoney(o.Price), faMoney(res.Wallet)), nil)
		msg := fmt.Sprintf("✅ <b>کیف پول شما شارژ شد</b>\n%s\nمبلغ: %s تومان\nموجودی: <b>%s تومان</b>", line, faMoney(o.Price), faMoney(res.Wallet))
		for _, id := range res.Settled {
			msg += fmt.Sprintf("\n🧾 فاکتور #%s از کیف پول پرداخت شد.", faInt(id))
		}
		b.send(ctx, o.Chat, msg, &Keyboard{Rows: [][]Button{row(cbBtn("💼 کیف پول", "P:w"))}})
		return true
	}
	if o.Seller != "" {
		pay := fmt.Sprintf("قیمت عمده (%s تومان) از کیف پول شما کم شد.", faMoney(o.Cost))
		var kb *Keyboard
		if res.Debt != 0 {
			pay = fmt.Sprintf("💳 قیمت عمده (<b>%s تومان</b>) به حساب اعتباری شما اضافه شد.", faMoney(o.Cost))
			if a, err := b.Store.RepAccountOf(ctx, o.Seller); err == nil {
				pay += debtLine(a)
			}
			kb = b.walletLinkKB(ctx)
		} else if res.Bill != 0 {
			pay = fmt.Sprintf("⚠️ موجودی کیف پول کافی نبود؛ <b>فاکتور #%s</b> به مبلغ <b>%s تومان</b> صادر شد و تا <b>۲۴ ساعت</b> باید پرداخت شود. بعد از مهلت، فروش و ساخت کاربر تا پرداخت قفل می‌شود.", faInt(res.Bill), faMoney(o.Cost))
			kb = b.walletLinkKB(ctx)
		}
		b.tellApprover(ctx, chat, pay, kb)
	}
	if o.Kind == "topup" {
		b.tellApprover(ctx, chat, fmt.Sprintf("✅ سفارش #%s تحویل شد: %s به پنل <code>%s</code> اضافه شد.", faInt(o.ID), gbWord(o.GB), esc(o.RepID)), nil)
		extra := ""
		if res.Converted {
			extra = "\n\n🎉 پنل تستی شما <b>دائمی</b> شد و همهٔ کاربرهایش دوباره روشن شدند."
		}
		b.send(ctx, o.Chat, fmt.Sprintf("✅ <b>پنل شما شارژ شد</b>\n%s\n%s اضافه شد.\nاعتبار فعلی: <b>%s</b>%s", line, gbWord(o.GB), gb(b.Store.RepCredit(ctx, o.RepID)), extra), homeKB)
		return true
	}
	b.tellApprover(ctx, chat, fmt.Sprintf("✅ سفارش #%s تحویل شد: پنل <code>%s</code> با %s اعتبار ساخته شد.", faInt(o.ID), esc(o.RepID), gbWord(o.GB)), nil)
	tail := "همین ربات هم برای شما به حالت نمایندگی رفته است: /start را بزنید تا داشبورد، ساخت کاربر و تمدید را ببینید."
	if n := len(b.Store.ChatRoles(ctx, o.Chat)); n > 1 {
		tail = fmt.Sprintf("این پنل کنار پنل‌های قبلی شما اضافه شد (%s پنل) و ربات و مینی‌اپ الان روی همین پنل تازه‌اند. با دکمهٔ «🔁 پنل‌های من» بینشان جابه‌جا شوید.", faInt(int64(n)))
	}
	var kb *Keyboard
	setup := ""
	if u := b.panelAppURL(); u != "" {
		kb = &Keyboard{Rows: [][]Button{{{Text: "🚀 راه‌اندازی پنل", WebApp: &WebApp{URL: u + "&v=setup"}, Style: "success"}}}}
		setup = "\n\n🚀 با دکمهٔ «راه‌اندازی پنل» اسم و لوگو، پشتیبانی، کارت، پلن‌ها و ادمین‌های پنل را قدم‌به‌قدم داخل مینی‌اپ تنظیم کنید."
	}
	b.send(ctx, o.Chat, fmt.Sprintf("🎉 <b>پنل نمایندگی شما آماده است</b>\n%s\n🆔 پنل: <code>%s</code>\n💳 اعتبار: <b>%s</b>\n⚙️ نوع پنل: <b>%s</b>%s\n\n%s\n\n<i>ورود دستی به پنل وب (اختیاری): %s، نام کاربری: <code>%s</code>، رمز موقت: <code>%s</code>؛ بعد از اولین ورود رمز را عوض کنید.</i>",
		line, esc(o.RepID), gbWord(o.GB), billingWord(o.Billing == "usage"), setup, tail, esc(strings.TrimRight(b.SubBase, "/")), esc(o.RepID), esc(res.Password)), kb)
	return true
}

// ---- the owner's settings ----

// pkgTerms words what a panel bought with the package may do.
func pkgTerms(p hubcore.RepPackage) string {
	var l []string
	if p.AllowUnlimited {
		kind := "فروش حجمی و نامحدود"
		if p.Units > 0 {
			kind += fmt.Sprintf(" (%s واحد نامحدود)", faInt(p.Units))
		}
		l = append(l, kind)
	} else {
		l = append(l, "فقط فروش حجمی")
	}
	if len(p.Inbounds) > 0 {
		l = append(l, "اینباندها: "+esc(strings.Join(p.Inbounds, "، ")))
	} else {
		l = append(l, "همهٔ اینباندها")
	}
	capOf := func(n int64, unit string) string {
		if n == 0 {
			return "بدون سقف"
		}
		return faInt(n) + unit
	}
	l = append(l, "حداکثر کاربر: "+capOf(p.MaxClients, ""), "حداکثر مدت هر کاربر: "+capOf(p.MaxDays, " روز"), "حداکثر حجم هر کاربر: "+capOf(p.MaxClientGB, " گیگ"))
	yes := func(v bool) string {
		if v {
			return "بله"
		}
		return "خیر"
	}
	l = append(l, "حذف کاربر: "+yes(p.CanDelete), "برگشت حجم مصرف‌نشده هنگام حذف: "+yes(p.RefundUnused))
	return "• " + strings.Join(l, "\n• ")
}

// repSaleConfig handles "P:cfg[:act[:id[:arg]]]".
func (b *Bot) repSaleConfig(ctx context.Context, chat int64, args []string) {
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	act, id := arg(0), arg(1)
	sale := b.Store.RepSale(ctx)
	var pk *hubcore.RepPackage
	for i := range sale.Packages {
		if sale.Packages[i].ID == id {
			pk = &sale.Packages[i]
		}
	}
	save := func(backTo string) bool {
		if err := b.Store.PutRepSale(ctx, sale); err != nil {
			msg := esc(faErr(err))
			switch {
			case strings.Contains(err.Error(), "define a package first"):
				msg = "اول یک بسته تعریف کنید."
			case strings.Contains(err.Error(), "payment card"):
				msg = "اول شماره کارت پرداخت را در پنل (فروشگاه تلگرام) ثبت کنید."
			}
			b.send(ctx, chat, "ذخیره نشد: "+msg, &Keyboard{Rows: [][]Button{back(backTo)}})
			return false
		}
		return true
	}
	ask := func(field, prompt string) {
		b.setAwait(chat, "P:pv:"+field+":"+id)
		b.send(ctx, chat, prompt, &Keyboard{Rows: [][]Button{back("P:cfg:e:" + id)}})
	}
	switch act {
	case "on", "off":
		sale.Enabled = act == "on"
		if !save("P:cfg") {
			return
		}
	case "wt":
		b.setAwait(chat, "P:wtb")
		b.send(ctx, chat, "💼 <b>قیمت عمدهٔ هر ترابایت برای نماینده‌ها</b> را به تومان بفرستید.\nمثال: <code>1300000</code>\n\nنماینده‌هایی که اجازهٔ فروش پنل دارند، با این قیمت از شما می‌خرند و در ربات خودشان می‌فروشند (۰ = خاموش). برای یک نمایندهٔ خاص می‌توانید در پنل قیمت جدا بگذارید.", &Keyboard{Rows: [][]Button{back("P:cfg")}})
		return
	case "add":
		b.setAwait(chat, "P:pkg")
		b.send(ctx, chat, "بستهٔ جدید را در یک خط بفرستید: <b>حجم به گیگ</b> و <b>قیمت به تومان</b>.\nمثال: <code>500 1200000</code>\n\nبعد از آن تنظیمات پنل همین بسته را می‌بینید.", &Keyboard{Rows: [][]Button{back("P:cfg")}})
		return
	case "del":
		kept := sale.Packages[:0]
		for _, p := range sale.Packages {
			if p.ID != id {
				kept = append(kept, p)
			}
		}
		sale.Packages = kept
		if len(sale.Packages) == 0 {
			sale.Enabled = false
		}
		if !save("P:cfg") {
			return
		}
	case "e", "tu", "td", "tr", "ib", "it", "ia", "gp", "un", "mc", "md", "mg", "oo", "to":
		if pk == nil {
			b.send(ctx, chat, "این بسته دیگر وجود ندارد.", &Keyboard{Rows: [][]Button{back("P:cfg")}})
			return
		}
		switch act {
		case "oo", "to": // kept beside the packages: nothing of the package itself changes
			var err error
			if act == "oo" {
				err = b.Store.SetPackageOwnerOnly(ctx, pk.ID, !b.Store.OwnerOnlyPackages(ctx)[pk.ID])
			} else {
				err = b.Store.SetPackageTopupOnly(ctx, pk.ID, !b.Store.TopupOnlyPackages(ctx)[pk.ID])
			}
			if err != nil {
				b.send(ctx, chat, "ذخیره نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("P:cfg:e:" + id)}})
				return
			}
			b.repSalePackage(ctx, chat, *pk)
			return
		case "tu":
			pk.AllowUnlimited = !pk.AllowUnlimited
		case "td":
			pk.CanDelete = !pk.CanDelete
		case "tr":
			pk.RefundUnused = !pk.RefundUnused
		case "ia":
			pk.Inbounds = nil
		case "it":
			all := b.Store.SellerInbounds(ctx, "")
			if n, err := strconv.Atoi(arg(2)); err == nil && n >= 0 && n < len(all) {
				tag, kept, had := all[n], []string{}, false
				for _, t := range pk.Inbounds {
					if t == tag {
						had = true
					} else {
						kept = append(kept, t)
					}
				}
				if !had {
					kept = append(kept, tag)
				}
				pk.Inbounds = kept
			}
		case "gp":
			ask("gp", "حجم به گیگ و قیمت به تومان را در یک خط بفرستید. مثال: <code>500 1200000</code>")
			return
		case "un":
			ask("un", "تعداد واحد نامحدودی که همراه این بسته داده می‌شود را بفرستید (۰ = هیچ):")
			return
		case "mc":
			ask("mc", "حداکثر تعداد کاربر پنل را بفرستید (۰ = بدون سقف):")
			return
		case "md":
			ask("md", "حداکثر مدت هر کاربر به روز را بفرستید (۰ = بدون سقف):")
			return
		case "mg":
			ask("mg", "حداکثر حجم هر کاربر به گیگ را بفرستید (۰ = بدون سقف):")
			return
		}
		if act != "e" && act != "ib" && !save("P:cfg:e:"+id) {
			return
		}
		if act == "ib" || act == "it" || act == "ia" {
			b.repSaleInbounds(ctx, chat, *pk)
			return
		}
		b.repSalePackage(ctx, chat, *pk)
		return
	}
	sale = b.Store.RepSale(ctx)
	state, toggle := "🔴 خاموش", cbBtn("🟢 روشن کردن", "P:cfg:on")
	if sale.Enabled {
		state, toggle = "🟢 روشن", cbBtn("🔴 خاموش کردن", "P:cfg:off")
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "🤝 <b>فروش پنل نمایندگی</b>\n\nوضعیت: <b>%s</b>\n\nمشتری از منوی ربات پنل می‌خرد و نماینده‌ها پنلشان را شارژ می‌کنند؛ هر دو با رسید کارت‌به‌کارت و تأیید شما. پنل جدید با تنظیمات همان بسته ساخته می‌شود.\n\n<b>بسته‌ها</b> (برای دیدن و تغییر تنظیمات روی بسته بزنید)\n", state)
	kb := &Keyboard{Rows: [][]Button{{toggle}}}
	if len(sale.Packages) == 0 {
		sb.WriteString("هنوز بسته‌ای تعریف نشده است.\n")
	}
	only, topup := b.Store.OwnerOnlyPackages(ctx), b.Store.TopupOnlyPackages(ctx)
	for _, p := range sale.Packages {
		kind := "فقط حجمی"
		if p.AllowUnlimited {
			kind = "حجمی + نامحدود"
		}
		if only[p.ID] {
			kind += "، فقط ربات خودم"
		}
		if topup[p.ID] {
			kind += "، فقط شارژ"
		}
		fmt.Fprintf(&sb, "• %s — %s\n", pkgLine(p), kind)
		kb.Rows = append(kb.Rows, row(cbBtn("⚙️ "+gbWord(p.GB), "P:cfg:e:"+p.ID)))
	}
	wtb := "خاموش"
	if sale.WholesaleTB > 0 {
		wtb = faMoney(sale.WholesaleTB) + " تومان"
	}
	fmt.Fprintf(&sb, "\n💼 قیمت عمدهٔ نماینده‌ها (هر ترابایت): <b>%s</b>\n", wtb)
	kb.Rows = append(kb.Rows, row(cbBtn("➕ بستهٔ جدید", "P:cfg:add")), row(cbBtn("💼 قیمت عمدهٔ نماینده‌ها", "P:cfg:wt")), back("a:settings"))
	b.send(ctx, chat, sb.String(), kb)
}

// repSalePackage is one package's settings: what a panel bought with it gets.
func (b *Bot) repSalePackage(ctx context.Context, chat int64, p hubcore.RepPackage) {
	on := func(v bool, yes, no string) string {
		if v {
			return yes
		}
		return no
	}
	c := "P:cfg:"
	kb := &Keyboard{Rows: [][]Button{
		row(cbBtn("📦 حجم و قیمت", c+"gp:"+p.ID)),
		row(cbBtn(on(p.AllowUnlimited, "نوع فروش: حجمی + نامحدود", "نوع فروش: فقط حجمی"), c+"tu:"+p.ID)),
	}}
	if p.AllowUnlimited {
		kb.Rows = append(kb.Rows, row(cbBtn(fmt.Sprintf("واحد نامحدود همراه بسته: %s", faInt(p.Units)), c+"un:"+p.ID)))
	}
	kb.Rows = append(kb.Rows,
		row(cbBtn("🔌 اینباندها", c+"ib:"+p.ID)),
		row(cbBtn("👥 حداکثر کاربر", c+"mc:"+p.ID), cbBtn("📅 حداکثر روز", c+"md:"+p.ID)),
		row(cbBtn("📏 حداکثر حجم هر کاربر", c+"mg:"+p.ID)),
		row(cbBtn(on(p.CanDelete, "حذف کاربر: مجاز", "حذف کاربر: غیرمجاز"), c+"td:"+p.ID)),
		row(cbBtn(on(p.RefundUnused, "برگشت حجم هنگام حذف: بله", "برگشت حجم هنگام حذف: خیر"), c+"tr:"+p.ID)),
		// Whose shops sell it (hubcore/pkgmarks.go).
		row(cbBtn(on(b.Store.OwnerOnlyPackages(ctx)[p.ID], "فروش: فقط ربات خودم", "فروش: ربات خودم و نماینده‌های ویژه"), c+"oo:"+p.ID)),
		row(cbBtn(on(b.Store.TopupOnlyPackages(ctx)[p.ID], "کاربرد: فقط شارژ پنل", "کاربرد: خرید پنل تازه و شارژ"), c+"to:"+p.ID)),
		row(cbBtn("🗑 حذف بسته", c+"del:"+p.ID)), back("P:cfg"))
	b.send(ctx, chat, fmt.Sprintf("⚙️ <b>بستهٔ %s</b> — %s تومان\n%s\nپنلی که با این بسته خریده شود با این تنظیمات ساخته می‌شود:\n\n%s\n\nشارژ پنل‌های موجود فقط اعتبار اضافه می‌کند و تنظیمات آن پنل را عوض نمی‌کند.",
		gbWord(p.GB), faMoney(p.Price), line, pkgTerms(p)), kb)
}

func (b *Bot) repSaleInbounds(ctx context.Context, chat int64, p hubcore.RepPackage) {
	has := map[string]bool{}
	for _, t := range p.Inbounds {
		has[t] = true
	}
	kb := &Keyboard{}
	mark := "⚪️ "
	if len(p.Inbounds) == 0 {
		mark = "✅ "
	}
	kb.Rows = append(kb.Rows, row(cbBtn(mark+"همهٔ اینباندها (بعدی‌ها هم)", "P:cfg:ia:"+p.ID)))
	for i, t := range b.Store.SellerInbounds(ctx, "") {
		m := "⚪️ "
		if has[t] {
			m = "✅ "
		}
		kb.Rows = append(kb.Rows, row(cbBtn(m+t, fmt.Sprintf("P:cfg:it:%s:%d", p.ID, i))))
	}
	kb.Rows = append(kb.Rows, back("P:cfg:e:"+p.ID))
	b.send(ctx, chat, "🔌 اینباندهایی که پنل این بسته می‌تواند بفروشد را انتخاب کنید:", kb)
}

// parseGBPrice reads "500 1200000".
func parseGBPrice(text string) (gbN, price int64, ok bool) {
	f := strings.Fields(strings.NewReplacer(",", "", "٬", "", "،", " ").Replace(text))
	if len(f) != 2 {
		return 0, 0, false
	}
	gbN, a := parseNum(f[0])
	price, c := parseNum(f[1])
	return gbN, price, a && c && gbN > 0
}

func (b *Bot) repSaleAddPackage(ctx context.Context, chat int64, text string) {
	gbN, price, ok := parseGBPrice(text)
	if !ok {
		b.setAwait(chat, "P:pkg")
		b.send(ctx, chat, "دو عدد بفرستید: حجم به گیگ و قیمت به تومان. مثال: <code>500 1200000</code>", &Keyboard{Rows: [][]Button{back("P:cfg")}})
		return
	}
	sale := b.Store.RepSale(ctx)
	// A new package starts strict: volume only, every inbound, no caps.
	sale.Packages = append(sale.Packages, hubcore.RepPackage{GB: gbN, Price: price, CanDelete: true})
	if err := b.Store.PutRepSale(ctx, sale); err != nil {
		b.send(ctx, chat, "ذخیره نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("P:cfg")}})
		return
	}
	sale = b.Store.RepSale(ctx)
	b.repSalePackage(ctx, chat, sale.Packages[len(sale.Packages)-1])
}

// repSaleSetValue takes a typed value for one field of a package
// (awaited as "P:pv:<field>:<package>").
func (b *Bot) repSaleSetValue(ctx context.Context, chat int64, what, field, id, text string) {
	sale := b.Store.RepSale(ctx)
	var pk *hubcore.RepPackage
	for i := range sale.Packages {
		if sale.Packages[i].ID == id {
			pk = &sale.Packages[i]
		}
	}
	if pk == nil {
		b.send(ctx, chat, "این بسته دیگر وجود ندارد.", &Keyboard{Rows: [][]Button{back("P:cfg")}})
		return
	}
	again := func(msg string) {
		b.setAwait(chat, what)
		b.send(ctx, chat, msg, &Keyboard{Rows: [][]Button{back("P:cfg:e:" + id)}})
	}
	if field == "gp" {
		gbN, price, ok := parseGBPrice(text)
		if !ok {
			again("دو عدد بفرستید: حجم به گیگ و قیمت به تومان. مثال: <code>500 1200000</code>")
			return
		}
		pk.GB, pk.Price, pk.Name = gbN, price, ""
	} else {
		n, ok := parseNum(text)
		if !ok || n < 0 {
			again("فقط یک عدد بفرستید (۰ = بدون سقف).")
			return
		}
		switch field {
		case "un":
			pk.Units = n
		case "mc":
			pk.MaxClients = n
		case "md":
			pk.MaxDays = n
		case "mg":
			pk.MaxClientGB = n
		default:
			return
		}
	}
	if err := b.Store.PutRepSale(ctx, sale); err != nil {
		again("ذخیره نشد: " + esc(faErr(err)))
		return
	}
	b.repSalePackage(ctx, chat, *pk)
}

// panelCapText is the customer's message for a panel cap (hubcore/panellimits.go).
func panelCapText(err error) string {
	m := err.Error()
	n := ""
	for _, r := range m {
		if r >= '0' && r <= '9' {
			n += string(r)
		} else if n != "" {
			break
		}
	}
	v, _ := strconv.ParseInt(n, 10, 64)
	switch {
	case strings.Contains(m, "may have at most"):
		return fmt.Sprintf("⛔️ به سقف خرید پنل رسیده‌اید: هر حساب حداکثر <b>%s</b> پنل نمایندگی می‌تواند داشته باشد.\nمی‌توانید پنل‌های فعلی‌تان را شارژ کنید.", faInt(v))
	case strings.Contains(m, "panel capacity"):
		return fmt.Sprintf("⛔️ ظرفیت فروش پنل این ربات (<b>%s</b> پنل) پر شده است. لطفاً با پشتیبانی در تماس باشید.", faInt(v))
	}
	return ""
}

// panelTypeFact is a new panel's type on the approver's card.
func panelTypeFact(o hubcore.RepOrder) string {
	if o.Kind != "new" {
		return ""
	}
	return fact("⚙️", "نوع پنل", billingWord(o.Billing == "usage"))
}
