package hubcore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The Telegram Mini App is the customer store inside the bot: services
// with usage and links, the catalog, orders, and linking an existing
// subscription. It is served next to /sub (the public address) under
// /app/. Every API call carries Telegram's signed initData, checked
// against the bot token, so the chat id is trusted without any login.

//go:embed miniapp
var miniappFS embed.FS

// The store's fonts are WOFF and WOFF2 (Persian: Vazirmatn); nosniff needs the right type.
func init() {
	_ = mime.AddExtensionType(".woff", "font/woff")
	_ = mime.AddExtensionType(".woff2", "font/woff2")
}

var tgToken, miniBase string

// invoiceLinker makes Telegram Stars invoice links (set by the bot).
var invoiceLinker func(ctx context.Context, title, desc, payload string, stars int64) (string, error)

// SetInvoiceLinker lets the Mini App sell for Stars.
func SetInvoiceLinker(f func(ctx context.Context, title, desc, payload string, stars int64) (string, error)) {
	invoiceLinker = f
}

// SetPublicBase is the public subscription address (links in the Mini App).
func SetPublicBase(b string) { miniBase = strings.TrimRight(b, "/") }

// SetTelegramToken enables the Mini App API (the bot token signs initData).
func SetTelegramToken(tok string) { tgToken = strings.TrimSpace(tok) }

// TgUser is the Telegram user a verified initData names.
type TgUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
	Lang      string `json:"language_code"`
}

var errInitData = errors.New("telegram init data rejected")

// VerifyInitData checks Telegram WebApp initData (HMAC-SHA256 with the
// key HMAC("WebAppData", bot token)) and its age.
func VerifyInitData(initData, botToken string, now time.Time, maxAge time.Duration) (TgUser, error) {
	if botToken == "" || initData == "" {
		return TgUser{}, errInitData
	}
	q, err := url.ParseQuery(initData)
	if err != nil {
		return TgUser{}, errInitData
	}
	hash := q.Get("hash")
	q.Del("hash")
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+q.Get(k))
	}
	km := hmac.New(sha256.New, []byte("WebAppData"))
	km.Write([]byte(botToken))
	m := hmac.New(sha256.New, km.Sum(nil))
	m.Write([]byte(strings.Join(lines, "\n")))
	want := hex.EncodeToString(m.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(strings.ToLower(hash))) {
		return TgUser{}, errInitData
	}
	at, _ := strconv.ParseInt(q.Get("auth_date"), 10, 64)
	if at == 0 || now.Sub(time.Unix(at, 0)) > maxAge {
		return TgUser{}, fmt.Errorf("%w: expired — reopen the app from the bot", errInitData)
	}
	var u TgUser
	if json.Unmarshal([]byte(q.Get("user")), &u) != nil || u.ID == 0 {
		return TgUser{}, errInitData
	}
	return u, nil
}

// MiniAppService is one of the customer's services.
type MiniAppService struct {
	Email     string  `json:"email"`
	Enabled   bool    `json:"enabled"`
	Status    string  `json:"status"` // active | ended | expired | disabled
	Used      int64   `json:"used"`
	Total     int64   `json:"total"` // -1 = unlimited
	Until     int64   `json:"until"` // 0 = no expiry yet
	DaysOnUse int64   `json:"days_on_use"`
	Online    bool    `json:"online"`
	SubURL    string  `json:"sub_url"`
	Days      []int64 `json:"days"`             // last 7 days of traffic, oldest first
	Paused    bool    `json:"paused,omitempty"` // turned off by the customer (custpause.go)
}

type miniOrder struct {
	ID      int64  `json:"id"`
	Product string `json:"product"`
	Amount  int64  `json:"amount"`
	Status  string `json:"status"`
	Renew   string `json:"renew"`
	Created int64  `json:"created"`
	// NeedsReceipt: a card order that still waits for its receipt photo.
	NeedsReceipt bool `json:"needs_receipt"`
}

