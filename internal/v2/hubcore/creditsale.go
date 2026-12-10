package hubcore

import (
	"context"
	"fmt"
)

// A special reseller on credit (fin_mode credit) sells panels without a
// bill: the wholesale price of each panel it sells goes on its account as
// a charge, the account goes negative, and it pays it like the rest of its
// debt (books_debt.go). No due date and no lock; the owner may set the most
// it may owe (rep_resale.debt_cap, 0 = no limit). The panels it sold are
// charged this way only: their traffic is no longer on its account.
//
// Bills it had open when it was put on credit become charges too.

const repChargesSchema = `
CREATE TABLE IF NOT EXISTS rep_charges (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  unix INTEGER NOT NULL,
  rep_id TEXT NOT NULL,
  amount INTEGER NOT NULL,
  order_id INTEGER NOT NULL DEFAULT 0,
  bill_id INTEGER NOT NULL DEFAULT 0,
  note TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS rep_charges_rep ON rep_charges(rep_id, unix);`

func (s *Store) ensureRepChargesSchema() error {
	if _, err := s.db.Exec(repChargesSchema); err != nil {
		return err
	}
	_, err := s.BillsToDebt(context.Background(), "")
	return err
}

// RepCharge is a panel sold on credit, on its seller's account.
type RepCharge struct {
	ID     int64  `json:"id"`
	Unix   int64  `json:"unix"`
	Rep    string `json:"rep"`
	Amount int64  `json:"amount"`
	Order  int64  `json:"order"`
	Bill   int64  `json:"bill"` // the bill it replaced, if any
	Note   string `json:"note"`
}

// RepCharges are a reseller's charges, the newest first.
func (s *Store) RepCharges(ctx context.Context, rep string, limit int) []RepCharge {
	if limit <= 0 {
		limit = 20
	}
	out := []RepCharge{}
	rows, err := s.ro.QueryContext(ctx, `SELECT id,unix,rep_id,amount,order_id,bill_id,note FROM rep_charges WHERE rep_id=? ORDER BY id DESC LIMIT ?`, rep, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c RepCharge
		if rows.Scan(&c.ID, &c.Unix, &c.Rep, &c.Amount, &c.Order, &c.Bill, &c.Note) == nil {
			out = append(out, c)
		}
	}
	return out
}

// repChargeSums are a reseller's charges, all and in [from, to): panels sold
// on credit, and debts the owner wrote by hand (no order, no bill;
// repgroupsweb.go).
func (s *Store) repChargeSums(ctx context.Context, rep string, from, to int64) (panels, monthPanels, written, monthWritten int64) {
	_ = s.ro.QueryRowContext(ctx, `SELECT
COALESCE(SUM(CASE WHEN order_id<>0 OR bill_id<>0 THEN amount END),0), COALESCE(SUM(CASE WHEN (order_id<>0 OR bill_id<>0) AND unix>=? AND unix<? THEN amount END),0),
COALESCE(SUM(CASE WHEN order_id=0 AND bill_id=0 THEN amount END),0), COALESCE(SUM(CASE WHEN order_id=0 AND bill_id=0 AND unix>=? AND unix<? THEN amount END),0)
FROM rep_charges WHERE rep_id=?`, from, to, from, to, rep).Scan(&panels, &monthPanels, &written, &monthWritten)
	return
}

// BillsToDebt moves the open panel bills of resellers on credit (rep, or
// all of them for "") onto their accounts. It returns how many it moved.
func (s *Store) BillsToDebt(ctx context.Context, rep string) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.id,b.rep_id,b.amount,b.order_id FROM rep_bills b
JOIN settings f ON f.key='fin_mode:'||b.rep_id AND f.value='credit'
WHERE b.status='open' AND (?='' OR b.rep_id=?) ORDER BY b.id`, rep, rep)
	if err != nil {
		return 0, err
	}
	type bill struct {
		id, amount, order int64
		rep               string
	}
	var bills []bill
	for rows.Next() {
		var b bill
		if rows.Scan(&b.id, &b.rep, &b.amount, &b.order) == nil {
			bills = append(bills, b)
		}
	}
	rows.Close()
	n := 0
	for _, b := range bills {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return n, err
		}
		now := s.now().Unix()
		r, err := tx.ExecContext(ctx, `UPDATE rep_bills SET status='debt', paid_unix=?, note=note||' · moved to the credit account' WHERE id=? AND status='open'`, now, b.id)
		if err == nil {
			if k, _ := r.RowsAffected(); k == 1 {
				_, err = tx.ExecContext(ctx, `INSERT INTO rep_charges(unix,rep_id,amount,order_id,bill_id,note,actor) VALUES(?,?,?,?,?,?,?)`,
					now, b.rep, b.amount, b.order, b.id, fmt.Sprintf("panel order #%d (was bill #%d)", b.order, b.id), "system")
				n++
			}
		}
		if err != nil {
			tx.Rollback()
			return n, err
		}
		if err := tx.Commit(); err != nil {
			return n, err
		}
	}
	return n, nil
}

// creditCap is why a credit reseller may not owe cost more, or nil.
func (s *Store) creditCap(ctx context.Context, rep string, cost int64) error {
	var debtCap int64
	_ = s.ro.QueryRowContext(ctx, `SELECT debt_cap FROM rep_resale WHERE rep_id=?`, rep).Scan(&debtCap)
	if debtCap <= 0 {
		return nil
	}
	a, err := s.RepAccountOf(ctx, rep)
	if err != nil {
		return err
	}
	if a.Balance+cost > debtCap {
		return fmt.Errorf("%w: the account would pass the debt limit (%d owed, limit %d)", ErrFunds, max(a.Balance, 0), debtCap)
	}
	return nil
}
