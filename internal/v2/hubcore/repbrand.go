package hubcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// RepBrand is a reseller's own look for their customers: the subscription
// page, the names apps show, and optionally their own address for links.
// Empty fields fall back to the parent reseller's, then the panel's.
type RepBrand struct {
	Title          string `json:"title"`
	Announce       string `json:"announce"`
	SupportURL     string `json:"support_url"`
	Accent         string `json:"accent"`
	Logo           string `json:"logo"`
	RemarkTemplate string `json:"remark_template"`
	BaseURL        string `json:"base_url"` // e.g. https://sub.myshop.com (points at the HUB's subscription address)
	Telegram       string `json:"telegram"` // a seller's Telegram username: customers are sent to their private chat
	// Locations names servers the seller's own way: the panel's name for a
	// server ({path}, e.g. "🇩🇪 Germany 2 - All Net") → the seller's.
	Locations map[string]string `json:"locations,omitempty"`
}

// tgUserRE is a Telegram username (5–32 letters, digits or _).
var tgUserRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)

// cleanTgUser accepts @name, t.me/name or https://t.me/name.
func cleanTgUser(v string) string {
	v = strings.TrimSpace(v)
	for _, p := range []string{"https://", "http://", "t.me/", "telegram.me/", "@"} {
		v = strings.TrimPrefix(v, p)
	}
	return strings.TrimRight(v, "/")
}

func (s *Store) RepBrand(ctx context.Context, repID string) RepBrand {
	var b RepBrand
	if repID != "" {
		_ = json.Unmarshal([]byte(s.Setting(ctx, "rep_brand:"+repID)), &b)
	}
	return b
}

func (s *Store) PutRepBrand(ctx context.Context, repID string, b RepBrand) error {
	var x int
	if s.ro.QueryRowContext(ctx, `SELECT 1 FROM reps WHERE id=?`, repID).Scan(&x) != nil {
		return ErrNotFound
	}
	return s.putBrand(ctx, repID, b)
}

var emptyBrandJSON = func() string { raw, _ := json.Marshal(RepBrand{}); return string(raw) }()

// putBrand checks and stores a brand under a seller key (a reseller id, or
// a tenant's "~id").
func (s *Store) putBrand(ctx context.Context, repID string, b RepBrand) error {
	b.Title, b.Announce, b.SupportURL = strings.TrimSpace(b.Title), strings.TrimSpace(b.Announce), strings.TrimSpace(b.SupportURL)
	b.RemarkTemplate, b.BaseURL = strings.TrimSpace(b.RemarkTemplate), strings.TrimRight(strings.TrimSpace(b.BaseURL), "/")
	b.Telegram = cleanTgUser(b.Telegram)
	locs := map[string]string{}
	for k, v := range b.Locations {
		if k, v = strings.TrimSpace(k), strings.TrimSpace(v); k != "" && v != "" && v != k {
			if utf8.RuneCountInString(v) > 40 || len(k) > 200 || strings.ContainsAny(v, "\n\r") {
				return fmt.Errorf("%w: a location's name is 1-40 characters", ErrInvalid)
			}
			locs[k] = v
		}
	}
	if len(locs) > 60 {
		return fmt.Errorf("%w: too many location names", ErrInvalid)
	}
	b.Locations = locs
	if len(locs) == 0 {
		b.Locations = nil
	}
	switch {
	case b.Telegram != "" && !tgUserRE.MatchString(b.Telegram):
		return fmt.Errorf("%w: Telegram id looks like @myshop", ErrInvalid)
	case len(b.Title) > 80 || len(b.Announce) > 1000 || len(b.RemarkTemplate) > 200:
		return fmt.Errorf("%w: too long", ErrInvalid)
	case b.SupportURL != "" && !strings.HasPrefix(b.SupportURL, "https://") && !strings.HasPrefix(b.SupportURL, "tg://"):
		return fmt.Errorf("%w: support link must start with https:// or tg://", ErrInvalid)
	case b.Accent != "" && !accentRE.MatchString(b.Accent):
		return fmt.Errorf("%w: colour must look like #2de2e6", ErrInvalid)
	case b.Logo != "" && !validLogo(b.Logo):
		return fmt.Errorf("%w: logo must be a PNG, JPEG, WebP or SVG image under 150 KB", ErrInvalid)
	}
	if b.BaseURL != "" {
		u, err := url.Parse(b.BaseURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
			return fmt.Errorf("%w: the address looks like https://sub.example.com", ErrInvalid)
		}
	}
	raw, _ := json.Marshal(b)
	if string(raw) == emptyBrandJSON {
		raw = nil // nothing set: no brand at all
	}
	return s.SetSetting(ctx, "rep_brand:"+repID, string(raw))
}

