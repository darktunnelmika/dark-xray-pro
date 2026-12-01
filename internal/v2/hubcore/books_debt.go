package hubcore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// A credit reseller sees what it owes in the main bot and can pay there:
// it asks to pay an amount, is shown a card, sends the receipt, and once
// the owner approves it the payment is recorded on its account as if the
// owner had entered it by hand (which stays possible). A reseller whose
// debt has passed the owner's threshold is reminded every few days.

const debtPaySchema = `
CREATE TABLE IF NOT EXISTS rep_debt_pays (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  unix INTEGER NOT NULL,
  rep TEXT NOT NULL,
  chat_id INTEGER NOT NULL,
  amount INTEGER NOT NULL,
  receipt TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'await_receipt', -- await_receipt | pending | approved | rejected | cancelled
  decided_unix INTEGER NOT NULL DEFAULT 0,
  decided_by TEXT NOT NULL DEFAULT '',
  entry_id INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS rep_debt_pays_chat ON rep_debt_pays(chat_id, status);`

// DebtPayRef is a debt payment's card reference.
func DebtPayRef(id int64) string { return "d:" + strconv.FormatInt(id, 10) }

// DebtPay is a credit reseller's payment sent from the bot.
type DebtPay struct {
	ID        int64  `json:"id"`
	Unix      int64  `json:"unix"`
	Rep       string `json:"rep"`
	Name      string `json:"name"`
	Chat      int64  `json:"chat"`
	Amount    int64  `json:"amount"`
	Status    string `json:"status"`
	Receipt   bool   `json:"receipt"`
	DecidedBy string `json:"decided_by"`
	Balance   int64  `json:"balance"` // after it (filled when decided)
}

// RepAccountOf is one reseller's account this month.
func (s *Store) RepAccountOf(ctx context.Context, rep string) (RepAccount, error) {
	from, to, err := jMonthRange(jMonthOf(s.now().Unix()))
	if err != nil {
		return RepAccount{}, err
	}
	list, err := s.repAccounts(ctx, from, to)
	if err != nil {
		return RepAccount{}, err
	}
	for _, a := range list {
		if a.ID == rep {
			return a, nil
		}
	}
	return RepAccount{}, ErrNotFound
}

// RepPayments are the last payments recorded on a reseller's account.
func (s *Store) RepPayments(ctx context.Context, rep string, limit int) []FinEntry {
	out := []FinEntry{}
	rows, err := s.ro.QueryContext(ctx, `SELECT `+finEntryCols+` FROM fin_entries WHERE kind='rep' AND party=? ORDER BY unix DESC, id DESC LIMIT ?`, rep, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if e, err := scanFinEntry(rows); err == nil {
			out = append(out, e)
		}
	}
	return out
}

// ErrNotCredit: the reseller is not on credit (or has no price yet).
var ErrNotCredit = errors.New("not a credit reseller")

