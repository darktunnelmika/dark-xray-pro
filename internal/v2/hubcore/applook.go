package hubcore

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"unicode/utf8"
)

// A store's Mini App look for its customers, beyond its theme (theme:<seller>):
// light or dark, a colour over the theme's own, the bottom bar's buttons and
// their order, the home page's sections and their order, and a few links.
// Each seller (the owner's main store, every reseller's) keeps its own.

// AppLook is stored as JSON under app_look:<seller>.
type AppLook struct {
	Mode   string        `json:"mode"`   // auto (as Telegram) | dark | light
	Accent string        `json:"accent"` // "" = the theme's own; brand = the shop's colour; or a preset
	Tabs   []string      `json:"tabs"`   // the bottom bar in order; none = automatic
	Mid    string        `json:"mid"`    // the big middle button, one of Tabs ("" = none)
	Home   []LookSection `json:"home"`   // every home section, in order
	Links  []LookLink    `json:"links"`  // buttons to the shop's channel, support, site...
	// BotLayout is how the bot's menu draws a service: "" in a frame, card
	// (open, under a line) or compact (one line each).
	BotLayout string `json:"bot_layout"`
}

type LookSection struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

type LookLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// The themes a store can wear (app.css). The colour names are the first
// themes, kept for stores that chose them: each is the default look in that
// colour.
var lookThemes = map[string]bool{"": true, "teal": true, "emerald": true, "rose": true, "coral": true,
	"blossom": true, "aurora": true, "royal": true, "cyber": true, "minimal": true, "sunset": true, "ocean": true}

var lookAccents = map[string]bool{"": true, "brand": true, "teal": true, "emerald": true, "rose": true, "coral": true, "violet": true, "amber": true}

// The bottom bar's buttons; panel shows only while the store sells panels.
var lookTabs = map[string]bool{"services": true, "shop": true, "wallet": true, "guide": true, "status": true, "panel": true}

// The home page's sections in their first order, and whether each shows.
var lookHome = []LookSection{{"sky", true}, {"services", true}, {"wheel", true}, {"history", true}, {"trial", true},
	{"links", true}, {"panel", false}, {"guide", true}}

func validTheme(t string) bool { return lookThemes[t] }

// HubTheme is the hub's own living theme (the control room): only the hub's
// own store (seller "") can wear it.
const HubTheme = "signature"

// validThemeFor is validTheme for one store: the hub's own has one more.
func validThemeFor(seller, t string) bool {
	return validTheme(t) || (seller == "" && t == HubTheme)
}

// LookError is a look that cannot be saved, in words for the seller.
type LookError struct{ Fa string }

func (e LookError) Error() string { return "invalid look: " + e.Fa }
func (e LookError) Unwrap() error { return ErrInvalid }

func lookErr(fa string) error { return LookError{fa} }

func appLookKey(seller string) string { return "app_look:" + seller }

// AppLookFor is a seller's look, complete: every home section is there.
func (s *Store) AppLookFor(ctx context.Context, seller string) AppLook {
	var l AppLook
	_ = json.Unmarshal([]byte(s.Setting(ctx, appLookKey(seller))), &l)
	out, err := normLook(l)
	if err != nil {
		out, _ = normLook(AppLook{})
	}
	return out
}

// PutAppLook checks and saves a seller's look.
func (s *Store) PutAppLook(ctx context.Context, seller string, l AppLook) (AppLook, error) {
	l, err := normLook(l)
	if err != nil {
		return l, err
	}
	b, _ := json.Marshal(l)
	return l, s.SetSetting(ctx, appLookKey(seller), string(b))
}

func normLook(l AppLook) (AppLook, error) {
	switch l.Mode {
	case "", "auto":
		l.Mode = "auto"
	case "dark", "light":
	default:
		return l, lookErr("حالت روشن/تیره نامعتبر است.")
	}
	switch l.BotLayout {
	case "", "card", "compact":
	default:
		return l, lookErr("قالب پیام ربات نامعتبر است.")
	}
	if !lookAccents[l.Accent] {
		return l, lookErr("رنگ نامعتبر است.")
	}
	// The bottom bar: up to five buttons; the services and the shop always.
	if len(l.Tabs) > 0 {
		seen := map[string]bool{}
		tabs := []string{}
		for _, t := range l.Tabs {
			if !lookTabs[t] {
				return l, lookErr("دکمهٔ نوار پایین نامعتبر است.")
			}
			if !seen[t] {
				seen[t] = true
				tabs = append(tabs, t)
			}
		}
		if !seen["services"] || !seen["shop"] {
			return l, lookErr("«سرویس من» و «خرید» همیشه در نوار پایین می‌مانند.")
		}
		if len(tabs) > 5 {
			return l, lookErr("نوار پایین حداکثر ۵ دکمه دارد.")
		}
		l.Tabs = tabs
		if l.Mid != "" && !seen[l.Mid] {
			l.Mid = ""
		}
	} else {
		l.Tabs, l.Mid = nil, ""
	}
	// The home page: the sections given, in that order, then any left out
	// (a section added later shows where it is first placed).
	known := map[string]bool{}
	for _, d := range lookHome {
		known[d.ID] = true
	}
	seen := map[string]bool{}
	home := []LookSection{}
	for _, x := range l.Home {
		if !known[x.ID] {
			return l, lookErr("بخش صفحهٔ اول نامعتبر است.")
		}
		if !seen[x.ID] {
			seen[x.ID] = true
			home = append(home, x)
		}
	}
	for _, d := range lookHome {
		if !seen[d.ID] {
			home = append(home, d)
		}
	}
	for i := range home {
		if home[i].ID == "services" {
			home[i].On = true // a customer always finds its services
		}
	}
	l.Home = home
	if len(l.Links) > 4 {
		return l, lookErr("حداکثر ۴ لینک.")
	}
	links := []LookLink{}
	for _, k := range l.Links {
		k.Title, k.URL = strings.TrimSpace(k.Title), strings.TrimSpace(k.URL)
		if k.Title == "" && k.URL == "" {
			continue
		}
		if k.Title == "" || utf8.RuneCountInString(k.Title) > 32 {
			return l, lookErr("اسم هر لینک ۱ تا ۳۲ حرف باشد.")
		}
		if strings.HasPrefix(k.URL, "@") && tgUserRE.MatchString(k.URL[1:]) {
			k.URL = "https://t.me/" + k.URL[1:]
		}
		u, err := url.Parse(k.URL)
		if err != nil || len(k.URL) > 300 || !(u.Scheme == "https" && u.Host != "" || u.Scheme == "tg") {
			return l, lookErr("لینک باید با https:// شروع شود یا آیدی تلگرام مثل @mychannel باشد.")
		}
		links = append(links, k)
	}
	l.Links = links
	return l, nil
}
