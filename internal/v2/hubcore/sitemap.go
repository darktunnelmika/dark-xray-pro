package hubcore

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// The site's hero: a dot map with a route from Iran to every server. The
// dot grids are made ahead of time from Natural Earth (via world-atlas) for
// two frames: Europe with its neighbours, and the whole world when a server
// is outside that frame. Each dot carries its country, so the countries that
// have servers light up.

type siteMapData struct {
	Name   string             `json:"name"`
	W      float64            `json:"W"`
	H      float64            `json:"H"`
	LonMin float64            `json:"lonMin"`
	LatMax float64            `json:"latMax"`
	KX     float64            `json:"kx"`
	K      float64            `json:"k"`
	Step   float64            `json:"step"` // grid spacing
	Dots   map[string][]int32 `json:"dots"` // ISO country code ("_" = none) → x*10,y*10 pairs
}

var (
	siteMapsOnce sync.Once
	siteMaps     map[string]*siteMapData
)

func loadSiteMaps() map[string]*siteMapData {
	siteMapsOnce.Do(func() {
		siteMaps = map[string]*siteMapData{}
		for _, n := range []string{"europe", "world"} {
			b, err := siteFS.ReadFile("site/map-" + n + ".json")
			if err != nil {
				continue
			}
			var m siteMapData
			if json.Unmarshal(b, &m) == nil {
				siteMaps[n] = &m
			}
		}
	})
	return siteMaps
}

func (m *siteMapData) project(lat, lon float64) (float64, float64) {
	return (lon - m.LonMin) * m.KX * m.K, (m.LatMax - lat) * m.K
}

func (m *siteMapData) inside(lat, lon float64) bool {
	x, y := m.project(lat, lon)
	return x >= 20 && x <= m.W-20 && y >= 20 && y <= m.H-20
}

// country is where a server stands on the map and what it is called.
type country struct {
	lat, lon float64
	fa, en   string
}

