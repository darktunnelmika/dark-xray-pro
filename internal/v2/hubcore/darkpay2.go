package hubcore

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DarkPay, the owner's side: settling a payment by hand, matching a stray
// deposit to the payment it most likely is, the numbers of the day, and
// what the phone's battery is doing.

// DarkPayMarkPaid settles an invoice by hand (the owner saw the money in
// the bank app): it is delivered like a confirmed deposit, for its exact
// amount.
func (s *Store) DarkPayMarkPaid(ctx context.Context, id int64) (DarkPayInvoice, error) {
	darkpayMu.Lock()
	defer darkpayMu.Unlock()
	i, err := s.DarkPayInvoiceByID(ctx, id)
	if err != nil {
		return i, err
	}
	if i.State != "open" && i.State != "expired" {
		return i, fmt.Errorf("%w: this invoice is not waiting for a payment", ErrInvalid)
	}
	r, err := s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='paid', paid_unix=?, paid_toman=amount, sms_id=0, how='manual' WHERE id=? AND state='open'`, s.now().Unix(), id)
	if err != nil {
		return i, err
	}
	if k, _ := r.RowsAffected(); k != 1 {
		return i, fmt.Errorf("%w: this invoice is not waiting for a payment", ErrInvalid)
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='void', result='replaced' WHERE ref=? AND state='open' AND id<>?`, i.Ref, id)
	darkpayWake()
	return s.DarkPayInvoiceByID(ctx, id)
}

// DarkPayCancel closes an invoice without a payment. An order or a wallet
// top-up behind it is cancelled too (other payments keep their own flow).
// A transfer that still comes for it later goes to the payer's wallet.
func (s *Store) DarkPayCancel(ctx context.Context, id int64, by Principal) (DarkPayInvoice, error) {
	i, err := s.DarkPayInvoiceByID(ctx, id)
	if err != nil {
		return i, err
	}
	if i.State != "open" && i.State != "expired" {
		return i, fmt.Errorf("%w: this invoice is not waiting for a payment", ErrInvalid)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE darkpay_invoices SET state='void', result='cancelled' WHERE ref=? AND state='open'`, i.Ref); err != nil {
		return i, err
	}
	kind, idText, _ := strings.Cut(i.Ref, ":")
	ref, _ := strconv.ParseInt(idText, 10, 64)
	switch kind {
	case "o":
		_ = s.CancelOrder(ctx, by, ref)
	case "t":
		if t, err := s.TopupByID(ctx, ref); err == nil && (t.Status == "awaiting" || t.Status == "review") {
			_, _ = s.DecideTopup(ctx, "", ref, false, "cancelled:"+by.User)
		}
	}
	return s.DarkPayInvoiceByID(ctx, id)
}

// darkpayCloseness is how far a deposit is from an invoice: from its exact
// amount, or from its price (a buyer who paid the round price).
func darkpayCloseness(toman int64, i DarkPayInvoice) int64 {
	d := toman - i.Amount
	if d < 0 {
		d = -d
	}
	p := toman - i.Price
	if p < 0 {
		p = -p
	}
	return min(d, p)
}

// DarkPaySuggest lists the invoices a stray deposit most likely pays: those
// still waiting whose amount or price is close to it (5% of the price, at
// least 2,000 toman), nearest first, then the one made closest before it.
func (s *Store) DarkPaySuggest(ctx context.Context, m DarkPaySMS, n int) []DarkPayInvoice {
	toman := m.Toman()
	rows, err := s.ro.QueryContext(ctx, `SELECT `+darkpayInvCols+` FROM darkpay_invoices WHERE state='open' AND hold_until>=? AND created_unix<=?`,
		s.now().Unix(), m.SMSUnix+600)
	if err != nil {
		return nil
	}
	var list []DarkPayInvoice
	for rows.Next() {
		i, err := scanDarkPayInvoice(rows)
		if err != nil {
			continue
		}
		if darkpayCloseness(toman, i) <= max(2000, i.Price/20) {
			list = append(list, i)
		}
	}
	rows.Close()
	age := func(i DarkPayInvoice) int64 {
		d := m.SMSUnix - i.Created
		if d < 0 {
			d = 3600 - d // made after the deposit: less likely
		}
		return d
	}
	sort.SliceStable(list, func(a, b int) bool {
		ca, cb := darkpayCloseness(toman, list[a]), darkpayCloseness(toman, list[b])
		if ca != cb {
			return ca < cb
		}
		return age(list[a]) < age(list[b])
	})
	if len(list) > n {
		list = list[:n]
	}
	for k := range list {
		list[k] = s.darkpayDecorate(ctx, list[k])
		list[k].Name = s.TgName(ctx, list[k].Chat)
	}
	return list
}

// DarkPayStrayFor finds a deposit with no invoice that likely pays the
// given invoice (a receipt came for it): close in amount, after the invoice
// was made, within three hours. ok=false: none.
func (s *Store) DarkPayStrayFor(ctx context.Context, i DarkPayInvoice) (DarkPaySMS, bool) {
	rows, err := s.ro.QueryContext(ctx, `SELECT `+darkpaySMSCols+` FROM darkpay_sms WHERE kind='in' AND state='unmatched' AND sms_unix>=? AND sms_unix>=? ORDER BY id DESC LIMIT 50`,
		i.Created-600, s.now().Add(-3*time.Hour).Unix())
	if err != nil {
		return DarkPaySMS{}, false
	}
	defer rows.Close()
	var best DarkPaySMS
	found := false
	for rows.Next() {
		m, err := scanDarkPaySMS(rows)
		if err != nil {
			continue
		}
		c := darkpayCloseness(m.Toman(), i)
		if c > max(2000, i.Price/20) {
			continue
		}
		if !found || c < darkpayCloseness(best.Toman(), i) {
			best, found = m, true
		}
	}
	return best, found
}

// DarkPayDay is one day's DarkPay takings.
type DarkPayDay struct {
	Day   string `json:"day"` // Tehran date, YYYY-MM-DD
	Count int64  `json:"count"`
	Toman int64  `json:"toman"`
}

// DarkPayToday are the day's numbers (Tehran day).
type DarkPayToday struct {
	Count   int64   `json:"count"`
	Toman   int64   `json:"toman"`
	Auto    int64   `json:"auto"`     // confirmed by the SMS alone
	Manual  int64   `json:"manual"`   // the owner confirmed, matched or settled it
	AvgSecs float64 `json:"avg_secs"` // SMS on the phone → delivered, for the automatic ones
	Waiting int64   `json:"waiting"`  // deposits that wait for the owner
	Stray   int64   `json:"stray"`    // deposits that matched no invoice today
}

func (s *Store) darkpayDay(ctx context.Context, from, to int64) DarkPayToday {
	var t DarkPayToday
	rows, err := s.ro.QueryContext(ctx, `SELECT how, COUNT(*), COALESCE(SUM(paid_toman),0) FROM darkpay_invoices WHERE state IN ('paid','applying','done','failed') AND paid_unix>=? AND paid_unix<? GROUP BY how`, from, to)
	if err == nil {
		for rows.Next() {
			var how string
			var n, sum int64
			if rows.Scan(&how, &n, &sum) == nil {
				t.Count += n
				t.Toman += sum
				if how == "auto" {
					t.Auto += n
				} else {
					t.Manual += n
				}
			}
		}
		rows.Close()
	}
	var avg *float64
	_ = s.ro.QueryRowContext(ctx, `SELECT AVG(i.paid_unix - m.sms_unix) FROM darkpay_invoices i JOIN darkpay_sms m ON m.id=i.sms_id
		WHERE i.how='auto' AND i.paid_unix>=? AND i.paid_unix<? AND i.paid_unix>=m.sms_unix`, from, to).Scan(&avg)
	if avg != nil {
		t.AvgSecs = *avg
	}
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM darkpay_sms WHERE kind='in' AND state IN ('held','unmatched')`).Scan(&t.Waiting)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM darkpay_sms WHERE kind='in' AND state IN ('unmatched','assigned','wallet','dismissed') AND sms_unix>=? AND sms_unix<?`, from, to).Scan(&t.Stray)
	return t
}

// DarkPayTodayStats is today's numbers.
func (s *Store) DarkPayTodayStats(ctx context.Context) DarkPayToday {
	from := tehranDayStart(s.now())
	return s.darkpayDay(ctx, from, from+86400)
}

// DarkPayWeek is the last seven days, oldest first.
func (s *Store) DarkPayWeek(ctx context.Context) []DarkPayDay {
	today := tehranDayStart(s.now())
	out := make([]DarkPayDay, 0, 7)
	for d := 6; d >= 0; d-- {
		from := time.Unix(today, 0).In(tehranLoc).AddDate(0, 0, -d)
		start := from.Unix()
		end := from.AddDate(0, 0, 1).Unix()
		var day DarkPayDay
		day.Day = from.Format("2006-01-02")
		_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(paid_toman),0) FROM darkpay_invoices WHERE state IN ('paid','applying','done','failed') AND paid_unix>=? AND paid_unix<?`, start, end).Scan(&day.Count, &day.Toman)
		out = append(out, day)
	}
	return out
}

