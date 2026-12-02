package hubcore

// The site's built-in words. {n} style marks are filled in by the page
// (sitepages.go); the owner can replace the headline, the lead, the home
// page's title and description, and the questions from the panel.

var siteText = map[string]map[string]string{
	"fa": {
		"nav_plans": "پلن‌ها", "nav_connect": "آموزش اتصال", "nav_reseller": "پنل نمایندگی", "nav_status": "وضعیت سرورها",
		"nav_faq": "سؤال‌ها", "nav_blog": "مقاله‌ها", "nav_bot": "ربات خرید", "home_aria": "صفحهٔ اصلی",

		"home_title":   "خرید کانفیگ V2Ray و پنل نمایندگی با {servers} سرور | {brand}",
		"home_desc":    "خرید کانفیگ V2Ray یک‌ماهه از {from} تومان با {servers} سرور در {countries} کشور. تست رایگان، خرید و پشتیبانی داخل ربات تلگرام {brand}. پنل نمایندگی با برند و ربات خودت.",
		"headline":     "خرید کانفیگ V2Ray با {servers} سرور در {countries} کشور",
		"lead":         "یک لینک اشتراک که همهٔ سرورها را با هم دارد. برای روزهای قطعی هم همیشه یک کانفیگ وصل در اشتراکت هست.",
		"lead_unl":     "یک لینک اشتراک که همهٔ سرورها را با هم دارد، بدون محدودیت تعداد کاربر. برای روزهای قطعی هم همیشه یک کانفیگ وصل در اشتراکت هست.",
		"path_connect": "می‌خواهم وصل شوم", "path_connect_sub": "اشتراک از {from} تومان",
		"path_sell": "می‌خواهم بفروشم", "path_sell_sub": "پنل نمایندگی با برند و ربات خودت",
		"trial_line": "اول رایگان امتحانش کن:", "trial_link": "{size} برای {hours} ساعت در ربات",

		"live": "وضعیت زنده:", "all_up": "همهٔ {n} سرور پایدارند", "some_up": "{up} سرور پایدار، {down} در حال ارتقا",
		"updated": "به‌روز ساعت {t}", "pause": "توقف حرکت نقشه", "play": "پخش حرکت نقشه",
		"stable": "پایدار", "upgrading": "در حال ارتقا", "servers_aria": "وضعیت هر سرور",
		"map_title": "مسیر ترافیک از ایران به {servers} سرور {brand}",

		"plans_h": "اشتراک‌ها", "plans_intro": "حجمی را که لازم داری انتخاب کن.", "plans_intro_days": "همهٔ پلن‌ها {days} روزه‌اند.",
		"plans_intro_gb": "هر گیگ {pergb} تومان است.", "plans_legend": "حجم اشتراک",
		"gb": "گیگ", "tb": "ترابایت", "mb": "مگ", "unlimited": "نامحدود", "toman": "تومان", "days": "{n} روزه", "month": "یک‌ماهه",
		"buy": "خرید {size} در ربات", "users": "{n} کاربر هم‌زمان",
		"fact_unl": "بدون محدودیت تعداد کاربر و دستگاه", "fact_all": "هر {servers} سرور در یک لینک اشتراک",
		"fact_renew": "تمدید با همان لینک، از «سرویس‌های من» در ربات", "fact_pay": "پرداخت و تحویل لینک داخل ربات تلگرام",
		"more_plans": "پلن‌های دیگر در ربات",
		"trial_h":    "اول رایگان امتحان کن", "trial_p": "{size} برای {hours} ساعت، روی همان سرورهای اشتراک. هر حساب تلگرام یک بار می‌تواند تست بگیرد.",
		"trial_btn": "گرفتن تست رایگان",

		"connect_h": "اتصال در سه قدم", "connect_intro": "برای اندروید، آیفون، ویندوز و مک.",
		"step1_h": "برنامه را نصب کن", "step1_p": "برنامهٔ مناسب دستگاهت را بگیر:",
		"step2_h": "لینک اشتراک را کپی کن", "step2_p": "در ربات به «سرویس‌های من» برو و لینک اشتراکت را کپی کن.",
		"step3_h": "در برنامه وارد کن و وصل شو", "step3_p": "لینک را از کلیپ‌بورد اضافه کن و وصل شو. هر از گاهی اشتراک را Update کن تا سرورهای تازه هم بیایند.",
		"app_android": "Happ برای اندروید", "app_ios": "V2Box برای آیفون", "app_desktop": "Hiddify برای ویندوز و مک", "apps_more": "راهنمای کامل برنامه‌ها",

		"rs_h": "پنل نمایندگی: با برند خودت بفروش", "rs_intro": "حجم را عمده بخر و با اسم و ربات خودت کانفیگ بساز و بفروش. سرورها، تونل‌ها و نگهداری با ما است.",
		"rs_f1_h": "ربات فروش اختصاصی", "rs_f1_p": "ربات تلگرام با اسم، لوگو و پشتیبانی خودت؛ مشتری‌هایت فقط برند تو را می‌بینند.",
		"rs_f2_h": "ساخت و تمدید کاربر از مینی‌اپ", "rs_f2_p": "کاربر را با پلن آماده یا حجم و زمان دلخواه بساز و لینکش را بفرست.",
		"rs_f3_h": "زمان پنل نامحدود است", "rs_f3_p": "فقط حجم مصرف می‌شود و هر وقت خواستی پنل را دوباره شارژ می‌کنی.",
		"rs_f4_h": "حجم کاربر حذف‌شده برمی‌گردد", "rs_f4_p": "حجم مصرف‌نشدهٔ کاربری که حذف کنی به اعتبارت اضافه می‌شود.",
		"rs_f5_h": "ربات میرزا داری؟", "rs_f5_p": "پنل به ربات میرزای خودت هم وصل می‌شود و مشتری‌هایت همان‌جا می‌مانند.",
		"rs_caption": "بسته‌های پنل نمایندگی (فقط حجمی)", "rs_buy_one": "خرید در ربات",
		"rs_s1": "بسته را در ربات انتخاب کن", "rs_s2": "رسید کارت‌به‌کارت را بفرست", "rs_s3": "بعد از تأیید، پنل را با برند خودت راه بینداز",
		"rs_btn": "خرید پنل نمایندگی در ربات", "rs_more": "همه‌چیز دربارهٔ پنل نمایندگی",

		"faq_h": "سؤال‌های رایج", "faq_intro": "جوابت را پیدا نکردی؟ داخل ربات «پشتیبانی» را بزن.",
		"blog_h": "مقاله‌ها و آموزش‌ها", "blog_intro": "راهنماهای کوتاه برای وصل شدن، انتخاب سرویس و فروش کانفیگ.", "read": "خواندن",
		"minutes": "{n} دقیقه مطالعه", "blog_all": "همهٔ مقاله‌ها",
		"final_h": "از همین الان وصل شو", "final_p": "خرید، تست رایگان و پشتیبانی همه داخل ربات تلگرام {brand} است.",
		"open_bot": "باز کردن ربات {brand}", "channel": "کانال تلگرام", "support": "پشتیبانی",
		"footer_status": "وضعیت سرورها", "footer_apps": "دانلود برنامه‌ها", "footer_blog": "مقاله‌ها", "other_lang": "English",

		"rs_page_title": "پنل نمایندگی V2Ray و پنل فروش کانفیگ با ربات اختصاصی | {brand}",
		"rs_page_desc":  "پنل نمایندگی V2Ray با برند، لوگو و ربات فروش خودت. حجم را عمده بخر، کانفیگ بساز و بفروش؛ سرور و نگهداری با {brand}. بسته‌ها از {from} تومان.",
		"rs_page_h":     "پنل نمایندگی V2Ray با ربات فروش اختصاصی",
		"rs_page_lead":  "برای فروش کانفیگ لازم نیست سرور بخری و پنل نصب کنی. یک پنل آماده با اسم و ربات خودت می‌گیری و فقط می‌فروشی.",
		"rs_how_h":      "چطور کار می‌کند؟",
		"rs_how_p":      "پنل نمایندگی حجمی است: یک بسته حجم می‌خری و هر کاربری که می‌سازی از همین حجم کم می‌شود. زمان پنل محدود نیست و هر وقت حجم تمام شد، از ربات شارژش می‌کنی. کاربرهایت روی همان سرورهایی وصل می‌شوند که خود ما به مشتری‌هایمان می‌دهیم.",

		"apps_title": "دانلود برنامهٔ V2Ray برای اندروید، آیفون، ویندوز و مک | {brand}",
		"apps_desc":  "بهترین برنامه‌ها برای اتصال به کانفیگ V2Ray: Happ برای اندروید، V2Box برای آیفون و Hiddify برای ویندوز و مک، با آموزش قدم به قدم.",
		"apps_h":     "برنامه‌های اتصال",
		"apps_lead":  "برای هر دستگاه یک برنامهٔ ساده پیشنهاد می‌کنیم. لینک اشتراکت را از ربات کپی کن و در برنامه وارد کن.",
		"android_h":  "اندروید", "android_p": "Happ را از گوگل‌پلی نصب کن. در برنامه دکمهٔ + را بزن و «از کلیپ‌بورد» را انتخاب کن. بعد یک سرور را انتخاب کن و وصل شو.",
		"ios_h": "آیفون و آیپد", "ios_p": "V2Box را از اپ‌استور نصب کن. در بخش Configs دکمهٔ + را بزن و «Import from clipboard» را انتخاب کن. اجازهٔ افزودن VPN را بده و وصل شو.",
		"desktop_h": "ویندوز و مک", "desktop_p": "Hiddify را نصب کن. دکمهٔ + را بزن و «Add from clipboard» را انتخاب کن. در ویندوز حالت VPN را روشن کن تا همهٔ برنامه‌ها از آن رد شوند.",
		"download": "دانلود {app}", "tip_update": "هر از گاهی اشتراک را در برنامه Update کن تا سرورهای تازه بیایند.",

		"status_title": "وضعیت زندهٔ سرورها | {brand}",
		"status_desc":  "وضعیت لحظه‌ای سرورهای {brand}: کدام سرور پایدار است و کدام در حال ارتقا.",
		"status_h":     "وضعیت زندهٔ سرورها", "status_lead": "این صفحه هر ۳۰ ثانیه خودش به‌روز می‌شود.",

		"blog_title": "مقاله‌ها و آموزش‌های V2Ray | {brand}", "blog_desc": "آموزش اتصال به V2Ray، انتخاب سرویس مناسب، و راهنمای فروش کانفیگ با پنل نمایندگی.",
		"nf_title": "این صفحه پیدا نشد", "nf_p": "آدرس را بررسی کن یا از صفحهٔ اصلی شروع کن.", "nf_home": "صفحهٔ اصلی",
		"crumb_home": "خانه",
	},
	"en": {
		"nav_plans": "Plans", "nav_connect": "How to connect", "nav_reseller": "Reseller panel", "nav_status": "Server status",
		"nav_faq": "FAQ", "nav_blog": "Articles", "nav_bot": "Open the bot", "home_aria": "Home",

		"home_title":   "V2Ray subscription with {servers} servers in {countries} countries | {brand}",
		"home_desc":    "Monthly V2Ray subscription from {from} toman with {servers} servers in {countries} countries. Free trial, buying and support in the {brand} Telegram bot.",
		"headline":     "V2Ray subscription with {servers} servers in {countries} countries",
		"lead":         "One subscription link that carries every server. For outage days there is always a config in your subscription that stays connected.",
		"lead_unl":     "One subscription link that carries every server, with no limit on users or devices. For outage days there is always a config in your subscription that stays connected.",
		"path_connect": "I want to connect", "path_connect_sub": "Plans from {from} toman",
		"path_sell": "I want to sell", "path_sell_sub": "A reseller panel with your own brand and bot",
		"trial_line": "Try it free first:", "trial_link": "{size} for {hours} hours in the bot",

		"live": "Live status:", "all_up": "All {n} servers are stable", "some_up": "{up} stable, {down} being upgraded",
		"updated": "Updated {t}", "pause": "Pause the map", "play": "Play the map",
		"stable": "Stable", "upgrading": "Upgrading", "servers_aria": "Each server's status",
		"map_title": "Traffic routes from Iran to {servers} {brand} servers",

		"plans_h": "Subscriptions", "plans_intro": "Pick the volume you need.", "plans_intro_days": "Every plan runs {days} days.",
		"plans_intro_gb": "Each GB is {pergb} toman.", "plans_legend": "Subscription volume",
		"gb": "GB", "tb": "TB", "mb": "MB", "unlimited": "Unlimited", "toman": "toman", "days": "{n} days", "month": "1 month",
		"buy": "Buy {size} in the bot", "users": "{n} users at once",
		"fact_unl": "No limit on users or devices", "fact_all": "All {servers} servers in one link",
		"fact_renew": "Renew on the same link from “My services” in the bot", "fact_pay": "Pay and get your link inside the Telegram bot",
		"more_plans": "More plans in the bot",
		"trial_h":    "Try it free first", "trial_p": "{size} for {hours} hours on the same servers. One trial per Telegram account.",
		"trial_btn": "Get the free trial",

		"connect_h": "Connect in three steps", "connect_intro": "For Android, iPhone, Windows and Mac.",
		"step1_h": "Install an app", "step1_p": "Get the right app for your device:",
		"step2_h": "Copy your link", "step2_p": "In the bot, open “My services” and copy your subscription link.",
		"step3_h": "Add it and connect", "step3_p": "Add the link from the clipboard and connect. Update the subscription now and then to get new servers.",
		"app_android": "Happ for Android", "app_ios": "V2Box for iPhone", "app_desktop": "Hiddify for Windows and Mac", "apps_more": "Full app guide",

		"rs_h": "Reseller panel: sell under your own brand", "rs_intro": "Buy volume in bulk and sell configs with your own name and bot. Servers, tunnels and upkeep are on us.",
		"rs_f1_h": "Your own sales bot", "rs_f1_p": "A Telegram bot with your name, logo and support; your customers only see your brand.",
		"rs_f2_h": "Create and renew users in the Mini App", "rs_f2_p": "Make a user from a ready plan or any volume and time, and send the link.",
		"rs_f3_h": "No time limit", "rs_f3_p": "Only volume is used, and you top the panel up whenever you like.",
		"rs_f4_h": "Deleted users give volume back", "rs_f4_p": "The unused volume of a user you delete returns to your credit.",
		"rs_f5_h": "Already on Mirza bot?", "rs_f5_p": "The panel connects to your own Mirza bot, so your customers stay where they are.",
		"rs_caption": "Reseller panel packages (volume only)", "rs_buy_one": "Buy in the bot",
		"rs_s1": "Pick a package in the bot", "rs_s2": "Send the card-to-card receipt", "rs_s3": "Once approved, set the panel up with your brand",
		"rs_btn": "Buy a reseller panel in the bot", "rs_more": "All about the reseller panel",

		"faq_h": "Questions", "faq_intro": "Didn’t find your answer? Tap “Support” in the bot.",
		"blog_h": "Articles and guides", "blog_intro": "Short guides on connecting, choosing a service and selling configs.", "read": "Read",
		"minutes": "{n} min read", "blog_all": "All articles",
		"final_h": "Get connected now", "final_p": "Buying, the free trial and support are all in the {brand} Telegram bot.",
		"open_bot": "Open the {brand} bot", "channel": "Telegram channel", "support": "Support",
		"footer_status": "Server status", "footer_apps": "Apps", "footer_blog": "Articles", "other_lang": "فارسی",

		"rs_page_title": "V2Ray reseller panel with your own sales bot | {brand}",
		"rs_page_desc":  "A V2Ray reseller panel with your own brand, logo and sales bot. Buy volume in bulk, create and sell configs; servers and upkeep by {brand}.",
		"rs_page_h":     "V2Ray reseller panel with your own sales bot",
		"rs_page_lead":  "You don’t need servers or a panel install to sell configs. Get a ready panel with your own name and bot, and just sell.",
		"rs_how_h":      "How it works",
		"rs_how_p":      "The panel is volume based: you buy a package of volume and every user you create draws from it. The panel has no time limit; top it up in the bot when the volume runs low. Your users connect to the same servers our own customers use.",

		"apps_title": "V2Ray apps for Android, iPhone, Windows and Mac | {brand}",
		"apps_desc":  "The apps we recommend for V2Ray: Happ for Android, V2Box for iPhone and Hiddify for Windows and Mac, with step-by-step setup.",
		"apps_h":     "Apps to connect",
		"apps_lead":  "One simple app per device. Copy your subscription link from the bot and add it in the app.",
		"android_h":  "Android", "android_p": "Install Happ from Google Play. Tap +, choose “from clipboard”, pick a server and connect.",
		"ios_h": "iPhone and iPad", "ios_p": "Install V2Box from the App Store. In Configs tap +, choose “Import from clipboard”, allow the VPN and connect.",
		"desktop_h": "Windows and Mac", "desktop_p": "Install Hiddify. Tap +, choose “Add from clipboard”. On Windows turn VPN mode on so every app goes through it.",
		"download": "Download {app}", "tip_update": "Update the subscription in the app now and then to get new servers.",

		"status_title": "Live server status | {brand}", "status_desc": "Live status of the {brand} servers: which are stable and which are being upgraded.",
		"status_h": "Live server status", "status_lead": "This page refreshes itself every 30 seconds.",

		"blog_title": "V2Ray articles and guides | {brand}", "blog_desc": "Guides on connecting to V2Ray, choosing a service and selling configs with a reseller panel.",
		"nf_title": "Page not found", "nf_p": "Check the address or start from the home page.", "nf_home": "Home page",
		"crumb_home": "Home",
	},
}

