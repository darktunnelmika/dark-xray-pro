package hubcore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Usage-based credit ("مصرفی"). A reseller with usage_billing pays for the
// traffic its clients use, not for the volume it sells: making, renewing and
// topping up clients take nothing from its credit, and every usage report
// takes what its clients used (after the node's traffic percent) as it is
// stored (usedHereSQL, usageinbox.go), once.
//
// Credit never goes under zero (the reps table checks it): traffic past zero
// is kept as usage_debt and the next credit pays it first (a trigger). At
// zero the reseller may not sell (make, renew, add volume, reset, switch a
// client on) and its own clients are switched off; credit back switches on
// exactly those. Its sub-sellers keep their own credit and mode.
//
// Turning it on gives back the unused prepaid part of the reseller's live
// clients, as a delete with refunds would; turning it off takes that part
// again, so a client is never paid for twice or not at all.

const repUsageSchema = `CREATE TABLE IF NOT EXISTS rep_usage_off (
  email TEXT PRIMARY KEY,
  rep_id TEXT NOT NULL,
  unix INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS rep_usage_off_rep ON rep_usage_off(rep_id);
CREATE TABLE IF NOT EXISTS usage_expired (
  email TEXT PRIMARY KEY,
  bytes INTEGER NOT NULL, -- the unused volume an ended client's volume was lowered by
  unix INTEGER NOT NULL
);
CREATE TRIGGER IF NOT EXISTS reps_usage_settle AFTER UPDATE OF volume_credit ON reps
WHEN NEW.usage_debt>0 AND NEW.volume_credit>0
BEGIN
  UPDATE reps SET volume_credit=volume_credit-MIN(volume_credit,usage_debt), usage_debt=usage_debt-MIN(volume_credit,usage_debt) WHERE id=NEW.id;
END;`

func (s *Store) ensureRepUsageSchema() error {
	for _, c := range []struct{ col, def string }{
		{"usage_billing", "INTEGER NOT NULL DEFAULT 0"},
		{"usage_debt", "INTEGER NOT NULL DEFAULT 0"},        // traffic used past zero credit
		{"usage_unlogged", "INTEGER NOT NULL DEFAULT 0"},    // metered, not yet on the ledger
		{"usage_logged_unix", "INTEGER NOT NULL DEFAULT 0"}, // the last ledger row
		{"usage_peak", "INTEGER NOT NULL DEFAULT 0"},        // credit after the last top-up: 100% for the warnings
		{"usage_warned", "INTEGER NOT NULL DEFAULT 0"},      // the lowest warning told: 20, 10, 5; 100 = empty
		{"usage_seen", "INTEGER NOT NULL DEFAULT 0"},        // credit at the last check: more now is a top-up
	} {
		if err := s.addColumn("reps", c.col, c.def); err != nil {
			return err
		}
	}
	// Days of an unlimited client still paid when usage billing was turned
	// on (the part of a unit not given back), so turning it off charges only
	// the rest.
	if err := s.addColumn("clients", "usage_paid_days", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	_, err := s.db.Exec(repUsageSchema)
	return err
}

// billingMu keeps switching billing apart from the jobs that read a
// reseller's billing and then act on it in more than one transaction.
var billingMu sync.Mutex

// repUsageTick runs from RunResets every minute: not in the webhook loop,
// whose slow deliveries must not delay switching clients off.

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// dropHolds forgets that a hold (an empty usage credit, an ended term, a
// frozen trial) switched a client off: someone switched it off on purpose
// now, or it changes seller, so the end of the hold must not switch it on.
func dropHolds(ctx context.Context, x execer, email string) error {
	for _, table := range []string{"rep_usage_off", "rep_term_off"} {
		if _, err := x.ExecContext(ctx, `DELETE FROM `+table+` WHERE email=?`, email); err != nil {
			return err
		}
	}
	rep, f, ok := trialFrozenOf(ctx, x, email)
	if !ok {
		return nil
	}
	i := slices.Index(f.Emails, email)
	if i < 0 {
		return nil
	}
	f.Emails = slices.Delete(f.Emails, i, i+1)
	b, _ := json.Marshal(f)
	_, err := x.ExecContext(ctx, `UPDATE settings SET value=? WHERE key=?`, string(b), "rep_trial_frozen:"+rep)
	return err
}

// trialFrozenOf is the frozen-trial list of the client's seller (reptrial.go).
func trialFrozenOf(ctx context.Context, q rowQueryer, email string) (string, trialFreeze, bool) {
	var rep, v string
	var f trialFreeze
	if q.QueryRowContext(ctx, `SELECT rep_id FROM clients WHERE email=?`, email).Scan(&rep) != nil || rep == "" {
		return "", f, false
	}
	if q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, "rep_trial_frozen:"+rep).Scan(&v) != nil || v == "" {
		return "", f, false
	}
	return rep, f, json.Unmarshal([]byte(v), &f) == nil
}

