package tgbot

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// The owner's resellers, by group (hubcore/repgroups.go): a summary with a
// button per group, a list per group, a card per reseller, and moving a
// reseller to another group from its card.

const repsPerPage = 15

var repGroupName = map[string]string{
	hubcore.RepGroupCredit:  "💳 بدهکارها",
	hubcore.RepGroupSpecial: "⭐ ویژه",
	hubcore.RepGroupBot:     "🛒 ربات اصلی",
	hubcore.RepGroupAPI:     "🔌 API",
	hubcore.RepGroupNormal:  "🗂 قدیمی و اعتباری",
	hubcore.RepGroupUnder:   "🏪 زیرمجموعه",
}

var repGroupHead = map[string]string{
	hubcore.RepGroupCredit:  "💳 <b>نماینده‌های اعتباری</b>\nاول کار می‌کنند و بعد پرداخت؛ بیشترین بدهی بالا.",
	hubcore.RepGroupSpecial: "⭐ <b>نماینده‌های ویژه و پنل‌هایی که فروخته‌اند</b>\nاجازهٔ فروش پنل دارند؛ زیر هر کدام پنل‌هایی که فروخته.",
	hubcore.RepGroupBot:     "🛒 <b>خریداران ربات اصلی</b>\nپنل‌هایی که خودشان از ربات اصلی هاب خریده‌اند.",
	hubcore.RepGroupAPI:     "🔌 <b>فروخته‌شده با API</b>\nپنل‌هایی که از راه API پارتنر ساخته شده‌اند.",
	hubcore.RepGroupNormal:  "🗂 <b>نماینده‌های قدیمی و اعتباری</b>\nنماینده‌هایی که دستی ساخته شده‌اند و نماینده‌های اعتباری (جز ویژه‌ها).",
	hubcore.RepGroupUnder:   "🏪 <b>زیرمجموعه‌ها</b>\nزیرفروشنده‌ها و پنل‌هایی که نماینده‌های ویژه فروخته‌اند.",
}

// repTabs are the four lists of the summary, in order.
var repTabs = []string{hubcore.RepGroupNormal, hubcore.RepGroupSpecial, hubcore.RepGroupAPI, hubcore.RepGroupBot}

func repTitle(c hubcore.RepCard) string {
	t := "<b>" + esc(c.Name) + "</b>"
	if c.Name != c.ID {
		t += " <code>" + esc(c.ID) + "</code>"
	}
	return t
}

func repOn(c hubcore.RepCard) string {
	if c.Enabled {
		return "✅"
	}
	return "⏸"
}

// inGroup reports whether c is listed in group g. Each top-level panel is
// in one of the four tabs: a special reseller in ⭐, else one on credit in
// 🗂 (with the old ones), else its home; the panels under a reseller are
// listed under it.
func inGroup(c hubcore.RepCard, g string) bool {
	switch g {
	case hubcore.RepGroupCredit:
		return c.Credit
	case hubcore.RepGroupUnder:
		return c.Group == hubcore.RepGroupUnder
	}
	if c.Group == hubcore.RepGroupUnder {
		return false
	}
	tab := c.Group
	if c.Credit && c.Group != hubcore.RepGroupSpecial {
		tab = hubcore.RepGroupNormal
	}
	return tab == g
}

// tabOf is the list a reseller's card goes back to.
func tabOf(c hubcore.RepCard) string {
	for _, g := range append(repTabs, hubcore.RepGroupUnder) {
		if inGroup(c, g) {
			return g
		}
	}
	return hubcore.RepGroupNormal
}