// CreateDebtPay opens a payment of amount from a credit reseller's chat
// (an open one of the same chat is cancelled).
func (s *Store) CreateDebtPay(ctx context.Context, rep string, chat, amount int64) (int64, error) {
	if s.RepFinMode(ctx, rep) != "credit" || len(s.repPrices(ctx, rep)) == 0 {
		return 0, ErrNotCredit
	}
	if amount < 1000 || amount > 100_000_000_000 {
		return 0, fmt.Errorf("%w: amount", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE rep_debt_pays SET status='cancelled' WHERE chat_id=? AND status='await_receipt'`, chat); err != nil {
		return 0, err
	}
	r, err := tx.ExecContext(ctx, `INSERT INTO rep_debt_pays(unix,rep,chat_id,amount) VALUES(?,?,?,?)`, s.now().Unix(), rep, chat, amount)
	if err != nil {
		return 0, err
	}
	id, _ := r.LastInsertId()
	return id, tx.Commit()
}

// AwaitingDebtPay is the chat's payment still waiting for its receipt.
func (s *Store) AwaitingDebtPay(ctx context.Context, chat int64) (int64, error) {
	var id int64
	err := s.ro.QueryRowContext(ctx, `SELECT id FROM rep_debt_pays WHERE chat_id=? AND status='await_receipt' ORDER BY id DESC LIMIT 1`, chat).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (s *Store) debtPay(ctx context.Context, id int64) (DebtPay, error) {
	var d DebtPay
	var receipt string
	err := s.ro.QueryRowContext(ctx, `SELECT d.id,d.unix,d.rep,COALESCE(r.name,''),d.chat_id,d.amount,d.status,d.receipt,d.decided_by FROM rep_debt_pays d LEFT JOIN reps r ON r.id=d.rep WHERE d.id=?`, id).
		Scan(&d.ID, &d.Unix, &d.Rep, &d.Name, &d.Chat, &d.Amount, &d.Status, &receipt, &d.DecidedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	d.Receipt = receipt != ""
	return d, err
}

// AttachDebtReceipt keeps the receipt of an open payment: it waits for the owner.
func (s *Store) AttachDebtReceipt(ctx context.Context, id, chat int64, fileID string) (DebtPay, error) {
	r, err := s.db.ExecContext(ctx, `UPDATE rep_debt_pays SET receipt=?, status='pending' WHERE id=? AND chat_id=? AND status='await_receipt'`, fileID, id, chat)
	if err != nil {
		return DebtPay{}, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return DebtPay{}, ErrNotFound
	}
	s.markCardUse(ctx, DebtPayRef(id), "paid")
	return s.debtPay(ctx, id)
}

// DecideDebtPay approves (records the payment on the reseller's account) or
// refuses a payment sent from the bot.
func (s *Store) DecideDebtPay(ctx context.Context, id int64, approve bool, actor string) (DebtPay, error) {
	d, err := s.debtPay(ctx, id)
	if err != nil {
		return d, err
	}
	if d.Status != "pending" && d.Status != "await_receipt" {
		return d, fmt.Errorf("%w: already %s", ErrInvalid, d.Status)
	}
	if !approve {
		if _, err := s.db.ExecContext(ctx, `UPDATE rep_debt_pays SET status='rejected', decided_unix=?, decided_by=? WHERE id=? AND status IN ('pending','await_receipt')`, s.now().Unix(), actor, id); err != nil {
			return d, err
		}
		s.markCardUse(ctx, DebtPayRef(id), "void")
		d.Status = "rejected"
		return d, nil
	}
	r, err := s.db.ExecContext(ctx, `UPDATE rep_debt_pays SET status='approved', decided_unix=?, decided_by=? WHERE id=? AND status IN ('pending','await_receipt')`, s.now().Unix(), actor, id)
	if err != nil {
		return d, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return d, fmt.Errorf("%w: already decided", ErrInvalid)
	}
	eid, err := s.PutFinEntry(ctx, actor, FinEntry{Kind: "rep", Party: d.Rep, Amount: d.Amount, Note: fmt.Sprintf("پرداخت از ربات #%d", id)})
	if err != nil {
		_, _ = s.db.ExecContext(ctx, `UPDATE rep_debt_pays SET status='pending', decided_unix=0, decided_by='' WHERE id=?`, id)
		return d, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE rep_debt_pays SET entry_id=? WHERE id=?`, eid, id)
	d.Status, d.DecidedBy = "approved", actor
	if a, err := s.RepAccountOf(ctx, d.Rep); err == nil {
		d.Balance = a.Balance
	}
	return d, nil
}

// DebtPays lists payments sent from the bot (status "" = all), newest first.
func (s *Store) DebtPays(ctx context.Context, status string, limit int) ([]DebtPay, error) {
	q := `SELECT id FROM rep_debt_pays WHERE status<>'cancelled'`
	args := []any{}
	if status != "" {
		q += ` AND status=?`
		args = append(args, status)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.ro.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []DebtPay{}
	for _, id := range ids {
		if d, err := s.debtPay(ctx, id); err == nil {
			out = append(out, d)
		}
	}
	return out, nil
}

// DebtReceipt is a payment's receipt (a Telegram file id) and its chat.
func (s *Store) DebtReceipt(ctx context.Context, id int64) (string, error) {
	var f string
	err := s.ro.QueryRowContext(ctx, `SELECT receipt FROM rep_debt_pays WHERE id=?`, id).Scan(&f)
	return f, err
}

// ---- reminders ----

// DebtRemind is the owner's reminder rule: a credit reseller owing more
// than Over toman is reminded every Days days (Over 0 = off).
type DebtRemind struct {
	Over int64 `json:"over"`
	Days int   `json:"days"`
}

// DebtRemindRule is the reminder rule (days default 3).
func (s *Store) DebtRemindRule(ctx context.Context) DebtRemind {
	r := DebtRemind{Days: 3}
	r.Over, _ = strconv.ParseInt(s.Setting(ctx, "fin_remind_over"), 10, 64)
	if d, err := strconv.Atoi(s.Setting(ctx, "fin_remind_days")); err == nil && d > 0 {
		r.Days = d
	}
	return r
}

// SetDebtRemindRule sets the reminder rule.
func (s *Store) SetDebtRemindRule(ctx context.Context, r DebtRemind) error {
	if r.Over < 0 || r.Over > 100_000_000_000 || r.Days < 1 || r.Days > 60 {
		return ErrInvalid
	}
	if err := s.SetSetting(ctx, "fin_remind_over", strconv.FormatInt(r.Over, 10)); err != nil {
		return err
	}
	return s.SetSetting(ctx, "fin_remind_days", strconv.Itoa(r.Days))
}

// DebtsToRemind are the credit resellers to remind now; each is marked as
// reminded (the caller sends the messages).
func (s *Store) DebtsToRemind(ctx context.Context) []RepAccount {
	rule := s.DebtRemindRule(ctx)
	if rule.Over <= 0 {
		return nil
	}
	from, to, err := jMonthRange(jMonthOf(s.now().Unix()))
	if err != nil {
		return nil
	}
	list, err := s.repAccounts(ctx, from, to)
	if err != nil {
		return nil
	}
	now := s.now().Unix()
	var out []RepAccount
	for _, a := range list {
		if a.Mode != "credit" || len(a.Prices) == 0 || a.Balance <= rule.Over {
			continue
		}
		last, _ := strconv.ParseInt(s.Setting(ctx, "fin_reminded:"+a.ID), 10, 64)
		if now-last < int64(rule.Days)*86400 {
			continue
		}
		if s.SetSetting(ctx, "fin_reminded:"+a.ID, strconv.FormatInt(now, 10)) == nil {
			out = append(out, a)
		}
	}
	return out
}

func (s *Store) debtRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v2/admin/finance/debt-pays", guard(func(w http.ResponseWriter, r *http.Request) {
		list, err := s.DebtPays(r.Context(), r.URL.Query().Get("status"), 100)
		reply(w, list, err)
	}))
	mux.HandleFunc("POST /api/v2/admin/finance/debt-pays/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Approve bool `json:"approve"`
		}
		if !decode(w, r, &in) {
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		d, err := s.DecideDebtPay(r.Context(), id, in.Approve, who(r).User)
		if err == nil {
			s.tellFrom(r.Context(), "", d.Chat, DebtPayDecidedText(d))
		}
		reply(w, d, err)
	}))
	mux.HandleFunc("GET /api/v2/admin/finance/remind", guard(func(w http.ResponseWriter, r *http.Request) {
		reply(w, s.DebtRemindRule(r.Context()), nil)
	}))
	mux.HandleFunc("PUT /api/v2/admin/finance/remind", guard(func(w http.ResponseWriter, r *http.Request) {
		var in DebtRemind
		if !decode(w, r, &in) {
			return
		}
		err := s.SetDebtRemindRule(r.Context(), in)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
}

// DebtPayDecidedText tells the reseller what became of its payment.
func DebtPayDecidedText(d DebtPay) string {
	if d.Status != "approved" {
		return fmt.Sprintf("❌ پرداخت #%d (%s تومان) تأیید نشد. اگر مبلغ را واریز کرده‌اید، با پشتیبانی در تماس باشید.", d.ID, groupThousands(d.Amount))
	}
	left := "✅ بدهی شما تسویه شد."
	if d.Balance > 0 {
		left = fmt.Sprintf("💰 بدهی باقی‌مانده: <b>%s تومان</b>", groupThousands(d.Balance))
	} else if d.Balance < 0 {
		left = fmt.Sprintf("💚 بستانکار: <b>%s تومان</b>", groupThousands(-d.Balance))
	}
	return fmt.Sprintf("✅ پرداخت #%d به مبلغ <b>%s تومان</b> تأیید و در حساب شما ثبت شد.\n%s", d.ID, groupThousands(d.Amount), left)
}

// groupThousands writes n with thousands separators.
func groupThousands(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

// InsertSellerUsageForTest adds traffic to a seller's day (tests of other
// packages).
func (s *Store) InsertSellerUsageForTest(ctx context.Context, seller, day string, bytes int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES(?,'test',?,?) ON CONFLICT(seller,node_id,day) DO UPDATE SET bytes=bytes+excluded.bytes`, seller, day, bytes)
	return err
}
