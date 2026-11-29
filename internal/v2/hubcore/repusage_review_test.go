package hubcore

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// Reproductions of review findings on usage billing (repusage.go); each
// failed before its fix.

const rgb = int64(1 << 30)

type rv struct {
	t     *testing.T
	s     *Store
	clock *time.Time
	seq   uint64
}

func newRV(t *testing.T) *rv {
	s, clock := newStore(t)
	seed(t, s)
	return &rv{t: t, s: s, clock: clock}
}

func (r *rv) use(email string, bytes int64) {
	r.t.Helper()
	r.seq++
	if _, err := r.s.ApplyUsage(context.Background(), "de-1", wire.UsageBatch{Seq: r.seq, ToUnix: r.clock.Unix(), Traffic: []wire.UserTraffic{{Email: email, Down: bytes}}}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rv) credit(rep string) (vol, units, debt int64) {
	r.t.Helper()
	if err := r.s.ro.QueryRow(`SELECT volume_credit,unlimited_units,usage_debt FROM reps WHERE id=?`, rep).Scan(&vol, &units, &debt); err != nil {
		r.t.Fatal(err)
	}
	return
}

func (r *rv) enabled(email string) bool {
	var on bool
	_ = r.s.db.QueryRow(`SELECT enabled FROM clients WHERE email=?`, email).Scan(&on)
	return on
}

func (r *rv) put(rep, email string, vol int64, plan string, days int64) error {
	return r.s.RepPutClient(context.Background(), rep, rep, Client{Email: email, Enabled: true, VolumeBytes: vol, ExpiresUnix: r.clock.Unix() + days*86400, Inbounds: []string{"de-vless"}}, plan)
}

// 1. A client that expired while the reseller paid by usage keeps its full
// volume; after switching back to volume billing the expiry job refunds it.
func TestReviewExpiredThenOffRefunds(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 10, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "big", 500*rgb, "volume", 1); err != nil {
		t.Fatal(err)
	}
	r.use("big", rgb)
	*r.clock = r.clock.Add(2 * 24 * time.Hour)
	r.s.runExpiryRefunds(ctx)
	v0, _, _ := r.credit("shop")
	sw, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("off: taken %v GB", sw.TakenGB)
	r.s.runExpiryRefunds(ctx)
	v1, _, _ := r.credit("shop")
	t.Logf("credit before off %d GB, after off + expiry job %d GB", v0/rgb, v1/rgb)
	if v1 > v0 || sw.TakenGB != 0 {
		t.Fatalf("credit from nothing: +%d GB (taken %v)", (v1-v0)/rgb, sw.TakenGB)
	}
}

// 1b. ON refunds unused volume of a live client; it expires in usage mode;
// OFF does not charge it (expired); the expiry job refunds it a second time.
func TestReviewDoubleRefundOnThenExpiryAfterOff(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 100*rgb, "volume", 5); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 10*rgb)
	v0, _, _ := r.credit("shop") // 0
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", true); err != nil {
		t.Fatal(err)
	}
	v1, _, _ := r.credit("shop") // 90 back
	*r.clock = r.clock.Add(6 * 24 * time.Hour)
	r.s.runExpiryRefunds(ctx)
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); err != nil {
		t.Fatal(err)
	}
	r.s.runExpiryRefunds(ctx)
	v2, _, _ := r.credit("shop")
	t.Logf("paid 100, used 10: before on %d, after on %d, after off+expiry %d", v0/rgb, v1/rgb, v2/rgb)
	if v1 != 90*rgb || v2 != v1 {
		t.Fatalf("the unused 90 GB is refunded once: %d -> %d GB", v1/rgb, v2/rgb)
	}
}

