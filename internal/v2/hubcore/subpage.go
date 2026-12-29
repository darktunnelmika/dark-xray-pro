package hubcore

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

// The customer page: opening the subscription link in a browser shows
// usage, time left, a QR code and one-tap buttons for common apps,
// instead of raw links. Apps keep getting their formats as before.

// wantsPage: a browser asked, not a VPN app.
func wantsPage(r *http.Request) bool {
	q := r.URL.Query()
	if q.Has("raw") || q.Get("format") != "" {
		return false
	}
	ua := strings.ToLower(r.UserAgent())
	if !strings.HasPrefix(ua, "mozilla/") {
		return false
	}
	for _, app := range []string{"v2ray", "hiddify", "happ", "streisand", "clash", "mihomo", "sing-box", "sfa", "sfi", "karing", "v2box", "nekobox", "foxray", "shadowrocket"} {
		if strings.Contains(ua, app) {
			return false
		}
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

type pageApp struct {
	Name, Platform, Link string
	Rec                  bool // suits the visitor's device
}

type pageData struct {
	Lang, Dir, Title, Email, Status, StatusClass string
	Used, Total, Left, ExpiresText, DaysText     string
	DaysUnit                                     string
	ExpClass                                     string // "", "warn" (3 days or less) or "bad" (ended)
	Seen, SeenClass                              string // last connection: "Online", "5 min ago", "Not connected yet"
	Percent                                      int
	SubURL                                       string
	Links                                        []pageLink
	Apps                                         []pageApp
	Announce, Support                            string
	Nonce                                        string
	Ring                                         int // stroke offset of the usage ring (0–100)
	OtherLang, OtherLangName                     string
	BotLink                                      string // t.me deep link that ties this service to the visitor's Telegram
	Seller                                       bool   // a sub-seller's customer: the support button reads "message the seller"
	T                                            map[string]string
	Accent                                       template.CSS // checked #rrggbb
	Logo                                         template.URL // checked data:image/… URL
}

type pageLink struct {
	Name, URL string
	I         int
}

var pageText = map[string]map[string]string{
	"fa": {"bot": "اتصال به ربات تلگرام", "botsub": "هشدار پایان حجم و زمان، تمدید و پشتیبانی", "qr": "QR", "rec": "پیشنهادی برای دستگاه شما", "other": "برنامه‌های دیگر", "usage": "مصرف", "hide": "بستن", "used": "مصرف‌شده", "left": "باقی‌مانده", "expires": "انقضا", "days": "روز مانده", "dayunit": "روز", "noexp": "بدون انقضا", "notstarted": "از اولین اتصال شروع می‌شود", "hours": "ساعت مانده", "at": "ساعت", "seen": "آخرین اتصال", "online": "آنلاین", "never": "هنوز وصل نشده", "justnow": "همین الان", "minago": "دقیقه پیش", "hourago": "ساعت پیش", "dayago": "روز پیش",
		"active": "فعال", "ended": "تمام‌شده", "disabled": "غیرفعال", "sub": "لینک اشتراک", "copy": "کپی", "copied": "کپی شد", "add": "افزودن به برنامه",
		"configs": "کانفیگ‌ها", "support": "پشتیبانی", "seller": "پیام به فروشنده", "sellersub": "خرید، تمدید و پشتیبانی", "scan": "این کد را با برنامهٔ VPN اسکن کنید", "of": "از", "unlimited": "نامحدود"},
	"en": {"bot": "Connect the Telegram bot", "botsub": "Alerts before it runs out, renewal and support", "qr": "QR", "rec": "Suggested for your device", "other": "Other apps", "usage": "Usage", "hide": "Close", "used": "Used", "left": "Remaining", "expires": "Expires", "days": "days left", "dayunit": "days", "noexp": "No expiry", "notstarted": "Starts at first connection", "hours": "hours left", "at": "at", "seen": "Last connection", "online": "Online", "never": "Not connected yet", "justnow": "just now", "minago": "min ago", "hourago": "hours ago", "dayago": "days ago",
		"active": "Active", "ended": "Ended", "disabled": "Disabled", "sub": "Subscription link", "copy": "Copy", "copied": "Copied", "add": "Add to an app",
		"configs": "Configs", "support": "Support", "seller": "Message the seller", "sellersub": "Buy, renew and support", "scan": "Scan this code with your VPN app", "of": "of", "unlimited": "Unlimited"},
}

func (s *Store) subPageData(ctx context.Context, email, subURL, lang string) (pageData, error) {
	var c Client
	var u Usage
	var lastSeen int64
	err := s.ro.QueryRowContext(ctx, `SELECT c.email,c.enabled,c.volume_bytes,c.expires_unix,c.duration_seconds,COALESCE(cu.up,0),COALESCE(cu.down,0),COALESCE(cu.first_seen_unix,0),COALESCE(cu.last_seen_unix,0)
FROM clients c LEFT JOIN client_usage cu ON cu.email=c.email WHERE c.email=?`, email).
		Scan(&c.Email, &c.Enabled, &c.VolumeBytes, &c.ExpiresUnix, &c.DurationSeconds, &u.Up, &u.Down, &u.FirstSeen, &lastSeen)
	if err != nil {
		return pageData{}, ErrNotFound
	}
	T := pageText[lang]
	set, _ := s.brandFor(ctx, email)
	shown := s.publicName(ctx, c.Email)
	d := pageData{Lang: lang, Dir: "rtl", Email: shown, Title: or2(set.Title, shown), SubURL: subURL, Announce: set.Announce, Support: set.SupportURL, T: T}
	if accentRE.MatchString(set.Accent) {
		d.Accent = template.CSS(set.Accent)
	}
	if validLogo(set.Logo) {
		d.Logo = template.URL(set.Logo)
	}
	if lang == "en" {
		d.Dir = "ltr"
	}
	used := u.Up + u.Down
	d.Used = gbText(used)
	left := Remaining(c, u)
	d.Left = gbText(left)
	d.Total = T["unlimited"]
	if c.VolumeBytes > 0 {
		d.Total = gbText(c.VolumeBytes)
		d.Percent = int(100 * float64(used) / float64(c.VolumeBytes))
		if d.Percent > 100 {
			d.Percent = 100
		}
	}
	now := s.now().Unix()
	exp := EffectiveExpiry(c, u)
	switch {
	case exp > 0:
		days := (exp - now + 86399) / 86400
		if days < 0 {
			days = 0
		}
		d.DaysText, d.DaysUnit = fmt.Sprint(days), T["days"]
		if left := exp - now; left > 0 && left < 86400 {
			d.DaysText, d.DaysUnit = fmt.Sprint((left+3599)/3600), T["hours"]
		}
		d.ExpiresText = expiryText(lang, exp)
		switch {
		case exp <= now:
			d.ExpClass = "bad"
		case exp-now <= 3*86400:
			d.ExpClass = "warn"
		}
	case c.DurationSeconds > 0:
		d.DaysText, d.DaysUnit = fmt.Sprint(c.DurationSeconds/86400), T["dayunit"]
		d.ExpiresText = T["notstarted"]
	default:
		d.DaysText, d.ExpiresText = "∞", T["noexp"]
	}
	var onlineAt int64
	_ = s.ro.QueryRowContext(ctx, `SELECT COALESCE(MAX(seen_unix),0) FROM online WHERE email=?`, c.Email).Scan(&onlineAt)
	d.Seen, d.SeenClass = seenText(T, now, max(lastSeen, onlineAt), onlineAt >= now-OnlineWindow)
	d.Status, d.StatusClass = T["active"], "good"
	if !c.Enabled {
		d.Status, d.StatusClass = T["disabled"], "bad"
	} else if left == 0 || (exp > 0 && exp <= now) {
		d.Status, d.StatusClass = T["ended"], "bad"
	}
	links, _, err := s.Subscription(ctx, email)
	if err == nil {
		for _, l := range links {
			if strings.Contains(l, "00000000-0000-0000-0000-000000000000@127.0.0.1") {
				continue
			}
			name := l
			if i := strings.LastIndex(l, "#"); i >= 0 {
				if n, err := url.PathUnescape(l[i+1:]); err == nil {
					name = n
				}
			} else if strings.HasPrefix(l, "vmess://") {
				name = "VMess"
			}
			d.Links = append(d.Links, pageLink{Name: name, URL: l, I: len(d.Links)})
		}
	}
	enc := url.QueryEscape(subURL)
	// With fragment on, apps that import Xray JSON get that format.
	xenc, xurl := enc, subURL
	if set.Fragment {
		xurl = subURL + "?format=xray"
		xenc = url.QueryEscape(xurl)
	}
	name := url.QueryEscape(d.Title)
	d.Apps = []pageApp{
		{"v2rayNG", "Android", "v2rayng://install-sub?url=" + xenc + "&name=" + name, false},
		{"Hiddify", "Android · iOS · Desktop", "hiddify://import/" + subURL + "#" + url.PathEscape(d.Title), false},
		{"Happ", "Android · iOS", "happ://add/" + xurl, false},
		{"Streisand", "iOS", "streisand://import/" + subURL + "#" + url.PathEscape(d.Title), false},
		{"V2Box", "iOS", "v2box://install-sub?url=" + enc + "&name=" + name, false},
		{"sing-box", "Android · iOS", "sing-box://import-remote-profile?url=" + url.QueryEscape(subURL+"?format=singbox") + "#" + url.PathEscape(d.Title), false},
		{"Clash Meta", "Android · Desktop", "clash://install-config?url=" + url.QueryEscape(subURL+"?format=clash") + "&name=" + name, false},
		{"Karing", "Android · iOS · Desktop", "karing://install-config?url=" + enc + "&name=" + name, false},
	}
	d.Ring = 100 - d.Percent
	if c.VolumeBytes <= 0 {
		d.Ring = 0
	}
	var seller string
	_ = s.ro.QueryRowContext(ctx, `SELECT rep_id FROM clients WHERE email=?`, email).Scan(&seller)
	// Only the seller's own bot: the main bot for the panel's customers, the
	// reseller's registered bot for a reseller's, and no bot button at all
	// when that reseller has none — a customer is never sent to the main bot
	// or to another reseller's.
	bot := s.BotUsernameFor(ctx, seller)
	if _, ok := tenantOfRep(seller); ok {
		bot = "" // a connected shop's customers are never sent to the panel's bots
	}
	if s.IsSubSeller(ctx, seller) || s.soldByOf(ctx, seller) != "" {
		d.Seller = true // the support button reads "message the seller" (see brandFor)
	}
	if bot != "" && botNameRE.MatchString(bot) {
		if i := strings.LastIndex(subURL, "/sub/"); i >= 0 {
			if tok := subURL[i+5:]; tgStartRE.MatchString(tok) {
				d.BotLink = "https://t.me/" + bot + "?start=" + tok
			}
		}
	}
	d.OtherLang, d.OtherLangName = "en", "English"
	if lang == "en" {
		d.OtherLang, d.OtherLangName = "fa", "فارسی"
	}
	return d, nil
}

// suggestApps puts the apps for the visitor's system first.
func suggestApps(apps []pageApp, ua string) []pageApp {
	ua = strings.ToLower(ua)
	os := ""
	switch {
	case strings.Contains(ua, "android"):
		os = "Android"
	case strings.Contains(ua, "iphone"), strings.Contains(ua, "ipad"):
		os = "iOS"
	case strings.Contains(ua, "windows"), strings.Contains(ua, "macintosh"), strings.Contains(ua, "linux"):
		os = "Desktop"
	}
	if os == "" {
		return apps
	}
	var rec, rest []pageApp
	for _, a := range apps {
		if strings.Contains(a.Platform, os) && len(rec) < 3 {
			a.Rec = true
			rec = append(rec, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(rec, rest...)
}

// configQR is the QR of one config on the page (?qr=1&cfg=N).
func (s *Store) configQR(ctx context.Context, w http.ResponseWriter, email string, n int) {
	d, err := s.subPageData(ctx, email, "", "fa")
	if err != nil || n < 0 || n >= len(d.Links) {
		http.NotFound(w, nil)
		return
	}
	serveSubQR(w, d.Links[n].URL)
}

func or2(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func pageLang(r *http.Request) string {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "en") || r.URL.Query().Get("lang") == "en" {
		return "en"
	}
	return "fa"
}

func (s *Store) serveSubPage(w http.ResponseWriter, r *http.Request, email, subURL string) {
	d, err := s.subPageData(r.Context(), email, subURL, pageLang(r))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	nb := make([]byte, 16)
	_, _ = rand.Read(nb)
	d.Nonce = base64.StdEncoding.EncodeToString(nb)
	d.Apps = suggestApps(d.Apps, r.UserAgent())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; font-src 'self'; script-src 'nonce-"+d.Nonce+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = subPageTmpl.Execute(w, d)
}

func serveSubQR(w http.ResponseWriter, subURL string) {
	png, err := qrcode.Encode(subURL, qrcode.Medium, 320)
	if err != nil {
		http.Error(w, "qr", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

var subPageTmpl = template.Must(template.New("sub").Funcs(template.FuncMap{"safeURL": func(s string) template.URL { return template.URL(s) }}).Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}" dir="{{.Dir}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="dark"><meta name="robots" content="noindex"><title>{{.Title}}</title>
<style>
@font-face{font-family:"Dark Latin";src:url("/app/inter-regular.woff") format("woff");font-weight:100 500;font-display:swap}
@font-face{font-family:"Dark Latin";src:url("/app/inter-semibold.woff") format("woff");font-weight:600 900;font-display:swap}
@font-face{font-family:"Dark Fa";src:url("/app/vazir-regular.woff2") format("woff2");font-weight:100 500;font-display:swap}
@font-face{font-family:"Dark Fa";src:url("/app/vazir-bold.woff2") format("woff2");font-weight:600 700;font-display:swap}
@font-face{font-family:"Dark Fa";src:url("/app/vazir-extrabold.woff2") format("woff2");font-weight:800 900;font-display:swap}
:root{--bg:#05070b;--glass:#0a0f16e6;--line:#18222f;--text:#e8f0f7;--muted:#7d8a9c;--cyan:#28f7a0;--violet:#b36cff;--good:#28f7a0;--bad:#ff415d;--warn:#ff7a59}
{{if .Accent}}:root{--cyan:{{.Accent}};--violet:{{.Accent}}}{{end}}
.logo{width:44px;height:44px;border-radius:12px;object-fit:contain;flex:none}
*{box-sizing:border-box}html,body{overflow-x:hidden}body{margin:0;min-height:100vh;background:radial-gradient(900px 420px at 50% -10%,rgb(40 247 160/.10),transparent 60%),radial-gradient(rgb(139 151 180/.14) 1px,transparent 1.4px) 0 0/22px 22px,var(--bg);
color:var(--text);font:15px/1.7 "Dark Latin","Dark Fa","Segoe UI",Tahoma,system-ui,sans-serif;padding:20px 14px 40px}
.wrap{max-width:560px;margin:0 auto;display:grid;gap:14px;grid-template-columns:minmax(0,1fr)}.wrap>*{min-width:0}
.card{background:var(--glass);border:1px solid var(--line);border-radius:10px;padding:16px;box-shadow:none}
h1{margin:0;font-size:22px}.row{display:flex;gap:10px;align-items:center;flex-wrap:wrap}.sp{flex:1}
.badge{font-size:12px;padding:3px 12px;border-radius:99px;border:1px solid currentColor}.good{color:var(--good)}.bad{color:var(--bad)}.warn{color:var(--warn)}
.muted{color:var(--muted);font-size:13px}.big{font-size:26px;font-weight:700;text-shadow:0 0 18px rgb(40 247 160/.35);white-space:nowrap}.big small{font-size:13px;font-weight:500;color:var(--muted);text-shadow:none}
.grid{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:10px}.stat{background:rgb(255 255 255/.03);border:1px solid var(--line);border-radius:14px;padding:12px}
.bar{height:8px;border-radius:99px;background:rgb(255 255 255/.06);overflow:hidden;margin-top:10px}.bar i{display:block;height:100%;border-radius:inherit;background:linear-gradient(90deg,var(--violet),var(--cyan));box-shadow:0 0 12px var(--cyan)}
.qr{display:block;margin:6px auto;width:220px;height:220px;border-radius:14px;background:#fff;padding:8px}
code{display:block;direction:ltr;text-align:left;word-break:break-all;font-size:12px;background:rgb(0 0 0/.3);border-radius:10px;padding:10px}
button,.btn{appearance:none;border:1px solid var(--line);background:rgb(255 255 255/.05);color:var(--text);border-radius:12px;padding:9px 14px;font:inherit;cursor:pointer;text-decoration:none;display:inline-flex;gap:6px;align-items:center}
.btn.app{justify-content:space-between;width:100%}.apps{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:8px}
.primary{background:linear-gradient(90deg,rgb(179 108 255/.35),rgb(40 247 160/.35));border-color:rgb(40 247 160/.5)}
.cfg{display:flex;gap:8px;align-items:center;padding:8px 0;border-bottom:1px solid var(--line)}.cfg:last-child{border:0}.cfg span{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.ann{border-color:rgb(255 198 92/.4);color:var(--warn);white-space:pre-wrap}
@media(max-width:420px){.apps{grid-template-columns:1fr}}
.hero{display:grid;grid-template-columns:auto minmax(0,1fr);gap:18px;align-items:center}
.ring{position:relative;width:118px;height:118px}.ring svg{width:100%;height:100%;transform:rotate(-90deg)}
.ring .tr{stroke:rgb(255 255 255/.07)}.ring .fg{stroke:url(#g);stroke-linecap:round;filter:drop-shadow(0 0 6px var(--cyan))}
.ring .c{position:absolute;inset:0;display:grid;place-content:center;text-align:center;line-height:1.2}.ring .c b{font-size:20px}.ring .c span{font-size:11px;color:var(--muted)}
.kv{display:grid;gap:6px}.kv div{display:flex;justify-content:space-between;gap:10px;border-bottom:1px dashed var(--line);padding-bottom:6px}.kv div:last-child{border:0}
.kv b{white-space:nowrap}.lang{color:var(--muted);font-size:13px;text-decoration:none}
.rec{border-color:rgb(40 247 160/.55);box-shadow:0 0 18px -8px var(--cyan)}.lbl{font-size:12px;color:var(--muted);margin:12px 0 6px}
.cqr{display:none;margin:8px auto 4px;width:200px;height:200px;border-radius:12px;background:#fff;padding:6px}.cfg.open .cqr{display:block}.cfg{flex-wrap:wrap}
@media(max-width:400px){.hero{grid-template-columns:1fr;justify-items:center}.kv{width:100%}}
#splash{position:fixed;inset:0;width:100%;height:100%;z-index:99;background:#03050a;transition:opacity .4s ease}#splash.out{opacity:0;pointer-events:none}
</style></head><body><canvas id="splash" aria-hidden="true"></canvas><script nonce="{{.Nonce}}">
(function(){var c=document.getElementById("splash"),seen=false;try{seen=sessionStorage.getItem("splash")==="1";sessionStorage.setItem("splash","1")}catch(e){}
if(seen||!c.getContext||matchMedia("(prefers-reduced-motion: reduce)").matches){c.remove();return}
var x=c.getContext("2d"),T=Math.PI*2,I="40,247,160",K="75,185,255",W,H,D,s,cells,done=false;
function glow(a,b,r,col,o){var g=x.createRadialGradient(a,b,0,a,b,r);g.addColorStop(0,"rgba("+col+","+o+")");g.addColorStop(1,"rgba("+col+",0)");x.fillStyle=g;x.fillRect(a-r,b-r,2*r,2*r)}
function rs(){D=Math.min(window.devicePixelRatio||1,2);W=innerWidth;H=innerHeight;c.width=W*D;c.height=H*D;x.setTransform(D,0,0,D,0,0);s=Math.max(17,Math.min(26,Math.min(W,H)/22));var hx=s*1.5,hy=s*Math.sqrt(3);cells=[];
for(var i=-1;i<W/hx+1;i++)for(var j=-1;j<H/hy+1;j++){var a=i*hx,b=j*hy+(i%2?hy/2:0);cells.push([a,b,Math.hypot(a-W/2,b-H/2)])}}
function draw(u){x.globalCompositeOperation="source-over";x.fillStyle="#03050a";x.fillRect(0,0,W,H);x.globalCompositeOperation="lighter";glow(W/2,H/2,Math.max(W,H)*.6,I,.07);var k=s/17;
for(var n=0;n<cells.length;n++){var p=cells[n],d=p[2]/k,w=Math.pow(.5+.5*Math.cos(d/38-u*T*2),6),w2=Math.pow(.5+.5*Math.cos(d/90+u*T),3);
x.strokeStyle="rgba("+(w>.5?I:K)+","+(.07+.8*w+.12*w2)+")";x.lineWidth=.8+w*1.2;x.beginPath();for(var q=0;q<=6;q++){var an=q*T/6,px=p[0]+Math.cos(an)*(s-2),py=p[1]+Math.sin(an)*(s-2);q?x.lineTo(px,py):x.moveTo(px,py)}x.stroke();
if(w>.75){x.fillStyle="rgba("+I+","+(w-.75)*1.1+")";x.fill()}}glow(W/2,H/2,46*k,"255,255,255",.55)}
function fin(){if(done)return;done=true;c.classList.add("out");setTimeout(function(){c.remove()},450)}
addEventListener("resize",rs);rs();setTimeout(fin,1300);(function loop(t){if(c.isConnected){draw((t/4000)%1);requestAnimationFrame(loop)}})(0)})();
</script><div class="wrap">
<div class="row"><a class="lang" href="?lang={{.OtherLang}}">🌐 {{.OtherLangName}}</a></div>
<div class="card"><div class="row">{{if .Logo}}<img class="logo" src="{{.Logo}}" alt="">{{end}}<h1>{{.Title}}</h1><span class="sp"></span><span class="badge {{.StatusClass}}">{{.Status}}</span></div>
{{if ne .Title .Email}}<div class="muted">{{.Email}}</div>{{end}}</div>
{{if .Announce}}<div class="card ann">{{.Announce}}</div>{{end}}
<div class="card hero">
<div class="ring"><svg viewBox="0 0 36 36"><defs><linearGradient id="g"><stop offset="0" stop-color="var(--violet)"/><stop offset="1" stop-color="var(--cyan)"/></linearGradient></defs>
<circle class="tr" cx="18" cy="18" r="15.9" fill="none" stroke-width="3"/><circle class="fg" cx="18" cy="18" r="15.9" fill="none" stroke-width="3" pathLength="100" stroke-dasharray="100" stroke-dashoffset="{{.Ring}}"/></svg>
<div class="c"><b><bdi>{{.Left}}</bdi></b><span>{{index .T "left"}}</span></div></div>
<div class="kv">
<div><span class="muted">{{index .T "used"}}</span><b><bdi>{{.Used}}</bdi> <small class="muted">{{index .T "of"}} <bdi>{{.Total}}</bdi></small></b></div>
<div><span class="muted">{{index .T "expires"}}</span><b class="{{.ExpClass}}"><bdi>{{.DaysText}}</bdi> <small class="muted">{{.DaysUnit}}</small></b></div>
<div><span class="muted"></span><span class="muted"><bdi>{{.ExpiresText}}</bdi></span></div>
<div><span class="muted">{{index .T "seen"}}</span><b class="{{.SeenClass}}"><bdi>{{.Seen}}</bdi></b></div>
</div></div>
{{if .BotLink}}<a class="btn app rec" href="{{safeURL .BotLink}}"><span>🤖 {{index .T "bot"}}</span><span class="muted">{{index .T "botsub"}}</span></a>{{end}}
<div class="card"><b>{{index .T "add"}}</b>
{{$rec := false}}{{range .Apps}}{{if .Rec}}{{$rec = true}}{{end}}{{end}}
{{if $rec}}<div class="lbl">{{index .T "rec"}}</div><div class="apps">{{range .Apps}}{{if .Rec}}<a class="btn app rec" href="{{safeURL .Link}}"><span>{{.Name}}</span><span class="muted">{{.Platform}}</span></a>{{end}}{{end}}</div><div class="lbl">{{index .T "other"}}</div>{{end}}
<div class="apps"{{if not $rec}} style="margin-top:10px"{{end}}>{{range .Apps}}{{if not .Rec}}<a class="btn app" href="{{safeURL .Link}}"><span>{{.Name}}</span><span class="muted">{{.Platform}}</span></a>{{end}}{{end}}</div></div>
<div class="card"><div class="row"><b>{{index .T "sub"}}</b><span class="sp"></span><button class="primary" data-copy="{{.SubURL}}">{{index .T "copy"}}</button></div>
<img class="qr" src="?qr=1" alt="QR"><div class="muted" style="text-align:center">{{index .T "scan"}}</div><code>{{.SubURL}}</code></div>
{{if .Links}}<div class="card"><b>{{index .T "configs"}}</b>{{range .Links}}<div class="cfg"><span dir="ltr">{{.Name}}</span><button data-qr>{{index $.T "qr"}}</button><button data-copy="{{.URL}}">{{index $.T "copy"}}</button><img class="cqr" alt="QR" loading="lazy" data-src="?qr=1&amp;cfg={{.I}}"></div>{{end}}</div>{{end}}
{{if .Support}}{{if .Seller}}<a class="btn app rec" href="{{safeURL .Support}}"><span>💬 {{index .T "seller"}}</span><span class="muted">{{index .T "sellersub"}}</span></a>{{else}}<a class="btn" href="{{safeURL .Support}}">💬 {{index .T "support"}}</a>{{end}}{{end}}
</div><script nonce="{{.Nonce}}">
document.addEventListener("click",function(e){var q=e.target.closest("[data-qr]");if(q){var r=q.parentNode,im=r.querySelector(".cqr");if(!im.src)im.src=im.getAttribute("data-src");r.classList.toggle("open");return;}
var b=e.target.closest("[data-copy]");if(!b)return;var v=b.getAttribute("data-copy"),t=b.textContent;
(navigator.clipboard?navigator.clipboard.writeText(v):Promise.reject()).catch(function(){var a=document.createElement("textarea");a.value=v;document.body.appendChild(a);a.select();document.execCommand("copy");a.remove();})
.finally(function(){b.textContent={{index .T "copied"}};setTimeout(function(){b.textContent=t},1500)});});
</script></body></html>`))

var accentRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

var (
	botNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)
	tgStartRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`) // Telegram's limit for a start parameter
)

// validLogo accepts a small inline image (the page's CSP only allows data:
// images, so no third party ever sees a customer open their page).
func validLogo(v string) bool {
	if v == "" || len(v) > 200000 {
		return false
	}
	for _, p := range []string{"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/webp;base64,", "data:image/svg+xml;base64,"} {
		if strings.HasPrefix(v, p) {
			_, err := base64.StdEncoding.DecodeString(v[len(p):])
			return err == nil
		}
	}
	return false
}

// expiryText is when a service ends, on Tehran's clock: the Persian
// calendar date and the time for Persian readers, the ISO date otherwise.
func expiryText(lang string, exp int64) string {
	t := time.Unix(exp, 0).In(panelTZ)
	if lang == "fa" {
		return jalaliDate(exp) + " " + pageText["fa"]["at"] + " " + t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// seenText says when the client last used the service.
func seenText(T map[string]string, now, last int64, online bool) (string, string) {
	switch ago := now - last; {
	case online:
		return "🟢 " + T["online"], "good"
	case last <= 0:
		return T["never"], ""
	case ago < 60:
		return T["justnow"], ""
	case ago < 3600:
		return fmt.Sprint(ago/60) + " " + T["minago"], ""
	case ago < 86400:
		return fmt.Sprint(ago/3600) + " " + T["hourago"], ""
	default:
		return fmt.Sprint(ago/86400) + " " + T["dayago"], ""
	}
}
