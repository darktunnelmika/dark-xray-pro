package hubcore

import (
	"context"
	"strconv"
)

// Tickets close by themselves after a day.
//
// A ticket nobody touches for 24 hours is closed: one that was answered
// (the customer had no more to say) quietly, one left unanswered with a
// word to the customer that no answer came, so they are not left waiting
// for one. The staff are warned of this in the hour's reminder and again
// four hours before (tgbot/nudges.go).
//
// The day is counted from the customer's or the staff's last message, and
// never from before this rule existed: a panel upgraded with old open
// tickets gives them a day from the upgrade ("autoclose_from").

// TicketAutoClose is how long an untouched ticket stays open.
const TicketAutoClose = 24 * 3600

// autoCloseFrom is when this panel started closing tickets by itself.
func (s *Store) autoCloseFrom(ctx context.Context) int64 {
	if v, err := strconv.ParseInt(s.Setting(ctx, "autoclose_from"), 10, 64); err == nil && v > 0 {
		return v
	}
	now := s.now().Unix()
	_ = s.SetSetting(ctx, "autoclose_from", strconv.FormatInt(now, 10))
	return now
}

// ClosedTicket is a ticket the panel closed by itself.
type ClosedTicket struct {
	ID         int64
	Chat       int64
	Name       string
	Unanswered bool // the customer was still waiting for an answer
}

// AutoCloseTickets closes a seller's tickets untouched for a day and lists
// them.
func (s *Store) AutoCloseTickets(ctx context.Context, seller string) []ClosedTicket {
	now := s.now().Unix()
	if now-s.autoCloseFrom(ctx) < TicketAutoClose {
		return nil
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT id, chat_id, name, status, updated_unix FROM tg_tickets
WHERE seller=? AND status IN ('open','answered') AND updated_unix<=? ORDER BY id LIMIT 50`, seller, now-TicketAutoClose)
	if err != nil {
		return nil
	}
	type due struct {
		ClosedTicket
		status  string
		updated int64
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.ID, &d.Chat, &d.Name, &d.status, &d.updated) == nil {
			d.Unanswered = d.status == "open"
			list = append(list, d)
		}
	}
	rows.Close()
	var out []ClosedTicket
	for _, d := range list {
		// Only as it was read: a message that came meanwhile keeps it open.
		r, err := s.db.ExecContext(ctx, `UPDATE tg_tickets SET status='closed', updated_unix=?, close_notice=0 WHERE id=? AND status=? AND updated_unix=?`,
			now, d.ID, d.status, d.updated)
		if err != nil {
			continue
		}
		if n, _ := r.RowsAffected(); n == 1 {
			out = append(out, d.ClosedTicket)
		}
	}
	return out
}

// Backlog counts what a seller left waiting for longer than age seconds:
// receipts to confirm and tickets to answer. A panel that starts closing
// both by itself tells the sellers who have some (tgbot/receiptwait.go).
func (s *Store) Backlog(ctx context.Context, seller string, age int64) (receipts, tickets int) {
	cut := s.now().Unix() - age
	for _, q := range []string{
		`SELECT COUNT(*) FROM orders WHERE seller=? AND status='pending' AND method='manual' AND receipt<>'' AND buyer LIKE 'tg:%' AND receipt_unix<=?`,
		`SELECT COUNT(*) FROM rep_orders WHERE seller=? AND status='pending' AND unix<=?`,
		`SELECT COUNT(*) FROM toman_topups WHERE seller=? AND status='review' AND created_unix<=?`,
	} {
		var n int
		_ = s.ro.QueryRowContext(ctx, q, seller, cut).Scan(&n)
		receipts += n
	}
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM tg_tickets WHERE seller=? AND status='open' AND updated_unix<=?`, seller, cut).Scan(&tickets)
	return receipts, tickets
}
