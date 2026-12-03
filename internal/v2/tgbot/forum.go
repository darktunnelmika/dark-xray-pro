package tgbot

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Notices in a forum group. The owner (main bot) or a reseller (its own
// bot) makes a group with Topics on, adds the bot as an admin that may
// manage topics and sends /setup there: the bot opens one topic per kind
// of notice and posts each notice in its topic, so the private chat stays
// for menus and payment receipts. Receipts waiting for approval never go to
// the group: they come to the staff's private chats, and the group gets one
// line once a receipt is decided. Without a group, or if posting fails,
// notices go to the private chats as before. Only panel staff can use the
// buttons; anyone else in the group just reads.

type forumAPI interface {
	CreateForumTopic(ctx context.Context, chat int64, name string, color int) (int64, error)
	SendThread(ctx context.Context, chat, thread int64, text string, kb *Keyboard) (int64, error)
	SendPhotoIDThread(ctx context.Context, chat, thread int64, fileID, caption string, kb *Keyboard) error
	SendDocumentThread(ctx context.Context, chat, thread int64, name string, data []byte, caption string) error
}

type forumCfg struct {
	Chat   int64            `json:"chat"`
	Title  string           `json:"title"`
	Topics map[string]int64 `json:"topics"`
}

type topicDef struct {
	key, name string
	color     int
	about     string
}

// Topic colours are the six Telegram allows.
var ownerTopics = []topicDef{
	{"orders", "🛒 سفارش‌ها و پرداخت‌ها", 0x6FB9F0, "فروش‌ها، سفارش‌های تازه، فروش با استارز و نتیجهٔ هر رسید (تأیید یا رد) اینجا می‌آید. خود عکس رسیدها برای تأیید در چت خصوصی ربات می‌آید."},
	{"tickets", "🎫 تیکت‌ها", 0xFFD67E, "پیام مشتری‌ها به پشتیبانی. برای جواب، روی پیام تیکت Reply کنید یا «پاسخ» را بزنید."},
	{"nodes", "📡 نودها و تونل‌ها", 0xFF93B2, "قطع و وصل شدن نودها، تونل‌ها و Xray، و فشار CPU و رم نودها."},
	{"reps", "💼 نماینده‌ها", 0xCB86DB, "اعتبار رو به اتمام نماینده‌ها، پایان دورهٔ پنل‌ها، فاکتورها و نتیجهٔ رسیدهای نماینده‌ها."},
	{"reports", "📊 گزارش‌ها", 0x8EEE98, "گزارش روزانهٔ فروش و وضعیت."},
	{"backups", "💾 بکاپ‌ها", 0xFB6F5F, "فایل بکاپ رمزگذاری‌شدهٔ خودکار."},
	{"system", "🛡 سیستم و امنیت", 0x6FB9F0, "ورود به پنل، قفل شدن IP، آپدیت هاب، دیسک و CPU و رم هاب، API پارتنر و خاموش شدن خودکار اینباندها."},
}

var repTopics = []topicDef{
	{"orders", "🛒 سفارش‌ها و پرداخت‌ها", 0x6FB9F0, "سفارش‌ها و فروش‌های مشتری‌های شما و نتیجهٔ هر رسید (تأیید یا رد). خود عکس رسیدها برای تأیید در چت خصوصی ربات می‌آید."},
	{"tickets", "🎫 تیکت‌ها", 0xFFD67E, "پیام مشتری‌ها به پشتیبانی. برای جواب، روی پیام تیکت Reply کنید یا «پاسخ» را بزنید."},
	{"reports", "💳 اعتبار و گزارش", 0x8EEE98, "هشدار اعتبار رو به اتمام و خلاصهٔ روزانهٔ فروش."},
}

func (b *Bot) topicDefs() []topicDef {
	if b.Seller == "" {
		return ownerTopics
	}
	return repTopics
}

func (b *Bot) forumKey() string { return "tg_forum:" + b.Seller }

func (b *Bot) forum(ctx context.Context) (forumCfg, bool) {
	var c forumCfg
	if json.Unmarshal([]byte(b.Store.Setting(ctx, b.forumKey())), &c) != nil || c.Chat == 0 || len(c.Topics) == 0 {
		return c, false
	}
	return c, true
}

// noticeTarget: the topic for a kind of notice ("reps" falls back to
// "reports" in a reseller's group).
func (b *Bot) noticeTarget(ctx context.Context, topic string) (chat, thread int64, ok bool) {
	c, on := b.forum(ctx)
	if !on {
		return 0, 0, false
	}
	if _, isForum := b.API.(forumAPI); !isForum {
		return 0, 0, false
	}
	t, has := c.Topics[topic]
	if !has {
		if id := b.addTopic(ctx, topic); id != 0 {
			return c.Chat, id, true
		}
		t, has = c.Topics["reports"]
	}
	return c.Chat, t, has
}

// addTopic opens a topic this bot knows but its group lacks (the group was
// set up before the topic existed), at most once an hour per topic. It
// returns 0 when the topic is unknown here or cannot be made.
func (b *Bot) addTopic(ctx context.Context, key string) int64 {
	var def *topicDef
	for _, t := range b.topicDefs() {
		if t.key == key {
			def = &t
			break
		}
	}
	if def == nil {
		return 0
	}
	f, ok := b.API.(forumAPI)
	if !ok {
		return 0
	}
	b.topicMu.Lock()
	defer b.topicMu.Unlock()
	c, on := b.forum(ctx) // read again: another call may have made it
	if !on {
		return 0
	}
	if id := c.Topics[key]; id != 0 {
		return id
	}
	if b.topicTry == nil {
		b.topicTry = map[string]time.Time{}
	}
	if last, tried := b.topicTry[key]; tried && b.now().Sub(last) < time.Hour {
		return 0
	}
	b.topicTry[key] = b.now()
	id, err := f.CreateForumTopic(ctx, c.Chat, def.name, def.color)
	if err != nil {
		b.logf("tgbot forum: topic %s: %v", key, err)
		return 0
	}
	c.Topics[key] = id
	raw, _ := json.Marshal(c)
	if err := b.Store.SetSetting(ctx, b.forumKey(), string(raw)); err != nil {
		return 0
	}
	_, _ = f.SendThread(ctx, c.Chat, id, "📌 "+def.about, nil)
	return id
}

// staffChats: who gets notices without a group — the owner's chats in the
// main bot, the reseller and its bot admins in a reseller's bot.
func (b *Bot) staffChats(ctx context.Context) []int64 {
	if b.Seller == "" {
		out := make([]int64, 0, len(b.Owners))
		for id := range b.Owners {
			out = append(out, id)
		}
		return out
	}
	return b.Store.TgRepChats(ctx, b.Seller)
}

// notify posts a notice in its topic, or to the staff chats. It returns the
// sent message per chat (for Reply mapping).
func (b *Bot) notify(ctx context.Context, topic, text string, kb *Keyboard) map[int64]int64 {
	if chat, thread, ok := b.noticeTarget(ctx, topic); ok {
		id, err := b.API.(forumAPI).SendThread(ctx, chat, thread, text, kb)
		if err == nil {
			return map[int64]int64{chat: id}
		}
		b.logf("tgbot forum %s: %v (sending to private chats)", topic, err)
	}
	out := map[int64]int64{}
	for _, c := range b.staffChats(ctx) {
		out[c] = b.send(ctx, c, text, kb)
	}
	return out
}

func (b *Bot) notifyPhoto(ctx context.Context, topic, fileID, caption string, kb *Keyboard) {
	if chat, thread, ok := b.noticeTarget(ctx, topic); ok {
		if err := b.API.(forumAPI).SendPhotoIDThread(ctx, chat, thread, fileID, caption, kb); err == nil {
			return
		} else {
			b.logf("tgbot forum %s: %v", topic, err)
		}
	}
	for _, c := range b.staffChats(ctx) {
		if err := b.API.SendPhotoID(ctx, c, fileID, caption, kb); err != nil {
			b.logf("tgbot receipt: %v", err)
		}
	}
}

// notifyDoc posts a file in its topic; ok=false means no group took it.
func (b *Bot) notifyDoc(ctx context.Context, topic, name string, data []byte, caption string) bool {
	chat, thread, ok := b.noticeTarget(ctx, topic)
	if !ok {
		return false
	}
	if err := b.API.(forumAPI).SendDocumentThread(ctx, chat, thread, name, data, caption); err != nil {
		b.logf("tgbot forum %s: %v", topic, err)
		return false
	}
	return true
}

// notifyReceipt sends a payment receipt waiting for approval to the staff's
// private chats only, never to the group: money is checked and approved
// there, and the group gets one line about the decision (logDecision).
func (b *Bot) notifyReceipt(ctx context.Context, fileID, caption string, kb *Keyboard) {
	for _, c := range b.staffChats(ctx) {
		if err := b.API.SendPhotoID(ctx, c, fileID, caption, kb); err != nil {
			b.logf("tgbot receipt: %v", err)
		}
	}
}

// toStaff sends a text to the staff's private chats only (what belongs with
// the receipts, like the payer's card digits).
func (b *Bot) toStaff(ctx context.Context, text string, kb *Keyboard) {
	for _, c := range b.staffChats(ctx) {
		b.send(ctx, c, text, kb)
	}
}

// groupLog posts a line in a topic of the group, and nowhere else: without
// a group (or if posting fails) it is dropped, since the private chats
// already saw what it records.
func (b *Bot) groupLog(ctx context.Context, topic, text string) {
	chat, thread, ok := b.noticeTarget(ctx, topic)
	if !ok {
		return
	}
	if _, err := b.API.(forumAPI).SendThread(ctx, chat, thread, text, nil); err != nil {
		b.logf("tgbot forum %s: %v", topic, err)
	}
}

// staffName names a staff member for the group's log lines.
func (b *Bot) staffName(ctx context.Context, chat int64) string {
	if n := strings.TrimSpace(b.Store.TgName(ctx, chat)); n != "" {
		return n
	}
	return strconv.FormatInt(chat, 10)
}

// logDecision records in the group that a receipt was approved or
// rejected, and by whom.
func (b *Bot) logDecision(ctx context.Context, topic string, by int64, approve bool, what string, amount int64) {
	mark, verb := "✅", "تأیید شد"
	if !approve {
		mark, verb = "❌", "رد شد"
	}
	text := fmt.Sprintf("%s رسید %s · %s تومان · %s", mark, what, faMoney(amount), verb)
	if by != 0 {
		text += " · " + esc(b.staffName(ctx, by))
	}
	b.groupLog(ctx, topic, text)
}

// groupAdmin: may this user set the group up — an owner in the main bot,
// the reseller itself (role owner) in a reseller's bot.
func (b *Bot) groupAdmin(ctx context.Context, user int64) bool {
	if b.Seller == "" {
		return b.Owners[user]
	}
	rep, role := b.repOf(ctx, user)
	return rep == b.Seller && role == "owner"
}

func (b *Bot) groupSay(ctx context.Context, m *Message, text string) {
	if f, ok := b.API.(forumAPI); ok && m.Thread != 0 {
		if _, err := f.SendThread(ctx, m.Chat.ID, m.Thread, text, nil); err == nil {
			return
		}
	}
	_, _ = b.API.Send(ctx, m.Chat.ID, text, nil, 0)
}

// onGroupMessage handles the few things the bot does in a group: /setup,
// /unsetup, and staff answering a ticket by Reply.
func (b *Bot) onGroupMessage(ctx context.Context, m *Message) {
	text := strings.TrimSpace(m.Text)
	cmd := strings.SplitN(strings.SplitN(text, " ", 2)[0], "@", 2)[0]
	user := m.From.ID
	switch cmd {
	case "/setup":
		if !b.groupAdmin(ctx, user) {
			return
		}
		b.setupForum(ctx, m)
		return
	case "/unsetup":
		if !b.groupAdmin(ctx, user) {
			return
		}
		if c, ok := b.forum(ctx); ok && c.Chat == m.Chat.ID {
			_ = b.Store.SetSetting(ctx, b.forumKey(), "")
			b.groupSay(ctx, m, "اعلان‌ها از این گروه برداشته شد و دوباره به چت خصوصی می‌روند.")
		}
		return
	}
	// A staff Reply to a ticket notice answers the customer.
	if m.ReplyTo != nil && text != "" && !strings.HasPrefix(text, "/") && b.isTicketStaff(ctx, user) {
		if id, _, err := b.Store.TgTicketChat(ctx, m.Chat.ID, m.ReplyTo.ID); err == nil {
			t, err := b.Store.TicketReply(ctx, b.ticketPrincipal(user), id, "tg:"+strconv.FormatInt(user, 10), text, true)
			if err != nil {
				b.groupSay(ctx, m, "ارسال نشد.")
				return
			}
			b.send(ctx, t.Chat, fmt.Sprintf("📩 <b>پاسخ پشتیبانی</b> (تیکت #%d)\n%s\n%s", id, line, esc(text)), customerSupportKB)
			b.groupSay(ctx, m, fmt.Sprintf("✅ پاسخ تیکت #%d ارسال شد.", id))
		}
	}
}

func (b *Bot) setupForum(ctx context.Context, m *Message) {
	f, ok := b.API.(forumAPI)
	if !ok {
		return
	}
	if !m.Chat.IsForum {
		b.groupSay(ctx, m, "برای دسته‌بندی اعلان‌ها، اول در تنظیمات گروه «Topics» را روشن کنید، ربات را ادمین با دسترسی «مدیریت تاپیک‌ها» کنید و دوباره /setup بزنید.")
		return
	}
	c, _ := b.forum(ctx)
	if c.Chat != m.Chat.ID {
		c = forumCfg{Chat: m.Chat.ID, Topics: map[string]int64{}}
	}
	if c.Topics == nil {
		c.Topics = map[string]int64{}
	}
	c.Title = m.Chat.Title
	var made []string
	for _, t := range b.topicDefs() {
		if c.Topics[t.key] != 0 {
			continue
		}
		id, err := f.CreateForumTopic(ctx, m.Chat.ID, t.name, t.color)
		if err != nil {
			b.groupSay(ctx, m, "ساخت تاپیک ممکن نشد. ربات باید ادمین گروه با دسترسی «مدیریت تاپیک‌ها» باشد.\n"+esc(faErr(err)))
			return
		}
		c.Topics[t.key] = id
		made = append(made, t.name)
		_, _ = f.SendThread(ctx, m.Chat.ID, id, "📌 "+t.about, nil)
	}
	raw, _ := json.Marshal(c)
	if err := b.Store.SetSetting(ctx, b.forumKey(), string(raw)); err != nil {
		b.groupSay(ctx, m, "ذخیره نشد.")
		return
	}
	msg := "✅ اعلان‌ها از این به بعد در تاپیک‌های این گروه می‌آیند و چت خصوصی فقط برای منوهاست."
	if len(made) == 0 {
		msg = "✅ این گروه از قبل تنظیم است؛ تاپیک‌ها سر جایشان هستند."
	}
	msg += "\n\nدکمه‌ها (تأیید سفارش، پاسخ تیکت) فقط برای ادمین‌های پنل کار می‌کنند. برای برداشتن: /unsetup"
	b.groupSay(ctx, m, msg)
}
