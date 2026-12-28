package tgbot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A special reseller makes and charges its own resellers' panels by hand in
// its own bot, as in the Mini App's «نماینده‌های من»: a ready package or a
// volume of its choice on a package's settings (hubcore.SellPanelCustom).
// The wholesale price comes off its wallet at the main panel, so every make
// and charge is shown with its price and confirmed before it is done.
//
// Buttons: P:mk (start) → P:mp:<pkg> | P:mc → P:mcp:<pkg> → typed volume →
// typed username → P:mgo. P:ml (its panels) → P:mt:<panel> → P:mtp:<panel>:<pkg>
// | P:mtc:<panel> → typed volume → P:mgo. Typed answers wait under P:mkgb
// and P:mkname.

// mkDraft is the panel a chat is making or charging, until it confirms.
type mkDraft struct {
	Pkg    string
	GB     int64  // a volume of its choice (0 = the package's)
	Name   string // the new panel's username
	Target string // the panel being charged ("" = a new one)
}

func (b *Bot) mkGet(chat int64) *mkDraft {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mk[chat]
}

func (b *Bot) mkSet(chat int64, d *mkDraft) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mk == nil {
		b.mk = map[int64]*mkDraft{}
	}
	if d == nil {
		delete(b.mk, chat)
		return
	}
	b.mk[chat] = d
}

// makerOf is the special reseller this chat makes panels for in this bot:
// the bot's own reseller, allowed to sell panels, run by its owner or a
// helper who may manage its sellers.
func (b *Bot) makerOf(ctx context.Context, chat int64) (string, bool) {
	if b.Seller == "" {
		return "", false
	}
	rep, role := b.repOf(ctx, chat)
	if rep != b.Seller || !repCan(role, "sellers") {
		return "", false
	}
	if !b.Store.ResaleOf(ctx, rep).Allowed || b.Store.IsSubSeller(ctx, rep) {
		return "", false
	}
	return rep, true
}

// mkButtons is the dashboard's row for a special reseller.
func (b *Bot) mkButtons(ctx context.Context, chat int64) []Button {
	if _, ok := b.makerOf(ctx, chat); !ok {
		return nil
	}
	return row(cbBtn("🤝 ساخت نماینده", "P:mk"), cbBtn("👥 نماینده‌های من", "P:ml"))
}

var mkBackKB = &Keyboard{Rows: [][]Button{row(cbBtn("« ساخت نماینده", "P:mk"), repBtn("🏠 داشبورد", "home"))}}

func (b *Bot) mkPackage(ctx context.Context, id string) (hubcore.RepPackage, bool) {
	for _, p := range b.Store.PackagesFor(ctx, b.Seller) {
		if p.ID == id {
			return p, true
		}
	}
	return hubcore.RepPackage{}, false
}

// mkCost is what the draft takes from the reseller's wallet.
func (b *Bot) mkCost(ctx context.Context, rep string, d *mkDraft) (hubcore.RepPackage, int64, bool) {
	p, ok := b.mkPackage(ctx, d.Pkg)
	if !ok {
		return p, 0, false
	}
	if d.GB > 0 {
		p.GB = d.GB
	}
	return p, b.Store.Wholesale(ctx, rep, p), true
}

// mkReady says why nothing can be made now ("" = it can).
func (b *Bot) mkReady(ctx context.Context, rep string) string {
	switch {
	case b.Store.RepLocked(ctx, rep):
		return "⛔️ یک فاکتور شما از مهلتش گذشته و پرداخت نشده است. تا پرداخت آن، ساخت و شارژ نماینده قفل است."
	case len(b.Store.PackagesFor(ctx, b.Seller)) == 0:
		return "مدیر پنل هنوز بسته‌ای برای پنل نمایندگی تعریف نکرده است."
	case b.Store.WholesaleTB(ctx, rep) <= 0:
		return "مدیر پنل هنوز قیمت عمده برای شما نگذاشته است؛ از مدیر پنل بخواهید."
	}
	return ""
}

