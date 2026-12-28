package hubcore

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// The dashboard keeps its days of traffic for a while (they are read from
// every usage row), shows the events as they are now, and starts a new day
// afresh.
func TestDashboardKeepsItsTraffic(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	seed(t, s)
	day := panelDay(*now)
	if _, err := s.db.Exec(`INSERT INTO usage_daily(email,node_id,day,up,down) VALUES('alice','de-1',?,1,9)`, day); err != nil {
		t.Fatal(err)
	}
	first, err := s.insightsShared(ctx, 7)
	if err != nil || len(first.Daily) != 7 || first.Daily[6].Up != 1 || len(first.Events) != 0 {
		t.Fatalf("%v %+v", err, first)
	}
	// More traffic and an event a moment later: the event is seen, the
	// traffic is as it was worked out.
	if _, err := s.db.Exec(`UPDATE usage_daily SET up=up+100 WHERE email='alice'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO events(unix,node_id,email,kind) VALUES(1,'de-1','bob','blocked:volume')`); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	again, err := s.insightsShared(ctx, 7)
	if err != nil || again.Daily[6].Up != 1 || len(again.Events) != 1 {
		t.Fatalf("a minute later: %v up=%d events=%d", err, again.Daily[6].Up, len(again.Events))
	}
	if n := s.panelC.reads.Load(); n != 1 {
		t.Fatalf("%d reads of the usage rows, want 1", n)
	}
	// Another range is its own answer.
	if wide, err := s.insightsShared(ctx, 28); err != nil || len(wide.Daily) != 28 || wide.Daily[27].Up != 101 {
		t.Fatalf("28 days: %v %+v", err, wide.Daily)
	}
	// Past its age: read again.
	*now = now.Add(insightsUsageAge)
	fresh, err := s.insightsShared(ctx, 7)
	if err != nil || fresh.Daily[6].Up != 101 {
		t.Fatalf("after its age: %v up=%d", err, fresh.Daily[6].Up)
	}
	// What the tests and reports call directly is never kept.
	if _, err := s.db.Exec(`UPDATE usage_daily SET up=up+1 WHERE email='alice'`); err != nil {
		t.Fatal(err)
	}
	if in, err := s.Insights(ctx, 7); err != nil || in.Daily[6].Up != 102 {
		t.Fatalf("Insights itself: %v up=%d", err, in.Daily[6].Up)
	}
}

// One answer is worked out at a time: a request that arrives meanwhile
// takes that answer, and reads for itself only if it failed.
func TestPanelAnswerWorkedOutOnce(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	var mu sync.Mutex
	calls := 0
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	read := func(context.Context) (any, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		entered <- struct{}{}
		<-release
		return n, nil
	}
	got := make(chan any, 2)
	ask := func() {
		v, err := s.cachedSlow(ctx, "answer", time.Minute, read)
		if err != nil {
			got <- err
			return
		}
		got <- v
	}
	go ask()
	<-entered // the first is reading
	go ask()
	time.Sleep(50 * time.Millisecond) // the second finds it in progress (or, later, its answer)
	close(release)
	for i := 0; i < 2; i++ {
		if v := <-got; v != 1 {
			t.Fatalf("answer %v, want the first read's", v)
		}
	}
	mu.Lock()
	n := calls
	mu.Unlock()
	if n != 1 {
		t.Fatalf("worked out %d times", n)
	}

	// A read that fails is not an answer: the one waiting reads for itself.
	fail := true
	entered2 := make(chan struct{}, 4)
	release2 := make(chan struct{})
	flaky := func(context.Context) (any, error) {
		mu.Lock()
		bad := fail
		fail = false
		mu.Unlock()
		entered2 <- struct{}{}
		<-release2
		if bad {
			return nil, errors.New("read failed")
		}
		return "ok", nil
	}
	res := make(chan any, 2)
	ask2 := func() {
		v, err := s.cachedSlow(ctx, "flaky", time.Minute, flaky)
		if err != nil {
			res <- err
			return
		}
		res <- v
	}
	go ask2()
	<-entered2
	go ask2()
	time.Sleep(50 * time.Millisecond)
	close(release2)
	var oks, errs int
	for i := 0; i < 2; i++ {
		switch (<-res).(type) {
		case error:
			errs++
		default:
			oks++
		}
	}
	if oks != 1 || errs != 1 {
		t.Fatalf("%d answers and %d failures; want the failed read's caller told, and the other served", oks, errs)
	}
}
