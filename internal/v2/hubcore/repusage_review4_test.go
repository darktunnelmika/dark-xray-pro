package hubcore

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

// Reproductions of a fresh review of usage billing (repusage.go); each
// failed before its fix.

// R4-1: an unlimited client the owner renewed for free (a gift to its end)
// costs the usage reseller a unit when billing is switched off.
func TestUsageR4GiftUnitChargedAtOff(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 10, Units: 5, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "u1", -1, "unlimited", 30); err != nil {
		t.Fatal(err)
	}
	// The owner renews it for free: a gift of the whole 30 days.
	if _, err := r.s.RenewClient(ctx, Principal{User: "admin", Role: "owner"}, "u1", "unlimited", 0, 30); err != nil {
		t.Fatal(err)
	}
	var gu, gun, paid int64
	_ = r.s.ro.QueryRow(`SELECT gift_units,gift_until,usage_paid_days FROM clients WHERE email='u1'`).Scan(&gu, &gun, &paid)
	t.Logf("gift_units=%d gift_until=%d paid=%d", gu, gun, paid)
	*r.clock = r.clock.Add(1 * time.Hour)
	_, u0, _ := r.credit("shop")
	sw, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false)
	_, u1, _ := r.credit("shop")
	t.Logf("off: %+v err=%v units %d -> %d", sw, err, u0, u1)
	if u0 != u1 {
		t.Fatalf("a client the owner gave for free cost %d unit(s) at the switch off", u0-u1)
	}
}

// R4-1b: same with an owner's next plan applied under usage billing.
func TestUsageR4NextPlanGiftUnitChargedAtOff(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 10, Units: 5, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "v1", 1*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	if err := r.s.SetNextPlan(ctx, "v1", &NextPlan{GB: 0, Days: 30}); err != nil {
		t.Fatal(err)
	}
	r.use("v1", 2*rgb) // used up: the next plan applies
	r.s.runNextPlans(ctx)
	var plan string
	_ = r.s.ro.QueryRow(`SELECT plan FROM clients WHERE email='v1'`).Scan(&plan)
	*r.clock = r.clock.Add(5 * time.Hour)
	_, u0, _ := r.credit("shop")
	_, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false)
	_, u1, _ := r.credit("shop")
	t.Logf("plan=%s off err=%v units %d -> %d", plan, err, u0, u1)
	if u0 != u1 {
		t.Fatalf("the owner's next plan cost %d unit(s) at the switch off", u0-u1)
	}
}

// R4-2: a reseller's web panel / bot "off" (RepPutClient) of a client held by
// the empty usage credit keeps the hold: the top-up switches it back on.
func TestUsageR4PanelOffKeepsHold(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)
	if r.enabled("c1") {
		t.Fatal("held")
	}
	cv, _ := r.s.clientView(ctx, "c1")
	cl := cv.Client
	cl.Enabled = false
	if err := r.s.RepPutClient(ctx, "shop", "shop", cl, "volume"); err != nil {
		t.Fatal(err)
	}
	if err := r.s.ReleaseHold(ctx, "shop", "c1"); err != nil { // the panel's Disable sends it
		t.Fatal(err)
	}
	if err := r.s.AdjustCredit(ctx, "admin", "shop", 10*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if r.enabled("c1") {
		t.Fatalf("switched off in the reseller's panel while held, switched back on by the top-up")
	}
}

// R4-2b: the owner's PutClient (web panel list toggle / bulk disable,
// Telegram toggle) leaves the term hold: renewal switches it on.
func TestUsageR4OwnerPutClientOffKeepsTermHold(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`UPDATE reps SET term_until=?, term_mode='suspend', term_told=4 WHERE id='shop'`, r.clock.Unix()-86400); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.suspendRepClients(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	cv, _ := r.s.clientView(ctx, "c1")
	cl := cv.Client
	cl.Enabled = false
	if err := r.s.PutClient(ctx, cl); err != nil {
		t.Fatal(err)
	}
	if err := r.s.ReleaseHold(ctx, "", "c1"); err != nil { // the panel's Disable sends it
		t.Fatal(err)
	}
	if _, err := r.s.SetRepTerm(ctx, "admin", "shop", r.clock.Unix()+30*86400, "", -1); err != nil {
		t.Fatal(err)
	}
	if r.enabled("c1") {
		t.Fatalf("the owner switched it off (PutClient) during the hold; the renewal switched it on")
	}
}

