package hubcore

import (
	"context"
	"strings"
)

// A payment that waits for its seller.
//
// A customer who paid and sent the receipt can do nothing but wait: the
// seller's staff confirm it by hand. One notice went to the staff when the
// receipt came, and nothing after it; a receipt missed then stayed for hours
// or days (the commonest ticket of the main bot was "I paid, when is it
// confirmed?"). The bots remind the staff, tell the buyer that the payment
// is still being looked at, and the main bot tells the panel's owner of a
// reseller's payment left for hours (tgbot/receiptwait.go).
//
// Three things wait this way: a card order with its receipt ("order"), a
// panel order or a reseller's wallet payment ("panel", rep_orders) and a
// customer's wallet top-up ("topup"). receipt_waits keeps, for each, since
// when the bots have seen it waiting, the last reminder sent to its staff
// (level) and what the panel's owner was told (told); a row goes when its
// payment is decided.
//
// A day without an answer ends it: the payment is closed unconfirmed, its
// buyer is told to take it up with support, and the owner hears of a
// reseller's (the reseller was warned in every reminder).

const receiptWaitSchema = `CREATE TABLE IF NOT EXISTS receipt_waits (
  kind TEXT NOT NULL,
  id INTEGER NOT NULL,
  seller TEXT NOT NULL DEFAULT '',
  since INTEGER NOT NULL,
  level INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(kind, id)
);`

func (s *Store) ensureReceiptWaitSchema() error {
	if _, err := s.db.Exec(receiptWaitSchema); err != nil {
		return err
	}
	return s.addColumn("receipt_waits", "told", "INTEGER NOT NULL DEFAULT 0")
}

// ReceiptExpired is the level of a payment closed unconfirmed.
const ReceiptExpired = 5

// WaitingReceipt is one payment waiting to be confirmed.
type WaitingReceipt struct {
	Kind   string // order | panel | topup
	ID     int64
	Seller string // "" = the panel's owner
	Since  int64  // since when the bots have seen it waiting
	Level  int    // the last reminder sent to the staff (0 = none)
	Told   int    // what the owner was told: 1 it waits, 2 it was closed
	Gone   bool   // closed unconfirmed by its bot; listed (with "*") until the owner is told
}

type receiptKey struct {
	kind string
	id   int64
}

// receiptWaitQueries list what waits now, as (id, seller).
var receiptWaitQueries = [][2]string{
	{"order", `SELECT id, seller FROM orders WHERE status='pending' AND method='manual' AND receipt<>'' AND buyer LIKE 'tg:%'`},
	{"panel", `SELECT id, seller FROM rep_orders WHERE status='pending'`},
	{"topup", `SELECT id, seller FROM toman_topups WHERE status='review'`},
}

