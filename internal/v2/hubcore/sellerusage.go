package hubcore

import (
	"context"
	"database/sql"
)

// seller_usage_daily is the traffic of each seller's clients per node and
// day (Tehran days since v2.124; UTC days before): "" the main store, a reseller's id, or a connected shop's mark
// ("~id"); "?" for a client that was gone when its traffic arrived. It is
// counted when the traffic arrives, so deleting a client later does not
// take its traffic out of its seller's day (a connected shop is billed by
// it). It is never pruned: a bill must not shrink.
const sellerUsageSchema = `CREATE TABLE IF NOT EXISTS seller_usage_daily (
  seller TEXT NOT NULL,
  node_id TEXT NOT NULL,
  day TEXT NOT NULL,
  bytes INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(seller, node_id, day)
);`

// sellerUsageSQL adds one client's traffic to its seller's day.
const sellerUsageSQL = `INSERT INTO seller_usage_daily(seller,node_id,day,bytes)
VALUES(COALESCE((SELECT rep_id FROM clients WHERE email=?),'?'),?,?,?)
ON CONFLICT(seller,node_id,day) DO UPDATE SET bytes=bytes+excluded.bytes`

// ensureSellerUsageSchema makes the table and, the first time, fills it
// from the daily usage kept so far, by each client's seller today (traffic
// of clients deleted before this table existed goes to "?").
func (s *Store) ensureSellerUsageSchema() error {
	if _, err := s.db.Exec(sellerUsageSchema); err != nil {
		return err
	}
	var done string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key='seller_usage_filled'`).Scan(&done); err == nil && done == "1" {
		return nil
	} else if err != nil && err != sql.ErrNoRows {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes)
SELECT COALESCE(c.rep_id,'?'), u.node_id, u.day, SUM(u.up+u.down) FROM usage_daily u LEFT JOIN clients c ON c.email=u.email
GROUP BY 1,2,3
ON CONFLICT(seller,node_id,day) DO UPDATE SET bytes=bytes+excluded.bytes`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES('seller_usage_filled','1') ON CONFLICT(key) DO UPDATE SET value='1'`); err != nil {
		return err
	}
	return tx.Commit()
}

// sellerBytes is a seller's traffic per UTC day from day on (all nodes).
func (s *Store) sellerBytes(ctx context.Context, seller, from string) (map[string]int64, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT day, SUM(bytes) FROM seller_usage_daily WHERE seller=? AND day >= ? GROUP BY day`, seller, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var day string
		var b int64
		if err := rows.Scan(&day, &b); err != nil {
			return nil, err
		}
		out[day] = b
	}
	return out, rows.Err()
}
