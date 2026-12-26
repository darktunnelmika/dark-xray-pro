package hubcore

import (
	"context"
	"testing"
	"time"
)

// A read that asks a second question while its rows are still open needs
// two connections of the read pool; enough of them at once stop every read
// in the hub (26 Dec 2026). With the pool cut to one connection such a read
// cannot finish at all, so these must: the bots' client list, the running
// reseller bots, the tickets waiting for an answer, the DarkPay invoices.
func TestReadsNeedOneConnection(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s) // alice, bob
	for chat, email := range map[int64]string{501: "alice", 502: "bob"} {
		if err := s.TgLink(ctx, chat, email); err != nil {
			t.Fatal(err)
		}
	}
	now := s.now().Unix()
	for _, q := range []string{
		`INSERT INTO tg_links(chat_id,email) VALUES(501,'gone')`, // a client that was deleted
		`INSERT INTO settings(key,value) VALUES('rep_bot:ali','{"token":"1:a","enabled":true}')`,
		`INSERT INTO settings(key,value) VALUES('rep_bot:sara','{"token":"2:b","enabled":true}')`,
		`INSERT INTO settings(key,value) VALUES('rep_bot:off','{"token":"3:c","enabled":false}')`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		res, err := s.db.Exec(`INSERT INTO tg_tickets(chat_id,text,unix,answered,seller,status,updated_unix,name) VALUES(?,?,?,0,'','open',?,'U')`, 600+i, "first", now-7200, now-7200)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := s.db.Exec(`INSERT INTO tg_ticket_msgs(ticket_id,staff,text,unix) VALUES(?,0,'newest',?)`, id, now-7200); err != nil {
			t.Fatal(err)
		}
	}

	s.ro.SetMaxOpenConns(1)
	defer s.ro.SetMaxOpenConns(4)
	run := func(name string, f func(ctx context.Context) int, want int) {
		t.Helper()
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		done := make(chan int, 1)
		go func() { done <- f(c) }()
		select {
		case got := <-done:
			if got != want {
				t.Fatalf("%s: %d, want %d", name, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s needs a second connection while it holds one", name)
		}
	}
	run("TgClients", func(c context.Context) int {
		l, err := s.TgClients(c, 501)
		if err != nil || len(l) != 1 || l[0] != "alice" {
			return -1
		}
		return len(l)
	}, 1)
	run("RepBotsAll", func(c context.Context) int { return len(s.RepBotsAll(c)) }, 2)
	run("TicketsWaiting", func(c context.Context) int {
		l := s.TicketsWaiting(c, "*", 3600, 1)
		for _, w := range l {
			if w.Text != "newest" {
				return -1
			}
		}
		return len(l)
	}, 3)
	run("DarkPayRecent", func(c context.Context) int {
		l, err := s.DarkPayRecent(c, 10)
		if err != nil {
			return -1
		}
		return len(l)
	}, 0)
}
