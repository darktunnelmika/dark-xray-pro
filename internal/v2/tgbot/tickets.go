package tgbot

import (
	"context"
	"strconv"
	"strings"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// Support tickets in the bot. A customer's message joins their open ticket
// with this bot's seller (or opens one); the seller's staff get it with
// "answer" and "close" buttons and can also just Reply to it. Answers typed
// in the panel come through the outbox on each tick.

func (b *Bot) isTicketStaff(ctx context.Context, chat int64) bool {
	if b.Seller == "" {
		return b.Owners[chat]
	}
	rep, _ := b.repOf(ctx, chat)
	return rep == b.Seller
}

func (b *Bot) ticketPrincipal(chat int64) hubcore.Principal {
	if b.Seller == "" {
		return hubcore.Principal{User: "tg:" + strconv.FormatInt(chat, 10), Role: "owner"}
	}
	return hubcore.Principal{User: "tg:" + strconv.FormatInt(chat, 10), Role: "rep", RepID: b.Seller}
}

func ticketKB(id int64) *Keyboard {
	s := strconv.FormatInt(id, 10)
	return &Keyboard{Rows: [][]Button{{{Text: "✍️ پاسخ", Data: "T:r:" + s}, {Text: "✅ بستن تیکت", Data: "T:c:" + s}}}}
}

var customerSupportKB = &Keyboard{Rows: [][]Button{{{Text: "💬 پاسخ / پیام جدید", Data: "support"}, {Text: "« منو", Data: "home"}}}}

func (b *Bot) ticket(ctx context.Context, chat int64, name, username, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	id, isNew, err := b.Store.CustomerTicket(ctx, b.Seller, chat, name, text)
	if err != nil {
		b.logf("tgbot ticket: %v", err)
		b.send(ctx, chat, "پیام ثبت نشد؛ کوتاه‌تر بنویسید و دوباره بفرستید.", customerSupportKB)
		return
	}
	emails, _ := b.clients(ctx, chat)
	head := "🆕 تیکت جدید · #"
	if !isNew {
		head = "💬 پیام تازه در تیکت #"
	}
	svc := "ندارد"
	if len(emails) > 0 {
		if len(emails) > 4 {
			emails = append(emails[:4], "…")
		}
		svc = "<code>" + esc(strings.Join(emails, "، ")) + "</code>"
	}
	msg := notice(head+faInt(id), fact("👤", "مشتری", person(name, username, chat)), fact("📦", "سرویس‌ها", svc), said(text),
		tip("برای جواب «پاسخ» را بزنید یا روی همین پیام Reply کنید؛ در مینی‌اپ: مدیریت ← پشتیبانی."))
	for staff, mid := range b.notify(ctx, "tickets", msg, ticketKB(id)) {
		if mid != 0 {
			b.Store.TgMapMessage(ctx, staff, mid, id)
		}
	}
	if isNew {
		b.send(ctx, chat, notice("✅ پیام شما ثبت شد · تیکت #"+faInt(id), tip("جواب پشتیبانی همین‌جا برایتان می‌آید.")), nil)
	} else {
		b.send(ctx, chat, "✅ به تیکت #"+faInt(id)+" اضافه شد.", nil)
	}
}

// ticketPhoto adds a customer's picture to its ticket and shows it to staff.
func (b *Bot) ticketPhoto(ctx context.Context, chat int64, name, username, caption, fileID string) {
	id, isNew, err := b.Store.CustomerTicketPhoto(ctx, b.Seller, chat, name, caption, fileID)
	if err != nil {
		b.send(ctx, chat, "عکس ثبت نشد؛ دوباره بفرستید.", customerSupportKB)
		return
	}
	head := "🆕 تیکت جدید (عکس) · #"
	if !isNew {
		head = "📷 عکس تازه · تیکت #"
	}
	capLine := ""
	if strings.TrimSpace(caption) != "" {
		capLine = said(caption)
	}
	note := notice(head+faInt(id), fact("👤", "مشتری", person(name, username, chat)), capLine)
	b.notifyPhoto(ctx, "tickets", fileID, note, ticketKB(id))
	b.send(ctx, chat, "✅ عکس به تیکت #"+faInt(id)+" اضافه شد. می‌توانید توضیح هم بنویسید.", customerSupportKB)
	b.setAwait(chat, "support")
}

// staffAnswer sends a staff answer to the customer and records it.
func (b *Bot) staffAnswer(ctx context.Context, staff, id int64, text string) {
	t, err := b.Store.TicketReply(ctx, b.ticketPrincipal(staff), id, "tg:"+strconv.FormatInt(staff, 10), text, true)
	if err != nil {
		b.send(ctx, staff, "ارسال نشد: تیکت پیدا نشد یا پیام خالی است.", nil)
		return
	}
	b.send(ctx, t.Chat, notice("📩 پاسخ پشتیبانی · تیکت #"+faInt(id), esc(text)), customerSupportKB)
	b.send(ctx, staff, "✅ پاسخ تیکت #"+faInt(id)+" ارسال شد.", &Keyboard{Rows: [][]Button{{{Text: "✅ بستن تیکت", Data: "T:c:" + strconv.FormatInt(id, 10)}}}})
}

// ticketCallback handles "T:" buttons.
func (b *Bot) ticketCallback(ctx context.Context, chat int64, data string) bool {
	if !strings.HasPrefix(data, "T:") {
		return false
	}
	if !b.isTicketStaff(ctx, chat) {
		return true
	}
	parts := strings.Split(data, ":")
	if len(parts) < 3 {
		return true
	}
	id, _ := strconv.ParseInt(parts[2], 10, 64)
	switch parts[1] {
	case "r":
		b.setAwait(chat, "T:"+parts[2])
		b.send(ctx, chat, "✍️ جواب تیکت #"+faInt(id)+" را بنویسید و بفرستید:", &Keyboard{Rows: [][]Button{{{Text: "« انصراف", Data: "T:x:" + parts[2]}}}})
	case "x":
		b.takeAwait(chat)
		b.send(ctx, chat, "لغو شد.", nil)
	case "c":
		t, err := b.Store.TicketClose(ctx, b.ticketPrincipal(chat), id, false)
		if err != nil {
			b.send(ctx, chat, "تیکت پیدا نشد.", nil)
			return true
		}
		b.send(ctx, t.Chat, ticketClosedText(id), customerSupportKB)
		b.send(ctx, chat, "🔒 تیکت #"+faInt(id)+" بسته شد.", nil)
	}
	return true
}

// ticketMessage handles a staff Reply to a ticket message or a typed
// answer after "answer"; false = not a ticket answer.
func (b *Bot) ticketMessage(ctx context.Context, m *Message, text string) bool {
	chat := m.Chat.ID
	if text == "" || strings.HasPrefix(text, "/") || !b.isTicketStaff(ctx, chat) {
		return false
	}
	if w := b.peekAwait(chat); strings.HasPrefix(w, "T:") {
		b.takeAwait(chat)
		id, _ := strconv.ParseInt(strings.TrimPrefix(w, "T:"), 10, 64)
		b.staffAnswer(ctx, chat, id, text)
		return true
	}
	if m.ReplyTo != nil {
		if id, _, err := b.Store.TgTicketChat(ctx, chat, m.ReplyTo.ID); err == nil {
			b.staffAnswer(ctx, chat, id, text)
			return true
		}
	}
	return false
}

// deliverTickets sends answers and close notices typed in the panel.
func (b *Bot) deliverTickets(ctx context.Context) {
	for _, o := range b.Store.TicketOutbox(ctx, b.Seller) {
		if o.Close {
			b.send(ctx, o.Chat, ticketClosedText(o.Ticket), customerSupportKB)
		} else if len(o.Photo) > 0 {
			up, ok := b.API.(photoUploader)
			if !ok {
				b.Store.TicketSent(ctx, o)
				continue
			}
			caption := "<b>📩 پاسخ پشتیبانی · تیکت #" + faInt(o.Ticket) + "</b>"
			if t := strings.TrimSpace(o.Text); t != "" && t != "📷 عکس" {
				caption += "\n" + esc(t)
			}
			if _, err := up.UploadPhoto(ctx, o.Chat, "support.jpg", o.Photo, caption, customerSupportKB); err != nil && !isBlocked(err) {
				b.logf("tgbot ticket photo %d: %v", o.Ticket, err)
				if !strings.Contains(err.Error(), "Bad Request") {
					continue // a network error: try again on the next tick
				}
			}
		} else {
			b.send(ctx, o.Chat, notice("📩 پاسخ پشتیبانی · تیکت #"+faInt(o.Ticket), esc(o.Text)), customerSupportKB)
		}
		b.Store.TicketSent(ctx, o)
	}
}

// ticketClosedText tells a customer their ticket was closed.
func ticketClosedText(id int64) string {
	return notice("🔒 تیکت #"+faInt(id)+" بسته شد", tip("اگر باز سؤالی داشتید، همین‌جا پیام بدهید؛ تیکت تازه باز می‌شود."))
}