// DarkPayPowerAlert tells, once each, that the phone's battery is low
// (20% or less, not charging) or that it came off the charger. "" = nothing
// new.
func (s *Store) DarkPayPowerAlert(ctx context.Context) (string, int) {
	if !s.DarkPayConfig(ctx).On {
		return "", 0
	}
	d, ok := s.DarkPayPhone(ctx)
	if !ok || !d.Online || d.Battery <= 0 {
		return "", 0
	}
	var st struct {
		Low      bool `json:"low"`
		Charging bool `json:"charging"`
		Known    bool `json:"known"`
	}
	_ = json.Unmarshal([]byte(s.Setting(ctx, "darkpay_power")), &st)
	alert := ""
	switch {
	case st.Known && st.Charging && !d.Charging:
		alert = "unplugged"
	case !d.Charging && d.Battery <= 20 && !st.Low:
		alert = "low"
	}
	if alert == "low" || (!d.Charging && d.Battery <= 20) {
		st.Low = true
	}
	if d.Charging || d.Battery >= 30 {
		st.Low = false
	}
	st.Charging, st.Known = d.Charging, true
	raw, _ := json.Marshal(st)
	_ = s.SetSetting(ctx, "darkpay_power", string(raw))
	return alert, d.Battery
}

// DarkPaySummaryDue tells, once a day after 23:30 Tehran time, that the
// day's DarkPay summary is due (DarkPay on and something happened).
func (s *Store) DarkPaySummaryDue(ctx context.Context) (DarkPayToday, bool) {
	if !s.DarkPayConfig(ctx).On {
		return DarkPayToday{}, false
	}
	l := s.now().In(tehranLoc)
	if l.Hour()*60+l.Minute() < 23*60+30 {
		return DarkPayToday{}, false
	}
	day := l.Format("2006-01-02")
	if s.Setting(ctx, "darkpay_summary") == day {
		return DarkPayToday{}, false
	}
	_ = s.SetSetting(ctx, "darkpay_summary", day)
	t := s.DarkPayTodayStats(ctx)
	return t, t.Count > 0 || t.Stray > 0 || t.Waiting > 0
}
