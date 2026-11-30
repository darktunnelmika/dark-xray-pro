package hubcore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/nodeagent"
)

// Xray treats "Saeed" and "saeed" as one client and refuses the whole
// node config, which froze every change on every node.
func TestCaseClashNeverReachesXray(t *testing.T) {
	s, now := newStore(t)
	seed(t, s)
	ctx := context.Background()
	if err := s.PutClient(ctx, Client{Email: "Alice", Enabled: true, Inbounds: []string{"de-vless"}}); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "client already exists") {
		t.Fatalf("a name that differs only in case must be refused, got %v", err)
	}
	if err := s.CloneClient(ctx, "bob", "BOB"); err == nil {
		t.Fatal("a clone named like an existing client in other case must be refused")
	}
	// Pairs an older panel let in: the newer one stays out of the config.
	*now = now.Add(1e9)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO clients(email,uuid,secret,enabled,volume_bytes,expires_unix,duration_seconds,max_ips,sub_token,created_unix)
VALUES('ALICE','11111111-2222-4333-8444-555555555555','s',1,0,0,0,0,'tokALICE00000000',?)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO client_inbounds(email,tag) VALUES('ALICE','de-vless')`); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.RenderNode(ctx, "de-1")
	if err != nil {
		t.Fatal(err)
	}
	emails, _ := nodeagent.ConfigEmails(cfg)
	seen := map[string]bool{}
	for _, e := range emails {
		if seen[strings.ToLower(e)] {
			t.Fatalf("config holds %s twice: %v", e, emails)
		}
		seen[strings.ToLower(e)] = true
	}
	if !seen["alice"] || strings.Contains(string(cfg), `"ALICE"`) {
		t.Fatalf("the oldest alice must be kept, the newer ALICE left out: %v", emails)
	}
	cl, err := s.CaseClashes(ctx)
	if err != nil || len(cl) != 1 || strings.Join(cl[0], ",") != "alice,ALICE" {
		t.Fatalf("clashes %v %v", cl, err)
	}
	again, _ := s.RenderNode(ctx, "de-1")
	if string(again) != string(cfg) {
		t.Fatal("render must stay deterministic")
	}
}

func TestCleanBotToken(t *testing.T) {
	const tok = "1234567890:AAEaO6UzBAnAfEy0bJyEY_WnXOS3RTldYcU"
	for _, in := range []string{
		tok,
		"  " + tok + "\n",
		"‏" + tok + "‎",
		"۱۲۳۴۵۶۷۸۹۰:AAEaO6UzBAnAfEy0bJyEY_WnXOS3RTldYcU",
		"Done! Congratulations on your new bot.\nUse this token to access the HTTP API:\n" + tok + "\nKeep your token secure",
		"1234567890:AAEaO6UzBAnAfEy0bJy\nEY_WnXOS3RTldYcU",
	} {
		if got := CleanBotToken(in); got != tok {
			t.Errorf("%q → %q", in, got)
		}
	}
	if CleanBotToken("-") != "-" || botTokenRE.MatchString(CleanBotToken("hello")) {
		t.Fatal("non-tokens stay as they are")
	}
}

// A representative deletes a sub-seller it opened: its clients go, and its
// unused credit comes back. A panel it sold is the buyer's and stays.
func TestRepDeletesItsSubSeller(t *testing.T) {
	s, _ := newStore(t)
	seed(t, s)
	ctx := context.Background()
	if err := s.PutRep(ctx, Rep{ID: "boss", Name: "Boss", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.AdjustCredit(ctx, "owner", "boss", 100<<30, 0, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSeller(ctx, "boss", Rep{ID: "kid", Name: "Kid", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.TransferCredit(ctx, "boss", "boss", "kid", 40<<30, 0, "start"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE clients SET rep_id='kid' WHERE email='bob'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteSeller(ctx, "other", "kid"); err == nil {
		t.Fatal("only its own representative deletes a sub-seller")
	}
	before := s.RepCredit(ctx, "boss")
	n, err := s.DeleteSeller(ctx, "boss", "kid")
	if err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if got := s.RepCredit(ctx, "boss"); got != before+40<<30 {
		t.Fatalf("credit back: %d → %d", before, got)
	}
	var left int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients WHERE email='bob'`).Scan(&left)
	if left != 0 || s.IsSellerOf(ctx, "boss", "kid") {
		t.Fatal("the sub-seller and its clients are gone")
	}
	// A sold panel is refused.
	if err := s.PutSeller(ctx, "boss", Rep{ID: "buyer", Name: "Buyer", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO rep_orders(unix,chat_id,buyer_name,kind,rep_id,package,gb,price,status,seller,cost) VALUES(1,5,'b','new','buyer','tb1',1024,1,'approved','boss',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteSeller(ctx, "boss", "buyer"); err == nil || !strings.Contains(err.Error(), "belongs to its buyer") {
		t.Fatalf("a sold panel stays: %v", err)
	}
}
