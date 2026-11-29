package hubcore

import "context"

// HealthCounts are the numbers of the owner's daily report beyond sales.
type HealthCounts struct {
	NewUsers     int // people who started any bot in the last 24 hours
	Trials       int // trials taken in the last 24 hours
	OpenTickets  int // tickets waiting for an answer
	StaleTickets int // of those, untouched for over a day
	Unpaid       int // card orders still without a receipt
}

// Health counts them.
func (s *Store) Health(ctx context.Context) HealthCounts {
	var h HealthCounts
	day := s.now().Unix() - 86400
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(DISTINCT chat_id) FROM tg_bot_users WHERE first_unix>?`, day).Scan(&h.NewUsers)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM trial_claims WHERE unix>?`, day).Scan(&h.Trials)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(updated_unix<?),0) FROM tg_tickets WHERE status='open'`, day).Scan(&h.OpenTickets, &h.StaleTickets)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE status='pending' AND method='manual' AND receipt=''`).Scan(&h.Unpaid)
	return h
}