// repChain is the client's reseller and its parents, nearest first.
func (s *Store) repChain(ctx context.Context, email string) []string {
	var rep string
	if s.ro.QueryRowContext(ctx, `SELECT rep_id FROM clients WHERE email=?`, email).Scan(&rep) != nil || rep == "" {
		return nil
	}
	var out []string
	for i := 0; rep != "" && i < 4; i++ {
		out = append(out, rep)
		var parent string
		if s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, rep).Scan(&parent) != nil {
			break
		}
		rep = parent
	}
	return out
}

// brandFor is the subscription settings a client sees: the panel's, with
// their reseller's (and its parent's) own choices on top.
func (s *Store) brandFor(ctx context.Context, email string) (SubSettings, string) {
	set := s.SubSettings(ctx)
	base := ""
	chain := s.repChain(ctx, email)
	nearest := ""
	if len(chain) > 0 {
		nearest = chain[0]
	}
	if len(chain) == 1 {
		if _, ok := tenantOfRep(chain[0]); ok || s.soldByOf(ctx, chain[0]) != "" {
			// A connected shop's customers, and those of a panel a reseller
			// sold, see only that shop's own look: nothing of the panel's
			// title, notice, support or style (as a sub-seller's, below).
			set.Title, set.Announce, set.SupportURL, set.Accent, set.Logo = "", "", "", "", ""
		}
	}
	if len(chain) > 1 {
		// A sub-seller's customers are their own: nothing of the reseller
		// above or of the panel (title, notice, support, look) shows, only
		// what the sub-seller set. The link address still comes from above.
		for _, r := range chain[1:] {
			if b := s.RepBrand(ctx, r).BaseURL; b != "" && base == "" {
				base = b
			}
		}
		set.Title, set.Announce, set.SupportURL, set.Accent, set.Logo = "", "", "", "", ""
		chain = chain[:1]
	}
	for i := len(chain) - 1; i >= 0; i-- { // parent first, nearest reseller last
		b := s.RepBrand(ctx, chain[i])
		pick := func(dst *string, v string) {
			if v != "" {
				*dst = v
			}
		}
		pick(&set.Title, b.Title)
		pick(&set.Announce, b.Announce)
		pick(&set.SupportURL, b.SupportURL)
		if b.Telegram != "" {
			set.SupportURL = "https://t.me/" + b.Telegram
		}
		pick(&set.Accent, b.Accent)
		pick(&set.Logo, b.Logo)
		if b.RemarkTemplate != "" {
			set.RemarkTemplate = withServerName(b.RemarkTemplate)
		}
		for k, v := range b.Locations { // the nearest seller's names win
			if set.Names == nil {
				set.Names = map[string]string{}
			}
			set.Names[k] = v
		}
		pick(&base, b.BaseURL)
	}
	// The address as lists and QR codes have it (repBase): the nearest
	// seller's working own domain or address first, so a page and its links
	// never differ.
	if b := s.repBase(ctx, nearest); b != "" {
		base = b
	}
	return set, base
}

// withServerName keeps the server's name in a reseller's config names: a
// template without {path} gets it at the end, so its customers always see
// which server a config is. (The owner's own template is used as written.)
func withServerName(tpl string) string {
	if tpl = strings.TrimSpace(tpl); tpl == "" || strings.Contains(tpl, "{path}") {
		return tpl
	}
	return tpl + " | {path}"
}

