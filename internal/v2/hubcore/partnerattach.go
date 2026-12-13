package hubcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Attaching a reseller panel made elsewhere (by hand in the panel, or sold
// in the bot) to a partner key, so the key's program runs it like the
// panels it made: credit, renewals, on/off, its rules under a ceiling. Only
// the owner attaches and detaches; a key has no way to take a panel.
//
//	GET    /api/v2/admin/partner-keys/{id}/reps        the key's panels, made or attached
//	POST   /api/v2/admin/partner-keys/{id}/reps        attach {rep_id, external_ref, note}
//	DELETE /api/v2/admin/partner-keys/{id}/reps/{rep}  detach
//
// An attached panel:
//   - the credit it has is not counted in the key's limit, only what the key
//     adds later (given starts at 0);
//   - its rules as they are now are its ceiling: the key may tighten them,
//     never loosen them past what the owner set;
//   - the key cannot delete it, and takes back only credit it added itself.
//
// Detaching takes the panel off the key and nothing else: the panel and its
// credit stay, and what the key gave it stays counted in the key's limit.
// Sub-sellers and panels a reseller sold are refused: their credit comes
// from that reseller.

// attachError is a refusal with the HTTP status it answers with.
type attachError struct {
	status int
	msg    string
}

func (e attachError) Error() string { return e.msg }

func attachRefusal(status int, msg string) error { return attachError{status, msg} }

var errNoPartnerKey = attachRefusal(http.StatusNotFound, "partner key not found")

// AttachPartnerRep gives a key a panel it did not make.
func (s *Store) AttachPartnerRep(ctx context.Context, keyID, repID, ref, note string) (PartnerPanel, error) {
	repID, ref, note = strings.TrimSpace(repID), strings.TrimSpace(ref), strings.TrimSpace(note)
	if len(ref) > 128 || len(note) > 500 {
		return PartnerPanel{}, attachRefusal(http.StatusUnprocessableEntity, "external_ref: up to 128 characters, note: up to 500")
	}
	if _, err := s.partnerKey(ctx, keyID); err != nil {
		return PartnerPanel{}, errNoPartnerKey
	}
	pol, err := s.RepPolicyOf(ctx, repID)
	if repID == "" || errors.Is(err, ErrNotFound) {
		return PartnerPanel{}, attachRefusal(http.StatusNotFound, "reseller not found")
	}
	if err != nil {
		return PartnerPanel{}, err
	}
	if s.IsSubSeller(ctx, repID) {
		return PartnerPanel{}, attachRefusal(http.StatusUnprocessableEntity, "a sub-seller runs on its parent's credit; detach it from its parent first")
	}
	if seller := s.SellerOfPanel(ctx, repID); seller != "" {
		return PartnerPanel{}, attachRefusal(http.StatusUnprocessableEntity, "reseller "+seller+" sold this panel and tops it up; take it off its seller first")
	}
	var other, otherName string
	var attached bool
	if s.db.QueryRowContext(ctx, `SELECT p.key_id, COALESCE(k.name,''), p.attached FROM partner_reps p LEFT JOIN partner_keys k ON k.id=p.key_id WHERE p.rep_id=?`, repID).
		Scan(&other, &otherName, &attached) == nil {
		switch {
		case other == keyID && attached:
			return PartnerPanel{}, attachRefusal(http.StatusConflict, "the panel is already attached to this key")
		case other == keyID:
			return PartnerPanel{}, attachRefusal(http.StatusConflict, "this key made the panel; it is already the key's")
		default:
			return PartnerPanel{}, attachRefusal(http.StatusConflict, fmt.Sprintf("the panel belongs to partner key %q; detach it there first", otherName))
		}
	}
	now := s.now().Unix()
	if ref != "" { // left by a create that never finished (as in POST /api/v2/partner/reps)
		_, _ = s.db.ExecContext(ctx, `DELETE FROM partner_reps WHERE key_id=? AND external_ref=? AND created_unix<? AND rep_id NOT IN (SELECT id FROM reps)`, keyID, ref, now-300)
	}
	ceiling, _ := json.Marshal(pol)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO partner_reps(rep_id,key_id,created_unix,external_ref,note,package,ceiling,given_bytes,given_units,attached) VALUES(?,?,?,?,?,'',?,0,0,1)`,
		repID, keyID, now, ref, note, string(ceiling)); err != nil {
		if refTaken(err) {
			var x string
			_ = s.db.QueryRowContext(ctx, `SELECT rep_id FROM partner_reps WHERE key_id=? AND external_ref=?`, keyID, ref).Scan(&x)
			return PartnerPanel{}, attachRefusal(http.StatusConflict, "panel "+x+" of this key already has this external_ref")
		}
		if strings.Contains(err.Error(), "UNIQUE") {
			return PartnerPanel{}, attachRefusal(http.StatusConflict, "the panel already belongs to a partner key")
		}
		return PartnerPanel{}, err
	}
	p, err := s.partnerPanel(ctx, keyID, repID)
	if err != nil {
		return p, err
	}
	s.emitAPIEvent(ctx, partnerTarget(keyID), "panel.attached", panelEvent(p, nil))
	return p, nil
}

// DetachPartnerRep takes a panel off a key, attached or made by it; the
// panel and its credit stay.
func (s *Store) DetachPartnerRep(ctx context.Context, keyID, repID string) (PartnerPanel, error) {
	if _, err := s.partnerKey(ctx, keyID); err != nil {
		return PartnerPanel{}, errNoPartnerKey
	}
	p, err := s.partnerPanel(ctx, keyID, strings.TrimSpace(repID))
	if errors.Is(err, ErrNotFound) {
		return p, attachRefusal(http.StatusNotFound, "the panel is not this key's")
	}
	if err != nil {
		return p, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM partner_reps WHERE rep_id=? AND key_id=?`, p.ID, keyID); err != nil {
		return p, err
	}
	s.emitAPIEvent(ctx, partnerTarget(keyID), "panel.detached", panelEvent(p, map[string]any{"attached": p.Attached}))
	return p, nil
}