// repMake handles the "P:m…" buttons. It reports whether the chat may use them.
func (b *Bot) repMake(ctx context.Context, chat int64, parts []string) bool {
	rep, ok := b.makerOf(ctx, chat)
	if !ok {
		b.send(ctx, chat, "این بخش فقط برای نمایندهٔ ویژه در ربات خودش است.", nil)
		return false
	}
	arg := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	b.takeAwait(chat)
	if parts[0] != "mgo" {
		if why := b.mkReady(ctx, rep); why != "" && parts[0] != "ml" {
			b.send(ctx, chat, why, b.walletLinkKB(ctx))
			return true
		}
	}
	switch parts[0] {
	case "mk":
		b.mkSet(chat, nil)
		b.mkStart(ctx, chat, rep)
	case "mp": // a ready package for a new panel
		if _, ok := b.mkPackage(ctx, arg(1)); !ok {
			b.mkStart(ctx, chat, rep)
			return true
		}
		b.mkSet(chat, &mkDraft{Pkg: arg(1)})
		b.mkAskName(ctx, chat)
	case "mc": // a volume of its choice: which package's settings
		pkgs := b.Store.PackagesFor(ctx, b.Seller)
		if len(pkgs) == 1 {
			b.mkSet(chat, &mkDraft{Pkg: pkgs[0].ID})
			b.mkAskGB(ctx, chat, pkgs[0])
			return true
		}
		kb := &Keyboard{}
		for _, p := range pkgs {
			label := p.Name
			if p.Days > 0 {
				label += fmt.Sprintf(" · %s روزه", faInt(p.Days))
			}
			kb.Rows = append(kb.Rows, row(cbBtn(label, "P:mcp:"+p.ID)))
		}
		kb.Rows = append(kb.Rows, row(cbBtn("« بازگشت", "P:mk")))
		b.send(ctx, chat, "✍️ <b>حجم دلخواه</b>\n"+line+"\nسقف‌ها و اینباندهای پنل از یک بسته می‌آید و فقط حجمش را شما می‌گذارید.\n\nتنظیمات پنل از کدام بسته بیاید؟", kb)
	case "mcp":
		p, ok := b.mkPackage(ctx, arg(1))
		if !ok {
			b.mkStart(ctx, chat, rep)
			return true
		}
		b.mkSet(chat, &mkDraft{Pkg: p.ID})
		b.mkAskGB(ctx, chat, p)
	case "ml":
		b.mkSet(chat, nil)
		b.mkList(ctx, chat, rep)
	case "mt": // charge one of its panels: the packages
		id := arg(1)
		if !b.Store.SoldPanelOf(ctx, rep, id) {
			b.mkList(ctx, chat, rep)
			return true
		}
		kb := &Keyboard{}
		for _, p := range b.Store.PackagesFor(ctx, b.Seller) {
			kb.Rows = append(kb.Rows, row(cbBtn(fmt.Sprintf("%s — عمده %s تومان", gbWord(p.GB), faMoney(b.Store.Wholesale(ctx, rep, p))), "P:mtp:"+id+":"+p.ID)))
		}
		kb.Rows = append(kb.Rows, row(cbBtn("✍️ حجم دلخواه", "P:mtc:"+id)), row(cbBtn("« نماینده‌های من", "P:ml")))
		b.send(ctx, chat, fmt.Sprintf("💳 <b>شارژ پنل</b>\n%s\nپنل: <code>%s</code>\nاعتبار فعلی: <b>%s</b>\nکیف پول شما: <b>%s تومان</b>\n\nیک بسته را انتخاب کنید؛ قیمت عمده‌اش از کیف پول شما کم می‌شود:",
			line, esc(id), gb(b.Store.RepCredit(ctx, id)), faMoney(b.Store.RepWallet(ctx, rep))), kb)
	case "mtp":
		id := arg(1)
		if _, ok := b.mkPackage(ctx, arg(2)); !ok || !b.Store.SoldPanelOf(ctx, rep, id) {
			b.mkList(ctx, chat, rep)
			return true
		}
		b.mkSet(chat, &mkDraft{Pkg: arg(2), Target: id})
		b.mkConfirm(ctx, chat, rep)
	case "mtc":
		id := arg(1)
		pkgs := b.Store.PackagesFor(ctx, b.Seller)
		if !b.Store.SoldPanelOf(ctx, rep, id) || len(pkgs) == 0 {
			b.mkList(ctx, chat, rep)
			return true
		}
		// A charge takes no settings: a package without a term, so the
		// panel's term does not move.
		base := pkgs[0]
		for _, p := range pkgs {
			if p.Days == 0 {
				base = p
				break
			}
		}
		b.mkSet(chat, &mkDraft{Pkg: base.ID, Target: id})
		b.mkAskGB(ctx, chat, base)
	case "mgo":
		b.mkDo(ctx, chat, rep)
	}
	return true
}