// R4-3: a customer's pause during a frozen trial is not recorded; the
// conversion switches the service back on.
func TestUsageR4PauseDuringTrialFreeze(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	_ = r.s.SetSetting(ctx, "rep_trial_of:shop", "1")
	if err := r.s.FreezeRepTrial(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	if r.enabled("c1") {
		t.Fatal("frozen")
	}
	if err := r.s.CustomerSetOn(ctx, "c1", false); err != nil {
		t.Fatal(err)
	}
	t.Logf("paused recorded: %v", r.s.CustomerPaused(ctx, "c1"))
	if err := r.s.ConvertRepTrial(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	if r.enabled("c1") {
		t.Fatalf("paused by its customer during the freeze, switched on by the conversion")
	}
}

// R4-4: moving a usage reseller's client in bulk (owner bulk settings /
// "move clients") to a volume reseller: its never-paid volume is refunded
// there by the expiry job.
func TestUsageR4BulkMoveUsageToVolumeRefund(t *testing.T) {
	for _, how := range []string{"transfer", "bulk", "move"} {
		t.Run(how, func(t *testing.T) {
			r := newRV(t)
			ctx := context.Background()
			if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "ua", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
				t.Fatal(err)
			}
			if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "vb", Password: "shop-password-2", CreditGB: 0}); err != nil {
				t.Fatal(err)
			}
			if err := r.put("ua", "c1", 50*rgb, "volume", 1); err != nil {
				t.Fatal(err)
			}
			switch how {
			case "transfer":
				if err := r.s.TransferClient(ctx, "c1", "vb"); err != nil {
					t.Fatal(err)
				}
			case "bulk":
				to := "vb"
				if _, err := r.s.BulkExtend(ctx, BulkRequest{Emails: []string{"c1"}, RepID: &to}); err != nil {
					t.Fatal(err)
				}
			case "move":
				if _, err := r.s.MoveClients(ctx, MoveRequest{From: MoveSide{Kind: "rep", ID: "ua"}, To: MoveSide{Kind: "rep", ID: "vb"}}); err != nil {
					t.Fatal(err)
				}
			}
			*r.clock = r.clock.Add(2 * 24 * time.Hour)
			r.s.runExpiryRefunds(ctx)
			v, _, _ := r.credit("vb")
			t.Logf("%s: volume reseller credit after the expiry job: %d GB", how, v/rgb)
			if v != 0 {
				t.Fatalf("%s: %d GB of never-paid volume refunded to the volume reseller", how, v/rgb)
			}
		})
	}
}

