package hubcore

import (
	"context"
	"strings"
	"testing"
)

func TestExclusiveThemeIsOneStores(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	_ = s.PutRep(ctx, Rep{ID: "arda", Name: "Arda", Enabled: true})
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	if s.themeAllowed(ctx, "arda", "arda") || s.themeAllowed(ctx, "", "arda") {
		t.Fatal("nobody wears it before the owner gives it")
	}
	if err := s.GrantTheme(ctx, "arda", "arda"); err != nil {
		t.Fatal(err)
	}
	if !s.themeAllowed(ctx, "arda", "arda") || s.themeAllowed(ctx, "ali", "arda") || s.StoreTheme(ctx, "arda") != "arda" {
		t.Fatal("given and on, for that store only")
	}
	if !s.themeAllowed(ctx, "ali", "cyber") || s.themeAllowed(ctx, "ali", "signature") {
		t.Fatal("the others keep the usual themes")
	}
	// Its bot opens the Mini App with the theme's opening.
	_ = s.SetSetting(ctx, "miniapp", "1")
	_ = s.SetSetting(ctx, "miniapp_url", "https://hub.example/app/")
	if u := s.RepMiniAppURL(ctx, "arda", ""); u != "https://hub.example/app/?t=arda" {
		t.Fatalf("url %q", u)
	}
	if u := s.RepMiniAppURL(ctx, "ali", ""); strings.Contains(u, "t=") {
		t.Fatalf("another store's url %q", u)
	}
	// Another store may not choose it, even by hand.
	_ = s.SetSetting(ctx, "theme:ali", "arda")
	if s.StoreTheme(ctx, "ali") != "" {
		t.Fatal("a theme not given is not worn")
	}
	// Given to another, it leaves the first; taken back, the store goes to the default.
	if err := s.GrantTheme(ctx, "ali", "arda"); err != nil {
		t.Fatal(err)
	}
	if s.GrantedTheme(ctx, "arda") != "" || s.StoreTheme(ctx, "arda") != "" || len(s.ThemeGrants(ctx)) != 1 {
		t.Fatalf("one store per theme: %+v", s.ThemeGrants(ctx))
	}
	if err := s.GrantTheme(ctx, "ali", ""); err != nil || s.StoreTheme(ctx, "ali") != "" || len(s.ThemeGrants(ctx)) != 0 {
		t.Fatal("taken back")
	}
	if s.GrantTheme(ctx, "ali", "nope") == nil || s.GrantTheme(ctx, "", "arda") == nil || s.GrantTheme(ctx, "ghost", "arda") == nil {
		t.Fatal("unknown theme, the hub's own store, an unknown reseller")
	}
}
