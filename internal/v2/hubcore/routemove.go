package hubcore

import (
	"context"
	"fmt"
	"net/http"
)

// MoveRoute moves one node, with its ports and addresses, from one inbound
// to another: e.g. Finland from a REALITY inbound to a TCP+TLS one. The
// node leaves the first inbound before it joins the second, so a port it
// keeps is free again; if joining fails it is put back where it was.
func (s *Store) MoveRoute(ctx context.Context, from, to, node string) error {
	if from == to {
		return fmt.Errorf("%w: pick another inbound", ErrInvalid)
	}
	src, err := s.Routes(ctx, from)
	if err != nil {
		return err
	}
	dst, err := s.Routes(ctx, to)
	if err != nil {
		return err
	}
	var moving *Route
	keep := []Route{}
	for i := range src {
		if src[i].NodeID == node {
			moving = &src[i]
		} else {
			keep = append(keep, src[i])
		}
	}
	if moving == nil {
		return ErrNotFound
	}
	if len(keep) == 0 {
		return fmt.Errorf("%w: it is the only node of %s; add another node there first", ErrPolicy, from)
	}
	for _, r := range dst {
		if r.NodeID == node {
			return fmt.Errorf("%w: %s is on %s already", ErrInvalid, node, to)
		}
	}
	if err := s.PutRoutes(ctx, from, keep); err != nil {
		return err
	}
	if err := s.PutRoutes(ctx, to, append(dst, *moving)); err != nil {
		if back := s.PutRoutes(ctx, from, src); back != nil {
			return fmt.Errorf("%v (and putting it back failed: %v)", err, back)
		}
		return err
	}
	return nil
}

func (s *Store) routeMoveRoutes(mux routeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /api/v2/admin/inbounds/{tag}/routes/{node}/move", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			To string `json:"to"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := s.MoveRoute(r.Context(), r.PathValue("tag"), in.To, r.PathValue("node"))
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
}
