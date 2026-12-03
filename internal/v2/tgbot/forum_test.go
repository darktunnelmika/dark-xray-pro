package tgbot

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
	"github.com/darktunnelmika/dark-xray-pro/internal/v2/wire"
)

// fakeForum is fakeAPI that can also post into forum topics; a thread's
// messages are recorded with chat = group and thread kept apart.
type fakeForum struct {
	fakeAPI
	topics  map[string]int64
	threads map[int64]int64 // message id -> thread
	posts   []threadPost
}

type threadPost struct {
	thread int64
	text   string
}

func (f *fakeForum) CreateForumTopic(_ context.Context, chat int64, name string, _ int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.topics == nil {
		f.topics = map[string]int64{}
	}
	id := int64(100 + len(f.topics))
	f.topics[name] = id
	return id, nil
}

func (f *fakeForum) SendThread(ctx context.Context, chat, thread int64, text string, kb *Keyboard) (int64, error) {
	id, err := f.Send(ctx, chat, text, kb, 0)
	f.mu.Lock()
	if f.threads == nil {
		f.threads = map[int64]int64{}
	}
	f.threads[id] = thread
	f.posts = append(f.posts, threadPost{thread, text})
	f.mu.Unlock()
	return id, err
}

func (f *fakeForum) SendPhotoIDThread(ctx context.Context, chat, thread int64, fileID, caption string, kb *Keyboard) error {
	return f.SendPhotoID(ctx, chat, fileID, caption, kb)
}

func (f *fakeForum) SendDocumentThread(ctx context.Context, chat, thread int64, name string, data []byte, caption string) error {
	return f.SendDocument(ctx, chat, name, data, caption)
}

func groupMsg(group, user int64, text string, replyTo int64) Update {
	m := &Message{ID: 900, From: &User{ID: user}, Chat: Chat{ID: group, Type: "supergroup", IsForum: true, Title: "Dark staff"}, Text: text}
	if replyTo != 0 {
		m.ReplyTo = &Message{ID: replyTo}
	}
	return Update{Message: m}
}

func TestForumNotices(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	api := &fakeForum{}
	const owner, group, cust = int64(1), int64(-1001), int64(5000)
	b := &Bot{Store: s, API: api, SubBase: "https://x", Logf: t.Logf, Owners: map[int64]bool{owner: true}}
	// A stranger cannot set the group up; the owner can.
	b.Handle(ctx, groupMsg(group, 777, "/setup", 0))
	if len(api.topics) != 0 {
		t.Fatal("stranger set it up")
	}
	b.Handle(ctx, groupMsg(group, owner, "/setup@test_bot", 0))
	if len(api.topics) != len(ownerTopics) {
		t.Fatalf("topics: %v", api.topics)
	}
	find(t, api.take(), group, "اعلان‌ها از این به بعد")
	// A ticket lands in the group's ticket topic, not the private chat.
	b.Handle(ctx, cb(cust, "support"))
	b.Handle(ctx, msg(cust, "help me"))
	out := api.take()
	m := find(t, out, group, "help me")
	for _, x := range out {
		if x.chat == owner {
			t.Fatal("notice also went to the private chat")
		}
	}
	var noticeID int64
	for id, th := range api.threads {
		if th == api.topics["🎫 تیکت‌ها"] && id > noticeID {
			noticeID = id
		}
	}
	_ = m
	// The owner answers by Reply in the group; others' replies do nothing.
	b.Handle(ctx, groupMsg(group, 777, "spam", noticeID))
	for _, x := range api.take() {
		if x.chat == cust {
			t.Fatal("a stranger answered")
		}
	}
	b.Handle(ctx, groupMsg(group, owner, "try again now", noticeID))
	out = api.take()
	find(t, out, cust, "try again now")
	find(t, out, group, "ارسال شد")
	// Node notices go to their topic too; /unsetup brings them back.
	b.notify(ctx, "nodes", "node down", nil)
	find(t, api.take(), group, "node down")
	b.Handle(ctx, groupMsg(group, owner, "/unsetup", 0))
	api.take()
	b.notify(ctx, "nodes", "node up", nil)
	find(t, api.take(), owner, "node up")
}

