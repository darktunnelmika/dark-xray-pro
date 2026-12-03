package hubcore

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The support desk of the Mini App: the ticket list with counts and search,
// one ticket as a chat with a card about the customer, "seen by" so two
// admins do not answer the same customer, and pictures sent to the customer.

func (s *Store) ensureDeskSchema() error {
	for _, c := range [][3]string{{"tg_tickets", "seen_unix", "INTEGER NOT NULL DEFAULT 0"}, {"tg_tickets", "seen_by", "TEXT NOT NULL DEFAULT ''"}} {
		if err := s.addColumn(c[0], c[1], c[2]); err != nil {
			return err
		}
	}
	return nil
}

// DeskCounts are a seller's tickets by status.
type DeskCounts struct {
	Open     int `json:"open"`
	Answered int `json:"answered"`
	Closed   int `json:"closed"`
}

func (s *Store) DeskCounts(ctx context.Context, seller string) DeskCounts {
	var c DeskCounts
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='open'),0),COALESCE(SUM(status='answered'),0),COALESCE(SUM(status='closed'),0) FROM tg_tickets WHERE seller=?`, seller).
		Scan(&c.Open, &c.Answered, &c.Closed)
	return c
}

// DeskRow is a ticket in the list.
type DeskRow struct {
	Ticket
	Username  string `json:"username"`
	LastStaff bool   `json:"last_staff"`
	LastPhoto bool   `json:"last_photo"`
	SeenBy    string `json:"seen_by"`
}

// DeskTickets lists a seller's tickets: status open | answered | closed |
// active (open and answered) | "" (all); q matches the name, username, chat
// id, ticket number or any message.
func (s *Store) DeskTickets(ctx context.Context, seller, status, q string, limit int) ([]DeskRow, error) {
	if limit <= 0 || limit > 300 {
		limit = 150
	}
	q = strings.TrimSpace(q)
	like := "%" + strings.ToLower(q) + "%"
	rows, err := s.ro.QueryContext(ctx, `SELECT t.id,t.seller,t.chat_id,t.name,t.status,t.unix,t.updated_unix,t.seen_by,
COALESCE(m.text,t.text),COALESCE(m.staff,0),COALESCE(m.photo<>'',0),
(SELECT COUNT(*) FROM tg_ticket_msgs x WHERE x.ticket_id=t.id),COALESCE(u.username,'')
FROM tg_tickets t
LEFT JOIN tg_ticket_msgs m ON m.id=(SELECT MAX(id) FROM tg_ticket_msgs y WHERE y.ticket_id=t.id)
LEFT JOIN tg_users u ON u.chat_id=t.chat_id
WHERE t.seller=? AND (?='' OR t.status=? OR (?='active' AND t.status<>'closed'))
AND (?='' OR lower(t.name) LIKE ? OR lower(COALESCE(u.username,'')) LIKE ? OR CAST(t.chat_id AS TEXT)=? OR CAST(t.id AS TEXT)=?
  OR EXISTS (SELECT 1 FROM tg_ticket_msgs z WHERE z.ticket_id=t.id AND lower(z.text) LIKE ?))