// heldQ: a hold (an empty usage credit, an ended term, a frozen trial)
// switched the client off and keeps it off.
func heldQ(ctx context.Context, q rowQueryer, email string) bool {
	var n int
	_ = q.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM rep_usage_off WHERE email=?)+(SELECT COUNT(*) FROM rep_term_off WHERE email=?)`, email, email).Scan(&n)
	if n > 0 {
		return true
	}
	_, f, ok := trialFrozenOf(ctx, q, email)
	return ok && slices.Contains(f.Emails, email)
}

// ReleaseHold ends the holds of a client switched off on purpose with the
// panel's Disable (which sends it explicitly: an ordinary save of a held
// client's form keeps its hold). repID "" is the owner; a reseller may
// release only its own clients, and not under deny_edit (a frozen trial).
func (s *Store) ReleaseHold(ctx context.Context, repID, email string) error {
	if !heldQ(ctx, s.ro, email) {
		return nil
	}
	var owner string
	var on bool
	if s.ro.QueryRowContext(ctx, `SELECT rep_id,enabled FROM clients WHERE email=?`, email).Scan(&owner, &on) != nil {
		return ErrNotFound
	}
	if repID != "" {
		if owner != repID {
			return ErrNotFound
		}
		if pol, err := s.RepPolicyOf(ctx, repID); err != nil || pol.DenyEdit {
			return fmt.Errorf("%w: changing client settings is not allowed for this representative", ErrPolicy)
		}
	}
	if on {
		return nil
	}
	return dropHolds(ctx, s.db, email)
}

// addTrialHold puts a client into a frozen trial's list: switched on again
// when the trial is charged.
func addTrialHold(ctx context.Context, x execer, rep, email string) error {
	key := "rep_trial_frozen:" + rep
	var v string
	if x.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&v) != nil || v == "" {
		return nil
	}
	var f trialFreeze
	if json.Unmarshal([]byte(v), &f) != nil || slices.Contains(f.Emails, email) {
		return nil
	}
	f.Emails = append(f.Emails, email)
	b, _ := json.Marshal(f)
	_, err := x.ExecContext(ctx, `UPDATE settings SET value=? WHERE key=?`, string(b), key)
	return err
}

// clientMoving runs before a client changes seller: a usage reseller's
// client was never paid for up front, so at a reseller billed by volume
// what is left of it is the owner's gift there, never refunded as credit;
// and a hold of the old seller ends with the move (the new seller's own
// state decides whether it is on).
func clientMoving(ctx context.Context, x execer, email, from, to string, now int64) error {
	if from == to {
		return nil
	}
	isRep := func(r string) bool { return r != "" && !strings.HasPrefix(r, "~") }
	if isRep(from) && isRep(to) && repUsageQ(ctx, x, from) && !repUsageQ(ctx, x, to) {
		if _, err := x.ExecContext(ctx, `UPDATE clients SET gift_bytes=MAX(gift_bytes, MAX(volume_bytes,0)),
