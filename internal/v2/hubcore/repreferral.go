package hubcore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// A reseller's own invitations, in its own bot. They work like the owner's
// (commerce.go, referral.go) but are the reseller's from end to end: the
// rules are its own, a customer's inviter in one bot is not their inviter in
// another, and what it gives costs the reseller — the toman reward comes out
// of its customers' toman wallet in its bot, the discount out of its price,
// and a volume bonus is charged to its credit like any added volume. The
// owner allows them for all resellers (on by default) and can stop one.

const repReferralSchema = `
CREATE TABLE IF NOT EXISTS rep_referrals (
  seller TEXT NOT NULL,
  chat_id INTEGER NOT NULL,
  referrer INTEGER NOT NULL,
  unix INTEGER NOT NULL,
  PRIMARY KEY (seller, chat_id)
);
CREATE INDEX IF NOT EXISTS rep_referrals_by ON rep_referrals(seller, referrer);
`

func (s *Store) ensureRepReferralSchema() error {
	if _, err := s.db.Exec(repReferralSchema); err != nil {
		return err
	}
	// Volume bonuses name the shop they were earned in ("" = the owner's).
	return s.addColumn("tg_ref_bonus", "seller", "TEXT NOT NULL DEFAULT ''")
}

// RepReferralPolicy is a reseller's invitation rules. Money is toman.
type RepReferralPolicy struct {
	Enabled   bool  `json:"enabled"`
	Percent   int64 `json:"percent"`    // of what the invited customer paid, to the inviter's wallet
	Fixed     int64 `json:"fixed"`      // toman per qualifying purchase
	FirstOnly bool  `json:"first_only"` // only the invited customer's first purchase
	MaxReward int64 `json:"max_reward"` // toman per purchase, 0 = no cap
	// InviteePercent: the invited customer's discount on their first purchase.
	InviteePercent int64 `json:"invitee_percent"`
	// BonusGB: gigabytes added to the inviter's service for each invited
	// customer's first purchase, charged to the reseller's credit.
	BonusGB int64 `json:"bonus_gb"`
}

func repRefKey(rep string) string { return "rep_referral:" + rep }

// RepReferralPolicy is a reseller's rules; off until the reseller turns them on.
func (s *Store) RepReferralPolicy(ctx context.Context, rep string) RepReferralPolicy {
	p := RepReferralPolicy{Percent: 10}
	_ = json.Unmarshal([]byte(s.Setting(ctx, repRefKey(rep))), &p)
	return p
}

func (s *Store) PutRepReferralPolicy(ctx context.Context, rep string, p RepReferralPolicy) error {
	if rep == "" {
		return ErrInvalid
	}
	if p.Percent < 0 || p.Percent > 100 || p.Fixed < 0 || p.Fixed > 100_000_000 || p.MaxReward < 0 || p.MaxReward > 100_000_000 {
		return fmt.Errorf("%w: the reward is 0-100%% and at most 100,000,000 toman", ErrInvalid)
	}
	if p.InviteePercent < 0 || p.InviteePercent > 90 || p.BonusGB < 0 || p.BonusGB > 1000 {
		return fmt.Errorf("%w: the invited customer's discount is 0-90%%, the bonus 0-1000 GB", ErrInvalid)
	}
	if p.BonusGB > 0 && s.IsSubSeller(ctx, rep) {
		return fmt.Errorf("%w: sub-sellers cannot add volume, so they give no volume bonus", ErrPolicy)
	}
	if p.Enabled && !s.RepReferralAllowed(ctx, rep) {
		return fmt.Errorf("%w: invitations are not allowed for this panel", ErrPolicy)
	}
	b, _ := json.Marshal(p)
	return s.SetSetting(ctx, repRefKey(rep), string(b))
}

// RepReferralsAllowed is the owner's switch for all resellers (on unless
// turned off).
func (s *Store) RepReferralsAllowed(ctx context.Context) bool {
	return s.Setting(ctx, "rep_referral_allowed") != "0"
}

func (s *Store) SetRepReferralsAllowed(ctx context.Context, on bool) error {
	v := "1"
	if !on {
		v = "0"
	}
	return s.SetSetting(ctx, "rep_referral_allowed", v)
}