func (b *Bot) mkStart(ctx context.Context, chat int64, rep string) {
	kb := &Keyboard{}
	for _, p := range b.Store.PackagesFor(ctx, b.Seller) {
		kb.Rows = append(kb.Rows, row(cbBtn(fmt.Sprintf("%s — عمده %s تومان", gbWord(p.GB), faMoney(b.Store.Wholesale(ctx, rep, p))), "P:mp:"+p.ID)))
	}
	kb.Rows = append(kb.Rows, row(cbBtn("✍️ حجم دلخواه", "P:mc")), row(cbBtn("👥 نماینده‌های من", "P:ml"), repBtn("🏠 داشبورد", "home")))
	b.send(ctx, chat, fmt.Sprintf("🤝 <b>ساخت نماینده</b>\n%s\nکیف پول شما: <b>%s تومان</b>\nقیمت عمدهٔ هر ترابایت: <b>%s تومان</b>\n\nیک بسته را انتخاب کنید یا حجم دلخواه بدهید. قیمت عمده از کیف پول شما نزد مدیر پنل کم می‌شود.",
		line, faMoney(b.Store.RepWallet(ctx, rep)), faMoney(b.Store.WholesaleTB(ctx, rep))), kb)
}

func (b *Bot) mkAskGB(ctx context.Context, chat int64, p hubcore.RepPackage) {
	b.setAwait(chat, "P:mkgb")
	b.send(ctx, chat, fmt.Sprintf("✍️ حجم را به <b>گیگ</b> بفرستید (فقط عدد، دست‌کم <b>%s</b>).", faInt(hubcore.CustomMinGB(p))), mkBackKB)
}

func (b *Bot) mkAskName(ctx context.Context, chat int64) {
	b.setAwait(chat, "P:mkname")
	b.send(ctx, chat, "✍️ یک <b>نام کاربری</b> برای پنل تازه بفرستید.\nحروف کوچک انگلیسی و عدد، ۳ تا ۲۴ حرف (مثلاً <code>reza-shop</code>).", mkBackKB)
}

// mkInput takes the typed volume or username. It reports whether it was one.
func (b *Bot) mkInput(ctx context.Context, chat int64, what, text string) bool {
	if what != "P:mkgb" && what != "P:mkname" {
		return false
	}
	rep, ok := b.makerOf(ctx, chat)
	d := b.mkGet(chat)
	if !ok || d == nil {
		b.send(ctx, chat, "این درخواست دیگر معتبر نیست؛ از داشبورد دوباره شروع کنید.", repBackKB)
		return true
	}
	p, okp := b.mkPackage(ctx, d.Pkg)
	if !okp {
		b.mkSet(chat, nil)
		b.mkStart(ctx, chat, rep)
		return true
	}
	if what == "P:mkgb" {
		n, okn := parseNum(text)
		if min := hubcore.CustomMinGB(p); !okn || n < min || n > 1_000_000 {
			b.setAwait(chat, what)
			b.send(ctx, chat, fmt.Sprintf("حجم باید یک عدد از <b>%s</b> گیگ به بالا باشد. دوباره بفرستید:", faInt(min)), mkBackKB)
			return true
		}
		d.GB = n
		b.mkSet(chat, d)
		if d.Target != "" {
			b.mkConfirm(ctx, chat, rep)
		} else {
			b.mkAskName(ctx, chat)
		}
		return true
	}
	name := strings.ToLower(strings.TrimSpace(text))
	if !panelNameRE.MatchString(name) {
		b.setAwait(chat, what)
		b.send(ctx, chat, "نام کاربری باید ۳ تا ۲۴ حرف از حروف کوچک انگلیسی، عدد، خط تیره یا نقطه باشد. دوباره بفرستید:", mkBackKB)
		return true
	}
	if !b.Store.RepNameFree(ctx, name) {
		b.setAwait(chat, what)
		b.send(ctx, chat, "این نام کاربری گرفته شده است. نام دیگری بفرستید:", mkBackKB)
		return true
	}
	d.Name = name
	b.mkSet(chat, d)
	b.mkConfirm(ctx, chat, rep)
	return true
}

