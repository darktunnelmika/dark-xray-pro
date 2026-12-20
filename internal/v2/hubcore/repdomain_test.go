package hubcore

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
)

// A reseller's own domain: pending until the edge reports it working, then
// its customers' links use it; broken or removed, they fall back by themselves.
func TestRepDomain(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	for _, id := range []string{"ali", "sara"} {
		if err := s.PutRep(ctx, Rep{ID: id, Name: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	def := "https://panel.example:2087"
	for _, bad := range []string{"not a domain", "1.2.3.4", "localhost", "-x.com"} {
		if _, err := s.SetRepDomain(ctx, "ali", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := s.SetRepDomain(ctx, "nobody", "a.shop.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown reseller: %v", err)
	}
	d, err := s.SetRepDomain(ctx, "ali", "https://Sub.AliShop.com:2087/")
	if err != nil || d.Domain != "sub.alishop.com" || d.State != "pending" || d.URL != "" {
		t.Fatalf("set: %+v %v", d, err)
	}
	if _, err := s.SetRepDomain(ctx, "sara", "sub.alishop.com"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("taken domain: %v", err)
	}
	if b := s.clientBase(ctx, "ali", def); b != def {
		t.Fatalf("pending must not be used: %s", b)
	}
	ed, _ := s.EdgeDomains(ctx)
	if len(ed) != 1 || ed[0].Domain != "sub.alishop.com" || ed[0].State != "pending" {
		t.Fatalf("edge list: %+v", ed)
	}

	// Working: the links use it.
	if err := s.EdgeReportIn(ctx, EdgeReport{Domain: "sub.alishop.com", OK: true, CertUntil: 1900000000}); err != nil {
		t.Fatal(err)
	}
	if b := s.clientBase(ctx, "ali", def); b != "https://sub.alishop.com:2087" {
		t.Fatalf("active: %s", b)
	}
	if d := s.RepDomainOf(ctx, "ali"); d.State != "active" || d.CertUntil != 1900000000 || d.URL != "https://sub.alishop.com:2087" {
		t.Fatalf("active row: %+v", d)
	}
	// A sub-seller under ali gets ali's domain too.
	if err := s.PutSeller(ctx, "ali", Rep{ID: "kid", Name: "Kid", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	if b := s.clientBase(ctx, "kid", def); b != "https://sub.alishop.com:2087" {
		t.Fatalf("sub-seller: %s", b)
	}

	// Broken: back to the panel's address, with the reason kept.
	if err := s.EdgeReportIn(ctx, EdgeReport{Domain: "sub.alishop.com", Error: "DNS points elsewhere"}); err != nil {
		t.Fatal(err)
	}
	if b := s.clientBase(ctx, "ali", def); b != def {
		t.Fatalf("failed must fall back: %s", b)
	}
	if d := s.RepDomainOf(ctx, "ali"); d.State != "failed" || d.Error != "DNS points elsewhere" {
		t.Fatalf("failed row: %+v", d)
	}
	if ed, _ := s.EdgeDomains(ctx); len(ed) != 0 {
		t.Fatalf("a failed domain waits for the reseller: %+v", ed)
	}
	// Try again, then remove.
	if d, err := s.SetRepDomain(ctx, "ali", "sub.alishop.com"); err != nil || d.State != "pending" {
		t.Fatalf("retry: %+v %v", d, err)
	}
	if d, err := s.SetRepDomain(ctx, "ali", ""); err != nil || d.State != "removing" {
		t.Fatalf("remove: %+v %v", d, err)
	}
	if _, err := s.SetRepDomain(ctx, "ali", "other.alishop.com"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a new domain while the old is being removed: %v", err)
	}
	_ = s.EdgeReportIn(ctx, EdgeReport{Domain: "sub.alishop.com", Removed: true})
	if d := s.RepDomainOf(ctx, "ali"); d.State != "" {
		t.Fatalf("removed: %+v", d)
	}
	if _, err := s.SetRepDomain(ctx, "sara", "sub.alishop.com"); err != nil {
		t.Fatalf("free again: %v", err)
	}

	// The edge's key.
	r := httptest.NewRequest("GET", "/api/v2/edge/domains", nil)
	if s.edgeAuth(r) {
		t.Fatal("no key yet")
	}
	tok := s.edgeToken(ctx)
	r.Header.Set("Authorization", "Bearer "+tok)
	if !s.edgeAuth(r) || s.edgeToken(ctx) != tok {
		t.Fatal("key")
	}
	r.Header.Set("Authorization", "Bearer x"+tok)
	if s.edgeAuth(r) {
		t.Fatal("wrong key")
	}
}
