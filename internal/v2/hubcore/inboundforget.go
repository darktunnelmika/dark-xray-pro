package hubcore

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// When an inbound goes (deleted, or with the only node it lived on), the
// lists that name it would keep it: a shop's, a reseller's, trial policies,
// templates, partner ceilings. New clients get those lists, and inserting the
// missing tag fails, so every sale or trial with it breaks. forgetGoneInbounds
// takes tags that no longer exist out of those lists. A list that would end
// up empty is left alone: empty means "every inbound" in most places, and a
// removal must never widen what someone may give.
var inboundListKeys = map[string]bool{"inbounds": true, "Inbounds": true, "restore_inbounds": true}

func (s *Store) forgetGoneInbounds(ctx context.Context) (int, error) {
	live := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT tag FROM inbounds`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			live[t] = true
		}
	}
	rows.Close()
	keep := func(list []string) ([]string, bool) {
		out := make([]string, 0, len(list))
		for _, t := range list {
			if live[t] {
				out = append(out, t)
			}
		}
		if len(out) == len(list) || len(out) == 0 {
			return list, false
		}
		return out, true
	}
	var walk func(v any) bool
	walk = func(v any) bool {
		changed := false
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if arr, ok := val.([]any); ok && inboundListKeys[k] {
					list := make([]string, 0, len(arr))
					for _, a := range arr {
						str, ok := a.(string)
						if !ok {
							list = nil
							break
						}
						list = append(list, str)
					}
					if list == nil {
						continue
					}
					if out, ch := keep(list); ch {
						x[k] = out
						changed = true
					}
					continue
				}
				if walk(val) {
					changed = true
				}
			}
		case []any:
			for _, a := range x {
				if walk(a) {
					changed = true
				}
			}
		}
		return changed
	}
	fixed := 0
	for _, c := range []struct{ table, col, kind string }{
		{"reps", "inbounds", "csv"}, {"products", "inbounds", "csv"}, {"tenants", "inbounds", "array"},
		{"settings", "value", "json"}, {"client_templates", "body", "json"}, {"partner_reps", "ceiling", "json"},
	} {
		q := `SELECT rowid, ` + c.col + ` FROM ` + c.table + ` WHERE ` + c.col + `<>''`
		if c.kind == "json" {
			q += ` AND ` + c.col + ` LIKE '%nbounds"%'`
		}
		rs, err := s.db.QueryContext(ctx, q)
		if err != nil {
			continue // a table this build has not made yet
		}
		type fix struct {
			id  int64
			val string
		}
		var fixes []fix
		for rs.Next() {
			var id int64
			var raw string
			if rs.Scan(&id, &raw) != nil {
				continue
			}
			switch c.kind {
			case "csv":
				var list []string
				for _, t := range strings.Split(raw, ",") {
					if t = strings.TrimSpace(t); t != "" {
						list = append(list, t)
					}
				}
				if out, ch := keep(list); ch {
					fixes = append(fixes, fix{id, strings.Join(out, ",")})
				}
			case "array":
				var list []string
				if json.Unmarshal([]byte(raw), &list) != nil {
					continue
				}
				if out, ch := keep(list); ch {
					b, _ := json.Marshal(out)
					fixes = append(fixes, fix{id, string(b)})
				}
			default:
				d := json.NewDecoder(bytes.NewReader([]byte(raw)))
				d.UseNumber()
				var v any
				if d.Decode(&v) != nil || !walk(v) {
					continue
				}
				b, err := json.Marshal(v)
				if err != nil {
					continue
				}
				fixes = append(fixes, fix{id, string(b)})
			}
		}
		rs.Close()
		for _, f := range fixes {
			if _, err := s.db.ExecContext(ctx, `UPDATE `+c.table+` SET `+c.col+`=? WHERE rowid=?`, f.val, f.id); err != nil {
				return fixed, err
			}
			fixed++
		}
	}
	return fixed, nil
}
