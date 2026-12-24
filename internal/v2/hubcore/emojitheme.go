package hubcore

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// The bots' animated emoji: plain emoji → premium custom emoji id, set by
// the owner from the bot (/emoji) or the panel.

var emojiCache struct {
	sync.Mutex
	at  time.Time
	val map[string]string
}

func (s *Store) EmojiTheme(ctx context.Context) map[string]string {
	emojiCache.Lock()
	defer emojiCache.Unlock()
	if time.Since(emojiCache.at) < 20*time.Second && emojiCache.val != nil {
		return emojiCache.val
	}
	m := map[string]string{}
	_ = json.Unmarshal([]byte(s.Setting(ctx, "tg_emoji")), &m)
	emojiCache.val, emojiCache.at = m, time.Now()
	return m
}

// AddEmoji merges new pairs (an empty map clears the theme when reset).
func (s *Store) AddEmoji(ctx context.Context, add map[string]string, reset bool) (int, error) {
	m := map[string]string{}
	if !reset {
		_ = json.Unmarshal([]byte(s.Setting(ctx, "tg_emoji")), &m)
	}
	for k, v := range add {
		if len(k) > 0 && len(k) <= 40 && len(v) > 0 && len(v) <= 32 {
			m[k] = v
		}
	}
	if len(m) > 300 {
		return len(m), ErrInvalid
	}
	raw, _ := json.Marshal(m)
	if err := s.SetSetting(ctx, "tg_emoji", string(raw)); err != nil {
		return 0, err
	}
	emojiCache.Lock()
	emojiCache.val, emojiCache.at = m, time.Now()
	emojiCache.Unlock()
	return len(m), nil
}

// DelEmoji removes one plain emoji from the theme.
func (s *Store) DelEmoji(ctx context.Context, key string) error {
	m := map[string]string{}
	_ = json.Unmarshal([]byte(s.Setting(ctx, "tg_emoji")), &m)
	delete(m, key)
	raw, _ := json.Marshal(m)
	emojiCache.Lock()
	emojiCache.val, emojiCache.at = m, time.Now()
	emojiCache.Unlock()
	return s.SetSetting(ctx, "tg_emoji", string(raw))
}

// The hub's own bot also wears the Dark pack: a second map kept under
// "tg_emoji_hub". Resellers' bots never see it, and whatever the owner set
// by hand (/emoji) wins over the pack.

var hubEmojiCache struct {
	sync.Mutex
	at  time.Time
	val map[string]string
}

// HubEmojiPack is the Dark pack as stored: plain emoji → custom emoji id.
func (s *Store) HubEmojiPack(ctx context.Context) map[string]string {
	hubEmojiCache.Lock()
	defer hubEmojiCache.Unlock()
	if time.Since(hubEmojiCache.at) < 20*time.Second && hubEmojiCache.val != nil {
		return hubEmojiCache.val
	}
	m := map[string]string{}
	_ = json.Unmarshal([]byte(s.Setting(ctx, "tg_emoji_hub")), &m)
	hubEmojiCache.val, hubEmojiCache.at = m, time.Now()
	return m
}

// SetHubEmojiPack stores the Dark pack; an empty map takes it off.
func (s *Store) SetHubEmojiPack(ctx context.Context, pack map[string]string) error {
	m := map[string]string{}
	for k, v := range pack {
		if len(k) > 0 && len(k) <= 40 && len(v) > 0 && len(v) <= 32 {
			m[k] = v
		}
	}
	if len(m) > 400 {
		return ErrInvalid
	}
	raw, _ := json.Marshal(m)
	if err := s.SetSetting(ctx, "tg_emoji_hub", string(raw)); err != nil {
		return err
	}
	hubEmojiCache.Lock()
	hubEmojiCache.val, hubEmojiCache.at = m, time.Now()
	hubEmojiCache.Unlock()
	return nil
}

// HubEmojiTheme is what the hub's own bot uses: the Dark pack with the
// owner's hand-picked emoji on top.
func (s *Store) HubEmojiTheme(ctx context.Context) map[string]string {
	pack, own := s.HubEmojiPack(ctx), s.EmojiTheme(ctx)
	if len(pack) == 0 {
		return own
	}
	m := make(map[string]string, len(pack)+len(own))
	for k, v := range pack {
		m[k] = v
	}
	for k, v := range own {
		m[k] = v
	}
	return m
}

// Button icons of the hub's own bot are a set of their own ("tg_emoji_hub_btn"):
// empty (the default) leaves every button its plain emoji, because not every
// Telegram app draws an icon and a button with an icon loses the emoji in
// its text. The owner's hand-picked emoji (/emoji) are always used.

var hubBtnCache struct {
	sync.Mutex
	at  time.Time
	val map[string]string
}

func (s *Store) hubEmojiButtonPack(ctx context.Context) map[string]string {
	hubBtnCache.Lock()
	defer hubBtnCache.Unlock()
	if time.Since(hubBtnCache.at) < 20*time.Second && hubBtnCache.val != nil {
		return hubBtnCache.val
	}
	m := map[string]string{}
	_ = json.Unmarshal([]byte(s.Setting(ctx, "tg_emoji_hub_btn")), &m)
	hubBtnCache.val, hubBtnCache.at = m, time.Now()
	return m
}

// SetHubEmojiButtons stores the icons for the hub bot's buttons; an empty
// map gives the buttons their plain emoji back.
func (s *Store) SetHubEmojiButtons(ctx context.Context, pack map[string]string) error {
	m := map[string]string{}
	for k, v := range pack {
		if len(k) > 0 && len(k) <= 40 && len(v) > 0 && len(v) <= 32 {
			m[k] = v
		}
	}
	if len(m) > 400 {
		return ErrInvalid
	}
	raw, _ := json.Marshal(m)
	if err := s.SetSetting(ctx, "tg_emoji_hub_btn", string(raw)); err != nil {
		return err
	}
	hubBtnCache.Lock()
	hubBtnCache.val, hubBtnCache.at = m, time.Now()
	hubBtnCache.Unlock()
	return nil
}

// HubEmojiButtons is what the hub's own bot puts on its buttons.
func (s *Store) HubEmojiButtons(ctx context.Context) map[string]string {
	pack, own := s.hubEmojiButtonPack(ctx), s.EmojiTheme(ctx)
	m := make(map[string]string, len(pack)+len(own))
	for k, v := range pack {
		m[k] = v
	}
	for k, v := range own {
		m[k] = v
	}
	return m
}
