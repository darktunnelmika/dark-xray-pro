package tgbot

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// A receipt left waiting: the staff get it again after half an hour, the
// buyer hears after an hour, the staff once more after three, each once;
// a decided payment ends it.
func TestReceiptWait(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	owner := hubcore.Principal{User: "o", Role: "owner"}
	_ = s.PutCard(ctx, hubcore.CardInfo{Number: "6037000011112222", Holder: "Owner"})
	_ = s.PutProduct(ctx, owner, hubcore.Product{ID: "p30", Name: "30GB", Plan: "volume", GB: 30, Days: 30, Price: 60000, Status: "published"})
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Logf: t.Logf}
	base := time.Now()
	at := func(d time.Duration) {
		f := func() time.Time { return base.Add(d) }
		b.Now = f
		s.SetClock(f)
	}
	pass := func() []sent {
		b.nudgeReceipts(ctx)
		return api.take()
	}
	to := func(out []sent, chat int64) int {
		n := 0
		for _, m := range out {
			if m.chat == chat {
				n++
			}
		}
		return n
	}
	at(0)
	id, err := s.CreateOrder(ctx, owner, "p30", hubcore.TgBuyer(buyerID), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if out := pass(); len(out) != 0 {
		t.Fatalf("an order without a receipt waits for nobody: %+v", out)
	}
	if _, err := s.AttachReceipt(ctx, id, hubcore.TgBuyer(buyerID), "photo-1"); err != nil {
		t.Fatal(err)
	}
	if out := pass(); len(out) != 0 {
		t.Fatalf("the staff just got it: %+v", out)
	}
	at(20 * time.Minute)
	if out := pass(); len(out) != 0 {
		t.Fatalf("reminded too early: %+v", out)
	}
	at(31 * time.Minute)
	out := pass()
	card := find(t, out, ownerID, "هنوز منتظر تأیید است")
	if !card.photo || card.kb == nil || card.kb.Rows[0][0].Data != "ok:"+strconv.FormatInt(id, 10) || !strings.Contains(card.text, "انتظار") {
		t.Fatalf("the reminder is the receipt again, with its buttons: %+v", card)
	}
	if !strings.Contains(card.text, "خودکار لغو می‌شود") {
		t.Fatalf("every reminder says the payment closes by itself: %s", card.text)
	}
	if to(out, buyerID) != 0 {
		t.Fatalf("the buyer hears at an hour, not before: %+v", out)
	}
	if out := pass(); len(out) != 0 {
		t.Fatalf("one reminder at a time: %+v", out)
	}
	at(61 * time.Minute)
	out = pass()
	find(t, out, buyerID, "هنوز در حال بررسی است")
	if to(out, ownerID) != 0 {
		t.Fatalf("the hour's message is the buyer's: %+v", out)
	}
	at(3*time.Hour + time.Minute)
	out = pass()
	find(t, out, ownerID, "هنوز منتظر تأیید است")
	if to(out, buyerID) != 0 {
		t.Fatalf("the buyer is told once: %+v", out)
	}
	at(7 * time.Hour)
	if out := pass(); len(out) != 0 {
		t.Fatalf("the owner's own payment has nobody above to tell: %+v", out)
	}
	// The last call, then it closes by itself: the buyer is told, and the
	// staff that it is gone.
	at(22*time.Hour + time.Minute)
	last := find(t, pass(), ownerID, "هنوز منتظر تأیید است")
	if !strings.Contains(last.text, "خودکار لغو می‌شود") {
		t.Fatalf("the last call: %s", last.text)
	}
	at(24*time.Hour + time.Minute)
	out = pass()
	find(t, out, ownerID, "خودکار لغو شد")
	told := find(t, out, buyerID, "لغو شد")
	if !strings.Contains(told.text, "پشتیبانی") {
		t.Fatalf("the buyer is told where to take it: %s", told.text)
	}
	if o, _ := s.OrderByID(ctx, id); o.Status != "cancelled" {
		t.Fatalf("status %q", o.Status)
	}
	if out := pass(); len(out) != 0 {
		t.Fatalf("a closed payment is over: %+v", out)
	}
	if w := s.ReceiptsWaiting(ctx, "*"); len(w) != 0 {
		t.Fatalf("still waiting: %+v", w)
	}
}

