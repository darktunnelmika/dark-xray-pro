package hubcore

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"
)

// The owner's control room in the Mini App (liverate.go): the live page and
// the list of every user of the panel that is the owner's to manage. Only
// the panel's owner opens it, in the main bot's Mini App; a connected shop is
// there as figures, never as its users.

const roomUsersAge = 5 * time.Second
const roomUsersMax = 200

// RoomUser is a client in the control room's list.
type RoomUser struct {
	MiniClient
	Seller     string `json:"seller"`      // its reseller's id, "" = the owner's own
	SellerName string `json:"seller_name"` // that reseller's name
	BPS        int64  `json:"bps"`         // bytes a second right now
}

// roomClients is every client but the connected shops', shared for a few
// seconds: the list is searched as the owner types.
func (s *Store) roomClients(ctx context.Context) ([]ClientView, error) {
	v, err := s.cachedSlow(ctx, "room/users", roomUsersAge, func(ctx context.Context) (any, error) {
		return s.clientViews(ctx, "substr(c.rep_id,1,1)<>?", tenantMark)
	})
	if err != nil {
		return nil, err
	}
	return v.([]ClientView), nil
}

// RoomUsers lists the owner's and the resellers' clients: group "reps" or
// "own" (anything else: both), filter online | soon | ended | off, q a part
// of a name, a note or a reseller's id or name. The fastest come first. With
// the rows come the counts of each filter within the group and the search.
func (s *Store) RoomUsers(ctx context.Context, group, filter, q string) ([]RoomUser, map[string]int, error) {
	all, err := s.roomClients(ctx)
	if err != nil {
		return nil, nil, err
	}
	base, err := s.roomBase(ctx)
	if err != nil {
		return nil, nil, err
	}
	speed := s.roomSpeeds()
	now := s.now().Unix()
	q = strings.ToLower(strings.TrimSpace(q))
	counts := map[string]int{"all": 0, "online": 0, "soon": 0, "ended": 0, "off": 0}
	list := []RoomUser{}
	for _, c := range all {
		if (group == "reps" && c.RepID == "") || (group == "own" && c.RepID != "") {
			continue
		}
		name := base.repName[c.RepID]
		if q != "" && !strings.Contains(strings.ToLower(c.Email+" "+c.Note+" "+c.RepID+" "+name), q) {
			continue
		}
		mc := miniClientOf(c, now)
		counts["all"]++
		if mc.Online {
			counts["online"]++
		}
		if _, ok := counts[mc.Status]; ok && mc.Status != "online" {
			counts[mc.Status]++
		}
		switch filter {
		case "soon", "ended", "off":
			if mc.Status != filter {
				continue
			}
		case "online":
			if !mc.Online {
				continue
			}
		}
		list = append(list, RoomUser{MiniClient: mc, Seller: c.RepID, SellerName: name, BPS: speed[c.Email]})
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.BPS != b.BPS {
			return a.BPS > b.BPS
		}
		if a.Online != b.Online {
			return a.Online
		}
		return a.LastSeen > b.LastSeen
	})
	if len(list) > roomUsersMax {
		list = list[:roomUsersMax]
	}
	return list, counts, nil
}

func registerMiniRoom(mux *http.ServeMux, s *Store, mgr func(http.ResponseWriter, *http.Request) (miniMgr, bool)) {
	owner := func(w http.ResponseWriter, r *http.Request) bool {
		m, ok := mgr(w, r)
		if !ok {
			return false
		}
		if !m.Owner {
			http.Error(w, "این بخش فقط برای مالک پنل است.", http.StatusForbidden)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /app/api/m/room", func(w http.ResponseWriter, r *http.Request) {
		if !owner(w, r) {
			return
		}
		v, err := s.RoomLive(r.Context())
		reply(w, v, err)
	})
	mux.HandleFunc("GET /app/api/m/room/users", func(w http.ResponseWriter, r *http.Request) {
		if !owner(w, r) {
			return
		}
		qs := r.URL.Query()
		list, counts, err := s.RoomUsers(r.Context(), qs.Get("g"), qs.Get("f"), qs.Get("q"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, map[string]any{"users": list, "counts": counts}, nil)
	})
}
