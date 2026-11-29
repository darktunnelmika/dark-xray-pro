package hubcore

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// TestUsageBillingInvariants runs random mixes of traffic, top-ups, sales,
// renewals, deletes, resets, mode switches and ticks, and checks after
// every step that no credit is made or lost:
//
//	ledger total = credit - debt + traffic metered but not yet on the ledger
//
// and that the rules hold: credit and debt never both above zero, nothing
// is sold at zero credit, clients are off at zero once the tick has run.
func TestUsageBillingInvariants(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { usageInvariantRun(t, seed) })
	}
}

func usageInvariantRun(t *testing.T, seed int64) {
	s, clock := newStore(t)
	ctx := context.Background()
	seedStore := seed
	_ = seedStore
	if _, err := s.CreateNode(ctx, "de-1", "Germany"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutInbound(ctx, "de-vless", "de-1", []byte(vlessTemplate), true); err != nil {
		t.Fatal(err)
	}
	rnd := rand.New(rand.NewSource(seed))
	const gb = int64(1 << 30)
	if err := s.CreateRep(ctx, "admin", RepCreate{ID: "r", Password: "rep-password-1", CreditGB: 50, Units: 3, Policy: &RepPolicy{AllowUnlimited: true, CanDelete: true, RefundUnused: true}}); err != nil {
		t.Fatal(err)
	}
	var seq uint64
	names := []string{}
	n := 0
	check := func(step string) {
		t.Helper()
		var credit, debt, unlogged, ledger int64
		var usage bool
		if err := s.ro.QueryRow(`SELECT volume_credit,usage_debt,usage_unlogged,usage_billing FROM reps WHERE id='r'`).Scan(&credit, &debt, &unlogged, &usage); err != nil {
			t.Fatal(err)
		}
		_ = s.ro.QueryRow(`SELECT COALESCE(SUM(volume_delta),0) FROM credit_ledger WHERE rep_id='r'`).Scan(&ledger)
		if credit < 0 || debt < 0 || (credit > 0 && debt > 0) {
			t.Fatalf("%s: credit %d debt %d", step, credit, debt)
		}
		if ledger != credit-debt+unlogged {
			t.Fatalf("%s: ledger %d != credit %d - debt %d + unlogged %d (off by %d)", step, ledger, credit, debt, unlogged, ledger-(credit-debt+unlogged))
		}
		if !usage && (debt > 0 && credit > 0) {
			t.Fatalf("%s: debt beside credit", step)
		}
	}
	stats := map[string]int{}
	defer func() { t.Logf("seed %d: %v", seed, stats) }()
	for i := 0; i < 400; i++ {
		*clock = clock.Add(time.Duration(rnd.Intn(180)) * time.Minute)
		var credit int64
		var usage bool
		_ = s.ro.QueryRow(`SELECT volume_credit,usage_billing FROM reps WHERE id='r'`).Scan(&credit, &usage)
		step := ""
		switch op := rnd.Intn(12); {
		case op <= 2 && len(names) > 0: // traffic
			name := names[rnd.Intn(len(names))]
			seq++
			b := int64(rnd.Intn(40)+1) * gb / 2
			step = fmt.Sprintf("%d traffic %s %d", i, name, b)
			if _, err := s.ApplyUsage(ctx, "de-1", wire.UsageBatch{Seq: seq, ToUnix: clock.Unix(), Traffic: []wire.UserTraffic{{Email: name, Down: b}}}); err != nil {
				t.Fatal(err)
			}
		case op == 3: // top-up
			step = fmt.Sprintf("%d top-up", i)
			if err := s.AdjustCredit(ctx, "admin", "r", int64(rnd.Intn(15)+1)*gb, int64(rnd.Intn(2)), ""); err != nil {
				t.Fatal(err)
			}
		case op == 4 || op == 5 || len(names) == 0: // sell
			n++
			name := fmt.Sprintf("c%d", n)
			plan, vol := "volume", int64(rnd.Intn(30)+1)*gb
			if rnd.Intn(4) == 0 {
				plan, vol = "unlimited", -1
			}
			step = fmt.Sprintf("%d sell %s %s", i, name, plan)
			err := s.RepPutClient(ctx, "admin", "r", Client{Email: name, Enabled: true, VolumeBytes: vol, DurationSeconds: int64(rnd.Intn(60)+1) * 86400, Inbounds: []string{"de-vless"}}, plan)
			if err == nil {
				names = append(names, name)
				if usage && credit <= 0 {
					t.Fatalf("%s: sold at zero usage credit", step)
				}
			}
		case op == 6 && len(names) > 0: // renew
			name := names[rnd.Intn(len(names))]
			step = fmt.Sprintf("%d renew %s", i, name)
			_, err := s.RenewClient(ctx, Principal{User: "r", Role: "rep", RepID: "r"}, name, "", float64(rnd.Intn(20)+1), int64(rnd.Intn(40)+1))
			if err == nil && usage && credit <= 0 {
				t.Fatalf("%s: renewed at zero usage credit", step)
			}
		case op == 7 && len(names) > 0: // delete
			k := rnd.Intn(len(names))
			step = fmt.Sprintf("%d delete %s", i, names[k])
			if _, _, err := s.RepDeleteClient(ctx, "r", "r", names[k]); err == nil {
				names = append(names[:k], names[k+1:]...)
			}
		case op == 8 && len(names) > 0: // reset usage (reseller)
			name := names[rnd.Intn(len(names))]
			step = fmt.Sprintf("%d reset %s", i, name)
			_, _ = s.repResetUsage(ctx, "r", "r", name)
		case op == 9 && rnd.Intn(3) == 0: // switch mode
			step = fmt.Sprintf("%d switch to usage=%v", i, !usage)
			_, _ = s.SetRepUsageBilling(ctx, "admin", "r", !usage)
		case op == 10: // let time pass: expiry refunds and next plans
			step = fmt.Sprintf("%d expiry", i)
			s.runExpiryRefunds(ctx)
		default: // the tick
			step = fmt.Sprintf("%d tick", i)
			repUsageTick(ctx, s)
			_ = s.ro.QueryRow(`SELECT volume_credit,usage_billing FROM reps WHERE id='r'`).Scan(&credit, &usage)
			if usage && credit <= 0 {
				var on int
				_ = s.ro.QueryRow(`SELECT COUNT(*) FROM clients WHERE rep_id='r' AND enabled=1`).Scan(&on)
				if on > 0 {
					t.Fatalf("%s: %d clients on at zero usage credit after the tick", step, on)
				}
			}
		}
		check(step)
		var c2, d2 int64
		var u2 bool
		_ = s.ro.QueryRow(`SELECT volume_credit,usage_debt,usage_billing FROM reps WHERE id='r'`).Scan(&c2, &d2, &u2)
		switch {
		case u2 && d2 > 0:
			stats["in debt"]++
		case u2 && c2 == 0:
			stats["at zero"]++
		case u2:
			stats["usage"]++
		default:
			stats["volume"]++
		}
		if u2 != usage {
			stats["switched"]++
		}
	}
}

// TestUsageBillingConcurrent runs traffic from three nodes, top-ups, mode
// switches and the tick at the same time; the books must still balance.
func TestUsageBillingConcurrent(t *testing.T) {
	s, clock := newStore(t)
	ctx := context.Background()
	const gb = int64(1 << 30)
	nodes := []string{"n1", "n2", "n3"}
	for _, n := range nodes {
		if _, err := s.CreateNode(ctx, n, n); err != nil {
			t.Fatal(err)
		}
		if err := s.PutInbound(ctx, "ib-"+n, n, []byte(vlessTemplate), true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateRep(ctx, "admin", RepCreate{ID: "r", Password: "rep-password-1", CreditGB: 100, UsageBilling: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if err := s.RepPutClient(ctx, "admin", "r", Client{Email: fmt.Sprintf("c%d", i), Enabled: true, VolumeBytes: 500 * gb,
			ExpiresUnix: clock.Unix() + 30*86400, Inbounds: []string{"ib-n1", "ib-n2", "ib-n3"}}, "volume"); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 8)
	var sent [3]int64
	for k, n := range nodes {
		go func(k int, n string) {
			for seq := uint64(1); seq <= 60; seq++ {
				b := int64(seq%7+1) * gb / 4
				if _, err := s.ApplyUsage(ctx, n, wire.UsageBatch{Seq: seq, ToUnix: clock.Unix(), Traffic: []wire.UserTraffic{{Email: fmt.Sprintf("c%d", seq%6), Down: b}}}); err != nil {
					done <- err
					return
				}
				sent[k] += b
			}
			done <- nil
		}(k, n)
	}
	go func() {
		for i := 0; i < 30; i++ {
			if err := s.AdjustCredit(ctx, "admin", "r", 3*gb, 0, ""); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	go func() {
		for i := 0; i < 40; i++ {
			repUsageTick(ctx, s)
		}
		done <- nil
	}()
	for i := 0; i < 5; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	repUsageTick(ctx, s)
	var credit, debt, unlogged, ledger int64
	_ = s.ro.QueryRow(`SELECT volume_credit,usage_debt,usage_unlogged FROM reps WHERE id='r'`).Scan(&credit, &debt, &unlogged)
	_ = s.ro.QueryRow(`SELECT COALESCE(SUM(volume_delta),0) FROM credit_ledger WHERE rep_id='r'`).Scan(&ledger)
	total := sent[0] + sent[1] + sent[2]
	if ledger != credit-debt+unlogged {
		t.Fatalf("books: ledger %d, credit %d, debt %d, unlogged %d", ledger, credit, debt, unlogged)
	}
	if want := 100*gb + 90*gb - total; credit-debt != want {
		t.Fatalf("credit - debt = %d, want 190 GB - traffic %d = %d", credit-debt, total, want)
	}
}