// A reseller's payment: its own bot reminds its staff; left six hours, the
// main bot tells the panel's owner (and, the reseller's bot not running,
// reminds the reseller too, without buttons that only work in that bot).
func TestReceiptWaitReseller(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	if err := s.PutCardFor(ctx, "ali", hubcore.CardInfo{Number: "6219861012345678", Holder: "Ali R"}); err != nil {
		t.Fatal(err)
	}
	const repChat = int64(3000)
	code, _ := s.NewTgLinkCode(ctx, "ali")
	if _, err := s.ClaimTgLinkCode(ctx, code, repChat); err != nil {
		t.Fatal(err)
	}
	api, hubAPI := &fakeAPI{}, &fakeAPI{}
	rb := &Bot{Store: s, API: api, Owners: map[int64]bool{}, SubBase: "https://x", Seller: "ali", Logf: t.Logf}
	hb := &Bot{Store: s, API: hubAPI, Owners: map[int64]bool{ownerID: true}, SubBase: "https://x", Logf: t.Logf}
	base := time.Now()
	at := func(d time.Duration) {
		f := func() time.Time { return base.Add(d) }
		rb.Now, hb.Now = f, f
		s.SetClock(f)
	}
	pass := func(b *Bot, a *fakeAPI) []sent {
		b.nudgeReceipts(ctx)
		return a.take()
	}
	at(0)
	// A wallet top-up by receipt in the reseller's bot.
	rb.Handle(ctx, cb(buyerID, "topup"))
	api.take()
	rb.Handle(ctx, msg(buyerID, "۲۰۰٬۰۰۰"))
	api.take()
	photo := msg(buyerID, "")
	photo.Message.Photo = []PhotoSize{{FileID: "rcpt"}}
	rb.Handle(ctx, photo)
	find(t, api.take(), repChat, "شارژ کیف پول")
	if out := pass(rb, api); len(out) != 0 {
		t.Fatalf("too early: %+v", out)
	}
	at(31 * time.Minute)
	card := find(t, pass(rb, api), repChat, "هنوز منتظر تأیید است")
	if !card.photo || card.kb == nil || card.kb.Rows[0][0].Data != "tok:1" {
		t.Fatalf("the reseller's reminder: %+v", card)
	}
	if out := pass(hb, hubAPI); len(out) != 0 {
		t.Fatalf("the main bot repeats nothing the reseller's bot sent: %+v", out)
	}
	at(6*time.Hour + time.Minute)
	out := pass(hb, hubAPI)
	alert := find(t, out, ownerID, "پیش نماینده منتظر مانده")
	if !strings.Contains(alert.text, "ali") {
		t.Fatalf("the owner's alert names the reseller: %s", alert.text)
	}
	again := find(t, out, repChat, "هنوز منتظر تأیید است")
	if again.kb != nil {
		t.Fatalf("the main bot cannot offer the reseller's bot's buttons: %+v", again)
	}
	if out := pass(hb, hubAPI); len(out) != 0 {
		t.Fatalf("the owner is told once: %+v", out)
	}
	// A day: the reseller's bot closes it, tells its staff and the buyer;
	// the main bot tells the owner, once.
	at(24*time.Hour + time.Minute)
	out = pass(rb, api)
	find(t, out, repChat, "خودکار لغو شد")
	find(t, out, buyerID, "شارژ #۱ لغو شد")
	if tp, _ := s.TopupByID(ctx, 1); tp.Status != "rejected" {
		t.Fatalf("top-up %q", tp.Status)
	}
	closed := find(t, pass(hb, hubAPI), ownerID, "خودکار لغو شد")
	if !strings.Contains(closed.text, "ali") {
		t.Fatalf("the owner hears whose it was: %s", closed.text)
	}
	if out := pass(hb, hubAPI); len(out) != 0 {
		t.Fatalf("told once: %+v", out)
	}
	if w := s.ReceiptsWaiting(ctx, "*"); len(w) != 0 {
		t.Fatalf("kept: %+v", w)
	}
}