func (b *Bot) repCards(ctx context.Context, chat int64) ([]hubcore.RepCard, bool) {
	cards, err := b.Store.RepCards(ctx)
	if err != nil {
		b.send(ctx, chat, "خوانده نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("a:home")}})
		return nil, false
	}
	return cards, true
}

// repsView is the summary: the four tabs, the debts, a button for each.
func (b *Bot) repsView(ctx context.Context, chat int64) {
	cards, ok := b.repCards(ctx, chat)
	if !ok {
		return
	}
	newRep := row(cbBtn("➕ نمایندهٔ جدید", "a:repnew"))
	if len(cards) == 0 {
		b.send(ctx, chat, "نماینده‌ای نیست.", &Keyboard{Rows: [][]Button{newRep, back("a:home")}})
		return
	}
	n := map[string]int{}
	var owed int64
	off, sold, debtors := 0, 0, 0
	for _, c := range cards {
		for _, g := range append(repTabs, hubcore.RepGroupCredit) {
			if inGroup(c, g) {
				n[g]++
			}
		}
		if c.Credit && c.Balance > 0 {
			owed += c.Balance
			debtors++
		}
		if c.Special {
			sold += len(c.Panels)
		}
		if !c.Enabled {
			off++
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "💼 <b>نماینده‌ها</b> — %s پنل\n%s", faInt(int64(len(cards))), line)
	fmt.Fprintf(&sb, "\n🗂 قدیمی و اعتباری: <b>%s</b>", faInt(int64(n[hubcore.RepGroupNormal])))
	fmt.Fprintf(&sb, "\n⭐ ویژه: <b>%s</b> · %s پنل فروخته", faInt(int64(n[hubcore.RepGroupSpecial])), faInt(int64(sold)))
	fmt.Fprintf(&sb, "\n🔌 فروخته‌شده با API: <b>%s</b>", faInt(int64(n[hubcore.RepGroupAPI])))
	fmt.Fprintf(&sb, "\n🛒 خریداران ربات اصلی: <b>%s</b>", faInt(int64(n[hubcore.RepGroupBot])))
	if owed > 0 {
		fmt.Fprintf(&sb, "\n\n💳 بدهی اعتباری‌ها: <b>%s تومان</b> (%s نفر)", faMoney(owed), faInt(int64(debtors)))
	}
	if off > 0 {
		fmt.Fprintf(&sb, "\n⏸ خاموش: %s", faInt(int64(off)))
	}
	sb.WriteString(tip("یک دسته را بزنید. کارت هر نماینده دکمهٔ «🔀 جابه‌جایی» دارد."))
	btn := func(g string) Button {
		return cbBtn(fmt.Sprintf("%s (%s)", repGroupName[g], faInt(int64(n[g]))), "a:rg:"+g+":0")
	}
	b.send(ctx, chat, sb.String(), &Keyboard{Rows: [][]Button{
		row(btn(hubcore.RepGroupNormal), btn(hubcore.RepGroupSpecial)),
		row(btn(hubcore.RepGroupAPI), btn(hubcore.RepGroupBot)),
		row(btn(hubcore.RepGroupCredit), cbBtn("📊 گزارش نماینده‌ها", "a:rrep:30")),
		newRep, back("a:home")}})
}

// repLine is one reseller in a list (indent for one under another).
func repLine(c hubcore.RepCard, g, indent string) string {
	var sb strings.Builder
	sb.WriteString("\n" + indent + repOn(c) + " " + repTitle(c))
	if g != hubcore.RepGroupCredit && c.Credit {
		sb.WriteString(" 💳")
	}
	sub := "\n" + indent + "   "
	switch {
	case g == hubcore.RepGroupCredit:
		fmt.Fprintf(&sb, "%sبدهی %s تومان · این ماه %s", sub, faMoney(c.Balance), gb(c.MonthBytes))
	case c.Special:
		fmt.Fprintf(&sb, "%s%s پنل فروخته · %s کاربر · این ماه %s", sub, faInt(int64(len(c.Panels))), faInt(int64(c.Clients)), gb(c.MonthBytes))
	case indent != "":
		kind := "پنل فروخته‌شده"
		if c.ParentID != "" {
			kind = "زیرفروشنده"
		}
		fmt.Fprintf(&sb, "%s%s · اعتبار %s · %s کاربر", sub, kind, gb(c.VolumeCredit), faInt(int64(c.Clients)))
	default:
		fmt.Fprintf(&sb, "%sاعتبار %s · %s کاربر · این ماه %s", sub, gb(c.VolumeCredit), faInt(int64(c.Clients)), gb(c.MonthBytes))
	}
	if c.Credit && c.Balance > 0 && g != hubcore.RepGroupCredit {
		fmt.Fprintf(&sb, " · بدهی %s", faMoney(c.Balance))
	}
	return sb.String()
}

// repGroupView lists one group, a page at a time; under each reseller the
// panels it sold and its sub-sellers.
func (b *Bot) repGroupView(ctx context.Context, chat int64, g string, page int) {
	if repGroupName[g] == "" {
		b.repsView(ctx, chat)
		return
	}
	cards, ok := b.repCards(ctx, chat)
	if !ok {
		return
	}
	byID := map[string]hubcore.RepCard{}
	var list []hubcore.RepCard
	for _, c := range cards {
		byID[c.ID] = c
		if inGroup(c, g) {
			list = append(list, c)
		}
	}
	// The ones under a special reseller sit together, by that reseller;
	// otherwise the busiest first (a credit list: the biggest debt first).
	owner := func(c hubcore.RepCard) string { return firstNonEmpty(c.ParentID, c.SoldBy) }
	sort.SliceStable(list, func(i, j int) bool {
		a, z := list[i], list[j]
		if g == hubcore.RepGroupUnder && owner(a) != owner(z) {
			return owner(a) < owner(z)
		}
		if a.Enabled != z.Enabled {
			return a.Enabled
		}
		if (g == hubcore.RepGroupCredit || g == hubcore.RepGroupNormal) && a.Balance != z.Balance {
			return a.Balance > z.Balance
		}
		return a.MonthBytes > z.MonthBytes
	})
	pages := max((len(list)+repsPerPage-1)/repsPerPage, 1)
	page = min(max(page, 0), pages-1)
	shown := list[min(page*repsPerPage, len(list)):min((page+1)*repsPerPage, len(list))]
	var sb strings.Builder
	sb.WriteString(repGroupHead[g] + "\n")
	if len(list) == 0 {
		sb.WriteString("\nکسی در این دسته نیست. از کارت هر نماینده با «🔀 جابه‌جایی» می‌توانید او را به این دسته بیاورید.")
	}
	last := "-"
	kb := &Keyboard{}
	var pair []Button
	add := func(c hubcore.RepCard, prefix string) {
		pair = append(pair, cbBtn(prefix+repOn(c)+" "+c.Name, "a:rv:"+c.ID))
		if len(pair) == 2 {
			kb.Rows = append(kb.Rows, pair)
			pair = nil
		}
	}
	nested := g != hubcore.RepGroupUnder && g != hubcore.RepGroupCredit
	for _, c := range shown {
		if g == hubcore.RepGroupUnder && owner(c) != last {
			last = owner(c)
			name := last
			if o, ok := byID[last]; ok {
				name = o.Name
			}
			fmt.Fprintf(&sb, "\n⭐ <b>زیر %s</b>\n", esc(name))
		}
		sb.WriteString(repLine(c, g, ""))
		add(c, "")
		if !nested {
			continue
		}
		for _, id := range append(append([]string{}, c.Panels...), c.Subs...) {
			if k, ok := byID[id]; ok {
				sb.WriteString(repLine(k, g, "    └ "))
				add(k, "└ ")
			}
		}
	}
	if len(pair) > 0 {
		kb.Rows = append(kb.Rows, pair)
	}
	if pages > 1 {
		fmt.Fprintf(&sb, "\n\nصفحهٔ %s از %s", faInt(int64(page+1)), faInt(int64(pages)))
		var nav []Button
		if page > 0 {
			nav = append(nav, cbBtn("‹ قبلی", "a:rg:"+g+":"+strconv.Itoa(page-1)))
		}
		if page < pages-1 {
			nav = append(nav, cbBtn("بعدی ›", "a:rg:"+g+":"+strconv.Itoa(page+1)))
		}
		kb.Rows = append(kb.Rows, nav)
	}
	kb.Rows = append(kb.Rows, back("a:reps"))
	b.send(ctx, chat, sb.String(), kb)
}

func (b *Bot) repCardOf(ctx context.Context, chat int64, id string) (hubcore.RepCard, []hubcore.RepCard, bool) {
	cards, ok := b.repCards(ctx, chat)
	if !ok {
		return hubcore.RepCard{}, nil, false
	}
	for _, c := range cards {
		if c.ID == id {
			return c, cards, true
		}
	}
	b.send(ctx, chat, "این نماینده پیدا نشد.", &Keyboard{Rows: [][]Button{back("a:reps")}})
	return hubcore.RepCard{}, nil, false
}

// repCardView is one reseller: its numbers and what the owner can do.
func (b *Bot) repCardView(ctx context.Context, chat int64, id, note string) {
	c, _, ok := b.repCardOf(ctx, chat, id)
	if !ok {
		return
	}
	var sb strings.Builder
	if note != "" {
		sb.WriteString(note + "\n\n")
	}
	state := "✅ روشن"
	if !c.Enabled {
		state = "⏸ خاموش"
	}
	fmt.Fprintf(&sb, "💼 %s\n%s · دسته: %s", repTitle(c), state, repGroupName[tabOf(c)])
	if c.Credit {
		sb.WriteString(" · 💳 اعتباری")
	}
	switch {
	case c.ParentID != "":
		fmt.Fprintf(&sb, "\nزیرفروشندهٔ <b>%s</b>", esc(c.ParentID))
	case c.SoldBy != "":
		fmt.Fprintf(&sb, "\nفروخته‌شده توسط <b>%s</b> (از ربات او شارژ می‌کند)", esc(c.SoldBy))
	}
	fmt.Fprintf(&sb, "\n\n💾 اعتبار: <b>%s</b> · %s واحد\n👥 کاربر: %s\n📊 مصرف امروز %s · این ماه %s",
		gb(c.VolumeCredit), faInt(c.UnlimitedUnits), faInt(int64(c.Clients)), gb(c.TodayBytes), gb(c.MonthBytes))
	if len(c.Subs) > 0 || c.Credit && len(c.Panels) > 0 {
		sb.WriteString(" (با زیرمجموعه‌ها)")
	}
	if c.Credit {
		fmt.Fprintf(&sb, "\n💰 بدهی: <b>%s تومان</b> (هزینهٔ این ماه %s)", faMoney(c.Balance), faMoney(c.MonthCharged))
	}
	if len(c.Panels) > 0 {
		fmt.Fprintf(&sb, "\n🏪 پنل‌هایی که فروخته: %s", esc(strings.Join(c.Panels, "، ")))
	}
	if len(c.Subs) > 0 {
		fmt.Fprintf(&sb, "\n👥 زیرفروشنده‌ها: %s", esc(strings.Join(c.Subs, "، ")))
	}
	capRow := []Button(nil)
	if c.Credit && c.Special {
		fmt.Fprintf(&sb, "\n🔒 سقف بدهی: %s", debtCapText(b.Store.ResaleOf(ctx, c.ID).DebtCap))
		capRow = row(cbBtn("🔒 سقف بدهی", "a:rdc:"+c.ID))
	}
	toggle := cbBtn("⏸ خاموش شود", "a:ren:"+c.ID+":0")
	if !c.Enabled {
		toggle = cbBtn("▶️ روشن شود", "a:ren:"+c.ID+":1")
	}
	kb := &Keyboard{Rows: [][]Button{
		row(cbBtn("+۵۰ گیگ", "a:rc:"+c.ID+":50:0"), cbBtn("+۱ واحد", "a:rc:"+c.ID+":0:1")),
		row(toggle, cbBtn("🔀 جابه‌جایی", "a:rmv:"+c.ID))}}
	if capRow != nil {
		kb.Rows = append(kb.Rows, capRow)
	}
	kb.Rows = append(kb.Rows, back("a:rg:"+tabOf(c)+":0"))
	b.send(ctx, chat, sb.String(), kb)
}

// ownerRepSwitch turns a reseller on, or (after asking) off.
func (b *Bot) ownerRepSwitch(ctx context.Context, chat int64, id string, on, sure bool) {
	c, _, ok := b.repCardOf(ctx, chat, id)
	if !ok {
		return
	}
	if !on && !sure {
		b.send(ctx, chat, fmt.Sprintf("⏸ %s خاموش شود؟\nدیگر نمی‌تواند وارد پنل شود یا بفروشد؛ کاربرهایش کار می‌کنند.", repTitle(c)), &Keyboard{Rows: [][]Button{
			row(cbBtn("بله، خاموش شود", "a:renok:"+id+":0"), cbBtn("انصراف", "a:rv:"+id))}})
		return
	}
	if err := b.Store.PutRep(ctx, hubcore.Rep{ID: id, Name: c.Name, Enabled: on}); err != nil {
		b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("a:rv:" + id)}})
		return
	}
	note := "▶️ روشن شد."
	if !on {
		note = "⏸ خاموش شد."
	}
	b.repCardView(ctx, chat, id, note)
}