// RepReferralBlocked: the owner stopped invitations for one reseller.
func (s *Store) RepReferralBlocked(ctx context.Context, rep string) bool {
	return s.Setting(ctx, "rep_referral_block:"+rep) == "1"
}

func (s *Store) SetRepReferralBlocked(ctx context.Context, rep string, blocked bool) error {
	v := ""
	if blocked {
		v = "1"
	}
	return s.SetSetting(ctx, "rep_referral_block:"+rep, v)
}

// RepReferralAllowed: this reseller may run invitations.
func (s *Store) RepReferralAllowed(ctx context.Context, rep string) bool {
	return rep != "" && s.RepReferralsAllowed(ctx) && !s.RepReferralBlocked(ctx, rep)
}

// ReferralOn says whether a shop's invitations work ("" = the owner's).
func (s *Store) ReferralOn(ctx context.Context, seller string) bool {
	if seller == "" {
		return s.ReferralPolicy(ctx).Enabled
	}
	return s.RepReferralAllowed(ctx, seller) && s.RepReferralPolicy(ctx, seller).Enabled
}

// invitedIn is who invited a chat in a shop (0 = nobody).
func (s *Store) invitedIn(ctx context.Context, seller string, chat int64) int64 {
	if seller == "" {
		return s.invited(ctx, chat)
	}
	var r int64
	_ = s.ro.QueryRowContext(ctx, `SELECT referrer FROM rep_referrals WHERE seller=? AND chat_id=?`, seller, chat).Scan(&r)
	return r
}

// AttributeReferralFor records who invited a chat into a shop's bot. Only
// new customers of that shop count, and nobody invites themselves. The
// invite code is the inviter's own, the same in every bot.
func (s *Store) AttributeReferralFor(ctx context.Context, seller string, chat int64, code string) (int64, error) {
	if seller == "" {
		return s.AttributeReferral(ctx, chat, code)
	}
	if !s.ReferralOn(ctx, seller) {
		return 0, ErrNotFound
	}
	var referrer int64
	if err := s.ro.QueryRowContext(ctx, `SELECT chat_id FROM tg_ref_codes WHERE code=?`, strings.ToLower(strings.TrimSpace(code))).Scan(&referrer); err != nil {
		return 0, ErrNotFound
	}
	if referrer == chat {
		return 0, fmt.Errorf("%w: own invite link", ErrInvalid)
	}
	var orders int
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE buyer=? AND seller=?`, TgBuyer(chat), seller).Scan(&orders)
	if orders > 0 {
		return 0, fmt.Errorf("%w: only new customers can be invited", ErrInvalid)
	}
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO rep_referrals(seller,chat_id,referrer,unix) VALUES(?,?,?,?)`, seller, chat, referrer, s.now().Unix())
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, fmt.Errorf("%w: already invited", ErrInvalid)
	}
	return referrer, nil
}

