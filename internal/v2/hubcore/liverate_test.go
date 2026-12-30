package hubcore

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func roomSeed(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	for _, id := range []string{"n1", "n2"} {
		if _, err := s.CreateNode(ctx, id, "Node "+id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutRep(ctx, Rep{ID: "ali", Name: "Ali Shop", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTenant(ctx, Tenant{ID: "tish", Name: "Tishtar", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"a1", "ali"}, {"me1", ""}, {"t-u1", "~tish"}} {
		if err := s.PutClient(ctx, Client{Email: c[0], Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE clients SET rep_id=? WHERE email=?`, c[1], c[0]); err != nil {
			t.Fatal(err)
		}
	}
}

// The control room's speeds: what the nodes reported in the last three whole
// slots over their seconds, by group, node, reseller and client; a first
// report and a stale one are not speed; a report is spread over the time it
// covers; a shop is figures only.
func TestRoomLive(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	roomSeed(t, s)
	t0 := now.Unix() // a slot's first second
	if t0%rateBucket != 0 {
		t.Fatal("the test's clock starts on a slot")
	}
	if _, err := s.db.Exec(`INSERT INTO seller_usage_daily(seller,node_id,day,bytes) VALUES('~tish','n1',?,7000),('ali','n1',?,900),('','n2',?,50),('?','n2',?,5)`,
		panelDay(*now), panelDay(*now), panelDay(*now), panelDay(*now)); err != nil {
		t.Fatal(err)
	}
	// Each node's first report since the start says nothing of speed.
	s.rateAdd("n1", 1, t0, []liveAdd{{"a1", 1 << 30}})
	s.rateAdd("n2", 1, t0+5, []liveAdd{{"a1", 1 << 30}})
	// Five seconds later each: one slot.
	s.rateAdd("n1", 2, t0+5, []liveAdd{{"a1", 1500}, {"me1", 300}, {"t-u1", 6000}})
	s.rateAdd("n2", 2, t0+10, []liveAdd{{"tish+ghost", 3000}, {"a1", 1500}, {"nobody", 0}})
	// A node that was cut off sends what it kept: not speed.
	s.rateAdd("n1", 3, t0+50, []liveAdd{{"a1", 1 << 40}})

	const settle = rateSettle * rateBucket // a slot counts once it has settled
	*now = time.Unix(t0+15+settle, 0)
	v, err := s.RoomLive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.BPS != 820 || v.Window != 15 || v.Step != 5 || len(v.Hist) != rateHist || v.Hist[rateHist-1] != 820 || v.Hist[rateHist-2] != 520 || v.Hist[0] != 0 {
		t.Fatalf("speed %d, chart ends %v", v.BPS, v.Hist[rateHist-3:])
	}
	if v.Warm || v.Peak != 0 {
		t.Fatalf("no peak from a ring still filling: %+v", v)
	}
	if v.Users != 3 || v.Today != 7955 || len(v.Groups) != 3 {
		t.Fatalf("totals %+v", v)
	}
	shop, reps, own := v.Groups[0], v.Groups[1], v.Groups[2]
	if shop.Key != "~tish" || shop.Name != "Tishtar" || !shop.StatsOnly || shop.BPS != 600 || shop.Users != 1 || shop.Today != 7000 {
		t.Fatalf("the shop %+v", shop)
	}
	if reps.Key != "reps" || reps.BPS != 200 || reps.Users != 1 || reps.Panels != 1 || reps.Today != 900 || reps.StatsOnly {
		t.Fatalf("the resellers %+v", reps)
	}
	if own.Key != "own" || own.BPS != 20 || own.Users != 1 || own.Today != 50 {
		t.Fatalf("the owner's own %+v", own)
	}
	if len(v.Nodes) != 2 || v.Nodes[0].ID != "n1" || v.Nodes[0].BPS != 520 || v.Nodes[1].BPS != 300 || v.Nodes[0].Name != "Node n1" {
		t.Fatalf("nodes %+v", v.Nodes)
	}
	if len(v.TopReps) != 1 || v.TopReps[0].ID != "ali" || v.TopReps[0].Name != "Ali Shop" || v.TopReps[0].BPS != 200 || v.TopReps[0].Users != 1 {
		t.Fatalf("fastest resellers %+v", v.TopReps)
	}
	// A shop's clients are not listed, however fast.
	if len(v.TopUsers) != 2 || v.TopUsers[0].ID != "a1" || v.TopUsers[0].Owner != "ali" || v.TopUsers[0].BPS != 200 || v.TopUsers[1].ID != "me1" || v.TopUsers[1].Owner != "" {
		t.Fatalf("fastest clients %+v", v.TopUsers)
	}
	// One answer serves every page for roomSnapAge.
	s.rateAdd("n2", 3, t0+14, []liveAdd{{"me1", 15000}})
	if again, _ := s.RoomLive(ctx); again.BPS != 820 {
		t.Fatal("the answer was worked out again at once")
	}

	// A report covering twelve seconds is spread over three slots, and its
	// second part (the same seq) with it.
	s2, now2 := newStore(t)
	roomSeed(t, s2)
	s2.rateAdd("n2", 1, t0+10, []liveAdd{{"me1", 1}})
	s2.rateAdd("n2", 2, t0+22, []liveAdd{{"me1", 1200}})
	s2.rateAdd("n2", 2, t0+22, []liveAdd{{"a1", 301}})
	*now2 = time.Unix(t0+20+settle, 0) // the slot of second 20 is not counted yet: two of the three are
	if v, _ := s2.RoomLive(ctx); v.BPS != (400+400+100+100)/15 {
		t.Fatalf("two slots of a spread report: %d", v.BPS)
	}
	*now2 = time.Unix(t0+25+settle, 0)
	v, _ = s2.RoomLive(ctx)
	if v.BPS != 1501/15 || v.Groups[len(v.Groups)-1].BPS != 80 || v.Groups[len(v.Groups)-2].BPS != 301/15 {
		t.Fatalf("a spread report: %d %+v", v.BPS, v.Groups)
	}
	// Every client's speed, for the list of users.
	if sp := s2.roomSpeeds(); sp["me1"] != 80 || sp["a1"] != 301/15 {
		t.Fatalf("speeds %v", sp)
	}
	// Sums by client are dropped from slots that have grown old.
	s2.rateAdd("n2", 3, t0+27, []liveAdd{{"me1", 10}})
	s2.rateAdd("n2", 4, t0+52, []liveAdd{{"me1", 10}})
	kept := 0
	for i := range s2.rate.slots {
		if s2.rate.slots[i].email != nil {
			kept++
		}
	}
	if kept > rateEmails {
		t.Fatalf("%d slots keep sums by client", kept)
	}
}

// The day's peak: taken only once the ring is full, kept in a setting so a
// restart does not lose it, and started over with the day.
func TestRoomPeak(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	if p := s.roomPeak(ctx, *now, 900, false); p != 0 {
		t.Fatal("a peak from a ring still filling", p)
	}
	if p := s.roomPeak(ctx, *now, 500, true); p != 500 {
		t.Fatal(p)
	}
	if p := s.roomPeak(ctx, *now, 400, true); p != 500 {
		t.Fatal("a lower speed is no new peak", p)
	}
	if got := s.Setting(ctx, "room_peak"); got != panelDay(*now)+" 500" {
		t.Fatalf("kept %q", got)
	}
	// Higher within the minute: shown at once, written with the next minute.
	if p := s.roomPeak(ctx, *now, 700, true); p != 700 || s.Setting(ctx, "room_peak") != panelDay(*now)+" 500" {
		t.Fatal("written more than once a minute", p)
	}
	*now = now.Add(time.Minute)
	if p := s.roomPeak(ctx, *now, 10, true); p != 700 || s.Setting(ctx, "room_peak") != panelDay(*now)+" 700" {
		t.Fatal("the higher peak was not written", p)
	}
	// After a restart it is read back.
	s.rate = liveRate{}
	if p := s.roomPeak(ctx, *now, 100, false); p != 700 {
		t.Fatal("lost with a restart", p)
	}
	// A new day starts from nothing.
	*now = now.Add(24 * time.Hour)
	if p := s.roomPeak(ctx, *now, 30, true); p != 30 {
		t.Fatal("yesterday's peak today", p)
	}
}

// The list of users: the owner's and the resellers', never a shop's; by
// group, filter and search (a reseller's name too), the fastest first. And
// the pages are the owner's alone.
func TestRoomUsers(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	roomSeed(t, s)
	if err := s.PutClient(ctx, Client{Email: "a2", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	_, _ = s.db.Exec(`UPDATE clients SET rep_id='ali' WHERE email='a2'`)
	t0 := now.Unix()
	s.rateAdd("n1", 1, t0, []liveAdd{{"a1", 1}})
	s.rateAdd("n1", 2, t0+5, []liveAdd{{"a1", 300}, {"me1", 3000}, {"t-u1", 90000}})
	*now = time.Unix(t0+10+rateSettle*rateBucket, 0)
	list, counts, err := s.RoomUsers(ctx, "", "", "")
	if err != nil || len(list) != 3 || list[0].Name != "me1" || list[0].BPS != 200 || list[1].Name != "a1" || list[1].BPS != 20 || list[1].Seller != "ali" || list[1].SellerName != "Ali Shop" {
		t.Fatalf("all %v %+v", err, list)
	}
	if counts["all"] != 3 || counts["off"] != 1 {
		t.Fatalf("counts %v", counts)
	}
	if list, counts, _ := s.RoomUsers(ctx, "reps", "off", ""); len(list) != 1 || list[0].Name != "a2" || counts["all"] != 2 {
		t.Fatalf("a reseller's switched-off client %+v %v", list, counts)
	}
	if list, _, _ := s.RoomUsers(ctx, "own", "", ""); len(list) != 1 || list[0].Name != "me1" {
		t.Fatalf("the owner's own %+v", list)
	}
	if list, _, _ := s.RoomUsers(ctx, "", "", "ali sh"); len(list) != 2 {
		t.Fatalf("by the reseller's name %+v", list)
	}
	if list, _, _ := s.RoomUsers(ctx, "", "", "t-u1"); len(list) != 0 {
		t.Fatalf("a shop's client was listed %+v", list)
	}

	const mainTok = "111:main-bot-token-main-bot-token-000"
	SetTelegramToken(mainTok)
	defer SetTelegramToken("")
	_ = s.SetSetting(ctx, "tg_owners", "500")
	_ = s.SetTgRepOwners(ctx, "ali", []int64{600})
	h := SubHandler(s)
	get := func(chat, path string) (int, []byte) {
		req := httptest.NewRequest("GET", "https://hub.example/app/api/"+path, nil)
		req.Header.Set("X-Init-Data", signInitData(mainTok, `{"id":`+chat+`,"first_name":"A"}`, *now))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}
	for _, p := range []string{"m/room", "m/room/users"} {
		if code, _ := get("600", p); code != 403 {
			t.Fatalf("%s for a reseller: %d", p, code)
		}
		if code, _ := get("777", p); code == 200 {
			t.Fatalf("%s for a stranger: %d", p, code)
		}
	}
	code, body := get("500", "m/room")
	var live RoomLive
	if code != 200 || json.Unmarshal(body, &live) != nil || len(live.Groups) != 3 || len(live.Hist) != rateHist || live.Groups[0].Key != "~tish" {
		t.Fatalf("the owner's room %d %s", code, body)
	}
	code, body = get("500", "m/room/users?g=reps&q=a1")
	var users struct {
		Users  []RoomUser     `json:"users"`
		Counts map[string]int `json:"counts"`
	}
	if code != 200 || json.Unmarshal(body, &users) != nil || len(users.Users) != 1 || users.Users[0].Name != "a1" || users.Users[0].Seller != "ali" {
		t.Fatalf("the owner's list %d %s", code, body)
	}
}