func (s *Store) miniServices(ctx context.Context, chat int64, subBase, seller string) ([]MiniAppService, error) {
	emails, err := s.TgClients(ctx, chat)
	if seller != "" {
		emails, err = s.TgClientsOf(ctx, chat, seller)
	}
	if err != nil {
		return nil, err
	}
	now := s.now().Unix()
	out := []MiniAppService{}
	for _, e := range emails {
		c, err := s.ClientByEmail(ctx, e)
		if err != nil {
			continue
		}
		sv := MiniAppService{Email: c.Email, Enabled: c.Enabled, Used: c.Usage.Up + c.Usage.Down, Total: c.VolumeBytes,
			Until: c.EffectiveUntil, Online: c.Online, SubURL: strings.TrimRight(s.SubBaseFor(ctx, c.Email, subBase), "/") + "/sub/" + c.SubToken, Status: "active"}
		if c.EffectiveUntil == 0 {
			sv.DaysOnUse = c.DurationSeconds / 86400
		}
		if d, err := s.ClientDailyUsage(ctx, c.Email, 7); err == nil {
			for _, x := range d {
				sv.Days = append(sv.Days, x.Up+x.Down)
			}
		}
		switch {
		case !c.Enabled:
			sv.Status = "disabled"
			if s.CustomerPaused(ctx, c.Email) {
				sv.Status, sv.Paused = "paused", true
			}
		case c.Remaining == 0:
			sv.Status = "ended"
		case c.EffectiveUntil > 0 && c.EffectiveUntil <= now:
			sv.Status = "expired"
		}
		out = append(out, sv)
	}
	return out, nil
}

