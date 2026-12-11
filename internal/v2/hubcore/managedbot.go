package hubcore

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

// Managed bots (Bot API 9.6): a reseller makes its own bot with one tap on
// a t.me/newbot link; Telegram tells the panel's main bot (its manager),
// which fetches the token and connects the bot like a pasted one. The
// owner turns the main bot into a manager once in @BotFather.

// TelegramToken is the panel's main bot token ("" = no bot). The managed
// bot calls (token fetch and replace) only work with the manager's token.
func TelegramToken() string { return tgToken }

// BotIDOfToken is the bot's numeric id: the part of a token before ":".
func BotIDOfToken(tok string) int64 {
	id, _, _ := strings.Cut(tok, ":")
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

// RepBotToken is a reseller's stored bot token ("" = none). For the bot
// code that compares tokens; never shown or logged.
func (s *Store) RepBotToken(ctx context.Context, rep string) string {
	return s.repBotRaw(ctx, rep).Token
}

// RepBotID is the numeric id of a reseller's bot (0 = none).
func (s *Store) RepBotID(ctx context.Context, rep string) int64 {
	return BotIDOfToken(s.repBotRaw(ctx, rep).Token)
}

// SetRepManagedBot records that rep's bot (by id) is managed by the main
// bot, so its token can be replaced from the panel; 0 forgets it.
func (s *Store) SetRepManagedBot(ctx context.Context, rep string, id int64) error {
	v := ""
	if id != 0 {
		v = strconv.FormatInt(id, 10)
	}
	return s.SetSetting(ctx, "rep_mbot:"+rep, v)
}

// RepManagedBot reports whether rep's current bot is one the main bot
// manages (made with the one-tap link).
func (s *Store) RepManagedBot(ctx context.Context, rep string) bool {
	id := s.RepBotID(ctx, rep)
	return id != 0 && s.Setting(ctx, "rep_mbot:"+rep) == strconv.FormatInt(id, 10)
}

// PendingBot is a managed bot a reseller made while it already had one:
// it waits for a yes before it replaces the current bot.
type PendingBot struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

func (s *Store) SetRepPendingBot(ctx context.Context, rep string, p PendingBot) error {
	v := ""
	if p.ID != 0 {
		raw, _ := json.Marshal(p)
		v = string(raw)
	}
	return s.SetSetting(ctx, "rep_mbot_pending:"+rep, v)
}

func (s *Store) RepPendingBot(ctx context.Context, rep string) PendingBot {
	var p PendingBot
	_ = json.Unmarshal([]byte(s.Setting(ctx, "rep_mbot_pending:"+rep)), &p)
	return p
}

// CanManageBots reports whether the main bot may create bots for users
// (the @BotFather switch, read from getMe when the bot starts).
func (s *Store) CanManageBots(ctx context.Context) bool {
	return s.Setting(ctx, "tg_can_manage") == "1" && strings.TrimPrefix(s.Setting(ctx, "tg_username"), "@") != ""
}

// NewBotLink is the one-tap link that opens Telegram's "create bot" sheet
// for rep, with a name and username filled in from its brand ("" when the
// main bot cannot manage bots).
func (s *Store) NewBotLink(ctx context.Context, rep string) string {
	if !s.CanManageBots(ctx) {
		return ""
	}
	manager := strings.TrimPrefix(s.Setting(ctx, "tg_username"), "@")
	name := strings.TrimSpace(s.RepBrand(ctx, rep).Title)
	if name == "" {
		name = rep
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	return "https://t.me/newbot/" + manager + "/" + SuggestBotUsername(name, rep) + "?name=" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

// SuggestBotUsername makes a bot username from a brand name (Latin letters
// and digits kept), else from the reseller id: 5–32 characters, starting
// with a letter and ending in "bot". The reseller can change it in the
// sheet Telegram opens; a taken one is refused there.
func SuggestBotUsername(name, rep string) string {
	pick := func(s string) string {
		var b strings.Builder
		under := false
		for _, r := range strings.ToLower(s) {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
				b.WriteRune(r)
				under = false
			case (r == ' ' || r == '_' || r == '-' || r == '.') && b.Len() > 0 && !under:
				b.WriteByte('_')
				under = true
			}
		}
		out := strings.Trim(b.String(), "_")
		for out != "" && out[0] >= '0' && out[0] <= '9' {
			out = out[1:]
		}
		return strings.Trim(out, "_")
	}
	u := pick(name)
	if len(u) < 3 {
		u = pick(rep)
	}
	if len(u) < 3 {
		u = "shop" + u
	}
	if len(u) > 26 {
		u = strings.TrimRight(u[:26], "_")
	}
	if !strings.HasSuffix(u, "bot") {
		u += "_bot"
	}
	return u
}

// RepOfBotID is the reseller whose stored bot has this id ("" = none).
func (s *Store) RepOfBotID(ctx context.Context, id int64) string {
	if id == 0 {
		return ""
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT key,value FROM settings WHERE key LIKE 'rep_bot:%'`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		var b RepBot
		if rows.Scan(&k, &v) == nil && json.Unmarshal([]byte(v), &b) == nil && b.Token != "" && BotIDOfToken(b.Token) == id {
			return strings.TrimPrefix(k, "rep_bot:")
		}
	}
	return ""
}
