package tgbot

import (
	"fmt"
	"strings"
	"time"
)

// One look for every notice the bots send: a bold title with its icon, a
// dotted line, then one fact per line ("👤 مشتری: …"), and an optional
// italic hint at the end. Numbers in Persian, times in Tehran.

// notice builds a card; empty rows are skipped.
func notice(title string, rows ...string) string {
	var sb strings.Builder
	sb.WriteString("<b>" + title + "</b>")
	first := true
	for _, r := range rows {
		if strings.TrimSpace(r) == "" {
			continue
		}
		if first {
			sb.WriteString("\n" + line)
			first = false
		}
		sb.WriteString("\n" + r)
	}
	return sb.String()
}

// fact is one line of a card: "icon label: value" (value already escaped).
func fact(icon, label, value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return icon + " " + label + ": " + value
}

// tip is the italic last line of a card (blank-line separated).
func tip(text string) string { return "\n<i>" + text + "</i>" }

// said is a customer's words in a card.
func said(text string) string { return "💬 " + esc(text) }

// person names a Telegram user: their name, @username and a tappable id.
func person(name, username string, chat int64) string {
	out := esc(strings.TrimSpace(name))
	if username != "" {
		if out != "" {
			out += " "
		}
		out += "@" + esc(username)
	}
	if chat != 0 {
		id := fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, chat, faInt(chat))
		if out == "" {
			return id
		}
		out += " · " + id
	}
	return out
}

// clockFa is a time as "۱۴:۰۵" in Tehran.
func clockFa(t time.Time) string { return faNum(t.In(tehran).Format("15:04")) }

// alertCard shapes a plain-text alert from the HUB: its first line becomes
// the bold title and the rest the facts; everything is escaped.
func alertCard(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	rows := make([]string, 0, len(lines)-1)
	for _, l := range lines[1:] {
		rows = append(rows, esc(l))
	}
	return notice(esc(lines[0]), rows...)
}
