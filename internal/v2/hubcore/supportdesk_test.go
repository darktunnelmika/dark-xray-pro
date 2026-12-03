package hubcore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// TestSupportDesk: the list with counts and search, a ticket with the
// customer's card and "seen by", a picture to the customer through the
// outbox, reopening, and another seller seeing nothing.
func TestSupportDesk(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	const aliTok = "222333:ali-bot-token-ali-bot-token-abcdef"
	if err := s.CreateRep(ctx, "owner", RepCreate{ID: "ali", Name: "Ali", Password: "ali-password-1", CreditGB: 100, TgOwners: []int64{600}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRep(ctx, "owner", RepCreate{ID: "bob", Name: "Bob", Password: "bob-password-1", CreditGB: 100, TgOwners: []int64{650}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepBot(ctx, "ali", RepBot{Token: aliTok, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	const bobTok = "444555:bob-bot-token-bob-bot-token-abcdef"
	if err := s.PutRepBot(ctx, "bob", RepBot{Token: bobTok, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	h := SubHandler(s)
	call := func(tok, chat, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "https://hub.example"+path, bytes.NewReader(b))
		req.Header.Set("X-Init-Data", signInitData(tok, `{"id":`+chat+`,"first_name":"Ali"}`, *now))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	// Two customers write to Ali's bot.
	t1, _, err := s.CustomerTicket(ctx, "ali", 9001, "Sara", "سرعت خیلی کنده")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CustomerTicket(ctx, "ali", 9002, "Reza", "رسید فرستادم"); err != nil {
		t.Fatal(err)
	}
	code, r := call(aliTok, "600", "GET", "/app/api/m/desk?s=active", nil)
	if code != 200 || len(r["tickets"].([]any)) != 2 || r["counts"].(map[string]any)["open"].(float64) != 2 {
		t.Fatalf("desk list: %d %v", code, r)
	}
	if _, r = call(aliTok, "600", "GET", "/app/api/m/desk?s=&q=رسید", nil); len(r["tickets"].([]any)) != 1 {
		t.Fatalf("search: %v", r)
	}
	// Opening marks it seen; peeking does not change who saw it.
	code, r = call(aliTok, "600", "GET", "/app/api/m/desk/ticket?id="+deskID(t1), nil)
	if code != 200 || r["customer"].(map[string]any)["chat"].(float64) != 9001 || r["seen"].(map[string]any)["me"] != true {
		t.Fatalf("ticket: %d %v", code, r)
	}
	_, r = call(aliTok, "600", "GET", "/app/api/m/desk?s=open", nil)
	seen := 0
	for _, x := range r["tickets"].([]any) {
		if row := x.(map[string]any); row["seen_by"] != "" && row["id"].(float64) == float64(t1) {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("seen by: %v", r)
	}
	// Another seller cannot open it.
	if code, _ = call(bobTok, "650", "GET", "/app/api/m/desk/ticket?id="+deskID(t1), nil); code != 404 {
		t.Fatalf("bob opened ali's ticket: %d", code)
	}
	// A picture goes out through Ali's bot outbox.
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000IHDR"))
	if code, r = call(aliTok, "600", "POST", "/app/api/m/desk/photo", map[string]any{"id": t1, "image": png, "caption": "ببینید"}); code != 200 {
		t.Fatalf("photo: %d %v", code, r)
	}
	if code, _ = call(aliTok, "600", "POST", "/app/api/m/desk/photo", map[string]any{"id": t1, "image": "data:image/png;base64,bm90IGFuIGltYWdl"}); code == 200 {
		t.Fatal("not a picture was taken")
	}
	out := s.TicketOutbox(ctx, "ali")
	if len(out) != 1 || len(out[0].Photo) == 0 || out[0].Text != "ببینید" || out[0].Chat != 9001 {
		t.Fatalf("outbox: %+v", out)
	}
	s.TicketSent(ctx, out[0])
	if len(s.TicketOutbox(ctx, "ali")) != 0 {
		t.Fatal("sent twice")
	}
	// Close, then reopen to write again.
	if code, _ = call(aliTok, "600", "POST", "/app/api/m/ticket", map[string]any{"id": t1, "close": true}); code != 200 {
		t.Fatal("close")
	}
	if code, _ = call(aliTok, "600", "POST", "/app/api/m/desk/reopen", map[string]any{"id": t1}); code != 200 {
		t.Fatal("reopen")
	}
	if c := s.DeskCounts(ctx, "ali"); c.Answered != 1 || c.Open != 1 || c.Closed != 0 {
		t.Fatalf("counts: %+v", c)
	}
}

func deskID(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