// InviteGiftFor is the discount an invited customer gets now in a shop (0 =
// none): before their first purchase there.
func (s *Store) InviteGiftFor(ctx context.Context, seller string, chat int64) int64 {
	if seller == "" {
		return s.InviteGift(ctx, chat)
	}
	if !s.ReferralOn(ctx, seller) || s.invitedIn(ctx, seller, chat) == 0 {
		return 0
	}
	pct := s.RepReferralPolicy(ctx, seller).InviteePercent
	if pct <= 0 {
		return 0
	}
	var n int
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE buyer=? AND seller=? AND (status='fulfilled' OR (discount_code=? AND status='pending' AND created_unix>?))`,
		TgBuyer(chat), seller, InviteCode, s.now().Unix()-3600).Scan(&n)
	if n > 0 {
		return 0
	}
	return pct
}

// ReferralSummaryFor is a customer's invitations in a shop.
func (s *Store) ReferralSummaryFor(ctx context.Context, seller string, chat int64) (ReferralSummary, error) {
	if seller == "" {
		return s.ReferralSummary(ctx, chat)
	}
	code, err := s.RefCode(ctx, chat)
	if err != nil {
		return ReferralSummary{}, err
	}
	r := ReferralSummary{Code: code}
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM rep_referrals WHERE seller=? AND referrer=?`, seller, chat).Scan(&r.Invited)
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(delta),0) FROM toman_wallet WHERE seller=? AND chat_id=? AND kind='gift' AND note='invited customer bought'`, seller, chat).Scan(&r.EarnedToman)
	return r, nil
}

// InviteesFor lists who a customer invited into a shop, newest first.
func (s *Store) InviteesFor(ctx context.Context, seller string, chat int64, limit int) ([]Invitee, error) {
	if seller == "" {
		return s.Invitees(ctx, chat, limit)
	}
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT r.chat_id, r.unix, COALESCE(u.name,''),
 EXISTS(SELECT 1 FROM trial_claims t WHERE t.seller=r.seller AND t.chat_id=r.chat_id),
 (SELECT COUNT(*) FROM orders o WHERE o.buyer='tg:'||r.chat_id AND o.seller=r.seller AND o.status='fulfilled'),
 (SELECT COALESCE(SUM(w.delta),0) FROM toman_wallet w JOIN orders o ON o.id=w.order_id WHERE w.seller=r.seller AND w.chat_id=r.referrer AND w.kind='gift' AND o.buyer='tg:'||r.chat_id),
 (SELECT COALESCE(SUM(b.bytes),0) FROM tg_ref_bonus b JOIN orders o ON o.id=b.order_id WHERE b.seller=r.seller AND b.chat_id=r.referrer AND o.buyer='tg:'||r.chat_id)
FROM rep_referrals r LEFT JOIN tg_users u ON u.chat_id=r.chat_id WHERE r.seller=? AND r.referrer=? ORDER BY r.unix DESC LIMIT ?`, seller, chat, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Invitee
	for rows.Next() {
		var v Invitee
		if err := rows.Scan(&v.Chat, &v.Unix, &v.Name, &v.Trial, &v.Bought, &v.Toman, &v.Bytes); err != nil {
			return nil, err
		}
		v.Name = strings.Join(strings.Fields(v.Name), " ")
		out = append(out, v)
	}
	return out, rows.Err()
}

