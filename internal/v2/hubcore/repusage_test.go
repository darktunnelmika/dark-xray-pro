package hubcore

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

func TestUsageBilling(t *testing.T) {
	s, clock := newStore(t)
	ctx := context.Background()
	seed(t, s)
	const gb = int64(1 << 30)
	day := int64(86400)
	seq := uint64(0)
	use := func(email string, bytes int64) {
		t.Helper()
		seq++
		if _, err := s.ApplyUsage(ctx, "de-1", wire.UsageBatch{Seq: seq, ToUnix: clock.Unix(), Traffic: []wire.UserTraffic{{Email: email, Down: bytes}}}); err != nil {
			t.Fatal(err)
		}
	}
	credit := func(rep string) (vol, units, debt int64) {
		t.Helper()
		if err := s.ro.QueryRow(`SELECT volume_credit,unlimited_units,usage_debt FROM reps WHERE id=?`, rep).Scan(&vol, &units, &debt); err != nil {
			t.Fatal(err)
		}
		return
	}
	enabled := func(email string) bool {
		var on bool
		_ = s.db.QueryRow(`SELECT enabled FROM clients WHERE email=?`, email).Scan(&on)
		return on
	}
	put := func(email string, vol int64, plan string) error {
		return s.RepPutClient(ctx, "shop", "shop", Client{Email: email, Enabled: true, VolumeBytes: vol, ExpiresUnix: clock.Unix() + 30*day, Inbounds: []string{"de-vless"}}, plan)
	}

	// A volume reseller: 30 GB of which 5 used, and 30 days unlimited.
	if err := s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100, Units: 2}); err != nil {
		t.Fatal(err)
	}
	if err := put("v1", 30*gb, "volume"); err != nil {
		t.Fatal(err)
	}
	if err := put("u1", -1, "unlimited"); err != nil {
		t.Fatal(err)
	}
	use("v1", 5*gb)
	if v, u, _ := credit("shop"); v != 70*gb || u != 1 {
		t.Fatalf("volume billing charges up front: %d %d", v/gb, u)
	}

	// The tick: the unused prepaid part comes back.
	sw, err := s.SetRepUsageBilling(ctx, "admin", "shop", true)
	if err != nil || !sw.Changed || sw.BackGB != 25 || sw.BackU != 1 {
		t.Fatalf("switch on %+v %v", sw, err)
	}
	if v, u, _ := credit("shop"); v != 95*gb || u != 2 {
		t.Fatalf("after the switch: %d GB %d units", v/gb, u)
	}
	if again, _ := s.SetRepUsageBilling(ctx, "admin", "shop", true); again.Changed {
		t.Fatal("a second tick changes nothing")
	}

	// Selling, renewing and resetting take nothing; traffic does.
	if err := put("v2", 50*gb, "volume"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenewClient(ctx, Principal{User: "shop", Role: "rep", RepID: "shop"}, "v1", "volume", 40, 30); err != nil {
		t.Fatal(err)
	}
	if v, u, _ := credit("shop"); v != 95*gb || u != 2 {
		t.Fatalf("selling is free: %d GB %d units", v/gb, u)
	}
	use("v2", 10*gb)
	if v, _, _ := credit("shop"); v != 85*gb {
		t.Fatalf("traffic is charged: %d", v/gb)
	}
	if q, err := s.QuoteFor(ctx, "shop", QuoteIn{Action: "create", resClientIn: resClientIn{GB: 500, Days: 30}}); err != nil || !q.Allowed || q.ChargeGB != 0 || q.Billing != "usage" {
		t.Fatalf("quote %+v %v", q, err)
	}

	// Sub-sellers take the mode; their credit is their own.
	if err := s.CreateSeller(ctx, "shop", "shop", RepCreate{ID: "sub", Password: "sub-password-1", CreditGB: 5}); err != nil {
		t.Fatal(err)
	}
	if !s.RepUsageBilling(ctx, "sub") {
		t.Fatal("a sub-seller takes its reseller's billing")
	}
	if _, err := s.db.Exec(`INSERT INTO clients(email,uuid,secret,enabled,volume_bytes,expires_unix,duration_seconds,max_ips,sub_token,created_unix,rep_id,plan) VALUES('s1','u-s1','x',1,2147483648,0,2592000,0,'tok-s1',1,'sub','volume')`); err != nil {
		t.Fatal(err)
	}

	// Past zero: the rest is debt; no selling; the clients go off.
	use("v2", 90*gb)
	if v, _, d := credit("shop"); v != 0 || d != 10*gb {
		t.Fatalf("debt %d %d", v/gb, d/gb)
	}
	if err := put("v3", gb, "volume"); !errors.Is(err, ErrCredit) {
		t.Fatalf("selling at zero: %v", err)
	}
	if q, _ := s.QuoteFor(ctx, "shop", QuoteIn{Action: "create", resClientIn: resClientIn{GB: 1, Days: 30}}); q.Allowed || q.Code != codeCredit {
		t.Fatalf("quote at zero %+v", q)
	}
	repUsageTick(ctx, s)
	repUsageTick(ctx, s)
	if enabled("v1") || enabled("v2") || enabled("u1") || !enabled("s1") {
		t.Fatal("its own clients off, the sub-seller's on")
	}
	if err := s.RepPutClient(ctx, "shop", "shop", Client{Email: "v1", Enabled: true, VolumeBytes: 40 * gb, ExpiresUnix: clock.Unix() + 30*day, Inbounds: []string{"de-vless"}}, "volume"); !errors.Is(err, ErrCredit) {
		t.Fatalf("switching a client on at zero: %v", err)
	}
	if ev := eventKinds(t, s, repTarget("shop")); countOf(ev, "credit.exhausted") != 1 {
		t.Fatalf("exhausted once %v", ev)
	}

	// A top-up pays the debt first, then the same clients come back.
	if err := s.AdjustCredit(ctx, "admin", "shop", 50*gb, 0, "card"); err != nil {
		t.Fatal(err)
	}
	if v, _, d := credit("shop"); v != 40*gb || d != 0 {
		t.Fatalf("debt paid first: %d %d", v/gb, d/gb)
	}
	repUsageTick(ctx, s)
	if !enabled("v1") || !enabled("v2") || !enabled("u1") {
		t.Fatal("back on with credit")
	}
	if ev := eventKinds(t, s, repTarget("shop")); countOf(ev, "credit.restored") != 1 {
		t.Fatalf("restored %v", ev)
	}

	// Warnings at 20, 10 and 5 percent of the credit after the top-up, each once.
	use("v1", 33*gb) // 7 of 40 left: 17.5%
	repUsageTick(ctx, s)
	repUsageTick(ctx, s)
	use("v1", 3*gb) // 4 left: 10%
	repUsageTick(ctx, s)
	if ev := eventKinds(t, s, repTarget("shop")); countOf(ev, "credit.low") != 2 {
		t.Fatalf("warnings %v", ev)
	}
	u, _ := s.RepUsageOf(ctx, "shop")
	if !u.Usage || u.PercentOff != 10 || u.CreditGB != 4 || u.MonthGB != 136 || u.DaysLeft != 0 {
		t.Fatalf("usage state %+v", u)
	}

	// The traffic goes on the ledger, an hour at a time.
	*clock = clock.Add(61 * time.Minute)
	repUsageTick(ctx, s)
	var logged int64
	_ = s.ro.QueryRow(`SELECT COALESCE(SUM(-volume_delta),0) FROM credit_ledger WHERE rep_id='shop' AND kind='usage'`).Scan(&logged)
	if logged != 136*gb {
		t.Fatalf("ledger %d", logged/gb)
	}
	ov, _ := s.RepOverviews(ctx, "shop", false)
	if len(ov) != 1 || !ov[0].UsageBilling || ov[0].MonthUsed != 136*gb || ov[0].MonthSales != 2 {
		t.Fatalf("overview %+v", ov)
	}

	// No expiry refund for a usage reseller: nothing was paid up front.
	*clock = clock.Add(31 * 24 * time.Hour)
	s.runExpiryRefunds(ctx)
	if v, _, _ := credit("shop"); v != 4*gb {
		t.Fatalf("no expiry refund: %d", v/gb)
	}

	// Back to volume: the unused part of live clients is paid again, and
	// only with the credit for it.
	if err := s.AdjustCredit(ctx, "admin", "shop", 6*gb, 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := put("v4", 20*gb, "volume"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRepUsageBilling(ctx, "admin", "shop", false); !errors.Is(err, ErrCredit) {
		t.Fatalf("off without the credit for it: %v", err)
	}
	if err := s.AdjustCredit(ctx, "admin", "shop", 20*gb, 0, ""); err != nil {
		t.Fatal(err)
	}
	sw, err = s.SetRepUsageBilling(ctx, "admin", "shop", false)
	if err != nil || sw.TakenGB != 20 {
		t.Fatalf("switch off %+v %v", sw, err)
	}
	if v, _, _ := credit("shop"); v != 10*gb {
		t.Fatalf("after off: %d", v/gb)
	}
	use("v4", gb)
	if v, _, _ := credit("shop"); v != 10*gb {
		t.Fatal("a volume reseller's traffic takes no credit")
	}

	// Partner panels take their template's billing.
	if _, err := s.SetRepUsageBilling(ctx, "admin", "sub", true); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRep(ctx, "admin", RepCreate{ID: "tpl", Password: "tpl-password-1", UsageBilling: true}); err != nil || !s.RepUsageBilling(ctx, "tpl") {
		t.Fatalf("made with the tick: %v", err)
	}
}

func TestUsageBillingAPI(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	h := httptest.NewServer(AdminHandlerWith(s, "admintok", "", nil))
	defer h.Close()
	call := func(method, path, key string, body any) apiResp {
		t.Helper()
		return apiCall(t, h.URL, method, path, key, body)
	}
	if err := s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	rk, _ := s.CreateResKey(ctx, "shop", "test", ResKeyIn{Name: "bot"})
	me := call("GET", "/api/v2/reseller/me", rk.Key, nil)
	if b, _ := me.JSON["billing"].(map[string]any); b["mode"] != "usage" {
		t.Fatalf("me %s", me.Raw)
	}
	if q := call("POST", "/api/v2/reseller/quote", rk.Key, map[string]any{"gb": 10, "days": 30}); q.JSON["allowed"] != false || q.str("code") != codeCredit || q.str("billing") != "usage" {
		t.Fatalf("quote at zero %s", q.Raw)
	}
	if r := call("POST", "/api/v2/reseller/clients", rk.Key, map[string]any{"gb": 10, "days": 30}); r.Code != 402 {
		t.Fatalf("create at zero %d %s", r.Code, r.Raw)
	}
	if r := call("POST", "/api/v2/reseller/clients/bulk", rk.Key, map[string]any{"prefix": "b", "count": 2, "gb": 10, "days": 30}); r.Code != 402 {
		t.Fatalf("bulk at zero %d %s", r.Code, r.Raw)
	}
	if err := s.AdjustCredit(ctx, "admin", "shop", 1<<30, 0, ""); err != nil {
		t.Fatal(err)
	}
	if r := call("POST", "/api/v2/reseller/clients/bulk", rk.Key, map[string]any{"prefix": "b", "count": 3, "gb": 50, "days": 30}); r.Code != 201 && r.Code != 200 {
		t.Fatalf("bulk with 1 GB of usage credit sells any volume: %d %s", r.Code, r.Raw)
	}
	if u := call("GET", "/api/v2/admin/reps/shop/usage", "admintok", nil); u.JSON["usage_billing"] != true || u.num("credit_gb") != 1 {
		t.Fatalf("owner usage %s", u.Raw)
	}
	// Back to volume needs the credit for 150 GB of live clients.
	if r := call("PUT", "/api/v2/admin/reps/shop/billing", "admintok", map[string]any{"usage": false}); r.Code == 200 {
		t.Fatalf("off without the credit %s", r.Raw)
	}
	if err := s.AdjustCredit(ctx, "admin", "shop", 150<<30, 0, ""); err != nil {
		t.Fatal(err)
	}
	if r := call("PUT", "/api/v2/admin/reps/shop/billing", "admintok", map[string]any{"usage": false}); r.Code != 200 || r.num("taken_gb") != 150 || r.JSON["usage_billing"] != false {
		t.Fatalf("off %d %s", r.Code, r.Raw)
	}
}