// 2. The reseller API and the PasarGuard API switch clients on at zero credit.
func TestReviewEnableAtZero(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 50*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c2", 50*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)
	if r.enabled("c1") || r.enabled("c2") {
		t.Fatal("expected off")
	}
	if _, err := r.s.repEditClient(ctx, "shop", "c1", clientEdit{Enabled: ptr(true)}); !errors.Is(err, ErrCredit) {
		t.Fatalf("repEditClient: %v", err)
	}
	if err := r.s.pgSetEnabled(ctx, "shop", "c2", true); !errors.Is(err, ErrCredit) {
		t.Fatalf("pgSetEnabled: %v", err)
	}
	if r.enabled("c1") || r.enabled("c2") {
		t.Fatal("switched on at zero credit")
	}
	// Switched off on purpose while held: a top-up leaves it off.
	if _, err := r.s.repEditClient(ctx, "shop", "c1", clientEdit{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.AdjustCredit(ctx, "admin", "shop", 10*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if r.enabled("c1") || !r.enabled("c2") {
		t.Fatalf("after the top-up: c1 %v (off on purpose), c2 %v", r.enabled("c1"), r.enabled("c2"))
	}
}

func ptr[T any](v T) *T { return &v }

// 3. A tick that read the reseller as usage-at-zero and then runs
// usageEmpty after the owner switched it off leaves its clients off forever.
func TestReviewStaleEmptyAfterOff(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 1*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 1*rgb) // c1 used up its volume: nothing to charge at off
	if err := r.s.AdjustCredit(ctx, "admin", "shop", -99*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	// tick reads credit 0 ... owner switches off ... tick's usageEmpty runs
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); err != nil {
		t.Fatal(err)
	}
	r.s.usageEmpty(ctx, "shop", 0, 100*rgb)
	repUsageTick(ctx, r.s)
	repUsageTick(ctx, r.s)
	if !r.enabled("c1") {
		var n int
		_ = r.s.ro.QueryRow(`SELECT COUNT(*) FROM rep_usage_off WHERE rep_id='shop'`).Scan(&n)
		t.Fatalf("volume reseller's client stays off forever (rep_usage_off rows %d)", n)
	}
}

// 4. A usage sub-seller's clients come back on while its parent's term is
// suspended.
func TestReviewSubRestoreDuringParentSuspension(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.CreateSeller(ctx, "shop", "shop", RepCreate{ID: "sub", Password: "sub-password-1", CreditGB: 1}); err != nil {
		t.Fatal(err)
	}
	if !r.s.RepUsageBilling(ctx, "sub") {
		t.Fatal("sub not usage")
	}
	if err := r.s.RepPutClient(ctx, "sub", "sub", Client{Email: "s1", Enabled: true, VolumeBytes: 10 * rgb, ExpiresUnix: r.clock.Unix() + 30*86400, Inbounds: []string{"de-vless"}}, "volume"); err != nil {
		t.Logf("sub put: %v", err)
		if _, err := r.s.db.Exec(`INSERT INTO clients(email,uuid,secret,enabled,volume_bytes,expires_unix,duration_seconds,max_ips,sub_token,created_unix,rep_id,plan) VALUES('s1','u-s1','x',1,2147483648,0,2592000,0,'tok-s1',1,'sub','volume')`); err != nil {
			t.Fatal(err)
		}
	}
	r.use("s1", 2*rgb)
	repUsageTick(ctx, r.s)
	if r.enabled("s1") {
		t.Fatal("s1 should be off")
	}
	// The parent's term ends and is suspended.
	if _, err := r.s.db.Exec(`UPDATE reps SET term_until=?, term_mode='suspend', term_told=4 WHERE id='shop'`, r.clock.Unix()-86400); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.suspendRepClients(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	if err := r.s.AdjustCredit(ctx, "admin", "sub", 5*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if r.enabled("s1") {
		t.Fatal("sub-seller's client back on while the parent's term is suspended")
	}
}

// 5. Renewal after switching off refunds the volume of a client that expired
// in usage mode.
func TestReviewRenewAfterOffRefunds(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 10, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "big", 500*rgb, "volume", 1); err != nil {
		t.Fatal(err)
	}
	*r.clock = r.clock.Add(25 * time.Hour) // ended; the expiry job has not run yet
	// Its unused 500 GB was never paid: going back to volume pays it first.
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); !errors.Is(err, ErrCredit) {
		t.Fatalf("off without paying the ended client's volume: %v", err)
	}
	r.s.runExpiryRefunds(ctx) // lowers its volume to what it used, refunds nothing
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); err != nil {
		t.Fatal(err)
	}
	v0, _, _ := r.credit("shop")
	res, err := r.s.RenewClient(ctx, Principal{User: "shop", Role: "rep", RepID: "shop"}, "big", "volume", 1, 30)
	if err != nil {
		t.Fatal(err)
	}
	v1, _, _ := r.credit("shop")
	t.Logf("renew %+v credit %d -> %d GB", res, v0/rgb, v1/rgb)
	if v1 > v0 {
		t.Fatalf("renewal refunded never-paid volume: +%d GB", (v1-v0)/rgb)
	}
}

// 6. Legacy: switching on between a report and chargeLegacy loses the charge;
// switching off in that window charges twice. (window-sized)

// 7. Switching off re-enables usage-off clients while the term is suspended.
func TestReviewOffDuringSuspension(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 1*rgb, "volume", 30); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)
	if r.enabled("c1") {
		t.Fatal("off expected")
	}
	if _, err := r.s.db.Exec(`UPDATE reps SET term_until=?, term_mode='suspend', term_told=4 WHERE id='shop'`, r.clock.Unix()-86400); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.suspendRepClients(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if st, _ := r.s.RepTermOf(ctx, "shop"); r.enabled("c1") {
		t.Fatalf("client back on although the term is %s", st.State)
	}
	// The term renewed: the client comes back.
	if _, err := r.s.SetRepTerm(ctx, "admin", "shop", r.clock.Unix()+30*86400, "", -1); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if !r.enabled("c1") {
		t.Fatal("back on once the term is renewed")
	}
}

