package hubcore

import (
	"context"
	"strconv"
	"time"
)

// Insights feeds the live dashboard: traffic per day across all clients,
// today's heaviest users, and the latest enforcement events from nodes.
type Insights struct {
	Daily  []ClientDaily `json:"daily"`
	Top    []TopUser     `json:"top"`
	Events []Event       `json:"events"`
}

type TopUser struct {
	Email string `json:"email"`
	Bytes int64  `json:"bytes"`
}

type Event struct {
	Unix   int64  `json:"unix"`
	NodeID string `json:"node_id"`
	Email  string `json:"email"`
	Kind   string `json:"kind"`
}

func (s *Store) Insights(ctx context.Context, days int) (Insights, error) {
	var in Insights
	u, err := s.insightsUsage(ctx, days)
	if err != nil {
		return in, err
	}
	in.Daily, in.Top = u.Daily, u.Top
	in.Events, err = s.insightsEvents(ctx)
	return in, err
}

// insightsUsageAge is how long the dashboard keeps its days of traffic. They
// are read from every usage row (two passes over the whole table, seconds
// of CPU with a month of rows) and an open dashboard asks every minute; the
// days gone by do not change and today's bar can be five minutes behind.
const insightsUsageAge = 5 * time.Minute

// insightsShared is Insights for the dashboard: the days of traffic and
// today's heaviest users as last worked out (insightsUsageAge), the events
// as they are now.
func (s *Store) insightsShared(ctx context.Context, days int) (Insights, error) {
	var in Insights
	key := "insights-usage:" + strconv.Itoa(days) + ":" + panelDay(s.now())
	v, err := s.cachedSlow(ctx, key, insightsUsageAge, func(ctx context.Context) (any, error) { return s.insightsUsage(ctx, days) })
	if err != nil {
		return in, err
	}
	u := v.(insightsUsed)
	in.Daily, in.Top = u.Daily, u.Top
	in.Events, err = s.insightsEvents(ctx)
	return in, err
}

// insightsUsed is the part of Insights read from the usage rows.
type insightsUsed struct {
	Daily []ClientDaily
	Top   []TopUser
}

func (s *Store) insightsUsage(ctx context.Context, days int) (insightsUsed, error) {
	// Up to 180 days: the dashboard asks for twice its range (90 at most)
	// to set the period against the one before it.
	if days <= 0 || days > 180 {
		days = 14
	}
	var in insightsUsed
	today := panelTime(s.now())
	from := today.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	rows, err := s.ro.QueryContext(ctx, `SELECT day,SUM(up),SUM(down),COUNT(DISTINCT email) FROM usage_daily WHERE day>=? GROUP BY day`, from)
	if err != nil {
		return in, err
	}
	got := map[string]ClientDaily{}
	for rows.Next() {
		var d ClientDaily
		if err := rows.Scan(&d.Day, &d.Up, &d.Down, &d.Users); err != nil {
			rows.Close()
			return in, err
		}
		got[d.Day] = d
	}
	rows.Close()
	for i := days - 1; i >= 0; i-- {
		day := today.AddDate(0, 0, -i).Format("2006-01-02")
		d := got[day]
		d.Day = day
		in.Daily = append(in.Daily, d)
	}
	rows, err = s.ro.QueryContext(ctx, `SELECT email,SUM(up+down) b FROM usage_daily WHERE day=? AND email NOT IN (SELECT email FROM clients WHERE substr(rep_id,1,1)='~') GROUP BY email ORDER BY b DESC LIMIT 8`, today.Format("2006-01-02"))
	if err != nil {
		return in, err
	}
	defer rows.Close()
	in.Top = []TopUser{}
	for rows.Next() {
		var u TopUser
		if err := rows.Scan(&u.Email, &u.Bytes); err != nil {
			return in, err
		}
		in.Top = append(in.Top, u)
	}
	return in, rows.Err()
}

func (s *Store) insightsEvents(ctx context.Context) ([]Event, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT unix,node_id,email,kind FROM events WHERE tenant_id='' ORDER BY id DESC LIMIT 15`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Unix, &e.NodeID, &e.Email, &e.Kind); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