gift_units=CASE WHEN volume_bytes<0 THEN MAX(gift_units, CASE WHEN expires_unix>0 THEN 1 ELSE (duration_seconds+2591999)/2592000 END) ELSE gift_units END,
gift_until=CASE WHEN volume_bytes<0 AND expires_unix>0 THEN MAX(gift_until, expires_unix) ELSE gift_until END WHERE email=?`, email); err != nil {
			return err
		}
	}
	if !heldQ(ctx, x, email) {
		return nil
	}
	if err := dropHolds(ctx, x, email); err != nil {
		return err
	}
	var credit int64
	var frozen int
	_ = x.QueryRowContext(ctx, `SELECT volume_credit FROM reps WHERE id=?`, to).Scan(&credit)
	_ = x.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key='rep_trial_frozen:'||? AND value<>''`, to).Scan(&frozen)
	switch term := suspendedTermQ(ctx, x, to, now); {
	case isRep(to) && frozen > 0:
		// A frozen trial: off, and on again when it is charged.
		return addTrialHold(ctx, x, to, email)
	case isRep(to) && term != "":
		_, err := x.ExecContext(ctx, `INSERT OR REPLACE INTO rep_term_off(email,rep_id,unix) VALUES(?,?,?)`, email, term, now)
		return err
	case isRep(to) && repUsageQ(ctx, x, to) && credit <= 0:
		_, err := x.ExecContext(ctx, `INSERT OR REPLACE INTO rep_usage_off(email,rep_id,unix) VALUES(?,?,?)`, email, to, now)
		return err
	}
	_, err := x.ExecContext(ctx, `UPDATE clients SET enabled=1 WHERE email=?`+notPausedSQL, email)
	return err
}

