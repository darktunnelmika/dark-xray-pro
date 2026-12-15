package hubcore

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	qrcode "github.com/skip2/go-qrcode"
)

// The panel's QR code is the same link the panel shows: the reseller's own
// address, else the default subscription address, else the HUB's.
func TestQRUsesTheSubscriptionAddress(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	if err := s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepBrand(ctx, "ali", RepBrand{BaseURL: "https://sub.ali.example"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutClient(ctx, Client{Email: "ali-c", Enabled: true, VolumeBytes: -1, Inbounds: []string{"de-vless"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE clients SET rep_id='ali' WHERE email='ali-c'`); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSubDomains(ctx, []SubDomain{{URL: "https://sub.iran.example:2087", Default: true}}); err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(AdminHandlerWith(s, "admintok", "https://hub.example:2087", nil))
	defer h.Close()
	qr := func(email string) []byte {
		req, _ := http.NewRequest("GET", h.URL+"/api/v2/admin/clients/"+email+"/qr.png", nil)
		req.Header.Set("Authorization", "Bearer admintok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("qr %s: %d %s", email, resp.StatusCode, b)
		}
		return b
	}
	for email, base := range map[string]string{"alice": "https://sub.iran.example:2087", "ali-c": "https://sub.ali.example"} {
		c, err := s.ClientByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := qrcode.Encode(base+"/sub/"+c.SubToken, qrcode.Medium, 320)
		if !bytes.Equal(qr(email), want) {
			t.Fatalf("%s: the QR code is not %s/sub/…", email, base)
		}
		if got := s.clientBase(ctx, c.RepID, "https://hub.example:2087"); got != base {
			t.Fatalf("%s: base %s, want %s", email, got, base)
		}
	}
	// No list: the HUB's own address.
	if err := s.PutSubDomains(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := s.clientBase(ctx, "", "https://hub.example:2087"); got != "https://hub.example:2087" {
		t.Fatalf("no list: %s", got)
	}
}