// RepReferralStats sums a reseller's invitations up, with its top inviters.
func (s *Store) RepReferralStats(ctx context.Context, rep string, top int) (ReferralStats, error) {
	var st ReferralStats
	q := func(dst any, query string, args ...any) {
		if err := s.ro.QueryRowContext(ctx, query, args...).Scan(dst); err != nil && err != sql.ErrNoRows {
			return
		}
	}
	q(&st.Inviters, `SELECT COUNT(DISTINCT referrer) FROM rep_referrals WHERE seller=?`, rep)
	q(&st.Invited, `SELECT COUNT(*) FROM rep_referrals WHERE seller=?`, rep)
	q(&st.Trial, `SELECT COUNT(*) FROM rep_referrals r WHERE r.seller=? AND EXISTS(SELECT 1 FROM trial_claims t WHERE t.seller=r.seller AND t.chat_id=r.chat_id)`, rep)
	q(&st.Bought, `SELECT COUNT(*) FROM rep_referrals r WHERE r.seller=? AND EXISTS(SELECT 1 FROM orders o WHERE o.buyer='tg:'||r.chat_id AND o.seller=r.seller AND o.status='fulfilled')`, rep)
	q(&st.Sales, `SELECT COALESCE(SUM(o.amount),0) FROM orders o JOIN rep_referrals r ON o.buyer='tg:'||r.chat_id AND o.seller=r.seller WHERE r.seller=? AND o.status='fulfilled'`, rep)
	q(&st.Toman, `SELECT COALESCE(SUM(delta),0) FROM toman_wallet WHERE seller=? AND kind='gift' AND note='invited customer bought'`, rep)
	q(&st.Bytes, `SELECT COALESCE(SUM(bytes),0) FROM tg_ref_bonus WHERE seller=?`, rep)
	q(&st.Discounts, `SELECT COALESCE(SUM(discount),0) FROM orders WHERE seller=? AND discount_code=? AND status='fulfilled'`, rep, InviteCode)
	if top <= 0 || top > 50 {
		top = 10
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT r.referrer, COALESCE(u.name,''), COUNT(*),
 SUM(EXISTS(SELECT 1 FROM orders o WHERE o.buyer='tg:'||r.chat_id AND o.seller=r.seller AND o.status='fulfilled')),
 (SELECT COALESCE(SUM(delta),0) FROM toman_wallet w WHERE w.seller=r.seller AND w.chat_id=r.referrer AND w.kind='gift' AND w.note='invited customer bought'),
 (SELECT COALESCE(SUM(bytes),0) FROM tg_ref_bonus b WHERE b.seller=r.seller AND b.chat_id=r.referrer)
FROM rep_referrals r LEFT JOIN tg_users u ON u.chat_id=r.referrer WHERE r.seller=? GROUP BY r.referrer ORDER BY 4 DESC, 3 DESC LIMIT ?`, rep, top)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var v Inviter
		if err := rows.Scan(&v.Chat, &v.Name, &v.Invited, &v.Bought, &v.Toman, &v.Bytes); err != nil {
			return st, err
		}
		v.Name = strings.Join(strings.Fields(v.Name), " ")
		st.Top = append(st.Top, v)
	}
	return st, rows.Err()
}

// RepReferralRow is one reseller in the owner's list of invitations.
type RepReferralRow struct {
	Rep     string `json:"rep"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"` // the reseller turned them on
	Blocked bool   `json:"blocked"` // the owner stopped them
	Invited int    `json:"invited"`
	Bought  int    `json:"bought"`
	Toman   int64  `json:"toman"`
}

// RepReferralRows lists the resellers that turned invitations on or have
// any, for the owner.
func (s *Store) RepReferralRows(ctx context.Context) ([]RepReferralRow, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT id, name FROM reps ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var all []RepReferralRow
	for rows.Next() {
		var r RepReferralRow
		if rows.Scan(&r.Rep, &r.Name) == nil {
			all = append(all, r)
		}
	}
	rows.Close()
	out := []RepReferralRow{}
	for _, r := range all {
		r.Enabled = s.RepReferralPolicy(ctx, r.Rep).Enabled
		r.Blocked = s.RepReferralBlocked(ctx, r.Rep)
		_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM rep_referrals WHERE seller=?`, r.Rep).Scan(&r.Invited)
		if !r.Enabled && !r.Blocked && r.Invited == 0 {
			continue
		}
		_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM rep_referrals rr WHERE rr.seller=? AND EXISTS(SELECT 1 FROM orders o WHERE o.buyer='tg:'||rr.chat_id AND o.seller=rr.seller AND o.status='fulfilled')`, r.Rep).Scan(&r.Bought)
		_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(delta),0) FROM toman_wallet WHERE seller=? AND kind='gift' AND note='invited customer bought'`, r.Rep).Scan(&r.Toman)
		out = append(out, r)
	}
	return out, nil
}

// firstPurchaseIn: an order is the buyer's first delivered one in its shop.
func (s *Store) firstPurchaseIn(ctx context.Context, seller, buyer string, orderID int64) bool {
	var earlier int
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE buyer=? AND seller=? AND status='fulfilled' AND id<?`, buyer, seller, orderID).Scan(&earlier)
	return earlier == 0
}