// mkConfirm shows what will be made or charged and what it costs.
func (b *Bot) mkConfirm(ctx context.Context, chat int64, rep string) {
	d := b.mkGet(chat)
	if d == nil {
		b.mkStart(ctx, chat, rep)
		return
	}
	p, cost, ok := b.mkCost(ctx, rep, d)
	if !ok {
		b.mkSet(chat, nil)
		b.mkStart(ctx, chat, rep)
		return
	}
	wallet := b.Store.RepWallet(ctx, rep)
	var sb strings.Builder
	if d.Target != "" {
		fmt.Fprintf(&sb, "🧾 <b>تأیید شارژ پنل</b>\n%s\nپنل: <code>%s</code>\nحجم: <b>%s</b>\n", line, esc(d.Target), gbWord(p.GB))
	} else {
		fmt.Fprintf(&sb, "🧾 <b>تأیید ساخت نماینده</b>\n%s\nنام کاربری: <code>%s</code>\nحجم: <b>%s</b>\n", line, esc(d.Name), gbWord(p.GB))
		if d.GB > 0 {
			fmt.Fprintf(&sb, "تنظیمات پنل از بستهٔ: %s\n", esc(p.Name))
		}
	}
	fmt.Fprintf(&sb, "قیمت عمده: <b>%s تومان</b>\nکیف پول شما: %s تومان", faMoney(cost), faMoney(wallet))
	if wallet < cost {
		if b.Store.ResaleOf(ctx, rep).Credit {
			sb.WriteString("\n\n⚠️ کیف پول کافی نیست؛ با تأیید، این مبلغ به حساب اعتباری یا فاکتور شما می‌رود.")
		} else {
			sb.WriteString("\n\n⚠️ کیف پول کافی نیست؛ اول کیف پول را شارژ کنید.")
		}
	}
	back := "P:mk"
	if d.Target != "" {
		back = "P:ml"
	}
	b.send(ctx, chat, sb.String(), &Keyboard{Rows: [][]Button{
		{{Text: "✅ تأیید و انجام", Data: "P:mgo", Style: "success"}},
		row(cbBtn("✖️ انصراف", back)),
	}})
}

