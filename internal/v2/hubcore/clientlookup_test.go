package hubcore

import (
	"context"
	"errors"
	"testing"
)

// One client is read on its own (the same view the full list gives), a
// connected shop's client stays out of the panel's lookups, and the bots'
// notices read only the clients a chat is linked to.
func TestClientByEmailAndLinkedClients(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s) // alice, bob
	for _, c := range []Client{
		{Email: "carol", Enabled: true, VolumeBytes: 10 << 30, Inbounds: []string{"de-vless"}},
		{Email: "dave", Enabled: true, VolumeBytes: 5 << 30, Inbounds: []string{"de-vless"}},
	} {
		if err := s.PutClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE clients SET rep_id='milo' WHERE email='carol'`); err != nil {
		t.Fatal(err)
	}
	all, err := s.Clients(ctx)
	if err != nil || len(all) < 4 {
		t.Fatalf("clients: %d %v", len(all), err)
	}
	for _, want := range all {
		got, err := s.ClientByEmail(ctx, want.Email)
		if err != nil {
			t.Fatalf("%s: %v", want.Email, err)
		}
		if got.Email != want.Email || got.UUID != want.UUID || got.VolumeBytes != want.VolumeBytes || got.RepID != want.RepID ||
			got.EffectiveUntil != want.EffectiveUntil || len(got.Inbounds) != len(want.Inbounds) || len(got.Inbounds) == 0 {
			t.Fatalf("%s: one read differs from the list: %+v / %+v", want.Email, got, want)
		}
	}
	if _, err := s.ClientByEmail(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// A shop's client (rep_id "~…") is not the panel's.
	if _, err := s.db.Exec(`UPDATE clients SET rep_id='~tish' WHERE email='dave'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClientByEmail(ctx, "dave"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a shop's client: %v", err)
	}

	// Linked: nobody yet; then alice and carol by a link, the shop's client never.
	if l, err := s.ClientsLinked(ctx, ""); err != nil || len(l) != 0 {
		t.Fatalf("no links: %d %v", len(l), err)
	}
	for chat, email := range map[int64]string{501: "alice", 502: "carol"} {
		if err := s.TgLink(ctx, chat, email); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO tg_links(chat_id,email) VALUES(503,'dave')`); err != nil {
		t.Fatal(err)
	}
	names := func(list []ClientView) map[string]bool {
		m := map[string]bool{}
		for _, c := range list {
			m[c.Email] = true
		}
		return m
	}
	l, err := s.ClientsLinked(ctx, "")
	if got := names(l); err != nil || len(got) != 2 || !got["alice"] || !got["carol"] {
		t.Fatalf("linked: %v %v", got, err)
	}
	for _, c := range l {
		if len(c.Inbounds) == 0 {
			t.Fatalf("%s: inbounds missing", c.Email)
		}
	}
	l, err = s.ClientsLinked(ctx, "milo")
	if got := names(l); err != nil || len(got) != 1 || !got["carol"] {
		t.Fatalf("one seller's: %v %v", got, err)
	}
	// Every linked client is the one the full list holds.
	links, _ := s.TgLinkedChats(ctx)
	full, _ := s.Clients(ctx)
	n := 0
	for _, c := range full {
		if len(links[c.Email]) > 0 {
			n++
		}
	}
	if l, _ := s.ClientsLinked(ctx, ""); len(l) != n {
		t.Fatalf("the narrow read (%d) and the list filtered by links (%d) differ", len(l), n)
	}
}
