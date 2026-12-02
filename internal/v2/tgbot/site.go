package tgbot

import (
	"context"
	"strings"
)

// Links from the owner's website (hubcore/site.go) open the main bot with a
// "web…" /start code, straight on what the visitor picked:
//
//	web            the menu
//	web_plans      the shop
//	web_buy_<id>   one plan, ready to pay
//	web_trial      the free trial
//	web_rs         reseller panels
//	web_rs_<pkg>   one reseller-panel package
//	web_status     the live server status
//
// The visit is noted so the site's page in the panel can count who came from
// it and what they bought.

// isSiteStart tells whether a /start argument came from the website.
func isSiteStart(arg string) bool {
	return arg == "web" || strings.HasPrefix(arg, "web_")
}

// siteLink carries a website visitor on to what they picked.
func (b *Bot) siteLink(ctx context.Context, chat int64, name, arg string) {
	if b.Seller != "" { // a reseller's bot: the site is the owner's
		b.menu(ctx, chat)
		return
	}
	switch {
	case arg == "web_trial":
		b.trial(ctx, chat)
	case arg == "web_plans":
		b.shop(ctx, chat)
	case arg == "web_status":
		b.showStatus(ctx, chat)
	case arg == "web_rs":
		b.repSaleList(ctx, chat)
	case strings.HasPrefix(arg, "web_rs_"):
		pkg := strings.TrimPrefix(arg, "web_rs_")
		known := false
		for _, p := range b.salePackages(ctx) {
			if p.ID == pkg {
				known = true
			}
		}
		switch {
		case !known:
			b.repSaleList(ctx, chat)
		case len(b.salePanels(ctx, chat)) > 0: // a reseller already: new panel or a top-up
			b.repSaleList(ctx, chat)
		default:
			b.repSalePick(ctx, chat, name, pkg)
		}
	case strings.HasPrefix(arg, "web_buy_"):
		b.showProduct(ctx, chat, strings.TrimPrefix(arg, "web_buy_"))
	default:
		b.menu(ctx, chat)
	}
}
