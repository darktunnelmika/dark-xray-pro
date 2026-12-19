package tgbot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

type fakeManager struct {
	tokens   map[int64]string
	replaced int
}

func (f *fakeManager) ManagedBotToken(_ context.Context, id int64) (string, error) {
	return f.tokens[id], nil
}

func (f *fakeManager) ReplaceManagedBotToken(_ context.Context, id int64) (string, error) {
	f.replaced++
	f.tokens[id] = strings.Replace(f.tokens[id], "A", "B", 1)
	return f.tokens[id], nil
}

func buttonURL(kb *Keyboard, text string) string {
	if kb == nil {
		return ""
	}
	for _, r := range kb.Rows {
		for _, x := range r {
			if strings.Contains(x.Text, text) {
				return x.URL
			}
		}
	}
	return ""
}

// A reseller makes its bot with one tap: the menu offers Telegram's
// newbot link, the main bot fetches the token when Telegram reports the
// bot, a second bot waits for a yes, and the token can be replaced.
func TestOneTapResellerBot(t *testing.T) {
	s, err := hubcore.Open(filepath.Join(t.TempDir(), "v2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	_ = s.PutRep(ctx, hubcore.Rep{ID: "moon", Name: "Moon", Enabled: true})
	_ = s.PutRepBrand(ctx, "moon", hubcore.RepBrand{Title: "Moon Vpn"})
	const chat, stranger = int64(4300), int64(4399)
	_ = s.SetTgRepOwners(ctx, "moon", []int64{chat})
	api := &fakeAPI{}
	mgr := &fakeManager{tokens: map[int64]string{
		70001: "70001:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		70002: "70002:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	}}
	b := &Bot{Store: s, API: api, Owners: map[int64]bool{}, SubBase: "https://sub.example", Logf: t.Logf, Manager: mgr}

	// The switch is off in @BotFather: only the manual way.
	b.Handle(ctx, cb(chat, "R:bot"))
	if m := find(t, api.take(), chat, "ربات فروش شما"); hasButton(m.kb, "یک لمس") {
		t.Fatalf("one-tap button with the switch off: %+v", m.kb)
	}
	_ = s.SetSetting(ctx, "tg_username", "darkhub_bot")
	_ = s.SetSetting(ctx, "tg_can_manage", "1")
	b.Handle(ctx, cb(chat, "R:bot"))
	m := find(t, api.take(), chat, "روش سریع")
	if u := buttonURL(m.kb, "ساخت ربات با یک لمس"); u != "https://t.me/newbot/darkhub_bot/moon_vpn_bot?name=Moon%20Vpn" {
		t.Fatalf("newbot link: %q", u)
	}

	// Telegram reports the new bot: it is connected.
	b.Handle(ctx, Update{ManagedBot: &ManagedBotUpdated{User: User{ID: chat}, Bot: User{ID: 70001, Username: "moon_vpn_bot"}}})
	find(t, api.take(), chat, "ساخته و وصل شد")
	if s.RepBotToken(ctx, "moon") != mgr.tokens[70001] || !s.RepManagedBot(ctx, "moon") {
		t.Fatal("managed bot not stored")
	}
	// The service note about it says nothing more.
	b.Handle(ctx, Update{Message: &Message{From: &User{ID: chat}, Chat: Chat{ID: chat, Type: "private"}, ManagedCreated: &ManagedBotCreated{Bot: User{ID: 70001}}}})
	if out := api.take(); len(out) != 0 {
		t.Fatalf("service note answered: %+v", out)
	}

	// A fresh token from the menu.
	b.Handle(ctx, cb(chat, "R:bot"))
	if m := find(t, api.take(), chat, "روش سریع"); !hasButton(m.kb, "توکن تازه") {
		t.Fatalf("no fresh-token button: %+v", m.kb)
	}
	b.Handle(ctx, cb(chat, "R:botrot"))
	find(t, api.take(), chat, "توکن ربات عوض شد")
	if mgr.replaced != 1 || s.RepBotToken(ctx, "moon") != mgr.tokens[70001] {
		t.Fatal("token not replaced")
	}
	// Telegram's report of that change is already known: no message.
	b.Handle(ctx, Update{ManagedBot: &ManagedBotUpdated{User: User{ID: chat}, Bot: User{ID: 70001}}})
	if out := api.take(); len(out) != 0 {
		t.Fatalf("own token change announced: %+v", out)
	}
	// A token revoked in @BotFather is followed.
	mgr.tokens[70001] = "70001:CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC"
	b.Handle(ctx, Update{ManagedBot: &ManagedBotUpdated{User: User{ID: chat}, Bot: User{ID: 70001, Username: "moon_vpn_bot"}}})
	find(t, api.take(), chat, "توکن تازه را گرفت")
	if s.RepBotToken(ctx, "moon") != mgr.tokens[70001] {
		t.Fatal("revoked token not followed")
	}

	// A second bot waits for a yes; "no" keeps the first.
	b.Handle(ctx, Update{ManagedBot: &ManagedBotUpdated{User: User{ID: chat}, Bot: User{ID: 70002, Username: "moon2_bot"}}})
	m = find(t, api.take(), chat, "جای ربات فعلی")
	if !hasButton(m.kb, "جایگزین کن") {
		t.Fatalf("confirm buttons: %+v", m.kb)
	}
	b.Handle(ctx, cb(chat, "R:mbno"))
	find(t, api.take(), chat, "سر جایش ماند")
	if s.RepBotID(ctx, "moon") != 70001 {
		t.Fatal("first bot replaced on no")
	}
	b.Handle(ctx, Update{ManagedBot: &ManagedBotUpdated{User: User{ID: chat}, Bot: User{ID: 70002, Username: "moon2_bot"}}})
	api.take()
	b.Handle(ctx, cb(chat, "R:mbok"))
	find(t, api.take(), chat, "@moon2_bot ساخته و وصل شد")
	if s.RepBotID(ctx, "moon") != 70002 || !s.RepManagedBot(ctx, "moon") {
		t.Fatal("second bot not connected on yes")
	}

	// Only the hub's own panels: a sub-seller gets no button and its bot
	// is not connected.
	if err := s.PutSeller(ctx, "moon", hubcore.Rep{ID: "moonkid", Name: "Kid", Enabled: true}, "moonkid", "password-123456"); err != nil {
		t.Fatal(err)
	}
	const kid = int64(4301)
	_ = s.SetTgRepOwners(ctx, "moonkid", []int64{kid})
	if l := b.newBotLink(ctx, "moonkid"); l != "" {
		t.Fatalf("one-tap link for a sub-seller: %q", l)
	}
	mgr.tokens[70004] = "70004:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	b.Handle(ctx, Update{ManagedBot: &ManagedBotUpdated{User: User{ID: kid}, Bot: User{ID: 70004, Username: "kid_bot"}}})
	api.take()
	if s.RepOfBotID(ctx, 70004) != "" {
		t.Fatal("sub-seller's bot connected")
	}
	// Nor inside a reseller's own bot.
	rb := &Bot{Store: s, API: &fakeAPI{}, Owners: map[int64]bool{}, Logf: t.Logf, Seller: "moon", Manager: mgr}
	if l := rb.newBotLink(ctx, "moon"); l != "" {
		t.Fatalf("one-tap link inside a reseller's bot: %q", l)
	}

	// Someone who is not a reseller is told so; nothing is stored.
	b.Handle(ctx, Update{ManagedBot: &ManagedBotUpdated{User: User{ID: stranger}, Bot: User{ID: 70003, Username: "x_bot"}}})
	find(t, api.take(), stranger, "فقط برای نماینده")
	if s.RepOfBotID(ctx, 70003) != "" {
		t.Fatal("stranger's bot stored")
	}
}

func TestSuggestBotUsername(t *testing.T) {
	for _, c := range [][3]string{
		{"Moon Vpn", "moon", "moon_vpn_bot"},
		{"میلو وی پی ان", "milo", "milo_bot"},
		{"ShopBot", "x", "shopbot"},
		{"9 Lives", "x", "lives_bot"},
		{"", "a", "shopa_bot"},
		{"A Very Long Brand Name For A Shop", "x", "a_very_long_brand_name_for_bot"},
	} {
		if got := hubcore.SuggestBotUsername(c[0], c[1]); got != c[2] {
			t.Errorf("SuggestBotUsername(%q,%q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// The hub's own bot marks its Mini App address, so only it shows the hub's
// opening screen.
func TestHubMark(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "",
		"https://x.io/app/":              "https://x.io/app/?h=1",
		"https://x.io/app/?m=1":          "https://x.io/app/?m=1&h=1",
		"https://x.io/app/#a":            "https://x.io/app/?h=1#a",
		"https://x.io/app/?h=1":          "https://x.io/app/?h=1",
		"https://x.io/app/?v=status&h=1": "https://x.io/app/?v=status&h=1",
	} {
		if got := hubMark(in); got != want {
			t.Fatalf("hubMark(%q) = %q, want %q", in, got, want)
		}
	}
}