func TestNodeAlertsWaitForGrace(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	clock := time.Unix(1794800000, 0)
	s.SetClock(func() time.Time { return clock })
	_, _ = s.CreateNode(ctx, "tr-1", "TR")
	sync := func(up bool, since int64) {
		h := wire.Host{Tunnels: []wire.Tunnel{{Name: "turkey", Iface: "dgr1", Peer: "10.77.10.1", Up: up, Since: since}}}
		if _, err := s.Sync(ctx, "tr-1", wire.SyncRequest{AgentVersion: "v", Host: &h}); err != nil {
			t.Fatal(err)
		}
	}
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{1: true}, Logf: t.Logf, Now: func() time.Time { return clock }}
	sync(true, clock.Unix())
	b.watchNodes(ctx)
	step := func(sec int64, synced bool) []sent {
		clock = clock.Add(time.Duration(sec) * time.Second)
		if synced {
			sync(true, clock.Unix()-1000)
		}
		b.watchNodes(ctx)
		return api.take()
	}
	// A 40-second hiccup says nothing, before or after.
	if out := step(40, false); len(out) != 0 {
		t.Fatalf("hiccup alerted: %+v", out)
	}
	if out := step(5, true); len(out) != 0 {
		t.Fatalf("hiccup recovery alerted: %+v", out)
	}
	// Three minutes down: one alert, then one when it is back.
	step(60, false)
	if out := step(130, false); len(out) != 1 || !strings.Contains(out[0].text, "به پنل وصل نیست") {
		t.Fatalf("down: %+v", out)
	}
	if out := step(60, false); len(out) != 0 {
		t.Fatal("repeated down alert")
	}
	if out := step(5, true); len(out) != 1 || !strings.Contains(out[0].text, "دوباره") {
		t.Fatalf("back: %+v", out)
	}
	// A tunnel down for a minute is quiet; three minutes alerts once.
	clock = clock.Add(5 * time.Second)
	sync(false, clock.Unix()-60)
	b.watchNodes(ctx)
	if out := api.take(); len(out) != 0 {
		t.Fatalf("short tunnel drop alerted: %+v", out)
	}
	clock = clock.Add(5 * time.Second)
	sync(false, clock.Unix()-200)
	b.watchNodes(ctx)
	if out := api.take(); len(out) != 1 || !strings.Contains(out[0].text, "تونل") {
		t.Fatalf("tunnel down: %+v", out)
	}
	clock = clock.Add(5 * time.Second)
	sync(true, clock.Unix())
	b.watchNodes(ctx)
	if out := api.take(); len(out) != 1 || !strings.Contains(out[0].text, "دوباره وصل") {
		t.Fatalf("tunnel back: %+v", out)
	}
}

func TestRenewalReminder(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	_ = s.PutClient(ctx, hubcore.Client{Email: "soon", Enabled: true, VolumeBytes: 10 << 30, ExpiresUnix: time.Now().Unix() + 2*86400, Inbounds: []string{"in1"}})
	_ = s.TgLink(ctx, 4242, "soon")
	if _, _, err := s.RemindRenewal(ctx, hubcore.Principal{Role: "owner"}, "soon"); err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{}
	// A reseller's bot leaves the owner's reminder alone; the main bot sends it once.
	rb := &Bot{Store: s, API: api, Seller: "ali", Logf: t.Logf}
	rb.deliverReminders(ctx)
	if len(api.take()) != 0 {
		t.Fatal("reseller bot sent the owner's reminder")
	}
	b := &Bot{Store: s, API: api, Logf: t.Logf}
	b.deliverReminders(ctx)
	m := find(t, api.take(), 4242, "یادآوری تمدید")
	if m.kb == nil || !strings.Contains(fmt.Sprint(m.kb.Rows), "rnw:soon") {
		t.Fatalf("no renew button: %+v", m.kb)
	}
	b.deliverReminders(ctx)
	if len(api.take()) != 0 {
		t.Fatal("sent twice")
	}
}