// Capitals (or the usual data-centre city) of the countries servers are
// usually rented in.
var siteCountries = map[string]country{
	"IR": {35.69, 51.39, "ایران", "Iran"},
	"DE": {50.11, 8.68, "آلمان", "Germany"}, "NL": {52.37, 4.90, "هلند", "Netherlands"}, "FR": {48.86, 2.35, "فرانسه", "France"},
	"FI": {60.17, 24.94, "فنلاند", "Finland"}, "PL": {52.23, 21.01, "لهستان", "Poland"}, "GB": {51.51, -0.13, "انگلیس", "United Kingdom"},
	"SE": {59.33, 18.07, "سوئد", "Sweden"}, "NO": {59.91, 10.75, "نروژ", "Norway"}, "DK": {55.68, 12.57, "دانمارک", "Denmark"},
	"AT": {48.21, 16.37, "اتریش", "Austria"}, "CH": {47.38, 8.54, "سوئیس", "Switzerland"}, "IT": {45.46, 9.19, "ایتالیا", "Italy"},
	"ES": {40.42, -3.70, "اسپانیا", "Spain"}, "PT": {38.72, -9.14, "پرتغال", "Portugal"}, "IE": {53.35, -6.26, "ایرلند", "Ireland"},
	"BE": {50.85, 4.35, "بلژیک", "Belgium"}, "LU": {49.61, 6.13, "لوکزامبورگ", "Luxembourg"}, "CZ": {50.08, 14.44, "چک", "Czechia"},
	"SK": {48.15, 17.11, "اسلواکی", "Slovakia"}, "HU": {47.50, 19.04, "مجارستان", "Hungary"}, "RO": {44.43, 26.10, "رومانی", "Romania"},
	"BG": {42.70, 23.32, "بلغارستان", "Bulgaria"}, "GR": {37.98, 23.73, "یونان", "Greece"}, "TR": {41.01, 28.98, "ترکیه", "Turkey"},
	"AM": {40.18, 44.51, "ارمنستان", "Armenia"}, "AZ": {40.41, 49.87, "آذربایجان", "Azerbaijan"}, "GE": {41.72, 44.79, "گرجستان", "Georgia"},
	"RU": {55.76, 37.62, "روسیه", "Russia"}, "UA": {50.45, 30.52, "اوکراین", "Ukraine"}, "MD": {47.01, 28.86, "مولداوی", "Moldova"},
	"LT": {54.69, 25.28, "لیتوانی", "Lithuania"}, "LV": {56.95, 24.11, "لتونی", "Latvia"}, "EE": {59.44, 24.75, "استونی", "Estonia"},
	"RS": {44.79, 20.45, "صربستان", "Serbia"}, "HR": {45.81, 15.98, "کرواسی", "Croatia"}, "SI": {46.06, 14.51, "اسلوونی", "Slovenia"},
	"CY": {35.17, 33.36, "قبرس", "Cyprus"}, "IS": {64.15, -21.94, "ایسلند", "Iceland"}, "AL": {41.33, 19.82, "آلبانی", "Albania"},
	"AE": {25.20, 55.27, "امارات", "UAE"}, "QA": {25.29, 51.53, "قطر", "Qatar"}, "SA": {24.71, 46.68, "عربستان", "Saudi Arabia"},
	"BH": {26.23, 50.59, "بحرین", "Bahrain"}, "OM": {23.59, 58.41, "عمان", "Oman"}, "KW": {29.38, 47.98, "کویت", "Kuwait"},
	"IQ": {33.31, 44.37, "عراق", "Iraq"}, "AF": {34.56, 69.21, "افغانستان", "Afghanistan"}, "PK": {24.86, 67.01, "پاکستان", "Pakistan"},
	"KZ": {43.24, 76.89, "قزاقستان", "Kazakhstan"}, "UZ": {41.30, 69.24, "ازبکستان", "Uzbekistan"}, "TM": {37.96, 58.33, "ترکمنستان", "Turkmenistan"},
	"IN": {19.08, 72.88, "هند", "India"}, "US": {40.71, -74.01, "آمریکا", "United States"}, "CA": {43.65, -79.38, "کانادا", "Canada"},
	"JP": {35.68, 139.69, "ژاپن", "Japan"}, "SG": {1.35, 103.82, "سنگاپور", "Singapore"}, "HK": {22.32, 114.17, "هنگ‌کنگ", "Hong Kong"},
	"KR": {37.57, 126.98, "کره جنوبی", "South Korea"}, "AU": {-33.87, 151.21, "استرالیا", "Australia"}, "BR": {-23.55, -46.63, "برزیل", "Brazil"},
	"ZA": {-26.20, 28.05, "آفریقای جنوبی", "South Africa"}, "MY": {3.14, 101.69, "مالزی", "Malaysia"}, "TH": {13.76, 100.50, "تایلند", "Thailand"},
	"VN": {10.82, 106.63, "ویتنام", "Vietnam"}, "TW": {25.03, 121.57, "تایوان", "Taiwan"}, "ID": {-6.21, 106.85, "اندونزی", "Indonesia"},
	"MX": {19.43, -99.13, "مکزیک", "Mexico"}, "AR": {-34.60, -58.38, "آرژانتین", "Argentina"}, "EG": {30.04, 31.24, "مصر", "Egypt"},
	"IL": {32.09, 34.78, "", "Israel"}, "CN": {39.90, 116.40, "چین", "China"},
}

// flagCode turns a flag emoji into its country code ("" for 🌐 and others).
func flagCode(flag string) string {
	var b strings.Builder
	for _, r := range flag {
		if r >= 0x1F1E6 && r <= 0x1F1FF {
			b.WriteRune('A' + (r - 0x1F1E6))
		}
	}
	if b.Len() != 2 {
		return ""
	}
	return b.String()
}

func hasPersian(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Arabic, r) {
			return true
		}
	}
	return false
}

// siteServerName is how the site names a server: the node's own name in
// English, or the country's Persian name with the node's number ("Germany 2"
// → «آلمان ۲»).
func siteServerName(name, flag, lang string) string {
	if lang != "fa" || hasPersian(name) {
		return name
	}
	c, ok := siteCountries[flagCode(flag)]
	if !ok || c.fa == "" {
		return name
	}
	num := ""
	f := strings.Fields(name)
	if len(f) > 1 && strings.Trim(f[len(f)-1], "0123456789") == "" {
		num = " " + faDigitsSite(f[len(f)-1])
	}
	return c.fa + num
}

func faDigitsSite(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return '۰' + (r - '0')
		}
		return r
	}, s)
}

type siteMapNode struct {
	ID, Name string
	Up       bool
	lat, lon float64
	x, y     float64
}

type labelBox struct{ x0, y0, x1, y1 float64 }

func (a labelBox) hits(b labelBox) bool {
	return a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1
}

// siteLayout places the servers on the right map and frames them with Iran.
type siteLayout struct {
	m                *siteMapData
	nodes            []*siteMapNode
	served           map[string]bool // country codes with servers
	hx, hy           float64         // Iran
	minX, minY, w, h float64         // the frame, in map units
}