// enableGateQ is the check before a reseller's client is switched on: not
// while an ended term (the reseller's or its parent's) or a frozen trial
// keeps its clients off, and for a usage reseller only with credit.
func enableGateQ(ctx context.Context, q rowQueryer, rep string, now int64) error {
	if rep == "" {
		return nil
	}
	if repSuspendedQ(ctx, q, rep, now) {
		return fmt.Errorf("%w: the panel's term ended and its customers are off until it is renewed", ErrPolicy)
	}
	var frozen int
	_ = q.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key='rep_trial_frozen:'||? AND value<>''`, rep).Scan(&frozen)
	if frozen > 0 {
		return fmt.Errorf("%w: the trial panel ended and its customers are off until it is charged", ErrPolicy)
	}
	if repUsageQ(ctx, q, rep) {
		return usageGateQ(ctx, q, rep)
	}
	return nil
}

// repSuspendedQ: the reseller's term, or its parent's, ended and switches
// (or switched) its customers off (repterm.go).
func repSuspendedQ(ctx context.Context, q rowQueryer, rep string, now int64) bool {
	return suspendedTermQ(ctx, q, rep, now) != ""
}

// suspendedTermQ names the reseller (it or its parent) whose ended term
// holds its customers off: past the grace in "suspend" mode, or already
// switched off, so neither the minute before the term job nor an owner's
// edit of the ended term opens a gap.
func suspendedTermQ(ctx context.Context, q rowQueryer, rep string, now int64) string {
	var id string
	_ = q.QueryRowContext(ctx, `SELECT id FROM reps WHERE term_until>0 AND term_until<=?
AND (term_told>=4 OR (term_mode='suspend' AND ?>=term_until+term_grace*86400))
AND (id=? OR id=(SELECT parent_id FROM reps WHERE id=? AND parent_id<>'')) ORDER BY id=? DESC LIMIT 1`, now, now, rep, rep, rep).Scan(&id)
	return id
}

// notPausedSQL keeps the end of a hold from switching on a client its
// customer paused itself (custpause.go).
const notPausedSQL = ` AND NOT EXISTS (SELECT 1 FROM settings WHERE key='cpause:'||clients.email AND value<>'')`

// repUsageQ reports whether a reseller pays by usage.
func repUsageQ(ctx context.Context, q rowQueryer, rep string) bool {
	var on bool
	_ = q.QueryRowContext(ctx, `SELECT usage_billing FROM reps WHERE id=?`, rep).Scan(&on)
	return on
}

// RepUsageBilling reports whether a reseller pays by usage.
func (s *Store) RepUsageBilling(ctx context.Context, rep string) bool {
	return repUsageQ(ctx, s.ro, rep)
}

// errUsageEmpty: a usage reseller with no credit left may not sell.
var errUsageEmpty = fmt.Errorf("%w: the usage credit is used up; top it up to sell again", ErrCredit)

// usageGateQ is the check before a usage reseller sells: some credit left.
func usageGateQ(ctx context.Context, q rowQueryer, rep string) error {
	var credit int64
	if q.QueryRowContext(ctx, `SELECT volume_credit FROM reps WHERE id=?`, rep).Scan(&credit) != nil || credit <= 0 {
		return errUsageEmpty
	}
	return nil
}

// UsageSwitch is what turning usage billing on or off moved.
type UsageSwitch struct {
	Usage   bool    `json:"usage_billing"`
	Changed bool    `json:"changed"`
	BackGB  float64 `json:"back_gb"` // on: unused prepaid volume given back
	BackU   int64   `json:"back_units"`
	TakenGB float64 `json:"taken_gb"` // off: unused volume of live clients taken again
	TakenU  int64   `json:"taken_units"`
}

// eventFields is a billing switch as a webhook event's extra fields.
func (u UsageSwitch) eventFields() map[string]any {
	return map[string]any{"usage_billing": u.Usage, "back_gb": u.BackGB, "back_units": u.BackU, "taken_gb": u.TakenGB, "taken_units": u.TakenU}
}

// prepaidLeft is the unused paid part of a reseller's clients: the volume
// not used (an ended client too, until the expiry job lowers its volume to
// what it used) and the 30-day units not run, less the owner's gifts; whole
// units given back (charge=false), started ones charged (charge=true), as a
// sale would. Old users are paid by their use and have none.
//
// The part of a unit not given back stays paid (usage_paid_days), and
// turning billing off charges only the days past it: on and off again
// costs nothing.
func prepaidLeft(ctx context.Context, tx *sql.Tx, rep string, now int64, charge bool) (bytes, units int64, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.email,c.plan,c.volume_bytes,c.expires_unix,c.duration_seconds,
COALESCE(u.up+u.down,0),COALESCE(u.first_seen_unix,0),c.gift_bytes,c.gift_units,c.gift_until,c.usage_paid_days
FROM clients c LEFT JOIN client_usage u ON u.email=c.email
WHERE c.rep_id=? AND c.email NOT IN (SELECT email FROM legacy_clients)`, rep)
	if err != nil {
		return 0, 0, err
	}
	paid := map[string]int64{}
	for rows.Next() {
		var email, plan string
		var c Client
		var used, first, giftB, giftU, giftUntil, paidDays int64
		if err := rows.Scan(&email, &plan, &c.VolumeBytes, &c.ExpiresUnix, &c.DurationSeconds, &used, &first, &giftB, &giftU, &giftUntil, &paidDays); err != nil {
			rows.Close()
			return 0, 0, err
		}
		switch {
		case plan == "unlimited" || c.VolumeBytes < 0:
			days := (max(0, max(0, termEnd(c, first, now)-now)-giftSecondsLeft(giftU, giftUntil, first, now)) + 86399) / 86400
			if charge {
				units += (max(0, days-paidDays) + unitDays - 1) / unitDays
			} else {
				units += days / unitDays
				paid[email] = days % unitDays
			}
		case c.VolumeBytes > 0:
			bytes += max(0, c.VolumeBytes-giftB-used)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if charge {
		_, err = tx.ExecContext(ctx, `UPDATE clients SET usage_paid_days=0 WHERE rep_id=? AND usage_paid_days<>0`, rep)
		return bytes, units, err
	}
	for email, d := range paid {
		if _, err := tx.ExecContext(ctx, `UPDATE clients SET usage_paid_days=? WHERE email=?`, d, email); err != nil {
			return 0, 0, err
		}
	}
	return bytes, units, nil
}

// giftSecondsLeft is giftDaysLeft in seconds, to set against a term left in
// seconds without a day lost to rounding.
func giftSecondsLeft(giftUnits, giftUntil, firstSeen, now int64) int64 {
	if giftUnits <= 0 {
		return 0
	}
	end := giftUntil
	if end == 0 {
		if firstSeen == 0 {
			return giftUnits * unitDays * 86400
		}
		end = firstSeen + giftUnits*unitDays*86400
	}
	return max(0, end-now)
}

// SetRepUsageBilling turns a reseller's usage billing on or off.
func (s *Store) SetRepUsageBilling(ctx context.Context, actor, rep string, on bool) (UsageSwitch, error) {
	out, err := s.setRepUsageBilling(ctx, actor, rep, on)
	if err == nil && out.Changed && !on {
		s.usageRestore(ctx, rep)
	}
	if err == nil && out.Changed {
		// Whoever switched it (owner, partner key, the panel itself in the
		// bot or the mini app), a partner panel's key is told.
		s.partnerPanelEvent(ctx, rep, "panel.billing_changed", out.eventFields())
	}
	return out, err
}

func (s *Store) setRepUsageBilling(ctx context.Context, actor, rep string, on bool) (UsageSwitch, error) {
	billingMu.Lock()
	defer billingMu.Unlock()
	out := UsageSwitch{Usage: on}
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var cur bool
	var credit, units int64
	if err := tx.QueryRowContext(ctx, `SELECT usage_billing,volume_credit,unlimited_units FROM reps WHERE id=?`, rep).Scan(&cur, &credit, &units); err != nil {
		return out, ErrNotFound
	}
	if cur == on {
		return out, nil
	}
	left, leftU, err := prepaidLeft(ctx, tx, rep, now, !on)
	if err != nil {
		return out, err
	}
	// Old users: what they used up to now is paid the old way (by the legacy
	// job when turning on); from now on the new way only.
	legacyNow := `COALESCE((SELECT up+down FROM client_usage u WHERE u.email=legacy_clients.email),0)`
	if on {
		if _, err := tx.ExecContext(ctx, `UPDATE reps SET volume_credit=MAX(0, volume_credit-COALESCE((SELECT SUM(CASE WHEN `+legacyNow+`>=last_used
THEN `+legacyNow+`-last_used ELSE `+legacyNow+` END) FROM legacy_clients WHERE rep_id=?),0)) WHERE id=?`, rep, rep); err != nil {
			return out, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE legacy_clients SET billed=billed+CASE WHEN ?=1 THEN (CASE WHEN `+legacyNow+`>=last_used
THEN `+legacyNow+`-last_used ELSE `+legacyNow+` END) ELSE 0 END, last_used=`+legacyNow+` WHERE rep_id=?`, on, rep); err != nil {
		return out, err
	}
	var dv, du int64
	note := ""
	if on {
		dv, du, note = left, leftU, "usage billing on: the unused prepaid part of live clients back"
		out.BackGB, out.BackU = roundGB(float64(left)/gibF), leftU
		if _, err := tx.ExecContext(ctx, `UPDATE reps SET usage_billing=1, usage_warned=0, usage_peak=volume_credit+?, usage_seen=volume_credit+? WHERE id=?`, left, left, rep); err != nil {
			return out, err
		}
		// Old users switched off by their own credit check are this check's now.
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO rep_usage_off(email,rep_id,unix)
SELECT email,rep_id,? FROM legacy_clients WHERE rep_id=? AND credit_off=1`, now, rep); err != nil {
			return out, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE legacy_clients SET credit_off=0 WHERE rep_id=? AND credit_off=1`, rep); err != nil {
			return out, err
		}
	} else {
		if left > credit || leftU > units {
			return out, fmt.Errorf("%w: back to volume credit, the unused part of the live clients is paid again: %s GB and %d units, and the credit has %s GB and %d units",
				ErrCredit, fmtGB(float64(left)/gibF), leftU, fmtGB(float64(credit)/gibF), units)
		}
		dv, du, note = -left, -leftU, "usage billing off: the unused part of live clients paid again"
		out.TakenGB, out.TakenU = roundGB(float64(left)/gibF), leftU
		if _, err := tx.ExecContext(ctx, `UPDATE reps SET usage_billing=0, usage_warned=0 WHERE id=?`, rep); err != nil {
			return out, err
		}
		// Clients the empty credit switched off come back (usageRestore,
		// after the commit): volume credit never switches clients off, but
		// an ended term or a frozen trial may still hold them.
	}
	if dv != 0 || du != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE reps SET volume_credit=volume_credit+?, unlimited_units=unlimited_units+? WHERE id=?`, dv, du, rep); err != nil {
			return out, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,volume_delta,units_delta,note) VALUES(?,?,?,?,?,?,?)`,
		now, rep, actor, "billing", dv, du, note); err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	out.Changed = true
	if dv != 0 || du != 0 {
		s.creditEvent(ctx, rep, dv, du, note)
	}
	return out, nil
}

// RepUsage is a usage reseller's state for its panel, its bot and the APIs.
type RepUsage struct {
	Usage      bool    `json:"usage_billing"`
	CreditGB   float64 `json:"credit_gb"`
	DebtGB     float64 `json:"debt_gb"`      // used past zero, paid first from the next credit
	MonthGB    float64 `json:"month_gb"`     // traffic charged this month
	DayGB      float64 `json:"day_avg_gb"`   // a day, on average, over the last 3 days
	DaysLeft   int64   `json:"days_left"`    // at that pace; -1 = no use to measure
	PercentOff int64   `json:"percent_left"` // of the credit after the last top-up
	Off        int     `json:"clients_off"`  // switched off by the empty credit
}

// RepUsageOf reads a reseller's usage state.
func (s *Store) RepUsageOf(ctx context.Context, rep string) (RepUsage, error) {
	var u RepUsage
	var credit, debt, unlogged, peak int64
	if err := s.ro.QueryRowContext(ctx, `SELECT usage_billing,volume_credit,usage_debt,usage_unlogged,usage_peak FROM reps WHERE id=?`, rep).
		Scan(&u.Usage, &credit, &debt, &unlogged, &peak); err != nil {
		return u, ErrNotFound
	}
	now := s.now()
	u.CreditGB, u.DebtGB = roundGB(float64(credit)/gibF), roundGB(float64(debt)/gibF)
	month := s.usageSince(ctx, rep, jMonthStart(now.Unix())) + unlogged
	u.MonthGB = roundGB(float64(month) / gibF)
	day := (s.usageSince(ctx, rep, now.Unix()-3*86400) + unlogged) / 3
	u.DayGB = roundGB(float64(day) / gibF)
	u.DaysLeft = -1
	if day > 0 {
		u.DaysLeft = credit / day
	}
	if peak > 0 {
		u.PercentOff = min(100, credit*100/peak)
	}
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM rep_usage_off WHERE rep_id=?`, rep).Scan(&u.Off)
	return u, nil
}

// usageSince is the traffic charged on the ledger since a time.
func (s *Store) usageSince(ctx context.Context, rep string, since int64) int64 {
	var n int64
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(-volume_delta),0) FROM credit_ledger WHERE rep_id=? AND kind='usage' AND unix>=?`, rep, since).Scan(&n)
	return n
}

// repUsageTick runs every minute: the metered traffic goes on the ledger
// (a row an hour), warnings at 20, 10 and 5 percent left, and clients off
// at zero and back on with credit.
func repUsageTick(ctx context.Context, s *Store) {
	type row struct {
		id                                   string
		usage                                bool
		credit, unlogged, logged, peak, seen int64
		warned                               int64
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT id,usage_billing,volume_credit,usage_unlogged,usage_logged_unix,usage_peak,usage_warned,usage_seen
FROM reps WHERE usage_billing=1 OR usage_unlogged>0 OR id IN (SELECT rep_id FROM rep_usage_off)`)
	if err != nil {
		return
	}
	var list []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.usage, &r.credit, &r.unlogged, &r.logged, &r.peak, &r.warned, &r.seen) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	now := s.now()
	for _, r := range list {
		if r.unlogged > 0 && (now.Unix()-r.logged >= 3600 || time.Unix(r.logged, 0).UTC().YearDay() != now.UTC().YearDay() || !r.usage) {
			s.logRepUsage(ctx, r.id, r.unlogged, now.Unix())
		}
		if !r.usage {
			s.usageRestore(ctx, r.id) // turned off while its clients were held
			continue
		}
		// Traffic only lowers the credit: more than at the last check is a
		// top-up, the new 100% for the warnings.
		if r.credit > r.seen {
			r.peak, r.warned = r.credit, 0
			_, _ = s.db.ExecContext(ctx, `UPDATE reps SET usage_peak=?, usage_warned=0 WHERE id=?`, r.peak, r.id)
		}
		if r.credit != r.seen {
			_, _ = s.db.ExecContext(ctx, `UPDATE reps SET usage_seen=? WHERE id=?`, r.credit, r.id)
		}
		if r.credit <= 0 {
			s.usageEmpty(ctx, r.id, r.warned, r.peak)
			continue
		}
		s.usageRestore(ctx, r.id)
		level := int64(0)
		for _, l := range []int64{20, 10, 5} {
			if r.peak > 0 && r.credit*100 <= r.peak*l {
				level = l
			}
		}
		switch {
		case level == 0 && r.warned != 0:
			_, _ = s.db.ExecContext(ctx, `UPDATE reps SET usage_warned=0 WHERE id=?`, r.id)
		case level > 0 && (r.warned == 0 || level < r.warned):
			_, _ = s.db.ExecContext(ctx, `UPDATE reps SET usage_warned=? WHERE id=?`, level, r.id)
			u, _ := s.RepUsageOf(ctx, r.id)
			pace := ""
			if u.DaysLeft >= 0 {
				pace = fmt.Sprintf(" با سرعت فعلی (روزی حدود %s گیگ) حدود %d روز دیگر تمام می‌شود.", fmtGB(u.DayGB), u.DaysLeft)
			}
			s.tellRep(ctx, r.id, fmt.Sprintf("⚠️ %d٪ از اعتبار مصرفی شما مانده (%s گیگ).%s با تمام شدن اعتبار، فروش بسته و کاربرهای شما قطع می‌شوند؛ پیش از آن شارژ کنید.",
				level, fmtGB(u.CreditGB), pace))
			s.emitAPIEvent(ctx, repTarget(r.id), "credit.low", map[string]any{"credit_gb": u.CreditGB, "percent_left": level, "days_left": u.DaysLeft, "usage_billing": true})
			notifyOwners(ctx, AlertReps, fmt.Sprintf("⚠️ اعتبار نمایندهٔ مصرفی رو به اتمام است\n💼 نماینده: %s\n📦 مانده: %s٪ (%s گیگ)", r.id, faDigits(strconv.FormatInt(level, 10)), faDigits(fmtGB(u.CreditGB))))
		}
	}
}