ORDER BY CASE t.status WHEN 'open' THEN 0 WHEN 'answered' THEN 1 ELSE 2 END, t.updated_unix DESC, t.id DESC LIMIT ?`,
		seller, status, status, status, q, like, like, strings.TrimPrefix(q, "#"), strings.TrimPrefix(q, "#"), like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeskRow{}
	for rows.Next() {
		var d DeskRow
		if err := rows.Scan(&d.ID, &d.Seller, &d.Chat, &d.Name, &d.Status, &d.Created, &d.Updated, &d.SeenBy, &d.Last, &d.LastStaff, &d.LastPhoto, &d.Count, &d.Username); err != nil {
			return nil, err
		}
		if r := []rune(d.Last); len(r) > 120 {
			d.Last = string(r[:120]) + "…"
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeskCustomer is what the desk shows about the person behind a ticket.
type DeskCustomer struct {
	Chat     int64        `json:"chat"`
	Name     string       `json:"name"`
	Username string       `json:"username"`
	Since    int64        `json:"since"`
	Orders   int          `json:"orders"`
	Spent    int64        `json:"spent"`
	Wallet   int64        `json:"wallet"`
	Tickets  int          `json:"tickets"`
	Reseller string       `json:"reseller"` // the panel this chat runs, if any
	Blocked  bool         `json:"blocked"`
	Services []MiniClient `json:"services"`
}

func (s *Store) deskCustomer(ctx context.Context, seller string, chat int64, name string) DeskCustomer {
	c := DeskCustomer{Chat: chat, Name: name, Services: []MiniClient{}}
	var tgName string
	_ = s.ro.QueryRowContext(ctx, `SELECT name,username,first_unix FROM tg_users WHERE chat_id=?`, chat).Scan(&tgName, &c.Username, &c.Since)
	if c.Name == "" {
		c.Name = tgName
	}
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(amount),0) FROM orders WHERE buyer=? AND seller=? AND status='fulfilled'`, TgBuyer(chat), seller).Scan(&c.Orders, &c.Spent)
	_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM tg_tickets WHERE chat_id=? AND seller=?`, chat, seller).Scan(&c.Tickets)
	_ = s.ro.QueryRowContext(ctx, `SELECT blocked FROM tg_bot_users WHERE seller=? AND chat_id=?`, seller, chat).Scan(&c.Blocked)
	c.Wallet = s.TomanBalance(ctx, seller, chat)
	if rep, _ := s.TgRepRole(ctx, chat); rep != "" {
		c.Reseller = rep
	}
	emails, _ := s.TgClientsOf(ctx, chat, seller)
	if len(emails) > 0 {
		if len(emails) > 20 {
			emails = emails[:20]
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(emails)), ",")
		args := make([]any, len(emails))
		for i, e := range emails {
			args[i] = e
		}
		if views, err := s.clientViews(ctx, "c.email IN ("+marks+")", args...); err == nil {
			now := s.now().Unix()
			for _, v := range views {
				c.Services = append(c.Services, miniClientOf(v, now))
			}
		}
	}
	return c
}

// staffAuthor turns the "tg:<chat>" a bot records into the person's name.
func (s *Store) staffAuthor(ctx context.Context, a string) string {
	if strings.HasPrefix(a, "tg:") {
		if id, err := strconv.ParseInt(strings.TrimPrefix(a, "tg:"), 10, 64); err == nil {
			if n := strings.TrimSpace(s.TgName(ctx, id)); n != "" {
				return n
			}
		}
		return "پشتیبانی"
	}
	return a
}

// TicketSeen records that staff opened a ticket waiting for them.
func (s *Store) TicketSeen(ctx context.Context, id int64, by string) {
	_, _ = s.db.ExecContext(ctx, `UPDATE tg_tickets SET seen_unix=?, seen_by=? WHERE id=? AND status='open'`, s.now().Unix(), by, id)
}

// TicketReplyPhoto records a picture (a data: URL) a staff member sends;
// the seller's bot uploads it on its next tick.
func (s *Store) TicketReplyPhoto(ctx context.Context, by Principal, id int64, author, dataURL, caption string) error {
	if _, err := decodeDataImage(dataURL); err != nil {
		return err
	}
	if utf8.RuneCountInString(caption) > 1000 {
		return ErrInvalid
	}
	if _, err := s.TicketByID(ctx, by, id); err != nil {
		return err
	}
	text := strings.TrimSpace(caption)
	if text == "" {
		text = "📷 عکس"
	}
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO tg_ticket_msgs(ticket_id,staff,author,text,unix,delivered,photo) VALUES(?,1,?,?,?,0,?)`, id, author, text, now, dataURL); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tg_tickets SET status='answered', answered=1, updated_unix=? WHERE id=?`, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

// decodeDataImage reads a JPEG, PNG or WebP data: URL of at most 1MB.
func decodeDataImage(u string) ([]byte, error) {
	i := strings.Index(u, ";base64,")
	if !strings.HasPrefix(u, "data:image/") || i < 0 {
		return nil, ErrInvalid
	}
	b, err := base64.StdEncoding.DecodeString(u[i+8:])
	if err != nil || len(b) == 0 || len(b) > 1<<20 {
		return nil, ErrInvalid
	}
	switch http.DetectContentType(b) {
	case "image/jpeg", "image/png", "image/webp":
		return b, nil
	}
	return nil, ErrInvalid
}

func registerDesk(mux *http.ServeMux, s *Store,
	mgr func(http.ResponseWriter, *http.Request) (miniMgr, bool), deny func(http.ResponseWriter, miniMgr, string) bool,
	read func(http.ResponseWriter, *http.Request, any) bool) {
	mux.HandleFunc("GET /app/api/m/desk", func(w http.ResponseWriter, r *http.Request) {
		m, okm := mgr(w, r)
		if !okm || deny(w, m, "tickets") {
			return
		}
		st := r.URL.Query().Get("s")
		switch st {
		case "open", "answered", "closed", "active", "":
		default:
			st = "active"
		}
		list, err := s.DeskTickets(r.Context(), m.Seller, st, r.URL.Query().Get("q"), 150)
		if err != nil {
			miniErr(w, err)
			return
		}
		reply(w, map[string]any{"tickets": list, "counts": s.DeskCounts(r.Context(), m.Seller)}, nil)
	})
	// One ticket as a chat, with the customer's card.
	mux.HandleFunc("GET /app/api/m/desk/ticket", func(w http.ResponseWriter, r *http.Request) {
		m, okm := mgr(w, r)
		if !okm || deny(w, m, "tickets") {
			return
		}
		ctx := r.Context()
		id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		t, err := s.TicketByID(ctx, m.P, id)
		if err == nil && t.Seller != m.Seller {
			err = ErrNotFound
		}
		if err != nil {
			miniErr(w, err)
			return
		}
		for i := range t.Msgs {
			if t.Msgs[i].Staff {
				t.Msgs[i].Author = s.staffAuthor(ctx, t.Msgs[i].Author)
			}
		}
		var seenUnix int64
		var seenBy string
		_ = s.ro.QueryRowContext(ctx, `SELECT seen_unix,seen_by FROM tg_tickets WHERE id=?`, id).Scan(&seenUnix, &seenBy)
		me := firstNonEmpty(s.TgName(ctx, m.Chat), m.P.User)
		if r.URL.Query().Get("peek") == "" && t.Status == "open" {
			s.TicketSeen(ctx, id, me)
			seenUnix, seenBy = s.now().Unix(), me
		}
		reply(w, map[string]any{"ticket": t, "customer": s.deskCustomer(ctx, m.Seller, t.Chat, t.Name),
			"seen": map[string]any{"unix": seenUnix, "by": seenBy, "me": seenBy == me}}, nil)
	})
	mux.HandleFunc("POST /app/api/m/desk/photo", func(w http.ResponseWriter, r *http.Request) {
		m, okm := mgr(w, r)
		if !okm || deny(w, m, "tickets") {
			return
		}
		var in struct {
			ID      int64  `json:"id"`
			Image   string `json:"image"`
			Caption string `json:"caption"`
		}
		if !read(w, r, &in) {
			return
		}
		ctx := r.Context()
		t, err := s.TicketByID(ctx, m.P, in.ID)
		if err == nil && t.Seller != m.Seller {
			err = ErrNotFound
		}
		if err == nil {
			err = s.TicketReplyPhoto(ctx, m.P, in.ID, firstNonEmpty(s.TgName(ctx, m.Chat), m.P.User), in.Image, in.Caption)
		}
		if err != nil {
			miniErr(w, err)
			return
		}
		reply(w, map[string]bool{"ok": true}, nil)
	})
	// Reopen a closed ticket (to write to the customer again).
	mux.HandleFunc("POST /app/api/m/desk/reopen", func(w http.ResponseWriter, r *http.Request) {
		m, okm := mgr(w, r)
		if !okm || deny(w, m, "tickets") {
			return
		}
		var in struct {
			ID int64 `json:"id"`
		}
		if !read(w, r, &in) {
			return
		}
		t, err := s.TicketByID(r.Context(), m.P, in.ID)
		if err == nil && t.Seller != m.Seller {
			err = ErrNotFound
		}
		if err == nil {
			_, err = s.db.ExecContext(r.Context(), `UPDATE tg_tickets SET status='answered', close_notice=0, updated_unix=? WHERE id=?`, s.now().Unix(), in.ID)
		}
		if err != nil {
			miniErr(w, err)
			return
		}
		reply(w, map[string]bool{"ok": true}, nil)
	})
}
