package hubcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What each page of the site shows, built from the panel's own data.

type sitePlan struct {
	ID, Size, Price, Days, Users, Link string
	H                                  string // bar height, 0–1
	Checked                            bool
}

type sitePack struct{ ID, Size, Price, Link string }

type siteServer struct {
	ID, Name, Flag string
	Up             bool
}

type siteCard struct {
	Slug, Title, Description, Date, Minutes string
}

type sitePageData struct {
	Lang, Dir, Page        string
	T                      map[string]string
	Brand, TitleBrand      string // TitleBrand: «دارک (Dark VPN)» for titles
	Main, URL, Path        string // https://domain, this page's address, its path
	Title, Description     string
	Asset, Ver             string
	Bot, BotURL, TrialURL  string
	PlansURL, RSURL        string
	StatusURL              string
	ChannelURL, SupportURL string
	Hide                   map[string]bool
	HasEN                  bool
	FAURL, ENURL           string
	Verify                 string

	Headline, Lead string
	Plans          []sitePlan
	MorePlans      bool
	FromPrice      string
	PlansIntro     string
	Facts          []string
	Packs          []sitePack
	PackFrom       string
	Trial          bool
	TrialText      string
	TrialLink      string

	Servers  []siteServer
	LiveLine string
	Updated  string
	MapSVG   template.HTML
	MapTitle string
	AllUp    bool
	FAQ      []SiteQA
	Articles []siteCard
	Article  *siteCard
	Body     template.HTML
	Apps     struct{ Android, IOS, Desktop string }
	Guides   map[string][]siteCard // app guides on the apps page, by device
	Why      []string
	Ops      bool // works on every operator (owner's claim, a setting)
	LD       template.JS
	Year     string
	Crumbs   []struct{ Name, URL string }
}

// tr fills {marks} in a text.
func tr(s string, kv ...string) string {
	for i := 0; i+1 < len(kv); i += 2 {
		s = strings.ReplaceAll(s, "{"+kv[i]+"}", kv[i+1])
	}
	return s
}

func siteNum(n int64, lang string) string {
	s := strconv.FormatInt(n, 10)
	if n >= 1000 || n <= -1000 {
		var b []byte
		for i, c := range []byte(s) {
			if i > 0 && (len(s)-i)%3 == 0 && c != '-' {
				if lang == "fa" {
					b = append(b, "٬"...)
				} else {
					b = append(b, ',')
				}
			}
			b = append(b, c)
		}
		s = string(b)
	}
	if lang == "fa" {
		return faDigitsSite(s)
	}
	return s
}

// siteMoney says a price the way people say it: «۲۰۰ هزار»، «۱٫۶ میلیون».
func siteMoney(n int64, lang string) string {
	if lang != "fa" {
		return siteNum(n, "en")
	}
	switch {
	case n >= 1_000_000 && n%10_000 == 0:
		v := strconv.FormatFloat(float64(n)/1e6, 'f', 2, 64)
		v = strings.TrimRight(strings.TrimRight(v, "0"), ".")
		return faDigitsSite(strings.ReplaceAll(v, ".", "٫")) + " میلیون"
	case n >= 1000 && n%1000 == 0:
		return siteNum(n/1000, "fa") + " هزار"
	}
	return siteNum(n, "fa")
}

func siteSize(gb int64, lang string) string {
	t := siteText[lang]
	switch {
	case gb <= 0:
		return t["unlimited"]
	case gb >= 1024 && gb%1024 == 0:
		return siteNum(gb/1024, lang) + " " + t["tb"]
	}
	return siteNum(gb, lang) + " " + t["gb"]
}

var botPayloadRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,56}$`)

// sitePlans is what the site sells: the owner's published plans.
func (s *Store) sitePlans(ctx context.Context) []Product {
	all, err := s.Products(ctx, Principal{User: "site", Role: "owner"}, true)
	if err != nil {
		return nil
	}
	var out []Product
	for _, p := range all {
		if p.Seller == "" && p.Price > 0 {
			out = append(out, p)
		}
	}
	return out
}

func siteBotURL(bot, payload string) string {
	if bot == "" {
		return ""
	}
	u := "https://t.me/" + bot
	if payload != "" {
		u += "?start=" + payload
	}
	return u
}

// sitePageBase fills what every page has.
func (s *Store) sitePageBase(ctx context.Context, v SiteSettings, lang, page, path, asset string) *sitePageData {
	t := siteText[lang]
	brand := v.Brand
	if brand == "" {
		brand = s.SubSettings(ctx).Title
	}
	if brand == "" {
		brand = "Dark"
	}
	if lang == "en" && v.BrandEN != "" {
		brand = v.BrandEN
	} else if lang == "en" && hasPersian(brand) {
		brand = "Dark"
	}
	bot := s.siteBot(ctx, v)
	main := ""
	if len(v.Domains) > 0 {
		main = "https://" + v.Domains[0]
	}
	titleBrand := brand
	if lang == "fa" && v.BrandEN != "" && v.BrandEN != brand {
		titleBrand = brand + " (" + v.BrandEN + ")"
	}
	d := &sitePageData{Lang: lang, Dir: "rtl", Page: page, T: map[string]string{}, Brand: brand, TitleBrand: titleBrand, Main: main, URL: main + path, Path: path,
		Asset: asset, Ver: HubVersion, Bot: bot, Hide: map[string]bool{}, Verify: v.Verify, Ops: v.Operators}
	if lang == "en" {
		d.Dir = "ltr"
	}
	for k, x := range t {
		d.T[k] = tr(x, "brand", brand, "tbrand", titleBrand)
	}
	for _, h := range v.Hide {
		d.Hide[h] = true
	}
	d.HasEN = !d.Hide["en"]
	d.FAURL, d.ENURL = main+"/", main+"/en/"
	d.BotURL = siteBotURL(bot, "web")
	d.TrialURL = siteBotURL(bot, "web_trial")
	d.PlansURL = siteBotURL(bot, "web_plans")
	d.RSURL = siteBotURL(bot, "web_rs")
	d.StatusURL = siteBotURL(bot, "web_status")
	if ch := s.siteChannel(ctx, v); ch != "" {
		d.ChannelURL = "https://t.me/" + strings.TrimPrefix(ch, "@")
	}
	if v.Support != "" {
		d.SupportURL = "https://t.me/" + strings.TrimPrefix(v.Support, "@")
	}
	y, _, _ := toJalali(s.now().Year(), int(s.now().Month()), s.now().Day())
	d.Year = siteNum(int64(y), "fa")
	if lang == "en" {
		d.Year = strconv.Itoa(s.now().Year())
	}
	d.Apps.Android, d.Apps.IOS, d.Apps.Desktop = v.AndroidURL, v.IOSURL, v.DesktopURL
	if d.Apps.Android == "" {
		d.Apps.Android = "https://play.google.com/store/apps/details?id=com.happproxy"
	}
	if d.Apps.IOS == "" {
		d.Apps.IOS = "https://apps.apple.com/app/v2box-v2ray-client/id6446814690"
	}
	if d.Apps.Desktop == "" {
		d.Apps.Desktop = "https://github.com/hiddify/hiddify-app/releases/latest"
	}
	return d
}

// fillShop adds the plans, packages, trial and status.
func (s *Store) fillShop(ctx context.Context, d *sitePageData, v SiteSettings) {
	lang, t := d.Lang, d.T
	plans := s.sitePlans(ctx)
	sort.SliceStable(plans, func(i, j int) bool {
		if plans[i].GB != plans[j].GB {
			gi, gj := plans[i].GB, plans[j].GB
			if gi <= 0 {
				gi = math.MaxInt64
			}
			if gj <= 0 {
				gj = math.MaxInt64
			}
			return gi < gj
		}
		return plans[i].Days < plans[j].Days
	})
	if len(plans) > 9 {
		plans, d.MorePlans = plans[:9], true
	}
	var maxGB int64 = 1
	var minPrice int64
	perGB, sameDays, allUnl := int64(-1), int64(-1), true
	for i, p := range plans {
		if p.GB > maxGB {
			maxGB = p.GB
		}
		if i == 0 || p.Price < minPrice {
			minPrice = p.Price
		}
		g := int64(0)
		if p.GB > 0 && p.Price%p.GB == 0 {
			g = p.Price / p.GB
		}
		if i == 0 {
			perGB, sameDays = g, p.Days
		} else {
			if g != perGB {
				perGB = 0
			}
			if p.Days != sameDays {
				sameDays = 0
			}
		}
		if p.MaxIPs != 0 {
			allUnl = false
		}
	}
	featured := v.Featured
	if featured == "" && len(plans) > 0 {
		featured = plans[len(plans)/2].ID
	}
	found := false
	for _, p := range plans {
		if p.ID == featured {
			found = true
		}
	}
	if !found && len(plans) > 0 {
		featured = plans[len(plans)/2].ID
	}
	for _, p := range plans {
		h := 1.0
		if p.GB > 0 {
			h = math.Max(0.12, math.Sqrt(float64(p.GB)/float64(maxGB)))
		}
		pl := sitePlan{ID: p.ID, Size: siteSize(p.GB, lang), Price: siteMoney(p.Price, lang), H: strconv.FormatFloat(h, 'f', 3, 64), Checked: p.ID == featured}
		if p.Days == 30 || p.Days == 31 {
			pl.Days = t["month"]
		} else if p.Days > 0 {
			pl.Days = tr(t["days"], "n", siteNum(p.Days, lang))
		}
		if p.MaxIPs > 0 && !allUnl {
			pl.Users = tr(t["users"], "n", siteNum(int64(p.MaxIPs), lang))
		}
		payload := "web_buy_" + p.ID
		if !botPayloadRE.MatchString(payload) {
			payload = "web_plans"
		}
		pl.Link = siteBotURL(d.Bot, payload)
		d.Plans = append(d.Plans, pl)
	}
	if len(plans) > 0 {
		d.FromPrice = siteMoney(minPrice, lang)
		intro := []string{t["plans_intro"]}
		if sameDays > 0 {
			intro = append(intro, tr(t["plans_intro_days"], "days", siteNum(sameDays, lang)))
		}
		if perGB > 0 {
			intro = append(intro, tr(t["plans_intro_gb"], "pergb", siteNum(perGB, lang)))
		}
		d.PlansIntro = strings.Join(intro, " ")
	}
	if allUnl && len(plans) > 0 {
		d.Facts = append(d.Facts, t["fact_unl"])
	}
	if d.Ops && len(plans) > 0 {
		d.Facts = append(d.Facts, t["ops_fact"])
	}
	// Reseller panels.
	if rs := s.RepSale(ctx); rs.Enabled {
		rs.Packages = s.ForNewPanel(ctx, rs.Packages) // the site's links open a new panel
		for _, p := range rs.Packages {
			if p.Price <= 0 {
				continue
			}
			payload := "web_rs_" + p.ID
			if !botPayloadRE.MatchString(payload) {
				payload = "web_rs"
			}
			d.Packs = append(d.Packs, sitePack{ID: p.ID, Size: siteSize(p.GB, lang), Price: siteMoney(p.Price, lang), Link: siteBotURL(d.Bot, payload)})
		}
		if len(rs.Packages) > 0 {
			min := rs.Packages[0].Price
			for _, p := range rs.Packages {
				if p.Price > 0 && p.Price < min {
					min = p.Price
				}
			}
			d.PackFrom = siteMoney(min, lang)
		}
	}
	// Free trial.
	if tp := s.TrialPolicy(ctx); tp.Enabled && tp.Hours > 0 {
		size := siteSize(tp.GB, lang)
		if tp.MB > 0 {
			size = siteNum(tp.MB, lang) + " " + t["mb"]
		}
		d.Trial = true
		d.TrialText = tr(t["trial_p"], "size", size, "hours", siteNum(tp.Hours, lang))
		d.TrialLink = tr(t["trial_link"], "size", size, "hours", siteNum(tp.Hours, lang))
	}
	s.fillStatus(ctx, d)
	if len(plans) > 0 {
		d.Facts = append(d.Facts, tr(t["fact_all"], "servers", siteNum(int64(max(1, len(d.Servers))), lang)), t["fact_renew"], t["fact_pay"])
	}
}

func (s *Store) fillStatus(ctx context.Context, d *sitePageData) {
	lang, t := d.Lang, d.T
	st := s.StatusFor(ctx, "", 0)
	up := 0
	d.Servers = nil
	for _, sv := range st.Servers {
		d.Servers = append(d.Servers, siteServer{ID: sv.ID, Name: siteServerName(sv.Name, sv.Flag, lang), Flag: sv.Flag, Up: sv.Up})
		if sv.Up {
			up++
		}
	}
	n := len(d.Servers)
	d.AllUp = up == n
	if d.AllUp {
		d.LiveLine = tr(t["all_up"], "n", siteNum(int64(n), lang))
	} else {
		d.LiveLine = tr(t["some_up"], "up", siteNum(int64(up), lang), "down", siteNum(int64(n-up), lang))
	}
	d.Updated = tr(t["updated"], "t", siteClock(s.now(), lang))
	d.MapTitle = tr(t["map_title"], "servers", siteNum(int64(n), lang))
	d.MapSVG = template.HTML(siteMapSVG(st.Servers, lang, d.MapTitle))
}

var siteTehran = time.FixedZone("IRST", 12600)

func siteClock(at time.Time, lang string) string {
	c := at.In(siteTehran).Format("15:04")
	if lang == "fa" {
		return faDigitsSite(c)
	}
	return c + " (Tehran)"
}

func siteCountryCount(servers []siteServer) int {
	seen := map[string]bool{}
	for _, sv := range servers {
		k := flagCode(sv.Flag)
		if k == "" {
			k = "?" + sv.ID
		}
		seen[k] = true
	}
	return len(seen)
}

func (s *Store) siteFAQ(d *sitePageData, v SiteSettings) []SiteQA {
	list := v.FAQ
	if len(list) == 0 || d.Lang == "en" {
		list = siteDefaultFAQ[d.Lang]
	}
	t := d.T
	users := t["fact_unl"] + "."
	if d.Lang == "fa" {
		users = "محدودیتی روی تعداد کاربر و دستگاه نیست. فقط حجم اشتراک مصرف می‌شود و هر وقت تمام شد می‌توانی تمدید کنی."
		if len(d.Facts) == 0 || d.Facts[0] != t["fact_unl"] {
			users = "تعداد کاربر هم‌زمان هر پلن کنار قیمتش نوشته شده است."
		}
	} else if len(d.Facts) == 0 || d.Facts[0] != t["fact_unl"] {
		users = "Each plan shows how many users can connect at once next to its price."
	} else {
		users = "There is no limit on users or devices. Only the volume is used, and you can renew whenever it runs out."
	}
	trial := "تست رایگان فعلاً فعال نیست؛ برای سؤال قبل از خرید داخل ربات «پشتیبانی» را بزن."
	if d.Lang == "en" {
		trial = "The free trial is off for now; ask Support in the bot before you buy."
	}
	if d.Trial {
		trial = tr("بله. در ربات «تست رایگان» را بزن: {x}", "x", d.TrialText)
		if d.Lang == "en" {
			trial = "Yes. Tap “Free trial” in the bot: " + d.TrialText
		}
	}
	if d.Ops && (len(v.FAQ) == 0 || d.Lang == "en") { // the built-in list gains the operators question
		withOps := append([]SiteQA{}, list[:min(2, len(list))]...)
		withOps = append(withOps, SiteQA{Q: d.T["ops_q"], A: d.T["ops_a"]})
		list = append(withOps, list[min(2, len(list)):]...)
	}
	out := make([]SiteQA, 0, len(list))
	for _, q := range list {
		a := tr(q.A, "brand", d.Brand, "users", users, "trial", trial)
		if q.A == "{trial}" && d.Hide["trial"] {
			continue
		}
		if strings.Contains(q.Q, "نمایندگی") || strings.Contains(q.Q, "reseller") {
			if d.Hide["reseller"] || len(d.Packs) == 0 {
				continue
			}
		}
		out = append(out, SiteQA{Q: tr(q.Q, "brand", d.Brand), A: a})
	}
	return out
}

func (s *Store) siteCards(ctx context.Context, lang string, limit int) []siteCard {
	list, _ := s.SiteArticles(ctx, true)
	var out []siteCard
	for _, a := range list {
		if a.Lang != lang {
			continue
		}
		out = append(out, articleCard(a))
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func articleCard(a SiteArticle) siteCard {
	mins := max(1, articleWords(a.Body)/200)
	c := siteCard{Slug: a.Slug, Title: a.Title, Description: a.Description}
	if a.Lang == "fa" {
		c.Date = jalaliDate(a.CreatedUnix)
		c.Date = faDigitsSite(c.Date)
		c.Minutes = tr(siteText["fa"]["minutes"], "n", siteNum(int64(mins), "fa"))
	} else {
		c.Date = time.Unix(a.CreatedUnix, 0).UTC().Format("2 Jan 2006")
		c.Minutes = tr(siteText["en"]["minutes"], "n", strconv.Itoa(mins))
	}
	return c
}

// ---- structured data for search engines ----

func (d *sitePageData) setLD(items ...map[string]any) {
	b, _ := json.Marshal(items)
	d.LD = template.JS(b)
}

func (d *sitePageData) orgLD() map[string]any {
	org := map[string]any{"@context": "https://schema.org", "@type": "Organization", "name": d.Brand, "url": d.Main + "/", "logo": d.Main + "/icon.svg"}
	if d.TitleBrand != d.Brand {
		org["alternateName"] = strings.TrimSuffix(strings.TrimPrefix(d.TitleBrand, d.Brand+" ("), ")")
	}
	var same []string
	if d.ChannelURL != "" {
		same = append(same, d.ChannelURL)
	}
	if d.Bot != "" {
		same = append(same, "https://t.me/"+d.Bot)
	}
	if len(same) > 0 {
		org["sameAs"] = same
	}
	return org
}

func (d *sitePageData) faqLD() map[string]any {
	var qs []map[string]any
	for _, q := range d.FAQ {
		qs = append(qs, map[string]any{"@type": "Question", "name": q.Q, "acceptedAnswer": map[string]any{"@type": "Answer", "text": q.A}})
	}
	return map[string]any{"@context": "https://schema.org", "@type": "FAQPage", "mainEntity": qs}
}

func (d *sitePageData) crumbLD() map[string]any {
	var items []map[string]any
	for i, c := range d.Crumbs {
		items = append(items, map[string]any{"@type": "ListItem", "position": i + 1, "name": c.Name, "item": c.URL})
	}
	return map[string]any{"@context": "https://schema.org", "@type": "BreadcrumbList", "itemListElement": items}
}

func (s *Store) offerLD(ctx context.Context, d *sitePageData) map[string]any {
	plans := s.sitePlans(ctx)
	if len(plans) == 0 {
		return nil
	}
	lo, hi := plans[0].Price, plans[0].Price
	for _, p := range plans {
		lo, hi = min(lo, p.Price), max(hi, p.Price)
	}
	name := "اشتراک V2Ray " + d.Brand
	if d.Lang == "en" {
		name = d.Brand + " V2Ray subscription"
	}
	return map[string]any{"@context": "https://schema.org", "@type": "Product", "name": name, "description": d.Description,
		"brand":  map[string]any{"@type": "Brand", "name": d.Brand},
		"offers": map[string]any{"@type": "AggregateOffer", "priceCurrency": "IRR", "lowPrice": lo * 10, "highPrice": hi * 10, "offerCount": len(plans), "url": d.Main + "/#plans"}}
}

// ---- templates ----

var (
	siteTplOnce sync.Once
	siteTpl     *template.Template
	siteCSS     template.CSS
	siteJS      template.JS
)

func siteTemplates() *template.Template {
	siteTplOnce.Do(func() {
		css, _ := siteFS.ReadFile("site/site.css")
		js, _ := siteFS.ReadFile("site/site.js")
		siteCSS, siteJS = template.CSS(css), template.JS(js)
		siteTpl = template.Must(template.New("site").Funcs(template.FuncMap{
			"css": func(asset string) template.CSS {
				return template.CSS(strings.ReplaceAll(string(siteCSS), "{{ASSET}}", asset))
			},
			"js":       func() template.JS { return siteJS },
			"minus1":   func(n int) int { return n - 1 },
			"fillSize": func(text, size string) string { return tr(text, "size", size) },
			"fillApp":  func(text, app string) string { return tr(text, "app", app) },
		}).ParseFS(siteFS, "site/*.html"))
	})
	return siteTpl
}

func renderSite(name string, d *sitePageData) ([]byte, error) {
	var b bytes.Buffer
	if err := siteTemplates().ExecuteTemplate(&b, name, d); err != nil {
		return nil, fmt.Errorf("site page %s: %w", name, err)
	}
	return b.Bytes(), nil
}