// repMoveView offers the groups a reseller can move to.
func (b *Bot) repMoveView(ctx context.Context, chat int64, id string) {
	c, _, ok := b.repCardOf(ctx, chat, id)
	if !ok {
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "🔀 <b>جابه‌جایی</b> %s\nالان: %s", repTitle(c), repGroupName[c.Group])
	if c.Credit {
		sb.WriteString(" · 💳 اعتباری")
	}
	kb := &Keyboard{}
	if c.ParentID != "" {
		fmt.Fprintf(&sb, "\n\nزیرفروشندهٔ <b>%s</b> است. برای رفتن به دستهٔ دیگر، اول پنل مستقل می‌شود؛ اگر %s نمایندهٔ ویژه باشد، زیر همان می‌ماند.", esc(c.ParentID), esc(c.ParentID))
		kb.Rows = append(kb.Rows, row(cbBtn("🔓 پنل مستقل شود", "a:rdt:"+id)))
	} else {
		sb.WriteString("\n\n⭐ ویژه: اجازهٔ فروش پنل می‌گیرد.\n🛒 / 🗂 / 🔌: فقط دسته‌اش عوض می‌شود (اگر ویژه یا زیرمجموعه بود، از آن بیرون می‌آید).\n🏪 زیر یک ویژه: فروشندهٔ پنلش آن نماینده می‌شود و از ربات او شارژ می‌کند.\n💳 / 💵: حسابش در بخش مالی اعتباری یا نقدی می‌شود.")
		var opts []Button
		for _, g := range []string{hubcore.RepGroupSpecial, hubcore.RepGroupBot, hubcore.RepGroupNormal, hubcore.RepGroupAPI} {
			if g != c.Group {
				opts = append(opts, cbBtn(repGroupName[g], "a:rto:"+id+":"+g))
			}
		}
		under := "🏪 زیر یک نمایندهٔ ویژه"
		if c.SoldBy != "" {
			under = "🏪 نمایندهٔ ویژهٔ دیگر"
		}
		opts = append(opts, cbBtn(under, "a:rto:"+id+":"+hubcore.RepGroupUnder))
		kb.Rows = append(kb.Rows, opts[:2], opts[2:4])
		if len(opts) > 4 {
			kb.Rows = append(kb.Rows, opts[4:])
		}
		if c.Credit {
			kb.Rows = append(kb.Rows, row(cbBtn("💵 نقدی شود", "a:rfm:"+id+":cash")))
		} else {
			kb.Rows = append(kb.Rows, row(cbBtn("💳 اعتباری شود", "a:rfm:"+id+":credit")))
		}
	}
	kb.Rows = append(kb.Rows, back("a:rv:"+id))
	b.send(ctx, chat, sb.String(), kb)
}