// PartnerKeyOf is the key a panel belongs to (made or attached), "" none.
func (s *Store) PartnerKeyOf(ctx context.Context, repID string) (keyID, name string, attached bool) {
	_ = s.ro.QueryRowContext(ctx, `SELECT p.key_id, COALESCE(k.name,''), p.attached FROM partner_reps p LEFT JOIN partner_keys k ON k.id=p.key_id WHERE p.rep_id=?`, repID).
		Scan(&keyID, &name, &attached)
	return
}

// partnerPanelEvent tells the key a panel belongs to about a change the
// owner made to it.
func (s *Store) partnerPanelEvent(ctx context.Context, repID, event string, extra map[string]any) {
	key, _, _ := s.PartnerKeyOf(ctx, repID)
	if key == "" {
		return
	}
	if p, err := s.partnerPanel(ctx, key, repID); err == nil {
		s.emitAPIEvent(ctx, partnerTarget(key), event, panelEvent(p, extra))
	}
}

func partnerAttachRoutes(s *Store, mux *docMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	answer := func(w http.ResponseWriter, v any, err error) {
		var ae attachError
		if errors.As(err, &ae) {
			http.Error(w, ae.msg, ae.status)
			return
		}
		reply(w, v, err)
	}
	mux.HandleFunc("GET /api/v2/admin/partner-keys/{id}/reps", guard(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if _, err := s.partnerKey(ctx, r.PathValue("id")); err != nil {
			answer(w, nil, errNoPartnerKey)
			return
		}
		list, _, err := s.partnerPanels(ctx, r.PathValue("id"), panelQuery{})
		answer(w, list, err)
	}))
	mux.HandleFunc("POST /api/v2/admin/partner-keys/{id}/reps", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			RepID       string `json:"rep_id"`
			ExternalRef string `json:"external_ref"`
			Note        string `json:"note"`
		}
		if !decode(w, r, &in) {
			return
		}
		p, err := s.AttachPartnerRep(r.Context(), r.PathValue("id"), in.RepID, in.ExternalRef, in.Note)
		if err == nil {
			p.PanelURL = s.panelAddress(r)
		}
		answer(w, p, err)
	}))
	mux.HandleFunc("DELETE /api/v2/admin/partner-keys/{id}/reps/{rep}", guard(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.DetachPartnerRep(r.Context(), r.PathValue("id"), r.PathValue("rep"))
		answer(w, map[string]any{"ok": err == nil, "id": p.ID}, err)
	}))
}