func newSiteLayout(servers []StatusServer, lang string, pad, aspect, minW float64) *siteLayout {
	maps := loadSiteMaps()
	home := siteCountries["IR"]
	L := &siteLayout{served: map[string]bool{}}
	perCountry := map[string]int{}
	for _, sv := range servers {
		code := flagCode(sv.Flag)
		c, ok := siteCountries[code]
		if !ok {
			continue
		}
		i := perCountry[code]
		perCountry[code]++
		L.served[code] = true
		// Two servers in one country: step the next ones aside a little.
		lat, lon := c.lat+1.5*float64(i)*math.Sin(float64(i)*2.1), c.lon+3.2*float64(i)*math.Cos(float64(i)*2.1)
		L.nodes = append(L.nodes, &siteMapNode{ID: sv.ID, Name: siteServerName(sv.Name, sv.Flag, lang), Up: sv.Up, lat: lat, lon: lon})
	}
	if len(L.nodes) == 0 {
		return nil
	}
	m := maps["europe"]
	for _, n := range L.nodes {
		if m == nil || !m.inside(n.lat, n.lon) {
			m = maps["world"]
			break
		}
	}
	if m == nil {
		return nil
	}
	L.m = m
	L.hx, L.hy = m.project(home.lat, home.lon)
	minX, minY, maxX, maxY := L.hx, L.hy, L.hx, L.hy
	for _, n := range L.nodes {
		n.x, n.y = m.project(n.lat, n.lon)
		minX, minY = math.Min(minX, n.x), math.Min(minY, n.y)
		maxX, maxY = math.Max(maxX, n.x), math.Max(maxY, n.y)
	}
	// The frame: every point with room around it, at a steady shape.
	minX, minY, maxX, maxY = minX-pad, minY-pad, maxX+pad, maxY+pad
	w, h := maxX-minX, maxY-minY
	if w < minW {
		minX -= (minW - w) / 2
		w = minW
	}
	if w/h > aspect {
		minY -= (w/aspect - h) / 2
		h = w / aspect
	} else {
		minX -= (h*aspect - w) / 2
		w = h * aspect
	}
	if w > m.W { // wider than the map: the whole width, cropped around the middle
		cy := minY + h/2
		w, h = m.W, m.W/aspect
		minX, minY = 0, cy-h/2
	}
	L.minX = math.Max(0, math.Min(minX, m.W-w))
	L.minY = math.Max(0, math.Min(minY, m.H-h))
	L.w, L.h = w, h
	return L
}