// specialsFor are the special resellers a panel can be put under, by id.
func specialsFor(cards []hubcore.RepCard, id string) []hubcore.RepCard {
	var out []hubcore.RepCard
	for _, c := range cards {
		if c.Special && c.ID != id {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// repMove moves a reseller (a:rto:<id>:<group>, a:rsb:<id>:<n> for the n-th
// special reseller).
func (b *Bot) repMove(ctx context.Context, chat int64, id, to string, pick int) {
	c, cards, ok := b.repCardOf(ctx, chat, id)
	if !ok {
		return
	}
	seller := ""
	if to == hubcore.RepGroupUnder {
		list := specialsFor(cards, id)
		if pick < 0 || pick >= len(list) {
			kb := &Keyboard{}
			for i, s := range list {
				kb.Rows = append(kb.Rows, row(cbBtn("⭐ "+s.Name, "a:rsb:"+id+":"+strconv.Itoa(i))))
			}
			kb.Rows = append(kb.Rows, back("a:rmv:"+id))
			text := fmt.Sprintf("🏪 %s زیر کدام نمایندهٔ ویژه برود؟", repTitle(c))
			if len(list) == 0 {
				text = "نمایندهٔ ویژهٔ دیگری نیست."
			}
			b.send(ctx, chat, text, kb)
			return
		}
		seller = list[pick].ID
	}
	if err := b.Store.MoveRep(ctx, "telegram", id, to, seller); err != nil {
		b.send(ctx, chat, "جابه‌جا نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("a:rmv:" + id)}})
		return
	}
	note := "✅ به دستهٔ " + repGroupName[to] + " رفت."
	if seller != "" {
		note = "✅ حالا زیر <b>" + esc(seller) + "</b> است."
	}
	b.repCardView(ctx, chat, id, note)
}

// repDetach asks, then makes a sub-seller a panel of its own.
func (b *Bot) repDetach(ctx context.Context, chat int64, id string, sure bool) {
	c, _, ok := b.repCardOf(ctx, chat, id)
	if !ok {
		return
	}
	if !sure {
		p := esc(c.ParentID)
		b.send(ctx, chat, fmt.Sprintf("🔓 %s از زیر <b>%s</b> جدا و پنل مستقل شود؟\n\n• کاربرها، اعتبار و ورودهایش می‌ماند.\n• خودش محصول تعریف می‌کند و قوانین %s دیگر رویش نیست.\n• اگر %s نمایندهٔ ویژه باشد، زیر همان می‌ماند و از ربات او شارژ می‌کند.\n\nاین کار از ربات برنمی‌گردد.", repTitle(c), p, p, p),
			&Keyboard{Rows: [][]Button{row(cbBtn("بله، جدا شود", "a:rdtok:"+id), cbBtn("انصراف", "a:rv:"+id))}})
		return
	}
	seller, err := b.Store.DetachSub(ctx, "telegram", id)
	if err != nil {
		b.send(ctx, chat, "جدا نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("a:rv:" + id)}})
		return
	}
	note := "✅ پنل مستقل شد."
	if seller != "" {
		note = "✅ پنل مستقل شد و زیر <b>" + esc(seller) + "</b> ماند."
	}
	b.repCardView(ctx, chat, id, note)
}

// repFinMode puts a reseller on credit or cash in the books.
func (b *Bot) repFinMode(ctx context.Context, chat int64, id, mode string) {
	if err := b.Store.SetRepFinMode(ctx, id, mode); err != nil {
		b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("a:rv:" + id)}})
		return
	}
	note := "💳 اعتباری شد. قیمت عمدهٔ پنل‌هایی که می‌فروشد (و فاکتورهای بازش) به حسابش می‌رود. برای مصرف خودش، قیمت هر ترابایت را در پنل ← مالی ← نماینده‌ها بزنید."
	if mode == "cash" {
		note = "💵 نقدی شد."
	}
	b.repCardView(ctx, chat, id, note)
}

// debtCapText is a credit reseller's debt limit in words.
func debtCapText(v int64) string {
	if v <= 0 {
		return "بدون سقف"
	}
	return faMoney(v) + " تومان"
}

// setDebtCap sets the most a credit reseller may owe (0 = no limit).
func (b *Bot) setDebtCap(ctx context.Context, chat int64, rep string, v int64) {
	if err := b.Store.SetResaleDebtCap(ctx, rep, v); err != nil {
		b.send(ctx, chat, "انجام نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("a:rv:" + rep)}})
		return
	}
	b.repCardView(ctx, chat, rep, "✅ سقف بدهی: "+debtCapText(v))
}

// repSalesView is the owner's report on the resellers over some days.
func (b *Bot) repSalesView(ctx context.Context, chat int64, days int) {
	r, err := b.Store.RepSalesReport(ctx, days)
	if err != nil {
		b.send(ctx, chat, "خوانده نشد: "+esc(faErr(err)), &Keyboard{Rows: [][]Button{back("a:reps")}})
		return
	}
	period := map[int]string{1: "امروز", 7: "۷ روز اخیر", 30: "۳۰ روز اخیر", 90: "۹۰ روز اخیر"}[r.Days]
	var sb strings.Builder
	fmt.Fprintf(&sb, "📊 <b>گزارش نماینده‌ها</b> · %s\n%s", period, line)
	t := r.Total
	fmt.Fprintf(&sb, "\n👥 فروش نماینده‌ها: <b>%s</b> کاربر · %s", faInt(t.Sales), gb(t.Sold))
	if t.ShopToman > 0 {
		fmt.Fprintf(&sb, "\n🛒 فروش فروشگاه‌هایشان: %s تومان", faMoney(t.ShopToman))
	}
	fmt.Fprintf(&sb, "\n⭐ پنل فروخته ویژه‌ها: <b>%s</b> · %s تومان · سهم شما %s تومان", faInt(t.Panels), faMoney(t.PanelToman), faMoney(t.PanelCost))
	if r.Owed > 0 {
		fmt.Fprintf(&sb, "\n💳 بدهی کل اعتباری‌ها: <b>%s تومان</b>", faMoney(r.Owed))
	}
	// The ones that sold, the busiest first.
	shown := 0
	sb.WriteString("\n\n<b>فروش هر نماینده</b>")
	for _, x := range r.Rows {
		if x.Sales == 0 && x.Sold == 0 && x.Panels == 0 {
			continue
		}
		if shown == 20 {
			sb.WriteString("\n…")
			break
		}
		shown++
		mark := ""
		if x.Special {
			mark = " ⭐"
		}
		if x.Credit {
			mark += " 💳"
		}
		fmt.Fprintf(&sb, "\n• <b>%s</b>%s: %s کاربر · %s", esc(x.Name), mark, faInt(x.Sales), gb(x.Sold))
		if x.Panels > 0 {
			fmt.Fprintf(&sb, " · %s پنل (%s تومان)", faInt(x.Panels), faMoney(x.PanelToman))
		}
	}
	if shown == 0 {
		sb.WriteString("\nدر این بازه فروشی نبوده است.")
	}
	var debtors []hubcore.RepSaleRow
	for _, x := range r.Rows {
		if x.Credit && x.Balance > 0 {
			debtors = append(debtors, x)
		}
	}
	sort.Slice(debtors, func(i, j int) bool { return debtors[i].Balance > debtors[j].Balance })
	if len(debtors) > 0 {
		sb.WriteString("\n\n<b>💳 حساب‌های منفی</b>")
		for _, x := range debtors {
			fmt.Fprintf(&sb, "\n• <b>%s</b>: −%s تومان", esc(x.Name), faMoney(x.Balance))
		}
	}
	chip := func(d int, label string) Button {
		if d == r.Days {
			label = "• " + label + " •"
		}
		return cbBtn(label, "a:rrep:"+strconv.Itoa(d))
	}
	b.send(ctx, chat, sb.String(), &Keyboard{Rows: [][]Button{
		row(chip(1, "امروز"), chip(7, "۷ روز"), chip(30, "۳۰ روز"), chip(90, "۹۰ روز")),
		back("a:reps")}})
}