// 8. Unlimited clients made free in usage mode: switching off charges whole
// 30-day units rounded down, 0 for a 29-day client.
func TestReviewOffUnitsRounding(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, Units: 0, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"u1", "u2", "u3"} {
		if err := r.put("shop", n, -1, "unlimited", 29); err != nil {
			t.Fatal(err)
		}
	}
	// A started 30 days costs a unit, as making them would.
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); !errors.Is(err, ErrCredit) {
		t.Fatalf("off without 3 units: %v", err)
	}
	if err := r.s.AdjustCredit(ctx, "admin", "shop", 0, 3, ""); err != nil {
		t.Fatal(err)
	}
	sw, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false)
	if err != nil || sw.TakenU != 3 {
		t.Fatalf("off: %+v %v", sw, err)
	}
}

// More of the same review: customers, deleted sub-sellers, moved clients,
// old users at the switch, and a new reseller with no credit.
func TestUsageBillingEdges(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	// A new usage reseller with no credit yet is not told it ran out.
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "fresh", Password: "fresh-password-1", UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if ev := eventKinds(t, r.s, repTarget("fresh")); countOf(ev, "credit.exhausted") != 0 {
		t.Fatalf("a new reseller told it ran out: %v", ev)
	}
	for _, n := range []string{"c1", "c2"} {
		if err := r.put("shop", n, 50*rgb, "volume", 30); err != nil {
			t.Fatal(err)
		}
	}
	r.use("c1", 2*rgb)
	repUsageTick(ctx, r.s)

	// A customer's own resume waits for its seller's credit; its pause wins
	// over the hold.
	if err := r.s.SetSetting(ctx, pauseKey("c2"), "1"); err != nil {
		t.Fatal(err)
	}
	if err := r.s.CustomerSetOn(ctx, "c2", true); !errors.Is(err, ErrPolicy) || r.enabled("c2") {
		t.Fatalf("customer resume at zero credit: %v", err)
	}
	if err := r.s.CustomerSetOn(ctx, "c1", false); err != nil || !r.s.CustomerPaused(ctx, "c1") {
		t.Fatalf("customer pause of a held service: %v", err)
	}
	if err := r.s.AdjustCredit(ctx, "admin", "shop", 10*rgb, 0, ""); err != nil {
		t.Fatal(err)
	}
	repUsageTick(ctx, r.s)
	if r.enabled("c1") {
		t.Fatal("paused by its customer: stays off after the top-up")
	}
	if err := r.s.CustomerSetOn(ctx, "c1", true); err != nil || !r.enabled("c1") {
		t.Fatalf("customer resume with credit: %v", err)
	}

	// A deleted sub-seller's traffic debt is its parent's.
	if err := r.s.CreateSeller(ctx, "shop", "shop", RepCreate{ID: "sub", Password: "sub-password-1", CreditGB: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`INSERT INTO clients(email,uuid,secret,enabled,volume_bytes,expires_unix,duration_seconds,max_ips,sub_token,created_unix,rep_id,plan) VALUES('s1','u-s1','x',1,107374182400,0,2592000,0,'tok-s1',1,'sub','volume')`); err != nil {
		t.Fatal(err)
	}
	r.use("s1", 4*rgb) // 1 GB of credit, 3 GB of debt
	pv, _, _ := r.credit("shop")
	if _, err := r.s.DeleteRep(ctx, "sub", true); err != nil {
		t.Fatal(err)
	}
	if v, _, d := r.credit("shop"); v != pv-3*rgb || d != 0 {
		t.Fatalf("parent pays the sub-seller's debt: %d -> %d GB, debt %d", pv/rgb, v/rgb, d/rgb)
	}

	// A usage reseller's client moved to a volume reseller is never refunded there.
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "vol", Password: "vol-password-1"}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.TransferClient(ctx, "c2", "vol"); err != nil {
		t.Fatal(err)
	}
	*r.clock = r.clock.Add(31 * 24 * time.Hour)
	r.s.runExpiryRefunds(ctx)
	if v, _, _ := r.credit("vol"); v != 0 {
		t.Fatalf("refunded never-paid volume at the new reseller: %d GB", v/rgb)
	}

	// Old users: their use up to the switch is paid the old way, after it
	// the new way, once.
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "old", Password: "old-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`INSERT INTO clients(email,uuid,secret,enabled,volume_bytes,expires_unix,duration_seconds,max_ips,sub_token,created_unix,rep_id,plan) VALUES('o1','u-o1','x',1,0,0,0,0,'tok-o1',1,'old','volume')`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`INSERT INTO legacy_clients(email,rep_id) VALUES('o1','old')`); err != nil {
		t.Fatal(err)
	}
	r.use("o1", 5*rgb) // not yet billed by the legacy job
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "old", true); err != nil {
		t.Fatal(err)
	}
	r.use("o1", 2*rgb) // billed as it comes
	r.s.chargeLegacy(ctx)
	if v, _, _ := r.credit("old"); v != 93*rgb {
		t.Fatalf("old user's use, once: %d GB", v/rgb)
	}
	if _, err := r.s.SetRepUsageBilling(ctx, "admin", "old", false); err != nil {
		t.Fatal(err)
	}
	r.s.chargeLegacy(ctx)
	r.use("o1", rgb)
	r.s.chargeLegacy(ctx)
	if v, _, _ := r.credit("old"); v != 92*rgb {
		t.Fatalf("after the switch back, only the new use: %d GB", v/rgb)
	}
}