// A ticket left unanswered: a last call four hours before, then it closes
// by itself with a word to the customer and to the staff.
func TestTicketAutoClose(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Logf: t.Logf}
	base := time.Now()
	at := func(d time.Duration) {
		f := func() time.Time { return base.Add(d) }
		b.Now = f
		s.SetClock(f)
	}
	at(0)
	id, _, err := s.CustomerTicket(ctx, "", buyerID, "Sara", "سلام، وصل نمی‌شوم")
	if err != nil {
		t.Fatal(err)
	}
	b.autoCloseTickets(ctx)
	api.take()
	at(21 * time.Hour) // a bot that only now looks: the last call alone
	b.nudgeTickets(ctx)
	out := api.take()
	call := find(t, out, ownerID, "هنوز بی‌جواب مانده")
	if !strings.Contains(call.text, "خودکار بسته می‌شود") {
		t.Fatalf("the last call says what happens next: %s", call.text)
	}
	for _, m := range out {
		if strings.Contains(m.text, "یک ساعت است") {
			t.Fatalf("not the hour's reminder on top: %+v", out)
		}
	}
	b.nudgeTickets(ctx)
	if out := api.take(); len(out) != 0 {
		t.Fatalf("once: %+v", out)
	}
	b.autoCloseTickets(ctx)
	if out := api.take(); len(out) != 0 {
		t.Fatalf("closed before its day: %+v", out)
	}
	at(25 * time.Hour)
	b.autoCloseTickets(ctx)
	out = api.take()
	find(t, out, buyerID, "بدون پاسخ بسته شد")
	find(t, out, ownerID, "خودکار بسته شد")
	if tk, _ := s.TicketByID(ctx, hubcore.Principal{User: "o", Role: "owner"}, id); tk.Status != "closed" {
		t.Fatalf("status %q", tk.Status)
	}
	b.autoCloseTickets(ctx)
	if out := api.take(); len(out) != 0 {
		t.Fatalf("once: %+v", out)
	}
}

// A reseller's ticket is the reseller's: its own bot reminds its staff, and
// the main bot tells the panel's owner nothing, however long it waits.
func TestResellerTicketsStayWithReseller(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "ali", Name: "Ali", Enabled: true})
	const repChat = int64(3000)
	code, _ := s.NewTgLinkCode(ctx, "ali")
	if _, err := s.ClaimTgLinkCode(ctx, code, repChat); err != nil {
		t.Fatal(err)
	}
	api, hubAPI := &fakeAPI{}, &fakeAPI{}
	rb := &Bot{Store: s, API: api, Owners: map[int64]bool{}, SubBase: "https://x", Seller: "ali", Logf: t.Logf}
	hb := &Bot{Store: s, API: hubAPI, Owners: map[int64]bool{ownerID: true}, SubBase: "https://x", Logf: t.Logf}
	base := time.Now()
	at := func(d time.Duration) {
		f := func() time.Time { return base.Add(d) }
		rb.Now, hb.Now = f, f
		s.SetClock(f)
	}
	at(0)
	if _, _, err := s.CustomerTicket(ctx, "ali", buyerID, "Sara", "سلام، وصل نمی‌شوم"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []time.Duration{2 * time.Hour, 21 * time.Hour, 30 * time.Hour, 50 * time.Hour} {
		at(d)
		hb.nudgeTickets(ctx)
		if out := hubAPI.take(); len(out) != 0 {
			t.Fatalf("after %s the owner was told of a reseller's ticket: %+v", d, out)
		}
	}
	at(21 * time.Hour)
	rb.nudgeTickets(ctx)
	find(t, api.take(), repChat, "هنوز بی‌جواب مانده")
}