// miniOrders are the chat's orders in this store only: a reseller's mini
// app never lists (or lets anyone act on) orders from another bot.
func (s *Store) miniOrders(ctx context.Context, chat int64, seller string) ([]miniOrder, error) {
	rows, err := s.ro.QueryContext(ctx, `SELECT o.id,COALESCE(p.name,o.product_id),o.amount,o.status,CASE WHEN o.renew=1 THEN o.client_email ELSE '' END,o.created_unix,
o.status='pending' AND o.receipt='' AND o.method='manual' AND o.amount>0
FROM orders o LEFT JOIN products p ON p.id=o.product_id WHERE o.buyer=? AND o.seller=? ORDER BY o.id DESC LIMIT 30`, TgBuyer(chat), seller)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []miniOrder{}
	for rows.Next() {
		var o miniOrder
		if err := rows.Scan(&o.ID, &o.Product, &o.Amount, &o.Status, &o.Renew, &o.Created, &o.NeedsReceipt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// MiniAppURL is where the bot opens the store ("" = off): the owner's
// address, or <sub base>/app/ when the public address is HTTPS.
func (s *Store) MiniAppURL(ctx context.Context, subBase string) string {
	if s.Setting(ctx, "miniapp") != "1" {
		return ""
	}
	if u := s.Setting(ctx, "miniapp_url"); u != "" {
		return u
	}
	if strings.HasPrefix(subBase, "https://") {
		return strings.TrimRight(subBase, "/") + "/app/"
	}
	return ""
}

// registerMiniApp adds /app/ to the public mux.
func registerMiniApp(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("GET /app/healthz", s.healthz) // the server's own watchdog (healthz.go)
	base := func(r *http.Request) string {
		if miniBase != "" {
			return miniBase
		}
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		return scheme + "://" + r.Host
	}
	mux.Handle("GET /app/", http.StripPrefix("/app/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' https://telegram.org; style-src 'self'; img-src 'self' data: https://t.me; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		serveMiniStatic(w, r, r.URL.Path) // gzipped, with an ETag, kept by the phone (miniappstatic.go)
	})))
	// sellerOf is filled per request by user(): "" for the main bot, a
	// reseller id when the Mini App was opened from that reseller's bot
	// (Telegram signs the data with the bot's own token).
	user := func(w http.ResponseWriter, r *http.Request) (TgUser, bool) {
		u, seller, err := s.verifyMiniUser(r.Context(), r.Header.Get("X-Init-Data"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return TgUser{}, false
		}
		if !s.MiniAppOn(r.Context(), seller) {
			http.Error(w, "the store is closed", http.StatusServiceUnavailable)
			return TgUser{}, false
		}
		if s.TgBanned(r.Context(), seller, u.ID) {
			http.Error(w, "⛔️ دسترسی شما به این فروشگاه محدود شده است.", http.StatusForbidden)
			return TgUser{}, false
		}
		_ = s.TgTouch(r.Context(), u.ID, u.FirstName, u.Username)
		*r = *r.WithContext(context.WithValue(r.Context(), miniSellerKey{}, seller))
		return u, true
	}
	sellerOf := func(r *http.Request) string { v, _ := r.Context().Value(miniSellerKey{}).(string); return v }
	mine := func(r *http.Request, chat int64) ([]string, error) {
		if sl := sellerOf(r); sl != "" {
			return s.TgClientsOf(r.Context(), chat, sl)
		}
		return s.TgClients(r.Context(), chat)
	}
	owner := Principal{User: "miniapp", Role: "owner"}
	registerMiniAdmin(mux, s, base) // management for resellers and the owner (miniadmin.go)
	registerDarkPay(mux, s)         // the DarkPay phone and payment status (darkpayhttp.go)
	mux.HandleFunc("GET /app/api/me", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		seller := sellerOf(r)
		services, err := s.miniServices(r.Context(), u.ID, base(r), seller)
		if err != nil {
			reply(w, nil, err)
			return
		}
		orders, err := s.miniOrders(r.Context(), u.ID, seller)
		if err != nil {
			reply(w, nil, err)
			return
		}
		all, err := s.Products(r.Context(), owner, true)
		if err != nil {
			reply(w, nil, err)
			return
		}
		products := []Product{}
		for _, p := range all {
			if p.Seller == seller {
				p.Inbounds = nil // internal
				products = append(products, p)
			}
		}
		ss := s.SubSettings(r.Context())
		out := map[string]any{"user": u, "services": services, "orders": orders, "products": products,
			"pay_text": s.Setting(r.Context(), "tg_pay_text"), "support": ss.SupportURL, "title": ss.Title, "announce": ss.Announce,
			"stars": invoiceLinker != nil && seller == "", "wallet": 0, "bot": s.Setting(r.Context(), "tg_username"),
			"toman": s.TomanBalance(r.Context(), seller, u.ID), "accent": ss.Accent, "logo": ss.Logo, "shop_text": s.ShopText(r.Context(), seller), "theme": s.StoreTheme(r.Context(), seller),
			"look": s.AppLookFor(r.Context(), seller)}
		if seller == "" {
			out["wallet"] = s.WalletBalance(r.Context(), u.ID)
		} else {
			// The reseller's own brand, bot and support (never the panel's
			// own name, as in the bot); Stars, trials and referrals belong
			// to the main store.
			b := s.RepBrand(r.Context(), seller)
			out["title"] = b.Title
			out["reseller"] = true
			out["announce"], out["support"], out["accent"], out["logo"] = b.Announce, b.SupportURL, b.Accent, b.Logo
			out["bot"] = s.RepBotOf(r.Context(), seller).Username
			out["pay_text"] = ""
		}
		if c := s.CardFor(r.Context(), seller); c.Number != "" {
			out["card"] = c
		}
		if tp := s.TrialPolicyFor(r.Context(), seller); tp.Enabled && !s.TrialUsed(r.Context(), seller, u.ID) {
			out["trial"] = map[string]int64{"gb": tp.GB, "mb": tp.MB, "hours": tp.Hours}
		}
		if rp := s.ReferralPolicy(r.Context()); seller == "" && rp.Enabled {
			if sum, err := s.ReferralSummary(r.Context(), u.ID); err == nil {
				out["referral"] = map[string]any{"code": sum.Code, "invited": sum.Invited, "earned": sum.Earned, "percent": rp.Percent, "fixed": rp.Fixed, "first_only": rp.FirstOnly,
					"invitee_percent": rp.InviteePercent, "bonus_gb": rp.BonusGB, "gift": s.InviteGift(r.Context(), u.ID)}
			}
		}
		reply(w, out, nil)
	})
	mux.HandleFunc("POST /app/api/order", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			Product string `json:"product"`
			Renew   string `json:"renew"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Renew != "" {
			list, _ := mine(r, u.ID)
			found := false
			for _, e := range list {
				found = found || e == in.Renew
			}
			if !found {
				http.Error(w, "not your service", http.StatusForbidden)
				return
			}
		}
		// One open order per product at a time keeps double taps harmless.
		var open int64
		_ = s.ro.QueryRowContext(r.Context(), `SELECT id FROM orders WHERE buyer=? AND seller=? AND product_id=? AND client_email=? AND status='pending' ORDER BY id DESC LIMIT 1`,
			TgBuyer(u.ID), sellerOf(r), in.Product, in.Renew).Scan(&open)
		if open > 0 {
			reply(w, s.miniPayInfo(r.Context(), sellerOf(r), u.ID, open, map[string]any{"id": open, "existing": true}), nil)
			return
		}
		if !s.productOf(r.Context(), in.Product, sellerOf(r)) {
			http.Error(w, "this plan is not sold here", http.StatusForbidden)
			return
		}
		id, err := s.CreateOrder(r.Context(), owner, in.Product, TgBuyer(u.ID), in.Renew, "mini app")
		if err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, s.miniPayInfo(r.Context(), sellerOf(r), u.ID, id, map[string]any{"id": id}), nil)
	})
	// The customer's own volume and days (customplan.go).
	mux.HandleFunc("GET /app/api/custom", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := user(w, r); !ok {
			return
		}
		c := s.CustomPlanFor(r.Context(), sellerOf(r))
		if !c.Enabled || (sellerOf(r) != "" && s.IsSubSeller(r.Context(), sellerOf(r))) {
			reply(w, map[string]any{"enabled": false}, nil)
			return
		}
		reply(w, c, nil)
	})
	mux.HandleFunc("POST /app/api/custom", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			GB    int64  `json:"gb"`
			Days  int64  `json:"days"`
			Renew string `json:"renew"`
			Quote bool   `json:"quote"` // only the product: the app then pays it like any plan
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Renew != "" {
			list, _ := mine(r, u.ID)
			found := false
			for _, e := range list {
				found = found || e == in.Renew
			}
			if !found {
				http.Error(w, "not your service", http.StatusForbidden)
				return
			}
		}
		p, err := s.CustomProduct(r.Context(), sellerOf(r), in.GB, in.Days)
		if err != nil {
			http.Error(w, "این حجم یا مدت مجاز نیست.", http.StatusBadRequest)
			return
		}
		if in.Quote {
			p.Inbounds = nil
			reply(w, p, nil)
			return
		}
		var open int64
		_ = s.ro.QueryRowContext(r.Context(), `SELECT id FROM orders WHERE buyer=? AND seller=? AND product_id=? AND client_email=? AND status='pending' ORDER BY id DESC LIMIT 1`,
			TgBuyer(u.ID), sellerOf(r), p.ID, in.Renew).Scan(&open)
		if open == 0 {
			if open, err = s.CreateOrder(r.Context(), owner, p.ID, TgBuyer(u.ID), in.Renew, "mini app (custom)"); err != nil {
				reply(w, nil, err)
				return
			}
		}
		out := s.miniPayInfo(r.Context(), sellerOf(r), u.ID, open, map[string]any{"id": open})
		out["product"] = p
		reply(w, out, nil)
	})
	// The customer's choice of countries for one of its services (subnodes.go).
	owns := func(r *http.Request, chat int64, email string) bool {
		list, _ := mine(r, chat)
		return email != "" && slices.Contains(list, email)
	}
	mux.HandleFunc("GET /app/api/servers", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		email := r.URL.Query().Get("service")
		if !owns(r, u.ID, email) {
			http.Error(w, "not your service", http.StatusForbidden)
			return
		}
		nodes, err := s.SubNodes(r.Context(), email)
		reply(w, map[string]any{"servers": nodes}, err)
	})
	mux.HandleFunc("POST /app/api/servers", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			Service string   `json:"service"`
			Hidden  []string `json:"hidden"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !owns(r, u.ID, in.Service) {
			http.Error(w, "not your service", http.StatusForbidden)
			return
		}
		if len(in.Hidden) > 200 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := s.PutSubHidden(r.Context(), in.Service, in.Hidden); err != nil {
			http.Error(w, "حداقل یک کشور باید روشن بماند.", http.StatusBadRequest)
			return
		}
		reply(w, map[string]any{"ok": true}, nil)
	})
	// The live server status (statuspage.go), polled every few seconds while
	// the page is open: checked like every call, without writing anything.
	mux.HandleFunc("GET /app/api/status", func(w http.ResponseWriter, r *http.Request) {
		u, seller, err := s.verifyMiniUser(r.Context(), r.Header.Get("X-Init-Data"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if !s.MiniAppOn(r.Context(), seller) {
			http.Error(w, "the store is closed", http.StatusServiceUnavailable)
			return
		}
		if s.TgBanned(r.Context(), seller, u.ID) {
			http.Error(w, "⛔️ دسترسی شما به این فروشگاه محدود شده است.", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		reply(w, s.StatusFor(r.Context(), seller, u.ID), nil)
	})
	// The customer's own on/off for one service (custpause.go).
	mux.HandleFunc("POST /app/api/service/power", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			Service string `json:"service"`
			On      bool   `json:"on"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !owns(r, u.ID, in.Service) {
			http.Error(w, "not your service", http.StatusForbidden)
			return
		}
		if err := s.CustomerSetOn(r.Context(), in.Service, in.On); err != nil {
			http.Error(w, "این سرویس را پشتیبانی خاموش کرده است؛ برای روشن کردن با پشتیبانی در تماس باشید.", http.StatusForbidden)
			return
		}
		reply(w, map[string]any{"ok": true}, nil)
	})
	// The daily wheel of fortune (wheel.go).
	mux.HandleFunc("GET /app/api/wheel", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		reply(w, s.WheelStatus(r.Context(), sellerOf(r), u.ID), nil)
	})
	mux.HandleFunc("POST /app/api/wheel/spin", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		sp, err := s.SpinWheel(r.Context(), sellerOf(r), u.ID)
		switch {
		case err == nil:
			reply(w, sp, nil)
		case errors.Is(err, ErrSpun):
			http.Error(w, "امروز گردونه را چرخانده‌اید؛ فردا دوباره سر بزنید.", http.StatusConflict)
		case errors.Is(err, ErrNotFound):
			http.Error(w, "گردونه فعلاً خاموش است.", http.StatusNotFound)
		case strings.Contains(err.Error(), "buy a service"):
			http.Error(w, "برای چرخاندن گردونه اول یک سرویس بخرید.", http.StatusForbidden)
		case strings.Contains(err.Error(), "all given"):
			http.Error(w, "جایزه‌های امروز تمام شد؛ فردا دوباره سر بزنید.", http.StatusForbidden)
		default:
			http.Error(w, "چرخاندن ممکن نشد؛ کمی بعد دوباره امتحان کنید.", http.StatusBadRequest)
		}
	})
	// A discount code, checked and held for the buyer's next order of this plan.
	mux.HandleFunc("POST /app/api/coupon", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			Code    string `json:"code"`
			Product string `json:"product"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !s.productOf(r.Context(), in.Product, sellerOf(r)) {
			http.Error(w, "این پلن اینجا فروخته نمی‌شود.", http.StatusForbidden)
			return
		}
		d, err := s.HoldDiscount(r.Context(), TgBuyer(u.ID), in.Code, in.Product)
		if err != nil {
			msg := map[error]string{ErrCodeUnknown: "این کد وجود ندارد.", ErrCodeExpired: "مهلت این کد تمام شده.", ErrCodeUsedUp: "ظرفیت این کد تمام شده.",
				ErrCodeUsed: "این کد را قبلاً استفاده کرده‌اید.", ErrCodeProduct: "این کد برای این پلن نیست.", ErrCodeDisabled: "این کد فعال نیست."}[err]
			if msg == "" {
				msg = "این کد پذیرفته نشد."
			}
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		p, _ := scanProduct(s.ro.QueryRowContext(r.Context(), `SELECT `+productCols+` FROM products WHERE id=?`, in.Product))
		price, stars := d.Discounted(p.Price, p.PriceStars)
		reply(w, map[string]any{"code": d.Code, "percent": d.Percent, "amount": d.Amount, "price": price, "price_stars": stars}, nil)
	})
	mux.HandleFunc("POST /app/api/pay", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			Product string `json:"product"`
			Renew   string `json:"renew"`
			Method  string `json:"method"` // stars | wallet
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Renew != "" {
			list, _ := mine(r, u.ID)
			found := false
			for _, e := range list {
				found = found || e == in.Renew
			}
			if !found {
				http.Error(w, "not your service", http.StatusForbidden)
				return
			}
		}
		if !s.productOf(r.Context(), in.Product, sellerOf(r)) {
			http.Error(w, "this plan is not sold here", http.StatusForbidden)
			return
		}
		if sellerOf(r) != "" && in.Method != "toman" {
			http.Error(w, "this store takes wallet (toman) or card payments", http.StatusBadRequest)
			return
		}
		if in.Method == "wallet" {
			email, left, err := s.WalletPay(r.Context(), u.ID, in.Product, in.Renew)
			reply(w, map[string]any{"email": email, "wallet": left}, err)
			return
		}
		if in.Method == "toman" {
			email, left, err := s.TomanPay(r.Context(), u.ID, in.Product, in.Renew)
			reply(w, map[string]any{"email": email, "toman": left}, err)
			return
		}
		if invoiceLinker == nil {
			http.Error(w, "Stars payments are not available", http.StatusServiceUnavailable)
			return
		}
		id, stars, title, err := s.StarsCheckout(r.Context(), u.ID, in.Product, in.Renew)
		if err != nil {
			reply(w, nil, err)
			return
		}
		link, err := invoiceLinker(r.Context(), title, "Dark VPN", "order:"+strconv.FormatInt(id, 10), stars)
		reply(w, map[string]any{"invoice": link, "order": id}, err)
	})
	// A toman top-up: the customer then sends the receipt photo to the bot.
	mux.HandleFunc("POST /app/api/topup", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			Amount int64 `json:"amount"`
		}
		if !decode(w, r, &in) {
			return
		}
		if s.CardFor(r.Context(), sellerOf(r)).Number == "" {
			http.Error(w, "card payment is not set up", http.StatusServiceUnavailable)
			return
		}
		if !s.PhoneOK(r.Context(), sellerOf(r), u.ID) {
			http.Error(w, "اول در ربات شمارهٔ موبایل خود را تأیید کنید (از «شارژ کیف پول» در ربات).", http.StatusForbidden)
			return
		}
		id, err := s.CreateTopup(r.Context(), sellerOf(r), u.ID, in.Amount)
		if err != nil {
			reply(w, nil, err)
			return
		}
		out := map[string]any{"id": id}
		if dp := s.darkpayOffer(r.Context(), sellerOf(r), TopupRef(id), u.ID, "شارژ کیف پول", in.Amount); dp != nil {
			out["darkpay"], out["card"] = dp, s.DarkPayCard(r.Context())
		} else if c, err := s.CardForPay(r.Context(), sellerOf(r), TopupRef(id), in.Amount); err == nil {
			out["card"] = c
		} else {
			_, _ = s.DecideTopup(r.Context(), sellerOf(r), id, false, "no card")
			http.Error(w, "امروز امکان پرداخت کارت‌به‌کارت نیست؛ کمی بعد دوباره امتحان کنید.", http.StatusServiceUnavailable)
			return
		}
		reply(w, out, nil)
	})
	mux.HandleFunc("POST /app/api/trial", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		email, err := s.ClaimTrial(r.Context(), sellerOf(r), u.ID)
		if errors.Is(err, ErrNotFound) {
			http.Error(w, "no free trial here", http.StatusForbidden)
			return
		}
		if errors.Is(err, ErrTrialUsed) {
			http.Error(w, "the free trial was already used", http.StatusConflict)
			return
		}
		reply(w, map[string]string{"email": email}, err)
	})
	mux.HandleFunc("POST /app/api/cancel/{id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var buyer, status, seller string
		if s.ro.QueryRowContext(r.Context(), `SELECT buyer,status,seller FROM orders WHERE id=?`, id).Scan(&buyer, &status, &seller) != nil || buyer != TgBuyer(u.ID) || seller != sellerOf(r) {
			http.NotFound(w, r)
			return
		}
		err := s.CancelOrder(r.Context(), owner, id)
		reply(w, map[string]bool{"ok": err == nil}, err)
	})
	mux.HandleFunc("POST /app/api/link", func(w http.ResponseWriter, r *http.Request) {
		u, ok := user(w, r)
		if !ok {
			return
		}
		var in struct {
			Link string `json:"link"`
		}
		if !decode(w, r, &in) {
			return
		}
		email, err := s.TgLinkByToken(r.Context(), u.ID, in.Link)
		if errors.Is(err, ErrNotFound) {
			http.Error(w, "this link was not found", http.StatusNotFound)
			return
		}
		reply(w, map[string]string{"email": email}, err)
	})
}

