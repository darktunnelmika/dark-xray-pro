package hubcore

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

// A reseller names each server its own way; its customers' configs carry
// those names (with its pattern), others' keep the panel's.
func TestResellerLocationNames(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	for _, n := range []string{"de-1", "fi-1"} {
		if _, err := s.CreateNode(ctx, n, n); err != nil {
			t.Fatal(err)
		}
	}
	routes := []Route{
		{NodeID: "de-1", DirectPort: 443, Hosts: []Host{{Path: "direct", Enabled: true, Address: "de.example.com", Port: 443, Remark: "🇩🇪 Germany 2 - All Net"}}},
		{NodeID: "fi-1", DirectPort: 443, Hosts: []Host{{Path: "direct", Enabled: true, Address: "fi.example.com", Port: 443, Remark: "🇫🇮 Finland - All Net"}}},
	}
	if err := s.ComposeInbound(ctx, PresetRequest{Tag: "multi", Preset: "vless-reality-tcp", SNI: "www.speedtest.net", Remark: "Dark"}, routes); err != nil {
		t.Fatal(err)
	}
	_ = s.PutSubSettings(ctx, SubSettings{RemarkTemplate: "{path}"})
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.AdjustCredit(ctx, "owner", "ali", 10<<30, 0, "")
	if err := s.RepPutClient(ctx, "ali", "ali", Client{Email: "a1", Enabled: true, VolumeBytes: 1 << 30, DurationSeconds: 86400, Inbounds: []string{"multi"}}, "volume"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutClient(ctx, Client{Email: "own", Enabled: true, VolumeBytes: -1, Inbounds: []string{"multi"}}); err != nil {
		t.Fatal(err)
	}
	if l := s.SellerLocations(ctx, "ali"); len(l) != 2 || l[0] != "🇩🇪 Germany 2 - All Net" {
		t.Fatalf("locations %v", l)
	}
	names := func(email string) string {
		links, _, err := s.Subscription(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range links {
			if i := strings.LastIndex(l, "#"); i >= 0 {
				n, _ := url.PathUnescape(l[i+1:])
				out = append(out, n)
			}
		}
		return strings.Join(out, "\n")
	}
	if err := s.PutRepBrand(ctx, "ali", RepBrand{Title: "Ali VPN", RemarkTemplate: "{title} | {path}",
		Locations: map[string]string{"🇩🇪 Germany 2 - All Net": " 🇩🇪 آلمان پرسرعت ", "🇫🇮 Finland - All Net": ""}}); err != nil {
		t.Fatal(err)
	}
	got := names("a1")
	if !strings.Contains(got, "Ali VPN | 🇩🇪 آلمان پرسرعت") || !strings.Contains(got, "Ali VPN | 🇫🇮 Finland - All Net") || strings.Contains(got, "Germany 2") {
		t.Fatalf("the reseller's names: %q", got)
	}
	if own := names("own"); !strings.Contains(own, "🇩🇪 Germany 2 - All Net") || strings.Contains(own, "آلمان") {
		t.Fatalf("the panel's own customers keep the panel's names: %q", own)
	}
	// A plain name (no pattern) also takes the server's own name.
	b := s.RepBrand(ctx, "ali")
	if len(b.Locations) != 1 {
		t.Fatalf("an empty name is dropped: %+v", b.Locations)
	}
	b.RemarkTemplate = ""
	_ = s.PutRepBrand(ctx, "ali", b)
	if got := names("a1"); !strings.Contains(got, "🇩🇪 آلمان پرسرعت") {
		t.Fatalf("without a pattern: %q", got)
	}
	if err := s.PutRepBrand(ctx, "ali", RepBrand{Locations: map[string]string{"x": strings.Repeat("ن", 41)}}); err == nil {
		t.Fatal("a 41-character name")
	}
	if v := s.SellerLocationViews(ctx, "ali"); len(v) != 2 || v[0].Custom != "🇩🇪 آلمان پرسرعت" || v[1].Custom != "" {
		t.Fatalf("views %+v", v)
	}
}