// ReceiptsWaiting lists a seller's payments waiting to be confirmed ("*" =
// every seller's), oldest first. One seen for the first time starts waiting
// now; with "*" the rows of payments decided since are dropped, after a
// reseller's that was closed unconfirmed has been listed as Gone for the
// owner's notice.
func (s *Store) ReceiptsWaiting(ctx context.Context, seller string) []WaitingReceipt {
	all := seller == "*"
	now := map[receiptKey]string{}
	var order []receiptKey
	for _, q := range receiptWaitQueries {
		sql, args := q[1], []any{}
		if !all {
			sql += ` AND seller=?`
			args = append(args, seller)
		}
		rows, err := s.ro.QueryContext(ctx, sql+` ORDER BY id LIMIT 200`, args...)
		if err != nil {
			if strings.Contains(err.Error(), "no such") {
				continue // a table of a part that is not set up yet
			}
			return nil
		}
		for rows.Next() {
			var id int64
			var sel string
			if rows.Scan(&id, &sel) == nil {
				k := receiptKey{q[0], id}
				now[k] = sel
				order = append(order, k)
			}
		}
		rows.Close()
	}
	type known struct {
		seller string
		since  int64
		level  int
		told   int
	}
	have := map[receiptKey]known{}
	sql, args := `SELECT kind, id, seller, since, level, told FROM receipt_waits`, []any{}
	if !all {
		sql += ` WHERE seller=?`
		args = append(args, seller)
	}
	rows, err := s.ro.QueryContext(ctx, sql, args...)
	if err != nil {
		return nil
	}
	for rows.Next() {
		var k receiptKey
		var v known
		if rows.Scan(&k.kind, &k.id, &v.seller, &v.since, &v.level, &v.told) == nil {
			have[k] = v
		}
	}
	rows.Close()
	t := s.now().Unix()
	out := make([]WaitingReceipt, 0, len(order))
	for _, k := range order {
		v, ok := have[k]
		if !ok {
			v = known{since: t}
			if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO receipt_waits(kind,id,seller,since,level) VALUES(?,?,?,?,0)`, k.kind, k.id, now[k], t); err != nil {
				continue
			}
		}
		out = append(out, WaitingReceipt{Kind: k.kind, ID: k.id, Seller: now[k], Since: v.since, Level: v.level, Told: v.told})
	}
	if all {
		for k, v := range have {
			if _, waits := now[k]; waits {
				continue
			}
			if v.level >= ReceiptExpired && v.seller != "" && v.told < 2 {
				out = append(out, WaitingReceipt{Kind: k.kind, ID: k.id, Seller: v.seller, Since: v.since, Level: v.level, Told: v.told, Gone: true})
				continue
			}
			_, _ = s.db.ExecContext(ctx, `DELETE FROM receipt_waits WHERE kind=? AND id=?`, k.kind, k.id)
		}
	}
	return out
}

// ReceiptTold records what the owner was told of a payment (1 it waits, 2 it
// was closed); false means it was told already.
func (s *Store) ReceiptTold(ctx context.Context, kind string, id int64, told int) bool {
	r, err := s.db.ExecContext(ctx, `UPDATE receipt_waits SET told=? WHERE kind=? AND id=? AND told<?`, told, kind, id, told)
	if err != nil {
		return false
	}
	n, _ := r.RowsAffected()
	return n == 1
}

// ExpireReceipt closes a payment nobody confirmed or refused, and marks its
// row. false means it was decided meanwhile (or by another bot's pass).
func (s *Store) ExpireReceipt(ctx context.Context, w WaitingReceipt) bool {
	switch w.Kind {
	case "order":
		r, err := s.db.ExecContext(ctx, `UPDATE orders SET status='cancelled', note=note||' · receipt not confirmed in 24h', done_unix=?, done_by='auto'
WHERE id=? AND status='pending' AND receipt<>''`, s.now().Unix(), w.ID)
		if err != nil {
			return false
		}
		if n, _ := r.RowsAffected(); n != 1 {
			return false
		}
		s.releaseDiscount(ctx, w.ID)
		s.markCardUse(ctx, OrderRef(w.ID), "void")
	case "panel":
		var st string
		if s.ro.QueryRowContext(ctx, `SELECT status FROM rep_orders WHERE id=?`, w.ID).Scan(&st) != nil || st != "pending" {
			return false
		}
		if _, err := s.RejectRepOrder(ctx, "auto", w.ID); err != nil {
			return false
		}
	case "topup":
		var st string
		if s.ro.QueryRowContext(ctx, `SELECT status FROM toman_topups WHERE id=?`, w.ID).Scan(&st) != nil || st != "review" {
			return false
		}
		if _, err := s.DecideTopup(ctx, w.Seller, w.ID, false, "auto"); err != nil {
			return false
		}
	default:
		return false
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE receipt_waits SET level=? WHERE kind=? AND id=?`, ReceiptExpired, w.Kind, w.ID)
	return true
}

// ReceiptNudged records a reminder; false means another bot (or an earlier
// pass) already sent this one or a later one.
func (s *Store) ReceiptNudged(ctx context.Context, kind string, id int64, level int) bool {
	r, err := s.db.ExecContext(ctx, `UPDATE receipt_waits SET level=? WHERE kind=? AND id=? AND level<?`, level, kind, id, level)
	if err != nil {
		return false
	}
	n, _ := r.RowsAffected()
	return n == 1
}

// typicalApprovalMin is how many of a seller's confirmed receipts it takes
// before their usual wait is told to a buyer.
const typicalApprovalMin = 5

// TypicalApproval is how long a seller's receipts usually wait: the median
// of the card orders confirmed in the last 30 days, in seconds. 0 means too
// few to tell.
func (s *Store) TypicalApproval(ctx context.Context, seller string) int64 {
	rows, err := s.ro.QueryContext(ctx, `SELECT done_unix-receipt_unix FROM orders
WHERE seller=? AND status='fulfilled' AND method='manual' AND receipt_unix>0 AND done_unix>=receipt_unix AND created_unix>?
ORDER BY 1 LIMIT 2000`, seller, s.now().Unix()-30*86400)
	if err != nil {
		return 0
	}
	defer rows.Close()
	var v []int64
	for rows.Next() {
		var d int64
		if rows.Scan(&d) == nil {
			v = append(v, d)
		}
	}
	if len(v) < typicalApprovalMin {
		return 0
	}
	return v[len(v)/2]
}
