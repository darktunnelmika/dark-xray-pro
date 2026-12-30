package hubcore

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// Exclusive themes: a Mini App theme made for one store (its own colours and
// an animated opening from its own picture, miniapp/splash.js). Only the
// owner gives one to a reseller; no other store sees or can choose it, and
// the reseller cannot pass it on. Every other store keeps the usual themes.

// ExclusiveTheme is one such theme.
type ExclusiveTheme struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Vibe string `json:"vibe"`
}

var exclusiveThemes = []ExclusiveTheme{
	{ID: "arda", Name: "ArdaVPN", Vibe: "نینجای نئونی، فیروزه‌ای و مشکی، با لودینگ زنده"},
}

func exclusiveTheme(id string) (ExclusiveTheme, bool) {
	for _, t := range exclusiveThemes {
		if t.ID == id {
			return t, true
		}
	}
	return ExclusiveTheme{}, false
}

// ExclusiveThemes lists the exclusive themes there are.
func ExclusiveThemes() []ExclusiveTheme { return exclusiveThemes }

// GrantedTheme is the exclusive theme the owner gave a reseller ("" = none).
func (s *Store) GrantedTheme(ctx context.Context, seller string) string {
	if seller == "" {
		return ""
	}
	t := s.Setting(ctx, "theme_grant:"+seller)
	if _, ok := exclusiveTheme(t); !ok {
		return ""
	}
	return t
}

// GrantTheme gives a reseller an exclusive theme and puts it on ("" takes it
// back: the store goes to the default theme if it wore it). One store per
// theme: giving it to another takes it from the first.
func (s *Store) GrantTheme(ctx context.Context, seller, theme string) error {
	if seller == "" {
		return fmt.Errorf("%w: exclusive themes are for resellers' stores", ErrInvalid)
	}
	if theme != "" {
		if _, ok := exclusiveTheme(theme); !ok {
			return fmt.Errorf("%w: unknown exclusive theme %q", ErrInvalid, theme)
		}
		var n int
		_ = s.ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM reps WHERE id=?`, seller).Scan(&n)
		if n == 0 {
			return ErrNotFound
		}
		for _, g := range s.ThemeGrants(ctx) {
			if g.Theme == theme && g.Rep != seller {
				if err := s.GrantTheme(ctx, g.Rep, ""); err != nil {
					return err
				}
			}
		}
	}
	prev := s.GrantedTheme(ctx, seller)
	if err := s.SetSetting(ctx, "theme_grant:"+seller, theme); err != nil {
		return err
	}
	switch {
	case theme != "":
		return s.SetSetting(ctx, "theme:"+seller, theme)
	case prev != "" && s.Setting(ctx, "theme:"+seller) == prev:
		return s.SetSetting(ctx, "theme:"+seller, "")
	}
	return nil
}

// ThemeGrant is one reseller holding an exclusive theme.
type ThemeGrant struct {
	Rep   string `json:"rep"`
	Name  string `json:"name"`
	Theme string `json:"theme"`
}

func (s *Store) ThemeGrants(ctx context.Context) []ThemeGrant {
	rows, err := s.ro.QueryContext(ctx, `SELECT substr(key, 13), value FROM settings WHERE key LIKE 'theme_grant:%' AND value<>''`)
	if err != nil {
		return nil
	}
	var out []ThemeGrant
	for rows.Next() {
		var g ThemeGrant
		if rows.Scan(&g.Rep, &g.Theme) == nil {
			if _, ok := exclusiveTheme(g.Theme); ok {
				out = append(out, g)
			}
		}
	}
	rows.Close()
	for i := range out {
		_ = s.ro.QueryRowContext(ctx, `SELECT name FROM reps WHERE id=?`, out[i].Rep).Scan(&out[i].Name)
	}
	return out
}

// themeAllowed: a store may wear this theme — the usual ones, the hub's own
// for the hub's store, and its exclusive theme if the owner gave it one.
func (s *Store) themeAllowed(ctx context.Context, seller, t string) bool {
	return validThemeFor(seller, t) || (t != "" && s.GrantedTheme(ctx, seller) == t)
}

// StoreTheme is the theme a store wears; an exclusive theme taken back is
// worn no more.
func (s *Store) StoreTheme(ctx context.Context, seller string) string {
	t := s.Setting(ctx, "theme:"+seller)
	if _, ok := exclusiveTheme(t); ok && s.GrantedTheme(ctx, seller) != t {
		return ""
	}
	return t
}

// themeMark adds a store's exclusive theme to its Mini App address (t=…), so
// the page can show the theme's opening before it has loaded anything.
func themeMark(u, theme string) string {
	if u == "" || theme == "" || strings.Contains(u, "t="+theme) {
		return u
	}
	frag := ""
	if i := strings.IndexByte(u, '#'); i >= 0 {
		u, frag = u[:i], u[i:]
	}
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	return u + sep + "t=" + url.QueryEscape(theme) + frag
}
