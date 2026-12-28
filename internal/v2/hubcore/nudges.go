package hubcore

import (
	"context"
	"strings"
)

// Nudges that keep sales and support moving:
//   - a card order with no receipt gets one reminder after 2 hours and is
//     cancelled after 24 (it no longer clutters the customer's page and the
//     seller's inbox);
//   - a ticket left unanswered reminds the seller's staff after an hour and
//     again four hours before it closes by itself (autoclose.go). The
//     panel's owner is not told of resellers' tickets.

const nudgesSchema = `CREATE TABLE IF NOT EXISTS order_nudges (
  order_id INTEGER PRIMARY KEY,
  unix INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS ticket_nudges (
  ticket_id INTEGER NOT NULL,
  level INTEGER NOT NULL,
  at_updated INTEGER NOT NULL,
  PRIMARY KEY(ticket_id, level)
);`

func (s *Store) ensureNudgesSchema() error {
	_, err := s.db.Exec(nudgesSchema)
	return err
}

const (
	unpaidNudgeAfter  = 2 * 3600
	unpaidCancelAfter = 24 * 3600
)

// UnpaidOrder is a card order still waiting for its receipt.
type UnpaidOrder struct {
	ID      int64
	Chat    int64
	Amount  int64
	Product string
	Created int64
}

func (s *Store) unpaid(ctx context.Context, seller, extra string, args ...any) []UnpaidOrder {
	q := `SELECT o.id, o.buyer, o.amount, COALESCE(p.name, o.product_id), o.created_unix FROM orders o LEFT JOIN products p ON p.id=o.product_id
WHERE o.seller=? AND o.status='pending' AND o.method='manual' AND o.receipt='' AND o.buyer LIKE 'tg:%' ` + extra + ` ORDER BY o.id LIMIT 50`
	rows, err := s.ro.QueryContext(ctx, q, append([]any{seller}, args...)...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []UnpaidOrder
	for rows.Next() {
		var o UnpaidOrder
		var buyer string
		if rows.Scan(&o.ID, &buyer, &o.Amount, &o.Product, &o.Created) != nil {
			continue
		}
		if c, ok := TgChatOfBuyer(buyer); ok {
			o.Chat = c
			out = append(out, o)
		}
	}
	return out
}

// UnpaidToNudge lists a seller's card orders 2–24 hours old with no receipt
// and no reminder yet.
func (s *Store) UnpaidToNudge(ctx context.Context, seller string) []UnpaidOrder {
	now := s.now().Unix()
	return s.unpaid(ctx, seller, `AND o.created_unix<=? AND o.created_unix>? AND NOT EXISTS (SELECT 1 FROM order_nudges n WHERE n.order_id=o.id)`,
		now-unpaidNudgeAfter, now-unpaidCancelAfter)
}

// OrderNudged records the reminder.
func (s *Store) OrderNudged(ctx context.Context, id int64) {
	_, _ = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO order_nudges(order_id, unix) VALUES(?,?)`, id, s.now().Unix())
}

// CancelUnpaid cancels a seller's card orders older than 24 hours that never
// got a receipt, and lists them so their buyers can be told.
func (s *Store) CancelUnpaid(ctx context.Context, seller string) []UnpaidOrder {
	list := s.unpaid(ctx, seller, `AND o.created_unix<=?`, s.now().Unix()-unpaidCancelAfter)
	var out []UnpaidOrder
	for _, o := range list {
		r, err := s.db.ExecContext(ctx, `UPDATE orders SET status='cancelled', note=note||' · no receipt in 24h', done_unix=?
WHERE id=? AND status='pending' AND receipt=''`, s.now().Unix(), o.ID)
		if err != nil {
			continue
		}
		if n, _ := r.RowsAffected(); n == 1 {
			out = append(out, o)
		}
	}
	return out
}

// WaitingTicket is a ticket whose customer is waiting for an answer.
type WaitingTicket struct {
	ID      int64
	Seller  string
	Chat    int64
	Name    string
	Text    string
	Updated int64
}

// TicketsWaiting lists open tickets (the customer wrote last) of a seller
// ("*" = every seller) untouched for at least age seconds, not yet nudged at
// this level since their last message.
func (s *Store) TicketsWaiting(ctx context.Context, seller string, age int64, level int) []WaitingTicket {
	rows, err := s.ro.QueryContext(ctx, `SELECT t.id, t.seller, t.chat_id, t.name, t.text, t.updated_unix FROM tg_tickets t
WHERE (?='*' OR t.seller=?) AND t.status='open' AND t.updated_unix<=?
  AND NOT EXISTS (SELECT 1 FROM ticket_nudges n WHERE n.ticket_id=t.id AND n.level=? AND n.at_updated=t.updated_unix)
ORDER BY t.id LIMIT 30`, seller, seller, s.now().Unix()-age, level)
	if err != nil {
		return nil
	}
	var out []WaitingTicket
	for rows.Next() {
		var t WaitingTicket
		if rows.Scan(&t.ID, &t.Seller, &t.Chat, &t.Name, &t.Text, &t.Updated) == nil {
			out = append(out, t)
		}
	}
	rows.Close() // before the next query: one connection of the read pool at a time
	for i := range out {
		// The newest message from the customer, for the reminder.
		var last string
		if s.ro.QueryRowContext(ctx, `SELECT text FROM tg_ticket_msgs WHERE ticket_id=? AND staff=0 ORDER BY id DESC LIMIT 1`, out[i].ID).Scan(&last) == nil && strings.TrimSpace(last) != "" {
			out[i].Text = last
		}
	}
	return out
}

// TicketNudged records a reminder at a level for the ticket's last message.
func (s *Store) TicketNudged(ctx context.Context, t WaitingTicket, level int) {
	_, _ = s.db.ExecContext(ctx, `INSERT INTO ticket_nudges(ticket_id, level, at_updated) VALUES(?,?,?)
ON CONFLICT(ticket_id, level) DO UPDATE SET at_updated=excluded.at_updated`, t.ID, level, t.Updated)
}