// R4-5: a held client moved to another reseller stays off.
func TestUsageR4HeldClientMoved(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "ua", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "vb", Password: "shop-password-2", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("ua", "c1", 50*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)
	if err := r.s.TransferClient(ctx, "c1", "vb"); err != nil {
		t.Fatal(err)
	}
	if err := r.s.AdjustCredit(ctx, "admin", "ua", 10*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	var n int
	_ = r.s.ro.QueryRow(`SELECT COUNT(*) FROM rep_usage_off WHERE email='c1'`).Scan(&n)
	if !r.enabled("c1") || n != 0 {
		t.Fatalf("moved to a reseller with credit: on %v, held rows %d", r.enabled("c1"), n)
	}
}

// R4-3b: the owner switches a frozen trial's client off on purpose; the
// conversion switches it back on.
func TestUsageR4OwnerOffDuringTrialFreeze(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	_ = r.s.SetSetting(ctx, "rep_trial_of:shop", "1")
	if err := r.s.FreezeRepTrial(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := r.s.BulkExtend(ctx, BulkRequest{Emails: []string{"c1"}, Enable: &off}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.ConvertRepTrial(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	if r.enabled("c1") {
		t.Fatalf("the owner switched it off during the freeze; the conversion switched it on")
	}
}

// R4-6: PasarGuard PUT {status: disabled, expire: X} on a held client (a
// service change too) keeps the hold.
func TestUsageR4PGDisabledWithChangeKeepsHold(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)
	cur, _ := r.s.clientView(ctx, "c1")
	p := &pgSrv{s: r.s}
	exp := fmt.Sprint(r.clock.Unix() + 40*86400)
	if err := p.modify(ctx, "shop", cur, pgIn{Status: "disabled", Expire: []byte(exp)}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.AdjustCredit(ctx, "admin", "shop", 10*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if r.enabled("c1") {
		t.Fatalf("PasarGuard asked it disabled (with a new expiry) while held; the top-up switched it on")
	}
}

// R4-7: block-mode ended term: a usage reseller may not switch a client on
// in its panel (RepPutClient) but may through the reseller API.
func TestUsageR4BlockModeEnableInconsistent(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	for _, usage := range []bool{false, true} {
		id := fmt.Sprintf("shop%v", usage)
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: id, Password: "shop-password-1", CreditGB: 100, UsageBilling: usage}); err != nil {
			t.Fatal(err)
		}
		c := "c" + id
		if err := r.put(id, c, 10*rgb, "volume", 30); err != nil {
			t.Fatal(err)
		}
		cv, _ := r.s.clientView(ctx, c)
		cl := cv.Client
		cl.Enabled = false
		if err := r.s.RepPutClient(ctx, id, id, cl, "volume"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.db.Exec(`UPDATE reps SET term_until=?, term_mode='block', term_told=3 WHERE id=?`, r.clock.Unix()-86400, id); err != nil {
			t.Fatal(err)
		}
		cl.Enabled = true
		if err := r.s.RepPutClient(ctx, id, id, cl, "volume"); err != nil {
			t.Fatalf("usage=%v: panel on after a block-mode end: %v", usage, err)
		}
		cl.Enabled = false
		if err := r.s.RepPutClient(ctx, id, id, cl, "volume"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.repEditClient(ctx, id, c, clientEdit{Enabled: ptr(true)}); err != nil {
			t.Fatalf("usage=%v: reseller API on after a block-mode end: %v", usage, err)
		}
	}
}

// R4-7: a term renewed while a usage reseller has no credit: its clients
// wait for credit instead of a minute of free traffic.
func TestUsageR4TermRenewedAtZero(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`UPDATE reps SET term_until=?, term_mode='suspend', term_told=4 WHERE id='shop'`, r.clock.Unix()-86400); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.suspendRepClients(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 2*rgb) // a late report: credit 0, 1 GB of debt
	if _, err := r.s.SetRepTerm(ctx, "admin", "shop", r.clock.Unix()+30*86400, "", -1); err != nil {
		t.Fatal(err)
	}
	if r.enabled("c1") {
		t.Fatal("switched on by the renewal at zero credit")
	}
	if err := r.s.AdjustCredit(ctx, "admin", "shop", 5*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if !r.enabled("c1") {
		t.Fatal("back on with credit")
	}
}

// R4-8: past the grace of a "suspend" term, before the term job has run,
// clients are already held: no restore or switch on in that minute.
func TestUsageR4SuspendBeforeTermJob(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	cv, _ := r.s.clientView(ctx, "c1")
	cl := cv.Client
	cl.Enabled = false
	if err := r.s.RepPutClient(ctx, "shop", "shop", cl, "volume"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`UPDATE reps SET term_until=?, term_mode='suspend', term_grace=0, term_told=3 WHERE id='shop'`, r.clock.Unix()-60); err != nil {
		t.Fatal(err)
	}
	if !repSuspendedQ(ctx, r.s.ro, "shop", r.clock.Unix()) {
		t.Fatal("held from the end of the grace")
	}
	if _, err := r.s.repEditClient(ctx, "shop", "c1", clientEdit{Enabled: ptr(true)}); err == nil {
		t.Fatal("switched on in the minute before the term job")
	}
}

// R5: only the panel's Disable ends a hold, never an ordinary save of the
// form; deny_edit (a frozen trial) cannot; moving into a frozen trial
// keeps the client off until the trial is charged.
func TestUsageR5ExplicitRelease(t *testing.T) {
	ctx := context.Background()
	held := func(r *rv, email string) bool { return heldQ(ctx, r.s.ro, email) }
	for _, who := range []string{"owner", "reseller"} {
		t.Run("form save keeps the hold: "+who, func(t *testing.T) {
			r := newRV(t)
			if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
				t.Fatal(err)
			}
			if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
				t.Fatal(err)
			}
			r.use("c1", 2*rgb)
			repUsageTick(ctx, r.s)
			cv, _ := r.s.clientView(ctx, "c1")
			cl := cv.Client
			cl.Enabled = false
			var err error
			if who == "owner" {
				err = r.s.PutClient(ctx, cl)
			} else {
				cl.UUID, cl.Secret, cl.SubToken = "", "", ""
				err = r.s.RepPutClient(ctx, "shop", "shop", cl, "volume")
			}
			if err != nil || !held(r, "c1") {
				t.Fatalf("a save keeps the hold: %v", err)
			}
			if err := r.s.AdjustCredit(ctx, "admin", "shop", 10*rgb, 0, ""); err != nil {
				t.Fatal(err)
			}
			repUsageTick(ctx, r.s)
			if !r.enabled("c1") {
				t.Fatal("back on with credit")
			}
		})
	}
	t.Run("deny_edit", func(t *testing.T) {
		r := newRV(t)
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
			t.Fatal(err)
		}
		if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
			t.Fatal(err)
		}
		_ = r.s.SetSetting(ctx, "rep_trial_of:shop", "1")
		if err := r.s.FreezeRepTrial(ctx, "shop"); err != nil {
			t.Fatal(err)
		}
		if err := r.s.ReleaseHold(ctx, "shop", "c1"); !errors.Is(err, ErrPolicy) || !held(r, "c1") {
			t.Fatalf("a frozen trial's reseller releases: %v", err)
		}
		if err := r.s.ReleaseHold(ctx, "", "c1"); err != nil || held(r, "c1") {
			t.Fatalf("the owner may: %v", err)
		}
		if err := r.s.ConvertRepTrial(ctx, "shop"); err != nil {
			t.Fatal(err)
		}
		if r.enabled("c1") {
			t.Fatal("switched off on purpose by the owner: stays off after the conversion")
		}
	})
	t.Run("transfer of a held client after a form save", func(t *testing.T) {
		r := newRV(t)
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "ua", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
			t.Fatal(err)
		}
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "vb", Password: "shop-password-2", CreditGB: 100}); err != nil {
			t.Fatal(err)
		}
		if err := r.put("ua", "c1", 10*rgb, "volume", 30); err != nil {
			t.Fatal(err)
		}
		r.use("c1", 2*rgb)
		repUsageTick(ctx, r.s)
		cv, _ := r.s.clientView(ctx, "c1")
		cl := cv.Client
		if err := r.s.PutClient(ctx, cl); err != nil {
			t.Fatal(err)
		}
		if err := r.s.TransferClient(ctx, "c1", "vb"); err != nil {
			t.Fatal(err)
		}
		if !r.enabled("c1") {
			t.Fatal("on at the reseller with credit")
		}
	})
	t.Run("move into a frozen trial", func(t *testing.T) {
		r := newRV(t)
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "ua", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
			t.Fatal(err)
		}
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "tr", Password: "shop-password-2", CreditGB: 100}); err != nil {
			t.Fatal(err)
		}
		if err := r.put("ua", "c1", 10*rgb, "volume", 30); err != nil {
			t.Fatal(err)
		}
		r.use("c1", 2*rgb)
		repUsageTick(ctx, r.s)
		_ = r.s.SetSetting(ctx, "rep_trial_of:tr", "1")
		if err := r.s.FreezeRepTrial(ctx, "tr"); err != nil {
			t.Fatal(err)
		}
		if err := r.s.TransferClient(ctx, "c1", "tr"); err != nil {
			t.Fatal(err)
		}
		if r.enabled("c1") {
			t.Fatal("on in a frozen trial")
		}
		if err := r.s.ConvertRepTrial(ctx, "tr"); err != nil {
			t.Fatal(err)
		}
		if !r.enabled("c1") {
			t.Fatal("on once the trial is charged")
		}
	})
}