// The expiry job scans, the owner turns usage billing on, then the job
// reaches the client: it must not refund what turning on already gave back.
func TestUsageBillingExpiryRace(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if err := r.put("shop", "c1", 100*rgb, "volume", 1); err != nil {
		t.Fatal(err)
	}
	r.use("c1", 10*rgb)
	*r.clock = r.clock.Add(2 * 24 * time.Hour) // ended, not yet refunded
	now := r.clock.Unix()
	sw, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", true)
	if err != nil || sw.BackGB != 90 {
		t.Fatalf("on gives back the ended client's unused volume: %+v %v", sw, err)
	}
	if err := r.s.expiryRefund(ctx, "c1", "shop", 100*rgb, 10*rgb, now); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := r.credit("shop"); v != 90*rgb {
		t.Fatalf("refunded once: %d GB", v/rgb)
	}
}

// Second review: customers during a term suspension, an on/off round trip
// of unlimited clients, deny_edit, and PasarGuard's extension of an ended
// client of a usage reseller.
func TestUsageBillingReview2(t *testing.T) {
	ctx := context.Background()
	t.Run("customer and term", func(t *testing.T) {
		r := newRV(t)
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
		if err := r.s.CustomerSetOn(ctx, "c1", false); err != nil {
			t.Fatal(err)
		}
		if err := r.s.CustomerSetOn(ctx, "c1", true); err == nil || r.enabled("c1") {
			t.Fatalf("customer on during the suspension: %v", err)
		}
		// Neither the reseller.
		if _, err := r.s.repEditClient(ctx, "shop", "c1", clientEdit{Enabled: ptr(true)}); !errors.Is(err, ErrPolicy) {
			t.Fatalf("reseller on during the suspension: %v", err)
		}
		if err := r.s.pgSetEnabled(ctx, "shop", "c1", true); !errors.Is(err, ErrPolicy) {
			t.Fatalf("PasarGuard on during the suspension: %v", err)
		}
		cv, _ := r.s.clientView(ctx, "c1")
		cl := cv.Client
		cl.Enabled = true
		if err := r.s.RepPutClient(ctx, "shop", "shop", cl, "volume"); !errors.Is(err, ErrPolicy) {
			t.Fatalf("panel on during the suspension: %v", err)
		}
		// Renewed: the paused customer stays off, and may resume.
		if _, err := r.s.SetRepTerm(ctx, "admin", "shop", r.clock.Unix()+30*86400, "", -1); err != nil {
			t.Fatal(err)
		}
		if r.enabled("c1") {
			t.Fatal("paused by its customer: stays off after the renewal")
		}
		if err := r.s.CustomerSetOn(ctx, "c1", true); err != nil || !r.enabled("c1") {
			t.Fatalf("resume after the renewal: %v", err)
		}
	})
	t.Run("round trip units", func(t *testing.T) {
		r := newRV(t)
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 10, Units: 20}); err != nil {
			t.Fatal(err)
		}
		for _, n := range []string{"u1", "u2", "u3", "u4", "u5"} {
			if err := r.put("shop", n, -1, "unlimited", 45); err != nil {
				t.Fatal(err)
			}
		}
		_, u0, _ := r.credit("shop")
		if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", true); err != nil {
			t.Fatal(err)
		}
		_, u1, _ := r.credit("shop")
		if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); err != nil {
			t.Fatal(err)
		}
		if _, u2, _ := r.credit("shop"); u1 != u0+5 || u2 != u0 {
			t.Fatalf("units %d -> %d -> %d", u0, u1, u2)
		}
		// Made under usage billing: a started 30 days costs a unit.
		if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", true); err != nil {
			t.Fatal(err)
		}
		if err := r.put("shop", "u6", -1, "unlimited", 29); err != nil {
			t.Fatal(err)
		}
		_, ua, _ := r.credit("shop")
		if _, err := r.s.SetRepUsageBilling(ctx, "admin", "shop", false); err != nil {
			t.Fatal(err)
		}
		if _, ub, _ := r.credit("shop"); ua-ub != 5+1 {
			t.Fatalf("off takes 5 for the old clients and 1 for the new: %d", ua-ub)
		}
	})
	t.Run("deny_edit", func(t *testing.T) {
		r := newRV(t)
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 1, UsageBilling: true}); err != nil {
			t.Fatal(err)
		}
		if err := r.put("shop", "c1", 10*rgb, "volume", 30); err != nil {
			t.Fatal(err)
		}
		r.use("c1", 2*rgb)
		repUsageTick(ctx, r.s)
		pol, _ := r.s.RepPolicyOf(ctx, "shop")
		pol.DenyEdit = true
		if err := r.s.SetRepPolicy(ctx, "shop", pol); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.repEditClient(ctx, "shop", "c1", clientEdit{Enabled: ptr(false)}); !errors.Is(err, ErrPolicy) {
			t.Fatalf("deny_edit: %v", err)
		}
		var n int
		_ = r.s.ro.QueryRow(`SELECT COUNT(*) FROM rep_usage_off WHERE email='c1'`).Scan(&n)
		if n != 1 {
			t.Fatal("the hold stays")
		}
	})
	t.Run("PasarGuard extension of an ended client", func(t *testing.T) {
		r := newRV(t)
		if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100, UsageBilling: true}); err != nil {
			t.Fatal(err)
		}
		if err := r.put("shop", "c1", 50*rgb, "volume", 1); err != nil {
			t.Fatal(err)
		}
		r.use("c1", 10*rgb)
		*r.clock = r.clock.Add(2 * 24 * time.Hour)
		r.s.runExpiryRefunds(ctx)
		cur, err := r.s.clientView(ctx, "c1")
		if err != nil || cur.VolumeBytes != 10*rgb {
			t.Fatalf("lowered to what it used: %d %v", cur.VolumeBytes/rgb, err)
		}
		p := &pgSrv{s: r.s}
		exp := fmt.Sprint(r.clock.Unix() + 30*86400)
		if err := p.modify(ctx, "shop", cur, pgIn{Expire: []byte(exp)}); err != nil {
			t.Fatal(err)
		}
		if cv, _ := r.s.clientView(ctx, "c1"); cv.VolumeBytes != 50*rgb {
			t.Fatalf("the extension keeps the unused 40 GB: %d GB", cv.VolumeBytes/rgb)
		}
		if v, _, _ := r.credit("shop"); v != 90*rgb {
			t.Fatalf("free under usage billing: %d", v/rgb)
		}
	})
}

// Third review: an old user is not switched on during a term suspension.
func TestUsageBillingLegacyDuringSuspension(t *testing.T) {
	r := newRV(t)
	ctx := context.Background()
	if err := r.s.CreateRep(ctx, "admin", RepCreate{ID: "shop", Password: "shop-password-1", CreditGB: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`INSERT INTO clients(email,uuid,secret,enabled,volume_bytes,expires_unix,duration_seconds,max_ips,sub_token,created_unix,rep_id,plan) VALUES('o1','u-o1','x',1,0,0,0,0,'tok-o1',1,'shop','volume')`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`INSERT INTO legacy_clients(email,rep_id) VALUES('o1','shop')`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.db.Exec(`UPDATE reps SET term_until=?, term_mode='suspend', term_told=4 WHERE id='shop'`, r.clock.Unix()-86400); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.suspendRepClients(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	if err := r.s.pgSetEnabled(ctx, "shop", "o1", true); !errors.Is(err, ErrPolicy) || r.enabled("o1") {
		t.Fatalf("old user on during the suspension: %v", err)
	}
}