type miniSellerKey struct{}

// verifyMiniUser checks Telegram's signature with the main bot's token,
// then with each reseller bot's; the matching bot tells whose store it is.
func (s *Store) verifyMiniUser(ctx context.Context, initData string) (TgUser, string, error) {
	u, err := VerifyInitData(initData, tgToken, s.now(), 24*time.Hour)
	if err == nil {
		return u, "", nil
	}
	for _, b := range s.RepBotsAll(ctx) {
		if ru, rerr := VerifyInitData(initData, b.Token, s.now(), 24*time.Hour); rerr == nil {
			return ru, b.Rep, nil
		}
	}
	return TgUser{}, "", err
}

// MiniAppOn: the store is open for the main bot when the owner turned it
// on; for a reseller's bot also unless the reseller turned it off.
func (s *Store) MiniAppOn(ctx context.Context, seller string) bool {
	if s.Setting(ctx, "miniapp") != "1" {
		return false
	}
	return seller == "" || s.Setting(ctx, "rep_miniapp:"+seller) != "0"
}

// RepMiniAppURL is the Mini App address for a reseller's bot ("" = off).
func (s *Store) RepMiniAppURL(ctx context.Context, seller, subBase string) string {
	if !s.MiniAppOn(ctx, seller) {
		return ""
	}
	u := s.MiniAppURL(ctx, subBase)
	if t := s.StoreTheme(ctx, seller); t != "" {
		if _, ok := exclusiveTheme(t); ok {
			u = themeMark(u, t) // its opening shows at once (miniapp/splash.js)
		}
	}
	return u
}

func (s *Store) productOf(ctx context.Context, id, seller string) bool {
	var got string
	return s.ro.QueryRowContext(ctx, `SELECT seller FROM products WHERE id=?`, id).Scan(&got) == nil && got == seller
}

// miniPayInfo adds to an order reply the card this order pays to (several
// cards: each order keeps its own), or that the phone must be verified in
// the bot first, or that no card can take it today.
func (s *Store) miniPayInfo(ctx context.Context, seller string, chat, id int64, out map[string]any) map[string]any {
	o, err := s.OrderByID(ctx, id)
	if err != nil || o.Amount <= 0 || s.CardFor(ctx, seller).Number == "" {
		return out
	}
	if !s.PhoneOK(ctx, seller, chat) {
		out["phone_needed"] = true
		return out
	}
	if dp := s.darkpayOffer(ctx, seller, OrderRef(id), chat, o.ProductName, o.Amount); dp != nil {
		out["darkpay"], out["card"] = dp, s.DarkPayCard(ctx) // paid to the DarkPay card, confirmed by its SMS
		return out
	}
	if c, err := s.CardForPay(ctx, seller, OrderRef(id), o.Amount); err == nil {
		out["card"] = c
	} else {
		out["no_card"] = true
	}
	return out
}