// A seller with receipts and tickets left for long is told, once, that both
// now close by themselves; a seller with nothing waiting is told nothing.
func TestAutoRulesNotice(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	api := &fakeAPI{}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{ownerID: true}, SubBase: "https://sub.example", Logf: t.Logf}
	base := time.Now()
	at := func(d time.Duration) {
		f := func() time.Time { return base.Add(d) }
		b.Now = f
		s.SetClock(f)
	}
	at(0)
	if _, _, err := s.CustomerTicket(ctx, "", buyerID, "Sara", "سلام"); err != nil {
		t.Fatal(err)
	}
	at(3 * time.Hour)
	b.tellAutoRules(ctx)
	note := find(t, api.take(), ownerID, "خودکار")
	if !strings.Contains(note.text, "تیکت بی‌جواب شما") || !strings.Contains(note.text, "۲۴ ساعت") {
		t.Fatalf("the notice: %s", note.text)
	}
	b.tellAutoRules(ctx)
	if out := api.take(); len(out) != 0 {
		t.Fatalf("once: %+v", out)
	}
	// Nothing waiting: nothing said.
	quiet := &fakeAPI{}
	(&Bot{Store: s, API: quiet, Seller: "ali", Logf: t.Logf, Now: b.Now}).tellAutoRules(ctx)
	if out := quiet.take(); len(out) != 0 {
		t.Fatalf("a seller with no backlog: %+v", out)
	}
}

// What buyers ask before paying for a panel is answered from the packages
// on sale, and only where it holds for all of them.
func TestPanelFacts(t *testing.T) {
	open := []hubcore.RepPackage{{ID: "a", GB: 1024, Price: 1, RefundUnused: true, CanDelete: true}, {ID: "b", GB: 2048, Price: 2, RefundUnused: true, CanDelete: true}}
	got := panelFacts(open, true)
	for _, want := range []string{"تعداد کاربر نامحدود", "حجمی", "مصرفی", "برمی‌گردد", "تاریخ انقضا ندارد", "برند خودتان"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	capped := []hubcore.RepPackage{{ID: "a", GB: 1024, Price: 1, MaxClients: 50, Days: 30}, open[0]}
	got = panelFacts(capped, false)
	for _, not := range []string{"تعداد کاربر نامحدود", "برمی‌گردد", "تاریخ انقضا ندارد", "برند خودتان"} {
		if strings.Contains(got, not) {
			t.Fatalf("%q does not hold for every package: %s", not, got)
		}
	}
	if panelFacts(nil, true) != "" {
		t.Fatal("no packages, no facts")
	}
}

type descAPI struct {
	*fakeAPI
	desc, short string
	sets        int
}

func (d *descAPI) Description(context.Context) (string, string, error) { return d.desc, d.short, nil }
func (d *descAPI) SetDescription(_ context.Context, desc, short string) error {
	if desc != "" {
		d.desc = desc
	}
	if short != "" {
		d.short = short
	}
	d.sets++
	return nil
}

// The main bot writes its description once, only where there is none, and
// says nothing of what is switched off.
func TestBotDescription(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	d := &descAPI{fakeAPI: &fakeAPI{}, short: "mine"}
	b := &Bot{Store: s, API: d, Owners: map[int64]bool{ownerID: true}, Logf: t.Logf}
	b.describeBot(ctx)
	if !strings.Contains(d.desc, "سرویس بخرید") || strings.Contains(d.desc, "پنل نمایندگی") || strings.Contains(d.desc, "تست رایگان") {
		t.Fatalf("description: %q", d.desc)
	}
	if d.short != "mine" {
		t.Fatalf("the owner's own short description was replaced: %q", d.short)
	}
	d.desc = "" // emptied by the owner later: it stays empty
	b.describeBot(ctx)
	if d.desc != "" || d.sets != 1 {
		t.Fatalf("written again: %q (%d)", d.desc, d.sets)
	}
	if n := len([]rune(botDescription(true, true))); n > 512 {
		t.Fatalf("description is %d characters", n)
	}
	if n := len([]rune(botShortDescription(true))); n > 120 {
		t.Fatalf("short description is %d characters", n)
	}
	// A reseller's bot is left alone.
	d2 := &descAPI{fakeAPI: &fakeAPI{}}
	(&Bot{Store: s, API: d2, Seller: "ali", Logf: t.Logf}).describeBot(ctx)
	if d2.sets != 0 {
		t.Fatal("a reseller's bot was described")
	}
}