// The panel's Disable over HTTP: the PUT with ReleaseHold ends the hold, the
// same PUT without it (a form's save) keeps it.
func TestUsageR5ReleaseOverHTTP(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	h := httptest.NewServer(AdminHandlerWith(r.s, "admintok", "", nil))
	defer h.Close()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"c1", "c2"} {
		if err := r.put("shop", n, 10*rgb, "volume", 30); err != nil {
			t.Fatal(err)
		}
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)
	for _, x := range []struct {
		email   string
		release bool
	}{{"c1", true}, {"c2", false}} {
		cv, _ := r.s.clientView(ctx, x.email)
		body := map[string]any{"Enabled": false, "MaxIPs": cv.MaxIPs, "VolumeBytes": cv.VolumeBytes, "ExpiresUnix": cv.ExpiresUnix,
			"DurationSeconds": cv.DurationSeconds, "Inbounds": cv.Inbounds, "Plan": "volume", "ReleaseHold": x.release}
		if res := apiCall(t, h.URL, "PUT", "/api/v2/admin/clients/"+x.email, "admintok", body); res.Code != 200 {
			t.Fatalf("%s: %d %s", x.email, res.Code, res.Raw)
		}
	}
	if err := r.s.AdjustCredit(ctx, "admin", "shop", 10*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if r.enabled("c1") || !r.enabled("c2") {
		t.Fatalf("Disable keeps c1 off (%v); a save leaves c2 to the hold (%v)", r.enabled("c1"), r.enabled("c2"))
	}
}