// With a group, payment receipts still come to the owners' private chats
// (with the buttons), and the group gets one line once each is decided.
// HUB alerts go to their topics; a topic added after /setup is made on
// first use; a secret stays private.
func TestForumReceiptsStayPrivate(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_, _ = s.CreateNode(ctx, "n1", "N")
	_ = s.PutInbound(ctx, "in1", "n1", []byte(`{"protocol":"vless","port":443,"settings":{}}`), true)
	if err := s.PutProduct(ctx, hubcore.Principal{User: "o", Role: "owner"}, hubcore.Product{ID: "p30", Name: "30GB", Plan: "volume", GB: 30, Days: 30, Inbounds: []string{"in1"}, Price: 200000, Status: "published"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutCard(ctx, hubcore.CardInfo{Number: "6037-9911-2233-4455", Holder: "Ali"}); err != nil {
		t.Fatal(err)
	}
	api := &fakeForum{}
	const group = int64(-1002)
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Now: time.Now, Logf: t.Logf}
	b.Tick(ctx)
	b.Handle(ctx, groupMsg(group, ownerID, "/setup", 0))
	api.take()
	inTopic := func(topic, sub string) bool {
		for _, p := range api.posts {
			if p.thread == api.topics[topic] && strings.Contains(p.text, sub) {
				return true
			}
		}
		return false
	}
	noGroupPhoto := func(out []sent) {
		t.Helper()
		for _, m := range out {
			if m.chat == group && m.photo {
				t.Fatalf("a receipt reached the group: %+v", m)
			}
		}
	}

	// Paid by card: the receipt photo comes to the owner in private.
	b.Handle(ctx, cb(buyerID, "buy:p30"))
	api.take()
	photo := msg(buyerID, "")
	photo.Message.Photo = []PhotoSize{{FileID: "rcpt-1"}}
	b.Handle(ctx, photo)
	out := api.take()
	noGroupPhoto(out)
	card := find(t, out, ownerID, "رسید پرداخت")
	if !card.photo || card.kb == nil || card.kb.Rows[0][0].Data != "ok:1" {
		t.Fatalf("receipt card: %+v", card)
	}
	// Approved: the group's orders topic logs the sale and who approved.
	b.Handle(ctx, cb(ownerID, "ok:1"))
	out = api.take()
	find(t, out, buyerID, "آماده شد")
	sale := find(t, out, group, "خرید #۱")
	if !strings.Contains(sale.text, "۲۰۰٬۰۰۰") || !strings.Contains(sale.text, "تأیید:") || !strings.Contains(sale.text, ">U<") {
		t.Fatalf("sale line: %s", sale.text)
	}
	if !inTopic("🛒 سفارش‌ها و پرداخت‌ها", "خرید #۱") {
		t.Fatal("the sale line is not in the orders topic")
	}
	if o, _ := s.OrderByID(ctx, 1); o.DoneBy != "tg:"+strconv.FormatInt(ownerID, 10) {
		t.Fatalf("done_by: %q", o.DoneBy)
	}
	// Rejected: one line in the group as well, the photo still private.
	b.Handle(ctx, cb(buyerID, "buy:p30"))
	api.take()
	photo.Message.Photo = []PhotoSize{{FileID: "rcpt-2"}}
	b.Handle(ctx, photo)
	out = api.take()
	noGroupPhoto(out)
	find(t, out, ownerID, "رسید پرداخت")
	b.Handle(ctx, cb(ownerID, "no:2"))
	out = api.take()
	find(t, out, buyerID, "تأیید نشد")
	find(t, out, group, "رسید سفارش #۲ رد شد")

	// A group set up before the system topic existed gets it on first use.
	c, _ := b.forum(ctx)
	delete(c.Topics, "system")
	raw, _ := json.Marshal(c)
	_ = s.SetSetting(ctx, b.forumKey(), string(raw))
	old := api.topics["🛡 سیستم و امنیت"]
	b.Alert(ctx, hubcore.AlertSystem, "🔐 ورود به پنل")
	out = api.take()
	find(t, out, group, "ورود به پنل")
	made := api.topics["🛡 سیستم و امنیت"]
	if made == old {
		t.Fatalf("system topic not made again: %v", api.topics)
	}
	if c, _ := b.forum(ctx); c.Topics["system"] != made {
		t.Fatal("system topic not saved")
	}
	b.Alert(ctx, hubcore.AlertSystem, "🔐 ورود دوم")
	api.take()
	if api.topics["🛡 سیستم و امنیت"] != made {
		t.Fatal("the topic was made twice")
	}
	if !inTopic("🛡 سیستم و امنیت", "ورود به پنل") {
		t.Fatal("the sign-in is not in the system topic")
	}
	b.Alert(ctx, hubcore.AlertNodes, "🔴 نود N قطع شد")
	find(t, api.take(), group, "نود N قطع شد")
	if !inTopic("📡 نودها و تونل‌ها", "نود N قطع شد") {
		t.Fatal("the node alert is not in the nodes topic")
	}
	// The hidden panel address never goes to the group.
	b.Alert(ctx, hubcore.AlertPrivate, "🔐 آدرس مخفی پنل عوض شد")
	out = api.take()
	find(t, out, ownerID, "آدرس مخفی")
	for _, m := range out {
		if m.chat == group {
			t.Fatal("the secret reached the group")
		}
	}
}