// siteMapSVG draws the map for these servers ("" when none can be placed).
func siteMapSVG(servers []StatusServer, lang, title string) string {
	L := newSiteLayout(servers, lang, 110, 1.37, 520)
	if L == nil {
		return ""
	}
	m, nodes, served, hx, hy := L.m, L.nodes, L.served, L.hx, L.hy
	minX, minY, w, h := L.minX, L.minY, L.w, L.h
	home := siteCountries["IR"]
	scale := w / 850 // labels and dots keep their size whatever the frame
	// Dots as one path per colour, each dot a relative move from the last
	// (about half the bytes of absolute ones).
	var land, lit, homeP dotPath
	for code, pts := range m.Dots {
		dst := &land
		switch {
		case code == "IR":
			dst = &homeP
		case served[code]:
			dst = &lit
		}
		for i := 0; i+1 < len(pts); i += 2 {
			x, y := pts[i], pts[i+1]
			if float64(x)/10 < minX-12 || float64(x)/10 > minX+w+12 || float64(y)/10 < minY-12 || float64(y)/10 > minY+h+12 {
				continue
			}
			dst.pts = append(dst.pts, [2]int32{x, y})
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="map" viewBox="%.1f %.1f %.1f %.1f" role="img" aria-labelledby="map-t" style="--dot:%.2f">`, minX, minY, w, h, m.Step*0.52)
	fmt.Fprintf(&b, `<title id="map-t">%s</title>`, html.EscapeString(title))
	fmt.Fprintf(&b, `<path class="land" d="%s"/><path class="land lit" d="%s"/><path class="land home" d="%s"/>`, land.d(), lit.d(), homeP.d())
	b.WriteString(`<g class="routes">`)
	for i, n := range nodes {
		d := siteArc(hx, hy, n.x, n.y)
		cls := "route"
		if !n.Up {
			cls += " upg"
		}
		fmt.Fprintf(&b, `<g class="%s" data-id="%s"><path class="wire" d="%s"/><path class="flow" d="%s"/>`, cls, html.EscapeString(n.ID), d, d)
		if n.Up {
			fmt.Fprintf(&b, `<circle class="pk" r="%.1f"><animateMotion dur="2.8s" repeatCount="indefinite" begin="-%.2fs" path="%s"/></circle>`, 3.2*scale, math.Mod(float64(i)*0.37, 2.8), d)
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</g><g class="nodes">`)
	for _, n := range nodes {
		cls := "node"
		if !n.Up {
			cls += " upg"
		}
		fmt.Fprintf(&b, `<g class="%s" data-id="%s" transform="translate(%.1f %.1f) scale(%.3f)"><circle class="halo" r="13"/><circle class="core" r="5.5"/></g>`,
			cls, html.EscapeString(n.ID), n.x, n.y, scale)
	}
	fmt.Fprintf(&b, `</g><g class="hub" transform="translate(%.1f %.1f) scale(%.3f)"><circle class="ring" r="20"/><circle class="core" r="8"/></g>`, hx, hy, scale)
	// Labels: above the dot, else below, else to a side, never on another.
	fs := 16 * scale
	var boxes []labelBox
	for _, n := range nodes {
		boxes = append(boxes, labelBox{n.x - 7*scale, n.y - 7*scale, n.x + 7*scale, n.y + 7*scale})
	}
	homeName := home.fa
	if lang != "fa" {
		homeName = home.en
	}
	boxes = append(boxes, labelBox{hx - 30*scale, hy - 22*scale, hx + 30*scale, hy + 48*scale})
	b.WriteString(`<g class="labels">`)
	for _, n := range nodes {
		tw := float64(len([]rune(n.Name))) * fs * 0.56
		var best labelBox
		var bx, by float64
		side := tw/2 + 16*scale
		for k, c := range [][2]float64{{0, -18 * scale}, {0, 30 * scale}, {-side, 6 * scale}, {side, 6 * scale}, {0, -36 * scale}, {0, 48 * scale}} {
			x, y := n.x+c[0], n.y+c[1]
			box := labelBox{x - tw/2, y - fs, x + tw/2, y + fs*0.3}
			free := true
			for _, o := range boxes {
				if box.hits(o) {
					free = false
					break
				}
			}
			if k == 0 || free {
				best, bx, by = box, x, y
			}
			if free {
				break
			}
		}
		boxes = append(boxes, best)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" style="font-size:%.1fpx">%s</text>`, bx, by, fs, html.EscapeString(n.Name))
	}
	fmt.Fprintf(&b, `<text class="home-label" x="%.1f" y="%.1f" text-anchor="middle" style="font-size:%.1fpx">%s</text>`, hx, hy+42*scale, 18*scale, html.EscapeString(homeName))
	b.WriteString(`</g></svg>`)
	return b.String()
}

// siteArc is the curved route from Iran to a server, bent upward.
func siteArc(x0, y0, x1, y1 float64) string {
	mx, my := (x0+x1)/2, (y0+y1)/2
	dx, dy := x1-x0, y1-y0
	l := math.Hypot(dx, dy)
	if l == 0 {
		return fmt.Sprintf("M%.1f %.1fL%.1f %.1f", x0, y0, x1, y1)
	}
	px, py := dy/l, -dx/l
	if py > 0 {
		px, py = -px, -py
	}
	bend := 0.22 * l
	return fmt.Sprintf("M%.1f %.1f Q%.1f %.1f %.1f %.1f", x0, y0, mx+px*bend, my+py*bend, x1, y1)
}

// dotPath draws dots (tenths of a unit) as one path: "M x y h0" for the
// first, then "m dx dy h0" from the one before.
type dotPath struct{ pts [][2]int32 }

func (p *dotPath) d() string {
	sort.Slice(p.pts, func(i, j int) bool {
		if p.pts[i][1] != p.pts[j][1] {
			return p.pts[i][1] < p.pts[j][1]
		}
		return p.pts[i][0] < p.pts[j][0]
	})
	var b strings.Builder
	num := func(v int32) string { // tenths, shortest form: 105 → "10.5", 120 → "12", -5 → "-.5"
		neg := v < 0
		if neg {
			v = -v
		}
		s := strconv.Itoa(int(v / 10))
		if v%10 != 0 {
			if s == "0" {
				s = ""
			}
			s += "." + strconv.Itoa(int(v%10))
		}
		if neg {
			return "-" + s
		}
		return s
	}
	var lx, ly int32
	for i, q := range p.pts {
		if i == 0 {
			b.WriteString("M" + num(q[0]) + " " + num(q[1]) + "h0")
		} else {
			dx, dy := num(q[0]-lx), num(q[1]-ly)
			b.WriteString("m" + dx)
			if !strings.HasPrefix(dy, "-") {
				b.WriteString(" ")
			}
			b.WriteString(dy + "h0")
		}
		lx, ly = q[0], q[1]
	}
	return b.String()
}