// R6: a trial converted while an ended term (here its parent's) holds its
// customers: they wait for the term's renewal.
func TestUsageR6ConvertUnderSuspendedTerm(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "ua", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "par", Password: "shop-password-2", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.PutSeller(ctx, "par", Rep{ID: "tr", Name: "tr", Enabled: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := r.put("ua", "c1", 10*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)
	_ = r.s.SetSetting(ctx, "rep_trial_of:tr", "1")
	if err := r.s.FreezeRepTrial(ctx, "tr"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.SetRepTerm(ctx, "admin", "par", r.clock.Unix()-86400, "suspend", 0); err != nil {
		t.Fatal(err)
	}
	repTermTick(ctx, r.s)
	if err := r.s.TransferClient(ctx, "c1", "tr"); err != nil {
		t.Fatal(err)
	}
	if err := r.s.ConvertRepTrial(ctx, "tr"); err != nil {
		t.Fatal(err)
	}
	if r.enabled("c1") {
		t.Fatal("on while the parent's term holds the trial's customers off")
	}
	if _, err := r.s.SetRepTerm(ctx, "admin", "par", r.clock.Unix()+30*86400, "", -1); err != nil {
		t.Fatal(err)
	}
	if !r.enabled("c1") {
		t.Fatal("on with the parent's renewal")
	}
}
