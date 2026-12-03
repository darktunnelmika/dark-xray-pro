package tgbot

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// healthLines add to the owner's daily report what may need a look: the
// resellers' bots that stopped, tickets waiting, the last backup, and how
// many came, tried and still owe a receipt.
func (b *Bot) healthLines(ctx context.Context) string {
	var sb strings.Builder
	h := b.Store.Health(ctx)
	fmt.Fprintf(&sb, "\n\n👥 کاربر تازه: %s · 🎁 تست: %s · 🧾 بدون رسید: %s", faInt(int64(h.NewUsers)), faInt(int64(h.Trials)), faInt(int64(h.Unpaid)))
	if h.OpenTickets > 0 {
		fmt.Fprintf(&sb, "\n💬 تیکت منتظر جواب: %s", faInt(int64(h.OpenTickets)))
		if h.StaleTickets > 0 {
			fmt.Fprintf(&sb, " (⚠️ %s تا بیش از یک روز)", faInt(int64(h.StaleTickets)))
		}
	}
	on, off := 0, []string{}
	for _, c := range b.Store.RepBotsAll(ctx) {
		st := b.Store.RepBotOf(ctx, c.Rep)
		switch {
		case st.Running:
			on++
		case c.Token != "":
			why := ""
			if st.Error != "" {
				why = "، " + clip(st.Error, 60)
			}
			off = append(off, "<code>"+esc(c.Rep)+"</code>"+esc(why))
		}
	}
	fmt.Fprintf(&sb, "\n🤖 ربات نماینده‌ها: %s روشن", faInt(int64(on)))
	if len(off) > 0 {
		fmt.Fprintf(&sb, "\n⚠️ ربات‌های خاموش: %s", strings.Join(off, "، "))
	}
	if b.Store.Setting(ctx, "tg_backup_pass") != "" {
		last, _ := strconv.ParseInt(b.Store.Setting(ctx, "tg_backup_last"), 10, 64)
		if last > 0 {
			ago := (b.now().Unix() - last) / 3600
			mark := "💾"
			if hrs := int64(b.Store.BackupHours(ctx)); hrs > 0 && ago > 2*hrs {
				mark = "⚠️ 💾"
			}
			fmt.Fprintf(&sb, "\n%s آخرین بکاپ تلگرام: %s ساعت پیش", mark, faInt(ago))
		}
	}
	return sb.String()
}

// healthReport tells the owners right away when nodes leave the panel (a
// node that is down already has its own alert in watchNodes).
func (b *Bot) healthReport(ctx context.Context) {
	nodes, err := b.Store.Nodes(ctx)
	if err != nil {
		return
	}
	var ids []string
	for _, n := range nodes {
		ids = append(ids, n.ID)
	}
	slices.Sort(ids)
	cur := strings.Join(ids, ",")
	prev := b.Store.Setting(ctx, "health_nodes")
	if prev == cur {
		return
	}
	_ = b.Store.SetSetting(ctx, "health_nodes", cur)
	if prev == "" {
		return // the first look: nothing to compare with
	}
	var gone []string
	for _, id := range strings.Split(prev, ",") {
		if id != "" && !slices.Contains(ids, id) {
			gone = append(gone, "<b>"+esc(id)+"</b>")
		}
	}
	if len(gone) == 0 {
		return
	}
	b.notify(ctx, "nodes", notice(fmt.Sprintf("⚠️ %s نود از پنل حذف شد", faInt(int64(len(gone)))), fact("📡", "نودها", strings.Join(gone, "، ")),
		fact("🖥", "الان در پنل", faInt(int64(len(ids)))+" نود"), tip("اگر این کار شما نبوده، بررسی کنید.")), nil)
}
