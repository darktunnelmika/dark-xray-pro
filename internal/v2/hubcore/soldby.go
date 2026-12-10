package hubcore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// A panel's seller is the special reseller that tops it up: the one that
// sold it through its bot (it sits under that reseller), or one the owner
// named for a panel bought elsewhere (reps.sold_by). A panel with a named
// seller stays a free-standing reseller with all its own features — only its
// volume is bought from that seller's bot at the seller's wholesale price,
// never from the main bot.

func (s *Store) ensureSoldBySchema() error {
	return s.addColumn("reps", "sold_by", "TEXT NOT NULL DEFAULT ''")
}

// SellerOfPanel is the reseller that tops the panel up; "" = the main store.
func (s *Store) SellerOfPanel(ctx context.Context, panel string) string {
	var parent, soldBy string
	if s.ro.QueryRowContext(ctx, `SELECT parent_id, sold_by FROM reps WHERE id=?`, panel).Scan(&parent, &soldBy) != nil {
		return ""
	}
	if parent != "" {
		return parent
	}
	if soldBy != "" && !s.ResaleOf(ctx, soldBy).Allowed {
		return "" // its seller lost the panel sale: the main store again
	}
	return soldBy
}

// SetPanelSeller names (or with seller "" clears) the special reseller a
// panel is topped up from. Only free-standing panels: one under a reseller
// already has its seller.
func (s *Store) SetPanelSeller(ctx context.Context, panel, seller string) error {
	var parent string
	if s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, panel).Scan(&parent) != nil {
		return ErrNotFound
	}
	if parent != "" {
		return fmt.Errorf("%w: this panel is under %s already", ErrPolicy, parent)
	}
	if seller != "" {
		var sp string
		if seller == panel || s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, seller).Scan(&sp) != nil || sp != "" {
			return fmt.Errorf("%w: pick a reseller of your own", ErrInvalid)
		}
		if !s.ResaleOf(ctx, seller).Allowed {
			return fmt.Errorf("%w: %s may not sell panels", ErrPolicy, seller)
		}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE reps SET sold_by=? WHERE id=?`, seller, panel)
	return err
}

// PanelSellers maps each panel with a named seller to that seller.
func (s *Store) PanelSellers(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := s.ro.QueryContext(ctx, `SELECT id, sold_by FROM reps WHERE sold_by<>'' AND parent_id=''`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, by string
		if rows.Scan(&id, &by) == nil {
			out[id] = by
		}
	}
	return out
}

func (s *Store) soldByRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v2/admin/panel-sellers", guard(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var choices []map[string]string
		if all, err := s.Reps(ctx); err == nil {
			for _, rp := range all {
				if rp.ParentID == "" && s.ResaleOf(ctx, rp.ID).Allowed {
					choices = append(choices, map[string]string{"id": rp.ID, "name": rp.Name})
				}
			}
		}
		reply(w, map[string]any{"panels": s.PanelSellers(ctx), "sellers": choices}, nil)
	}))
	mux.HandleFunc("PUT /api/v2/admin/reps/{id}/seller", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Seller string `json:"seller"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := s.SetPanelSeller(r.Context(), r.PathValue("id"), strings.TrimSpace(in.Seller))
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
}

// freeSoldSubs makes the panels resellers sold in their bots while such a
// sale still made a sub-seller (before v2.105.0) free-standing panels with
// that reseller as their seller, once: a sub-seller with an approved new-
// panel order from its own reseller. Its clients, credit, plans, brand and
// logins stay; it can do whatever a panel from the main bot can and still
// buys its volume in its reseller's bot. Sub-sellers a reseller opened for
// its own team (no sale) stay under it.
func (s *Store) freeSoldSubs(ctx context.Context) error {
	const done = "mig_free_sold_subs"
	if s.Setting(ctx, done) != "" {
		return nil
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT r.id, r.parent_id FROM reps r WHERE r.parent_id<>'' AND EXISTS (
SELECT 1 FROM rep_orders o WHERE o.rep_id=r.id AND o.seller=r.parent_id AND o.kind='new' AND o.status='approved')`)
	if err != nil {
		return err
	}
	type pair struct{ id, seller string }
	var list []pair
	for rows.Next() {
		var p pair
		if rows.Scan(&p.id, &p.seller) == nil {
			list = append(list, p)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range list {
		// Its plans were already its own products (made for it by its
		// reseller); from now on it edits them itself.
		if _, err := tx.ExecContext(ctx, `UPDATE reps SET parent_id='', sold_by=?, manage_products=1 WHERE id=? AND parent_id=?`, p.seller, p.id, p.seller); err != nil {
			return err
		}
		// Its links keep the address its reseller's gave them.
		if b := s.RepBrand(ctx, p.id); b.BaseURL == "" {
			if base := s.RepBrand(ctx, p.seller).BaseURL; base != "" {
				b.BaseURL = base
				raw, _ := json.Marshal(b)
				if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "rep_brand:"+p.id, string(raw)); err != nil {
					return err
				}
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, done, strconv.Itoa(len(list))); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, p := range list {
		log.Printf("panel %s (sold by %s) is a free-standing panel now", p.id, p.seller)
	}
	return nil
}