// rewardRepReferral pays a reseller's inviter for a delivered order in its
// bot: the toman reward into the inviter's wallet there, and the volume
// bonus onto their service (or kept for their next purchase there). Each
// once per order.
func (s *Store) rewardRepReferral(ctx context.Context, orderID int64) (seller string, referrer, toman, bytes int64, email string) {
	var buyer string
	var amount int64
	if s.ro.QueryRowContext(ctx, `SELECT buyer,seller,amount FROM orders WHERE id=? AND status='fulfilled'`, orderID).Scan(&buyer, &seller, &amount) != nil || seller == "" {
		return "", 0, 0, 0, ""
	}
	if !s.ReferralOn(ctx, seller) {
		return "", 0, 0, 0, ""
	}
	chat, ok := TgChatOfBuyer(buyer)
	if !ok {
		return "", 0, 0, 0, ""
	}
	referrer = s.invitedIn(ctx, seller, chat)
	if referrer == 0 {
		return "", 0, 0, 0, ""
	}
	pol := s.RepReferralPolicy(ctx, seller)
	first := s.firstPurchaseIn(ctx, seller, buyer, orderID)
	if (pol.Percent > 0 || pol.Fixed > 0) && (first || !pol.FirstOnly) {
		reward := pol.Fixed
		if amount > 0 {
			reward += amount * pol.Percent / 100
		}
		if pol.MaxReward > 0 && reward > pol.MaxReward {
			reward = pol.MaxReward
		}
		if reward > 0 {
			r, err := s.db.ExecContext(ctx, `INSERT INTO toman_wallet(seller,chat_id,unix,delta,kind,order_id,note)
SELECT ?,?,?,?,'gift',?,'invited customer bought' WHERE NOT EXISTS (SELECT 1 FROM toman_wallet WHERE seller=? AND chat_id=? AND order_id=? AND kind='gift')`,
				seller, referrer, s.now().Unix(), reward, orderID, seller, referrer, orderID)
			if err == nil {
				if n, _ := r.RowsAffected(); n == 1 {
					toman = reward
				}
			}
		}
	}
	if pol.BonusGB > 0 && first {
		b := pol.BonusGB << 30
		r, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO tg_ref_bonus(order_id,chat_id,bytes,unix,seller) VALUES(?,?,?,?,?)`, orderID, referrer, b, s.now().Unix(), seller)
		if err == nil {
			if n, _ := r.RowsAffected(); n == 1 {
				bytes = b
				if e := s.repBonusTarget(ctx, seller, referrer); e != "" && s.repAddBonus(ctx, seller, e, b) == nil {
					email = e
					_, _ = s.db.ExecContext(ctx, `UPDATE tg_ref_bonus SET email=? WHERE order_id=?`, e, orderID)
				}
			}
		}
	}
	return seller, referrer, toman, bytes, email
}

// repBonusTarget is the inviter's running volume service in a reseller's
// shop that lasts longest.
func (s *Store) repBonusTarget(ctx context.Context, seller string, chat int64) string {
	emails, err := s.TgClientsOf(ctx, chat, seller)
	if err != nil {
		return ""
	}
	now := s.now().Unix()
	best, bestRank := "", int64(-1)
	for _, e := range emails {
		var vol, exp int64
		var on bool
		if s.ro.QueryRowContext(ctx, `SELECT volume_bytes,expires_unix,enabled FROM clients WHERE email=? AND rep_id=? AND trial=0`, e, seller).Scan(&vol, &exp, &on) != nil {
			continue
		}
		if !on || vol <= 0 || (exp > 0 && exp <= now) {
			continue
		}
		rank := exp
		if exp == 0 {
			rank = 1 << 62
		}
		if rank > bestRank {
			best, bestRank = e, rank
		}
	}
	return best
}

// repAddBonus raises a reseller's client's volume by a bonus, charged to the
// reseller like any volume it adds.
func (s *Store) repAddBonus(ctx context.Context, seller, email string, bytes int64) error {
	cv, err := s.ClientByEmail(ctx, email)
	if err != nil {
		return err
	}
	if cv.RepID != seller || cv.VolumeBytes <= 0 {
		return ErrNotFound
	}
	c := cv.Client
	c.VolumeBytes += bytes
	return s.RepPutClient(ctx, "referral", seller, c, "volume")
}

// applyPendingRepBonus puts a reseller's waiting bonuses onto a service the
// inviter just bought or renewed in its bot. Returns the bytes added.
func (s *Store) applyPendingRepBonus(ctx context.Context, seller string, chat int64, email string) int64 {
	var total int64
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes),0) FROM tg_ref_bonus WHERE seller=? AND chat_id=? AND email=''`, seller, chat).Scan(&total)
	if total <= 0 {
		return 0
	}
	if s.repAddBonus(ctx, seller, email, total) != nil {
		return 0
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE tg_ref_bonus SET email=? WHERE seller=? AND chat_id=? AND email=''`, email, seller, chat)
	return total
}

// The bots' referral notices, one set per shop's bot ("" = the owner's).
type refNotices struct {
	reward func(referrer, stars, toman int64)
	bonus  func(chat, bytes int64, email string)
}

var refHooks sync.Map // seller → refNotices

// SetReferralNotices registers the shop's bot that tells inviters of their
// rewards; a newer bot of the same shop replaces the older.
func SetReferralNotices(seller string, reward func(referrer, stars, toman int64), bonus func(chat, bytes int64, email string)) {
	refHooks.Store(seller, refNotices{reward: reward, bonus: bonus})
}

func noticesFor(seller string) refNotices {
	if v, ok := refHooks.Load(seller); ok {
		return v.(refNotices)
	}
	return refNotices{}
}