// siteDefaultFAQ is the built-in list; {marks} are filled by the page.
var siteDefaultFAQ = map[string][]SiteQA{
	"fa": {
		{"چطور اشتراک بخرم؟", "روی دکمهٔ خرید پلن بزن تا ربات {brand} در تلگرام با همان پلن باز شود. مبلغ را کارت‌به‌کارت می‌کنی و عکس رسید را در ربات می‌فرستی. بعد از تأیید، لینک اشتراک در همان ربات به دستت می‌رسد."},
		{"با یک اشتراک چند نفر می‌توانند وصل شوند؟", "{users}"},
		{"تست رایگان دارید؟", "{trial}"},
		{"در قطعی‌های اینترنت هم کار می‌کند؟", "در اشتراک {brand} همیشه کانفیگی هست که برای روزهای قطعی ساخته شده و وصل می‌ماند. کافی است اشتراک را در برنامه به‌روز کنی تا سرورهای تازه هم بیایند."},
		{"با کدام برنامه وصل شوم؟", "در اندروید Happ، در آیفون V2Box و در ویندوز و مک Hiddify. لینک اشتراک را از «سرویس‌های من» در ربات کپی کن و در برنامه وارد کن."},
		{"تمدید چطور است؟", "از «سرویس‌های من» در ربات تمدید کن. لینک اشتراکت عوض نمی‌شود و لازم نیست چیزی را در برنامه دوباره وارد کنی."},
		{"پنل نمایندگی به چه درد می‌خورد؟", "اگر می‌خواهی کانفیگ بفروشی، حجم را عمده می‌خری و با اسم، لوگو و ربات فروش خودت کاربر می‌سازی. سرورها، تونل‌ها و نگهداری با ما است."},
	},
	"en": {
		{"How do I buy?", "Tap a plan’s buy button and the {brand} bot opens in Telegram on that plan. Pay by card-to-card and send the receipt photo in the bot. Once it is approved, your subscription link arrives in the bot."},
		{"How many people can use one subscription?", "{users}"},
		{"Is there a free trial?", "{trial}"},
		{"Does it work during internet outages?", "A {brand} subscription always carries a config built for outage days that stays connected. Update the subscription in your app to get new servers too."},
		{"Which app should I use?", "Happ on Android, V2Box on iPhone and Hiddify on Windows and Mac. Copy the link from “My services” in the bot and add it in the app."},
		{"How do renewals work?", "Renew from “My services” in the bot. Your subscription link stays the same, so there is nothing to add again in the app."},
		{"What is the reseller panel for?", "To sell configs: buy volume in bulk and create users under your own name, logo and sales bot. Servers, tunnels and upkeep are on us."},
	},
}
