package hubcore

import "time"

// The panel keeps and shows its days on Tehran's clock (UTC+3:30; Iran has
// no daylight saving since 2022): a day's usage is what was used from 00:00
// to 24:00 in Tehran, and "today" starts at Tehran's midnight.
var panelTZ = time.FixedZone("Asia/Tehran", tehranOffset)

// panelTime is t on the panel's clock (for date arithmetic by its days).
func panelTime(t time.Time) time.Time { return t.In(panelTZ) }

// panelDay is the panel's date of t ("2006-01-02").
func panelDay(t time.Time) string { return t.In(panelTZ).Format("2006-01-02") }

// panelDayUnix is the panel's date of a moment.
func panelDayUnix(u int64) string { return panelDay(time.Unix(u, 0)) }

// panelDayStart turns a panel date into the ISO time its day starts at.
const panelDayStart = "T00:00:00+03:30"
