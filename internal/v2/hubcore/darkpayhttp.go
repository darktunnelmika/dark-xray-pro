package hubcore

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// The DarkPay app for the owner's phone is built from android/darkpay and
// shipped inside the hub, so the panel can offer it without a store.
//
//go:embed darkpayapp
var darkpayAppFS embed.FS

// DarkPayAppVersion is the app version shipped with this hub ("" = none:
// a build without the Android app, like a developer's).
func DarkPayAppVersion() string {
	if _, err := darkpayAppFS.ReadFile("darkpayapp/darkpay-unsigned.apk"); err != nil {
		return ""
	}
	v, _ := darkpayAppFS.ReadFile("darkpayapp/version.txt")
	return strings.TrimSpace(string(v))
}

// registerDarkPay adds the phone's API and the Mini App's payment status to
// the public mux (the subscription address the phone and customers reach).
func registerDarkPay(mux *http.ServeMux, s *Store) {
	// signed reads the body of a request from the paired phone and checks
	// its signature.
	signed := func(w http.ResponseWriter, r *http.Request) (string, []byte, bool) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return "", nil, false
		}
		dev := r.Header.Get("X-DarkPay-Device")
		if err := s.darkpayVerify(r.Context(), dev, r.Header.Get("X-DarkPay-Time"), r.Header.Get("X-DarkPay-Sign"), body); err != nil {
			msg := "unauthorized"
			if strings.Contains(err.Error(), "clock") {
				msg = err.Error()
			}
			http.Error(w, msg, http.StatusUnauthorized)
			return "", nil, false
		}
		return dev, body, true
	}
	hello := func(ctx context.Context) map[string]any {
		c := s.DarkPayConfig(ctx)
		return map[string]any{"ok": true, "on": c.On, "sender": c.Sender, "bank": c.Bank, "time": s.now().Unix(), "app": DarkPayAppVersion()}
	}
	mux.HandleFunc("POST /api/v2/darkpay/ping", func(w http.ResponseWriter, r *http.Request) {
		dev, body, ok := signed(w, r)
		if !ok {
			return
		}
		var in darkpayInfo
		if json.Unmarshal(body, &in) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(in.Warnings) > 10 {
			in.Warnings = in.Warnings[:10]
		}
		reply(w, hello(r.Context()), s.darkpaySeen(r.Context(), dev, in))
	})
	mux.HandleFunc("POST /api/v2/darkpay/sms", func(w http.ResponseWriter, r *http.Request) {
		dev, body, ok := signed(w, r)
		if !ok {
			return
		}
		var in struct {
			History  bool           `json:"history"`
			Messages []DarkPaySMSIn `json:"messages"`
		}
		if json.Unmarshal(body, &in) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = s.db.ExecContext(r.Context(), `UPDATE darkpay_devices SET seen_unix=? WHERE id=?`, s.now().Unix(), dev)
		n, err := s.DarkPayIngest(r.Context(), dev, in.Messages, in.History)
		out := hello(r.Context())
		out["new"] = n
		reply(w, out, err)
	})
	mux.HandleFunc("GET /api/v2/darkpay/app.apk", func(w http.ResponseWriter, r *http.Request) {
		apk, err := s.DarkPayAPK(r.Context())
		if errors.Is(err, ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			reply(w, nil, err)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("Content-Disposition", `attachment; filename="DarkPay-`+DarkPayAppVersion()+`.apk"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(apk)))
		_, _ = w.Write(apk)
	})
	// The Mini App asks whether a payment arrived.
	mux.HandleFunc("GET /app/api/darkpay/{id}", func(w http.ResponseWriter, r *http.Request) {
		u, _, err := s.verifyMiniUser(r.Context(), r.Header.Get("X-Init-Data"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		i, err := s.DarkPayInvoiceByID(r.Context(), id)
		if err != nil || i.Chat != u.ID {
			http.NotFound(w, r)
			return
		}
		reply(w, darkpayView(i, s.now().Unix()), nil)
	})
}

// darkpayView is an invoice as the Mini App shows it.
func darkpayView(i DarkPayInvoice, now int64) map[string]any {
	left := i.Expires - now
	if left < 0 {
		left = 0
	}
	return map[string]any{"id": i.ID, "state": i.State, "amount": i.Amount, "rial": i.Rial(), "price": i.Price,
		"card": i.Card, "holder": i.Holder, "bank": i.Bank, "expires": i.Expires, "left": left, "result": i.Result}
}

// darkpayOffer is the DarkPay part of a Mini App reply, or nil when DarkPay
// does not take this payment (the card and a receipt then).
func (s *Store) darkpayOffer(ctx context.Context, seller, ref string, chat int64, title string, price int64) map[string]any {
	if seller != "" || price <= 0 || !s.DarkPayReady(ctx, "") {
		return nil
	}
	i, err := s.DarkPayInvoiceFor(ctx, ref, chat, title, price)
	if err != nil {
		return nil
	}
	return darkpayView(i, s.now().Unix())
}

// darkpayPairCode is what the phone takes: the hub's address and the key,
// as text to paste ("dpay1:…") and as a link the camera opens in the app.
func darkpayPairCode(base, id, secret string) (code, link string) {
	raw, _ := json.Marshal(map[string]string{"u": strings.TrimRight(base, "/"), "d": id, "k": secret})
	b := base64.RawURLEncoding.EncodeToString(raw)
	return "dpay1:" + b, "darkpay://pair/" + b
}

func darkpayQR(text string, size int) string {
	png, err := qrcode.Encode(text, qrcode.Medium, size)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// darkpayAdminRoutes: the owner's DarkPay page.
func darkpayAdminRoutes(s *Store, mux *docMux, guard func(http.HandlerFunc) http.HandlerFunc, subBase string) {
	base := func(r *http.Request) string {
		if strings.HasPrefix(subBase, "https://") {
			return strings.TrimRight(subBase, "/")
		}
		return publicBase(subBase, r)
	}
	mux.HandleFunc("GET /api/v2/admin/pay/darkpay", guard(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		phone, paired := s.DarkPayPhone(ctx)
		inv, _ := s.DarkPayRecent(ctx, 60)
		for k := range inv {
			inv[k].Name = s.TgName(ctx, inv[k].Chat)
		}
		msgs, _ := s.DarkPayMessages(ctx, "", 80)
		attention, _ := s.DarkPayMessages(ctx, "attention", 50)
		type wait struct {
			DarkPaySMS
			For     *DarkPayInvoice  `json:"for,omitempty"`     // a held deposit: the invoice it matches
			Suggest []DarkPayInvoice `json:"suggest,omitempty"` // an unmatched one: what it most likely pays
		}
		waits := make([]wait, 0, len(attention))
		for _, m := range attention {
			w := wait{DarkPaySMS: m}
			if m.State == "held" && m.Invoice != 0 {
				if i, err := s.DarkPayInvoiceByID(ctx, m.Invoice); err == nil {
					i.Name = s.TgName(ctx, i.Chat)
					w.For = &i
				}
			} else {
				w.Suggest = s.DarkPaySuggest(ctx, m, 3)
			}
			waits = append(waits, w)
		}
		out := map[string]any{"config": s.DarkPayConfig(ctx), "ready": s.DarkPayReady(ctx, ""), "paired": paired, "invoices": inv, "messages": msgs,
			"attention": waits, "today": s.DarkPayTodayStats(ctx), "week": s.DarkPayWeek(ctx), "now": s.now().Unix(),
			"app": map[string]string{"version": DarkPayAppVersion(), "url": base(r) + "/api/v2/darkpay/app.apk"}}
		if DarkPayAppVersion() != "" {
			out["app_qr"] = darkpayQR(base(r)+"/api/v2/darkpay/app.apk", 280)
		}
		if paired {
			out["phone"] = phone
		}
		reply(w, out, nil)
	}))
	mux.HandleFunc("PUT /api/v2/admin/pay/darkpay", guard(func(w http.ResponseWriter, r *http.Request) {
		var in DarkPaySettings
		if !decode(w, r, &in) {
			return
		}
		if in.Sender == "" {
			in.Sender = s.DarkPayConfig(r.Context()).Sender // set from the phone; not on the form
		}
		err := s.PutDarkPayConfig(r.Context(), in)
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("POST /api/v2/admin/pay/darkpay/pair", guard(func(w http.ResponseWriter, r *http.Request) {
		id, secret, err := s.NewDarkPayDevice(r.Context())
		if err != nil {
			reply(w, nil, err)
			return
		}
		code, link := darkpayPairCode(base(r), id, secret)
		reply(w, map[string]string{"code": code, "link": link, "qr": darkpayQR(link, 360), "url": base(r)}, nil)
	}))
	mux.HandleFunc("POST /api/v2/admin/pay/darkpay/unpair", guard(func(w http.ResponseWriter, r *http.Request) {
		err := s.RevokeDarkPay(r.Context())
		reply(w, map[string]bool{"ok": err == nil}, err)
	}))
	mux.HandleFunc("POST /api/v2/admin/pay/darkpay/invoices/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action string `json:"action"` // paid (settle by hand) | cancel
		}
		if !decode(w, r, &in) {
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var i DarkPayInvoice
		var err error
		switch in.Action {
		case "paid":
			i, err = s.DarkPayMarkPaid(r.Context(), id)
		case "cancel":
			i, err = s.DarkPayCancel(r.Context(), id, Principal{User: "panel:" + who(r).User, Role: "owner"})
		default:
			err = ErrInvalid
		}
		if errors.Is(err, ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		reply(w, i, err)
	}))
	mux.HandleFunc("POST /api/v2/admin/pay/darkpay/sms/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action  string `json:"action"`
			Invoice int64  `json:"invoice"`
			Chat    int64  `json:"chat"`
		}
		if !decode(w, r, &in) {
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		m, err := s.DarkPayDecide(r.Context(), id, in.Action, in.Invoice, in.Chat, "panel:"+who(r).User)
		if errors.Is(err, ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		reply(w, m, err)
	}))
}