// mkDo makes or charges the panel of the chat's draft. The draft is taken
// first, so a second tap on the same button does nothing.
func (b *Bot) mkDo(ctx context.Context, chat int64, rep string) {
	d := b.mkGet(chat)
	b.mkSet(chat, nil)
	if d == nil || (d.Target == "" && d.Name == "") {
		b.send(ctx, chat, "این درخواست دیگر معتبر نیست (شاید قبلاً انجام شده باشد).", &Keyboard{Rows: [][]Button{row(cbBtn("👥 نماینده‌های من", "P:ml"), repBtn("🏠 داشبورد", "home"))}})
		return
	}
	res, err := b.Store.SellPanelCustom(ctx, "telegram", rep, d.Target, d.Name, "", d.Pkg, false, d.GB, 0)
	if err != nil {
		msg, kb := "انجام نشد: "+esc(faErr(err)), mkBackKB
		switch {
		case errors.Is(err, hubcore.ErrFunds):
			msg, kb = "⛔️ <b>موجودی کیف پول شما در پنل اصلی کافی نیست.</b> اول کیف پول را شارژ کنید.", b.walletLinkKB(ctx)
		case strings.Contains(err.Error(), "overdue bill"):
			msg, kb = "⛔️ یک فاکتور شما از مهلتش گذشته و پرداخت نشده است. تا پرداخت آن، ساخت و شارژ نماینده قفل است.", b.walletLinkKB(ctx)
		case panelCapText(err) != "":
			msg = panelCapText(err)
		case d.Target != "" && errors.Is(err, hubcore.ErrNotFound):
			msg = "این پنل خاموش است یا دیگر زیر شما نیست؛ شارژ نشد."
		}
		b.send(ctx, chat, msg, kb)
		return
	}
	o := res.Order
	pay := fmt.Sprintf("قیمت عمده (%s تومان) از کیف پول شما کم شد.", faMoney(o.Cost))
	if res.Debt != 0 {
		pay = fmt.Sprintf("💳 قیمت عمده (<b>%s تومان</b>) به حساب اعتباری شما اضافه شد.", faMoney(o.Cost))
	} else if res.Bill != 0 {
		pay = fmt.Sprintf("⚠️ موجودی کیف پول کافی نبود؛ <b>فاکتور #%s</b> به مبلغ <b>%s تومان</b> صادر شد و تا <b>۲۴ ساعت</b> باید پرداخت شود.", faInt(res.Bill), faMoney(o.Cost))
	}
	kb := &Keyboard{Rows: [][]Button{row(cbBtn("👥 نماینده‌های من", "P:ml"), repBtn("🏠 داشبورد", "home"))}}
	if o.Kind == "topup" {
		b.send(ctx, chat, fmt.Sprintf("✅ <b>پنل شارژ شد</b>\n%s\nپنل: <code>%s</code>\n%s اضافه شد. اعتبار فعلی: <b>%s</b>\n\n%s",
			line, esc(o.RepID), gbWord(o.GB), gb(b.Store.RepCredit(ctx, o.RepID)), pay), kb)
		return
	}
	text := fmt.Sprintf("✅ <b>نماینده ساخته شد</b>\n%s\n%s\n\nاین‌ها را برای خریدار بفرستید:\n🌐 <code>%s</code>\n👤 <code>%s</code>\n🔑 <code>%s</code>",
		line, pay, esc(strings.TrimRight(b.SubBase, "/")), esc(o.RepID), esc(res.Password))
	// The buyer takes the panel in this bot (the seller's own), as with the
	// Mini App's link; the stored name stands in when Telegram does not answer.
	bot, _ := b.API.Me(ctx)
	if bot == "" {
		bot = b.Store.ManageBotFor(ctx, rep)
	}
	if bot = strings.TrimPrefix(bot, "@"); bot != "" {
		if code, err := b.Store.NewPanelLinkCode(ctx, o.RepID); err == nil {
			text += fmt.Sprintf("\n\n🔗 لینک اتصال تلگرام (یک‌بارمصرف، تا ۷ روز):\n<code>https://t.me/%s?start=rep_%s</code>\nخریدار با زدن این لینک، مالک همین پنل در تلگرام می‌شود و آن را داخل ربات و مینی‌اپ مدیریت می‌کند.", esc(bot), code)
		}
	}
	b.send(ctx, chat, text, kb)
}

// mkList is the special reseller's own panels, each with a button to charge it.
func (b *Bot) mkList(ctx context.Context, chat int64, rep string) {
	list, st, err := b.Store.SoldPanels(ctx, rep)
	if err != nil {
		b.send(ctx, chat, "فهرست نماینده‌ها خوانده نشد. دوباره تلاش کنید.", repBackKB)
		return
	}
	kb := &Keyboard{}
	var sb strings.Builder
	fmt.Fprintf(&sb, "👥 <b>نماینده‌های من</b> (%s)\n%s\n", faInt(int64(st.Panels)), line)
	if len(list) == 0 {
		sb.WriteString("هنوز نماینده‌ای نساخته‌اید.\n")
	}
	const most = 20 // a message and its buttons stay readable
	for i, p := range list {
		if i == most {
			fmt.Fprintf(&sb, "… و %s نمایندهٔ دیگر. فهرست کامل و سقف‌ها و یادداشت در مینی‌اپ است.\n", faInt(int64(len(list)-most)))
			break
		}
		id := firstNonEmpty(p.Login, p.ID)
		fmt.Fprintf(&sb, "• <code>%s</code> — اعتبار <b>%s</b> · %s کانفیگ", esc(id), gb(p.Credit), faInt(int64(p.Clients)))
		if !p.Enabled {
			sb.WriteString(" · خاموش")
		}
		if p.Buyer != "" {
			sb.WriteString(" · " + esc(p.Buyer))
		}
		sb.WriteString("\n")
		if p.Enabled {
			kb.Rows = append(kb.Rows, row(cbBtn("💳 شارژ "+id, "P:mt:"+p.ID)))
		}
	}
	sb.WriteString("\nسقف‌ها، یادداشت، خاموش و روشن و رمز تازهٔ هر نماینده در مینی‌اپ («نماینده‌های من») است.")
	kb.Rows = append(kb.Rows, row(cbBtn("🤝 ساخت نماینده", "P:mk"), repBtn("🏠 داشبورد", "home")))
	b.send(ctx, chat, sb.String(), kb)
}