// logRepUsage puts metered traffic on the ledger as one "usage" row.
func (s *Store) logRepUsage(ctx context.Context, rep string, n, now int64) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `UPDATE reps SET usage_unlogged=usage_unlogged-?, usage_logged_unix=? WHERE id=? AND usage_unlogged>=?`, n, now, rep, n)
	if err != nil {
		return
	}
	if k, _ := r.RowsAffected(); k != 1 {
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO credit_ledger(unix,rep_id,actor,kind,volume_delta,note) VALUES(?,?,?,?,?,?)`,
		now, rep, "system", "usage", -n, "traffic"); err != nil {
		return
	}
	if err := tx.Commit(); err != nil {
		log.Printf("usage ledger %s: %v", rep, err)
	}
}

// usageEmpty switches off a usage reseller's clients at zero credit.
func (s *Store) usageEmpty(ctx context.Context, rep string, warned, peak int64) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	// The tick read the credit a moment ago: the owner may have topped it up
	// or turned usage billing off since.
	var usage bool
	var credit int64
	if tx.QueryRowContext(ctx, `SELECT usage_billing,volume_credit FROM reps WHERE id=?`, rep).Scan(&usage, &credit) != nil || !usage || credit > 0 {
		return
	}
	now := s.now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO rep_usage_off(email,rep_id,unix) SELECT email,rep_id,? FROM clients WHERE rep_id=? AND enabled=1`, now, rep); err != nil {
		return
	}
	r, err := tx.ExecContext(ctx, `UPDATE clients SET enabled=0 WHERE rep_id=? AND email IN (SELECT email FROM rep_usage_off WHERE rep_id=?) AND enabled=1`, rep, rep)
	if err != nil {
		return
	}
	n, _ := r.RowsAffected()
	if _, err := tx.ExecContext(ctx, `UPDATE reps SET usage_warned=100 WHERE id=?`, rep); err != nil {
		return
	}
	if tx.Commit() != nil {
		return
	}
	if n > 0 || (warned != 100 && peak > 0) { // a new reseller never had credit to run out of
		s.tellRep(ctx, rep, fmt.Sprintf("⛔️ اعتبار مصرفی شما تمام شد؛ فروش بسته شد و %d کاربر قطع شدند. با شارژ اعتبار، همین کاربرها خودکار وصل می‌شوند.", n))
		s.emitAPIEvent(ctx, repTarget(rep), "credit.exhausted", map[string]any{"clients_off": n})
		notifyOwners(ctx, AlertReps, fmt.Sprintf("⛔️ اعتبار نمایندهٔ مصرفی تمام شد\n💼 نماینده: %s\n🔌 قطع‌شده: %s کاربر", rep, faDigits(strconv.FormatInt(n, 10))))
	}
}

