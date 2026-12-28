package tgbot

import (
	"context"
	"strings"
)

// The main bot's description. Telegram shows a bot's description in the
// empty chat, before Start, and its short description on the profile and in
// shared links; both were empty, so a newcomer saw a bare name and a Start
// button. The bot writes them once, only where there is none, from what it
// really offers; after that they are the owner's (BotFather edits them, and
// an emptied one stays empty).

type describer interface {
	Description(ctx context.Context) (desc, short string, err error)
	SetDescription(ctx context.Context, desc, short string) error
}

func (b *Bot) describeBot(ctx context.Context) {
	if b.Seller != "" || b.Store.Setting(ctx, "tg_described") != "" {
		return
	}
	d, ok := b.API.(describer)
	if !ok {
		return
	}
	desc, short, err := d.Description(ctx)
	if err != nil {
		return // at the next start
	}
	trial, panels := b.Store.TrialPolicy(ctx).Enabled, b.repSaleOn(ctx)
	var newDesc, newShort string
	if strings.TrimSpace(desc) == "" {
		newDesc = botDescription(trial, panels)
	}
	if strings.TrimSpace(short) == "" {
		newShort = botShortDescription(panels)
	}
	if newDesc != "" || newShort != "" {
		if err := d.SetDescription(ctx, newDesc, newShort); err != nil {
			b.logf("tgbot description: %v", err)
			return
		}
	}
	_ = b.Store.SetSetting(ctx, "tg_described", "1")
}

// botDescription is the text of the empty chat (Telegram allows 512
// characters): what can be done here, nothing that is switched off.
func botDescription(trial, panels bool) string {
	lines := []string{"در این ربات می‌توانید:", "• سرویس بخرید و تمدید کنید", "• حجم و زمان باقی‌ماندهٔ سرویستان را ببینید"}
	if trial {
		lines = append(lines, "• اکانت تست رایگان بگیرید")
	}
	if panels {
		lines = append(lines, "• پنل نمایندگی بگیرید و با ربات خودتان بفروشید")
	}
	lines = append(lines, "• با پشتیبانی در تماس باشید", "", "برای شروع «Start» را بزنید.")
	return strings.Join(lines, "\n")
}

// botShortDescription is the line on the bot's profile (120 characters).
func botShortDescription(panels bool) string {
	if panels {
		return "خرید و تمدید سرویس، پنل نمایندگی و پشتیبانی، همه در همین ربات."
	}
	return "خرید و تمدید سرویس و پشتیبانی، همه در همین ربات."
}
