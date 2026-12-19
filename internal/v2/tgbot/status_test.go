package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// The customers' status card: stable or upgrading only (no load, no
// "unreachable"), and the live page in the Mini App when there is one.
func TestStatusCardTwoStates(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.CreateNode(ctx, "de-1", "Germany"); err != nil {
		t.Fatal(err)
	}
	tpl := []byte(`{"protocol":"vless","port":18581,"listen":"0.0.0.0","settings":{"flow":"xtls-rprx-vision"},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"dest":"example.com:443","serverNames":["example.com"],"privateKey":"test","shortIds":[""]}}}`)
	if err := s.PutInboundMeta(ctx, "de-vless", "de-1", tpl, []byte(`{"public_key":"PUB","endpoints":[{"name":"DE","address":"203.0.113.10","port":18581}]}`), true); err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://x", Logf: t.Logf}
	const cust = int64(7400)
	b.Handle(ctx, cb(cust, "status"))
	m := find(t, api.take(), cust, "وضعیت سرورها")
	// The node never reported: it is being upgraded, never "down".
	if !strings.Contains(m.text, "🇩🇪 Germany · در حال ارتقا") || strings.Contains(m.text, "در دسترس نیست") || strings.Contains(m.text, "🔴") ||
		strings.Contains(m.text, "شلوغ") || strings.Contains(m.text, "روان") || hasButton(m.kb, "نمای زنده") {
		t.Fatalf("card: %q %+v", m.text, m.kb.Rows)
	}
	_ = s.SetSetting(ctx, "miniapp", "1")
	b.Handle(ctx, cb(cust, "status"))
	m = find(t, api.take(), cust, "وضعیت سرورها")
	if m.kb.Rows[0][0].WebApp == nil || m.kb.Rows[0][0].WebApp.URL != "https://x/app/?h=1&v=status" {
		t.Fatalf("live button: %+v", m.kb.Rows)
	}
}