// usageRestore switches back on the clients the empty credit switched off,
// once there is credit again (or billing is by volume now), unless an ended
// term (its own or its parent's, which holds its clients too) or a frozen
// trial keeps them off for now.
func (s *Store) usageRestore(ctx context.Context, rep string) {
	var n int
	if s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM rep_usage_off WHERE rep_id=?`, rep).Scan(&n) != nil || n == 0 {
		return
	}
	if repSuspendedQ(ctx, s.ro, rep, s.now().Unix()) || s.RepTrialStateOf(ctx, rep).Frozen {
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	var usage bool
	var credit int64
	if tx.QueryRowContext(ctx, `SELECT usage_billing,volume_credit FROM reps WHERE id=?`, rep).Scan(&usage, &credit) != nil || (usage && credit <= 0) {
		return
	}
	r, err := tx.ExecContext(ctx, `UPDATE clients SET enabled=1 WHERE rep_id=? AND email IN (SELECT email FROM rep_usage_off WHERE rep_id=?)`+notPausedSQL, rep, rep)
	if err != nil {
		return
	}
	on, _ := r.RowsAffected()
	if _, err := tx.ExecContext(ctx, `DELETE FROM rep_usage_off WHERE rep_id=?`, rep); err != nil {
		return
	}
	if tx.Commit() != nil {
		return
	}
	s.tellRep(ctx, rep, fmt.Sprintf("✅ اعتبار مصرفی شارژ شد؛ %d کاربر دوباره وصل شدند.", on))
	s.emitAPIEvent(ctx, repTarget(rep), "credit.restored", map[string]any{"clients_on": on})
}

// repUsageRoutes: the owner turns a reseller's usage billing on or off.
//
//	PUT /api/v2/admin/reps/{id}/billing {"usage": true}
//	GET /api/v2/admin/reps/{id}/usage
func (s *Store) repUsageRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("PUT /api/v2/admin/reps/{id}/billing", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Usage bool `json:"usage"`
		}
		if !decode(w, r, &in) {
			return
		}
		out, err := s.SetRepUsageBilling(r.Context(), who(r).User, r.PathValue("id"), in.Usage)
		reply(w, out, err)
	}))
	mux.HandleFunc("GET /api/v2/admin/reps/{id}/usage", guard(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.RepUsageOf(r.Context(), r.PathValue("id"))
		reply(w, u, err)
	}))
}