// RemarkPresets are the ready config names a reseller picks from (the bot
// and the Mini App offer the same); "" is the panel's own (the server name).
var RemarkPresets = []struct{ Tpl, Fa string }{
	{"", "فقط اسم سرور"},
	{"{title} | {path}", "اسم فروشگاه + سرور"},
	{"{path} | {left}", "سرور + حجم باقی‌مانده"},
	{"{path} | {days} روز", "سرور + روز باقی‌مانده"},
	{"{title} | {path} | {left}", "فروشگاه + سرور + حجم"},
}

// RemarkPreview is a config name as a reseller's customer sees it with tpl,
// on a sample server: the server name kept, the variables filled in.
func RemarkPreview(tpl, title string) string { return RemarkPreviewAt(tpl, title, "") }

// RemarkPreviewAt is RemarkPreview on a given server name ("" = a sample).
func RemarkPreviewAt(tpl, title, server string) string {
	if server == "" {
		server = "🇩🇪 Germany - All Net"
	}
	t := withServerName(tpl)
	if t == "" {
		t = "{path}"
	}
	out := strings.NewReplacer("{path}", server, "{remark}", "Germany", "{title}", title, "{left}", "12.5 GB",
		"{days}", "18", "{total}", "50 GB", "{used}", "37.5 GB", "{tag}", "de", "{proto}", "vless", "{email}", "ali").Replace(t)
	for prev := ""; prev != out; {
		prev, out = out, strings.NewReplacer(" ·  · ", " · ", " |  | ", " | ", " -  - ", " - ").Replace(out)
	}
	return strings.Trim(strings.TrimSpace(out), "·|- ")
}

// SellerLocations lists the servers a seller's customers get, by the
// panel's name for each (what RepBrand.Locations is keyed by), in order.
func (s *Store) SellerLocations(ctx context.Context, seller string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, tag := range s.SellerInbounds(ctx, seller) {
		eps, err := s.routeEndpoints(ctx, tag)
		if err != nil {
			continue
		}
		for _, ep := range eps {
			if ep.Name != "" && !seen[ep.Name] {
				seen[ep.Name] = true
				out = append(out, ep.Name)
			}
		}
	}
	return out
}

// LocationView is one server of a seller's: the panel's name and its own.
type LocationView struct {
	Name   string `json:"name"`
	Custom string `json:"custom"`
}

// SellerLocationViews pairs each of a seller's servers with its own name.
func (s *Store) SellerLocationViews(ctx context.Context, seller string) []LocationView {
	own := s.RepBrand(ctx, seller).Locations
	out := []LocationView{}
	for _, n := range s.SellerLocations(ctx, seller) {
		out = append(out, LocationView{Name: n, Custom: own[n]})
	}
	return out
}

// soldByOf is the reseller a free-standing panel was sold by ("" for none).
func (s *Store) soldByOf(ctx context.Context, repID string) string {
	var soldBy string
	_ = s.ro.QueryRowContext(ctx, `SELECT sold_by FROM reps WHERE id=? AND parent_id=''`, repID).Scan(&soldBy)
	return soldBy
}

// IsSubSeller reports whether a reseller sits under another reseller.
func (s *Store) IsSubSeller(ctx context.Context, repID string) bool {
	var parent string
	return repID != "" && s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, repID).Scan(&parent) == nil && parent != ""
}

// repBase is the address a reseller's clients use (their own, else their
// parent's), "" for none. Only rep rows are read, not the panel settings.
func (s *Store) repBase(ctx context.Context, rep string) string {
	base := ""
	for i := 0; rep != "" && i < 4; i++ {
		// A working own domain (repdomain.go) comes first; one that stopped
		// working is not "active" and so falls back by itself.
		if base == "" {
			base = s.activeRepDomain(ctx, rep)
		}
		if base == "" {
			base = s.RepBrand(ctx, rep).BaseURL
		}
		var parent string
		if s.ro.QueryRowContext(ctx, `SELECT parent_id FROM reps WHERE id=?`, rep).Scan(&parent) != nil {
			break
		}
		rep = parent
	}
	return base
}

// SubBaseFor is the address a client's links use: their reseller's own
// address if set, otherwise def.
func (s *Store) SubBaseFor(ctx context.Context, email, def string) string {
	if _, b := s.brandFor(ctx, email); b != "" {
		return b
	}
	return s.defaultBase(ctx, def) // the default subscription address (subdomains.go)
}
