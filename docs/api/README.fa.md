<div dir="rtl">

# API بیرونی دارک ایکس‌ری پرو

[English](README.md) · [SDK برای PHP](../../sdk/php/DarkXrayPro.php) · [SDK برای Python](../../sdk/python/darkxraypro.py)

دو API برای برنامه‌های دیگر، کنار API خود پنل:

| | API پارتنر | API نماینده |
| --- | --- | --- |
| برای | سایت یا رباتی که **پنل نمایندگی می‌فروشد** | **ربات یا سایت خود نماینده** که به مشتری می‌فروشد |
| کلید | `dp_<id>_<secret>`، ساخت مالک (نماینده‌ها ← API فروش پنل) | `dr_<id>_<secret>`، ساخت خود نماینده (تنظیمات ← API فروش من)، مالک یا پارتنری که پنل را فروخته |
| آدرس پایه | `/api/v2/partner` | `/api/v2/reseller` |
| چه می‌بیند | فقط پنل‌هایی که خودش ساخته، و پنل‌هایی که مالک به آن وصل کرده | فقط مشتری‌های همان نماینده |

هر دو دقیقاً قوانین خود پنل را دارند: کلید پارتنر هیچ‌وقت بیشتر از سقفش اعتبار نمی‌دهد و قوانین قالب یا پکیج را شل‌تر
نمی‌کند؛ کلید نماینده از اعتبار نماینده و طبق قوانینش خرج می‌کند، با همان برگشت اعتبار و همان دفتر حساب پنل. مشخصات
دقیق به صورت OpenAPI 3 در `GET /api/v2/openapi.json` است (برای نشست پنل یا هر کلید؛ `?api=partner` یا `?api=reseller`)
و مستقیم در Postman یا ابزارهای تولید کد باز می‌شود. همین راهنما با مثال داخل پنل هم هست (دکمهٔ «📖 راهنمای API»).

## قواعد کلی

**احراز هویت.** هدر `Authorization: Bearer <کلید>` (یا `X-API-Key: <کلید>`). مسیر مخفی پنل روی درخواست‌های API اثری ندارد.

**JSON.** درخواست و جواب JSON است. حجم‌ها گیگ (اعشاری، هر گیگ = ۲ به توان ۳۰ بایت)، زمان‌ها ثانیهٔ یونیکس، و حجم
نامحدود `-1` است.

**تکرار امن.** روی هر درخواست تغییری (POST، PATCH، DELETE) هدر `Idempotency-Key: <شناسهٔ سفارش شما>` بفرستید. همان کلید
با همان درخواست تا ۲۴ ساعت فقط یک بار اجرا می‌شود: اگر اتصال قطع شد و دوباره فرستادید، همان جواب قبلی با
`Idempotent-Replayed: true` برمی‌گردد؛ پنل دوتایی ساخته نمی‌شود و اعتبار دو بار کم نمی‌شود. همان کلید با درخواست دیگر رد
می‌شود (`idempotency_key_reused`) و درخواستی که هنوز در حال اجراست 409 می‌گیرد. فقط جواب‌های موفق نگه داشته می‌شوند؛
درخواست ردشده را می‌توانید اصلاح کنید و با همان کلید دوباره بفرستید. SDKها خودشان این هدر را می‌گذارند.

**خطاها.** همهٔ خطاها این شکل را دارند و `code` برای برنامه ثابت است:

```json
{"detail": "not enough credit", "code": "insufficient_credit", "request_id": "3f2a9c1b7d4e8a60"}
```

| HTTP | code | یعنی |
| --- | --- | --- |
| 400 | `invalid_json` | بدنه JSON نیست |
| 401 | `unauthorized`، `key_expired` | کلید اشتباه، خاموش یا منقضی |
| 402 | `insufficient_credit`، `insufficient_funds` | اعتبار نماینده (یا پنل) کافی نیست؛ موجودی کیف پول کلید پارتنر به قیمت نمی‌رسد |
| 403 | `scope_missing`، `ip_not_allowed`، `policy_denied`، `credit_limit`، `account_disabled` | کلید این اجازه را ندارد، قوانین اجازه نمی‌دهد، سقف کلید پارتنر پر شده، نماینده خاموش است |
| 404 | `not_found` | نیست، یا مال شما نیست |
| 409 | `conflict` | نام یا `external_ref` تکراری است، پنل هنوز مشتری دارد |
| 422 | `validation_failed`، `idempotency_key_reused` | یک فیلد اشتباه است |
| 429 | `rate_limited` | خیلی سریع؛ به اندازهٔ `Retry-After` صبر کنید |
| 500 | `internal_error` | `request_id` را برای مالک بفرستید |

**سرعت.** پیش‌فرض ۱۲۰ درخواست در دقیقه برای هر کلید (مالک می‌تواند ۱ تا ۶۰۰۰ بگذارد). هدرهای `X-RateLimit-Limit` و
`X-RateLimit-Remaining` در هر جواب هست. آدرسی که در یک دقیقه ۲۰ کلید اشتباه بفرستد مدتی رد می‌شود.

**فهرست‌ها.** با `limit` و `offset`؛ جواب `{"items": [...], "total": n, "limit": l, "offset": o}` است. فقط `GET /reps`
پارتنر مثل قبل آرایهٔ ساده برمی‌گرداند و تعداد کل در هدر `X-Total-Count` است. تاریخچه‌ها با `before=<next_before>` و
رویدادها با `after=<next_after>` ورق می‌خورند.

## API پارتنر

دسترسی‌ها: `panels:read`، `panels:write`، `credit:add`، `events` (پیش‌فرض روشن)؛ `credit:revoke`، `panels:delete`،
`clients:read` (مالک برای هر کلید روشن می‌کند). مالک می‌تواند کلید را به چند IP محدود کند، تاریخ انقضا و سقف سرعت بدهد و
پکیج‌های قابل فروش را انتخاب کند.

| متد | مسیر | دسترسی | |
| --- | --- | --- | --- |
| GET | `/api/v2/partner` | | خود کلید: سقف‌ها، `remaining_gb` و `remaining_units` (‎-1 = بدون سقف)، دسترسی‌ها، `features` |
| GET | `/packages` | | پکیج‌های قابل فروش (اعتبار، واحد، روزهای دوره، قوانین) |
| GET | `/wallet` | | نوع پرداخت، قیمت‌ها، موجودی و گردش کیف پول |
| POST | `/quote` | | قیمت ساخت، افزودن اعتبار یا تمدید و اینکه موجودی می‌رسد یا نه؛ چیزی تغییر نمی‌کند |
| GET | `/stats?days=30` | panels:read | آمار پنل‌ها، مشتری‌ها، اعتبار، فروش و برگشت در دوره |
| GET | `/ledger` | panels:read | اعتبار داده‌شده یا پس‌گرفته در همهٔ پنل‌ها |
| POST | `/reps` | panels:write | ساخت پنل |
| GET | `/reps?q=&enabled=&external_ref=` | panels:read | پنل‌ها، جدیدترین اول |
| GET | `/reps/{id}` | panels:read | یک پنل |
| PATCH | `/reps/{id}` | panels:write | نام، یادداشت، external_ref، روشن/خاموش، قوانین، آیدی تلگرام، هشدار کمبود اعتبار، `on_expiry`، `grace_days`، `usage_billing` |
| DELETE | `/reps/{id}?clients=1` | panels:delete | حذف (با مشتری‌ها وقتی `clients=1`)؛ اعتبار استفاده‌نشده به سقف کلید برمی‌گردد |
| POST | `/reps/{id}/credit` | credit:add | افزودن اعتبار `{credit_gb, units, note}` |
| POST | `/reps/{id}/credit/revoke` | credit:revoke | پس گرفتن اعتبار استفاده‌نشده |
| POST | `/reps/{id}/renew` | panels:write | تمدید دورهٔ نمایندگی: `{days}` یا `{package}` (اعتبار پکیج هم اضافه می‌شود و credit:add لازم دارد) |
| GET | `/reps/{id}/ledger` | panels:read | دفتر حساب پنل |
| GET | `/reps/{id}/overview` | panels:read | داشبورد پنل |
| GET | `/reps/{id}/clients` | clients:read | مشتری‌های پنل (فقط خواندن) |
| POST | `/reps/{id}/enable`، `/disable` | panels:write | خاموش = ورود و فروش بسته؛ مشتری‌ها وصل می‌مانند |
| POST | `/reps/{id}/password` | panels:write | `{password}` یا خالی برای رمز تصادفی؛ جواب رمز و متن آمادهٔ ارسال دارد |
| POST | `/reps/{id}/sessions/revoke` | panels:write | خروج پنل از همهٔ دستگاه‌ها |
| POST | `/reps/{id}/login-link` | panels:write | لینک ورود یک‌بارمصرف ۱۰ دقیقه‌ای (برای ورود دومرحله‌ای ساخته نمی‌شود) |
| GET، POST | `/reps/{id}/apikeys` | panels:read، panels:write | کلیدهای API نماینده برای همان پنل؛ پنل را همراه API بفروشید |
| DELETE | `/reps/{id}/apikeys/{key}` | panels:write | |

ساخت پنل:

```json
POST /api/v2/partner/reps
Idempotency-Key: order-1001

{"name": "Shop A", "package": "gold", "external_ref": "order-1001", "telegram_ids": [123456789], "policy": {"max_clients": 100}}
```

`package` اعتبار و قوانین پکیج را می‌دهد؛ بدون آن `credit_gb` و `units` بدهید (قوانین از نمایندهٔ قالب کلید می‌آید).
`policy` فقط می‌تواند قوانین را سخت‌تر کند. جواب، پنل است با `password`، `panel_url` و `message` (متن آمادهٔ ارسال با آدرس و
نام کاربری و رمز). `external_ref` برای هر کلید یکتاست، پس با `GET /reps?external_ref=order-1001` دوباره پیدا می‌شود.

### سقف تعداد کاربر (`max_clients`)

`max_clients` هنگام ساخت پنل فقط تعداد کاربرانی را که پنل می‌تواند داشته باشد تعیین می‌کند و بقیهٔ قوانین همچنان از نمایندهٔ
قالب (یا پکیج) می‌آید. `0` یا نفرستادنش یعنی سقف قالب. برخلاف `policy.max_clients` می‌تواند **بیشتر** از سقف قالب باشد، پس با
یک قالب می‌شود پنل‌هایی با اندازه‌های مختلف فروخت. همین عدد سقف آن پنل هم می‌شود: `PATCH` بعدی با `policy.max_clients` می‌تواند
سقف را کمتر کند و دوباره تا همین عدد بالا ببرد، نه بیشتر. فرستادن هم‌زمان `max_clients` (بیشتر از ۰) و `policy.max_clients` رد
می‌شود (422).

```json
POST /api/v2/partner/reps

{"name": "Shop B", "package": "gold", "max_clients": 500}
```

هر پنل در جواب `max_clients` دارد (۰ = بدون سقف)، همان عدد `policy.max_clients`.

### امکانات (`features`)

`GET /api/v2/partner` در جواب `features` دارد: آنچه این نسخهٔ پنل بیشتر از API اول پشتیبانی می‌کند، مثلاً
`"features": ["max_clients", "attached", "usage_billing"]`. پیش از فرستادن فیلد تازه آن را بررسی کنید؛ نسخهٔ قدیمی‌تر فیلدی را که نمی‌شناسد نادیده می‌گیرد.

### اعتبار مصرفی (`usage_billing`)

پنل یا حجم پیش‌پرداخت می‌فروشد (اعتبار با ساخت یا شارژ کاربر کم می‌شود)، یا مصرفی است (اعتبار با مصرف کاربرها کم می‌شود).
`usage_billing` هنگام ساخت پنل این را تعیین می‌کند: `true` یا `false`؛ اگر فرستاده نشود، از نمایندهٔ الگوی کلید گرفته می‌شود.
`PATCH /reps/{id}` با `{"usage_billing": true}` یا `false` آن را عوض می‌کند، دقیقاً مثل `PUT /api/v2/admin/reps/{id}/billing` مالک:

- **روشن:** حجم مصرف‌نشدهٔ کاربرهای پنل به اعتبار برمی‌گردد؛
- **خاموش:** کاربرها کار می‌کنند و حجم مصرف‌نشده‌شان دوباره از اعتبار کم می‌شود.

فرستادن مقدار فعلی چیزی را عوض نمی‌کند. روی پنل‌های اتصالی هم کار می‌کند. اعتباری که برمی‌گردد جزو اعتبار داده‌شده توسط کلید
حساب نمی‌شود، پس `credit/revoke` نمی‌تواند آن را پس بگیرد. هر پنل `usage_billing` و `usage_debt_gb` (مصرف بیش از صفر اعتبار، که
اول از اعتبار بعدی کم می‌شود) را برمی‌گرداند. هر تغییر، چه از کلید چه از مالک، رویداد `panel.billing_changed` را می‌فرستد.

### دورهٔ نمایندگی (فروش ماهانه)

پنل را می‌شود برای مدت مشخص فروخت: `term_days` هنگام ساخت (یا پکیجی که روز دارد) و `POST /reps/{id}/renew` برای تمدید.
هر پنل فیلد `term` دارد:

```json
"term": {"expires_unix": 1769817600, "on_expiry": "suspend", "grace_days": 2, "state": "active", "days_left": 30}
```

`state` یکی از `none` (بدون دوره)، `active`، `expiring` (۳ روز یا کمتر)، `expired` یا `suspended` است. با تمام شدن دوره
فروش پنل بسته می‌شود: مشتری جدید، تمدید، ریست و انتقال اعتبار به زیرفروشنده‌ها ممکن نیست (`policy_denied` و `locked` در
`/me`)، برای زیرفروشنده‌هایش هم. سرنوشت مشتری‌ها با `on_expiry` است: `block` (پیش‌فرض) مشتری‌ها را وصل نگه می‌دارد و
`suspend` آن‌ها را `grace_days` روز بعد از پایان دوره قطع می‌کند. تمدید به انتهای دوره اضافه می‌شود (یا اگر تمام شده از
امروز) و دقیقاً همان مشتری‌هایی را که دوره قطع کرده بود دوباره وصل می‌کند. نماینده ۳ روز و ۱ روز قبل، هنگام پایان و
هنگام قطع مشتری‌ها در پنل و تلگرامش خبردار می‌شود. دوره‌ها با نوع `term` در دفتر حساب ثبت می‌شوند.

```json
POST /api/v2/partner/reps/shop-a/renew
Idempotency-Key: renew-2041

{"days": 30, "on_expiry": "suspend", "grace_days": 3}
```

### کیف پول تومانی

مالک برای هر کلید نوع پرداخت را تعیین می‌کند. `cap` (پیش‌فرض): فقط سقف گیگ و واحد؛ تسویه بیرون از پنل. `wallet`: کلید
پیش‌پرداخت تومانی دارد و هر کاری که چیزی می‌دهد پیش از انجام از موجودی کم می‌شود:

| | هزینه |
| --- | --- |
| اعتبار | `credit_gb × price_gb + units × price_unit` (رو به بالا گرد می‌شود) |
| دوره | `price_month` برای هر ۳۰ روزِ شروع‌شده |
| پکیج | قیمت پکیج منهای `package_discount` درصد، به‌علاوهٔ روزهایی بیشتر از روزهای خود پکیج |

اگر موجودی نرسد هیچ چیزی ساخته یا عوض نمی‌شود (402، `insufficient_funds`). اگر کار بعد از برداشت شکست بخورد مبلغ برمی‌گردد
(`refund`). پس گرفتن اعتبار و حذف پنل پولی برنمی‌گرداند. تکرار با همان `Idempotency-Key` هیچ‌وقت دو بار برداشت نمی‌کند.
شارژ کیف پول را مالک در پنل انجام می‌دهد (نماینده‌ها ← API فروش پنل ← کیف پول). اول قیمت را بپرسید:

```json
POST /api/v2/partner/quote
{"action": "create", "package": "gold", "days": 60}

{"billing": "wallet", "cost": 850000, "balance": 2000000, "balance_after": 1150000, "credit_gb": 500, "units": 0,
 "term_days": 60, "allowed": true}
```

`action` یکی از `create` (`credit_gb`، `units`، `days` یا `package`)، `credit` (`credit_gb`، `units`) یا `renew` (`days` یا
`package`) است. `GET /wallet` قیمت‌ها، موجودی و ردیف‌های گردش را می‌دهد: `topup`، `charge`، `refund`، `adjust`، هر کدام با
`amount` (مثبت ورودی، منفی خروجی)، `panel` و `note`.

### پنل‌هایی که مالک به کلید وصل می‌کند

کلید فقط پنل‌هایی را می‌بیند که خودش ساخته. مالک می‌تواند پنلی را که جای دیگری ساخته شده (دستی در پنل، یا فروخته در ربات)
هم به کلید بدهد تا یک ربات همهٔ پنل‌ها را با API پارتنر اداره کند و به کلید ادمین نیازی نداشته باشد. این کار فقط دست مالک
است، در پنل (نماینده‌ها ← ⋯ ← «🔌 اتصال به کلید Partner») یا با API ادمین مالک؛ کلید پارتنر هیچ راهی برای برداشتن پنل ندارد:

| روش | مسیر | |
| --- | --- | --- |
| GET | `/api/v2/admin/partner-keys/{key_id}/reps` | پنل‌های کلید، ساخته‌شده یا وصل‌شده |
| POST | `/api/v2/admin/partner-keys/{key_id}/reps` | وصل کردن `{"rep_id": "shop7", "external_ref": "order-77", "note": ""}` |
| DELETE | `/api/v2/admin/partner-keys/{key_id}/reps/{rep_id}` | جدا کردن |

از آن به بعد کلید پنل را مثل پنل خودش اداره می‌کند: اعتبار، تمدید، روشن و خاموش، `PATCH`، و با `clients:read` مشتری‌هایش.
چنین پنلی `"attached": true` جواب می‌دهد (و `GET /api/v2/partner` امکان `attached` را دارد)، و:

- اعتباری که از قبل داشت جزو سقف کلید حساب نمی‌شود؛ فقط آنچه کلید بعداً اضافه می‌کند؛
- قوانینش در لحظهٔ وصل شدن سقف آن است: `policy` می‌تواند سخت‌ترشان کند، نه بازتر؛
- کلید نمی‌تواند حذفش کند (403، `policy_denied`) و `credit/revoke` فقط اعتباری را پس می‌گیرد که خود کلید داده (بیشتر از آن 403).

وصل کردن رد می‌شود برای پنلی که مال کلیدی است (409؛ اول جدایش کنید)، زیرفروشنده و پنلی که یک نمایندهٔ ویژه فروخته (422؛
اعتبارشان از همان نماینده است)، و `external_ref` ای که کلید برای پنل دیگری دارد (409). با جدا کردن، پنل و اعتبارش می‌ماند و
آنچه کلید به آن داده در سقف کلید حساب‌شده باقی می‌ماند. کلید رویدادهای `panel.attached` و `panel.detached` را می‌گیرد.

### API ادمین مالک برای نماینده‌ها

با کلید API ادمین (`dk_…`، سطح admin):

| روش | مسیر | |
| --- | --- | --- |
| GET | `/api/v2/admin/reps/{id}` | یک نماینده: `Name`، `Enabled`، `VolumeCredit` (بایت)، `UnlimitedUnits`، `Clients`، `UsedBytes`، `Policy`، `Usernames` (نام‌های کاربری ورود، قدیمی‌ترین اول)، `LowCreditGB` (حد هشدار اعتبار؛ ۰ = خاموش) |
| GET | `/api/v2/admin/reps` | همهٔ نماینده‌ها، هرکدام با `Usernames` و `LowCreditGB` (جست‌وجو با نام کاربری بدون درخواست جدا برای هر نماینده) |
| POST | `/api/v2/admin/reps/{id}/credit` | `{"VolumeGB": 50, "Units": 0, "Note": ""}`؛ با `Idempotency-Key` تکرار درخواست فقط یک بار اضافه می‌کند |
| POST | `/api/v2/admin/reps/{id}/enable`، `/disable` | روشن یا خاموش؛ چیز دیگری عوض نمی‌شود |
| PUT | `/api/v2/admin/reps/{id}` | `Name`، `Enabled`: فقط چیزی که فرستاده شود عوض می‌شود |

همه برای نمایندهٔ ناموجود 404 می‌دهند؛ `PUT` هیچ‌وقت نماینده نمی‌سازد (برای ساختن `POST /api/v2/admin/reps`). `Idempotency-Key`
مثل API پارتنر است: همان کلید با همان بدنه همان جواب اول را برمی‌گرداند (`Idempotent-Replayed: true`)، با بدنهٔ دیگر 422.

## API نماینده

دسترسی‌ها: `account:read`، `clients:read`، `clients:write`، `clients:delete`، `events` (پیش‌فرض روشن)؛ `sellers`.

| متد | مسیر | دسترسی | |
| --- | --- | --- | --- |
| GET | `/api/v2/reseller/me` | account:read | اعتبار، قوانین، کلید، `locked` (قبض سررسیدگذشته یا دورهٔ تمام‌شده)، `term` |
| GET | `/inbounds`، `/plans` | account:read | اینباندهای مجاز، پلن‌های منتشرشده |
| POST | `/quote` | account:read | قیمت ساخت یا تمدید و اینکه انجام می‌شود یا نه؛ چیزی تغییر نمی‌کند |
| GET | `/overview`، `/ledger` | account:read | داشبورد، دفتر حساب |
| GET | `/clients?status=&q=` | clients:read | مشتری‌ها |
| POST | `/clients` | clients:write | ساخت مشتری |
| POST | `/clients/bulk` | clients:write | ساخت گروهی `prefix-1 … prefix-n`؛ اگر نامی تکراری باشد یا اعتبار نرسد هیچ چیزی ساخته نمی‌شود |
| GET | `/clients/{name}` | clients:read | یک مشتری با `sub_url` |
| PATCH | `/clients/{name}` | clients:write | روشن/خاموش، محدودیت IP، اینباندها، یادداشت، محدودیت دستگاه، آیدی تلگرام |
| DELETE | `/clients/{name}` | clients:delete | حذف؛ اعتبار استفاده‌نشده طبق قوانین برمی‌گردد |
| POST | `/clients/{name}/renew` | clients:write | دورهٔ جدید؛ حجم استفاده‌نشدهٔ دورهٔ قبل برمی‌گردد |
| POST | `/clients/{name}/reset` | clients:write | صفر کردن مصرف؛ در پلن حجمی مقدار مصرف‌شده کم می‌شود |
| POST | `/clients/{name}/revoke` | clients:write | لینک و مشخصات تازه |
| POST | `/clients/{name}/enable`، `/disable` | clients:write | |
| GET | `/clients/{name}/links`، `/qr.png`، `/usage`، `/devices`، `/ips` | clients:read | لینک‌ها، QR، مصرف روزانه، دستگاه‌ها، IPها |
| GET | `/online` | clients:read | مشتری‌های آنلاین |
| GET، POST، PATCH | `/sellers`، `/sellers/{id}` | sellers | زیرفروشنده‌ها (قوانین هیچ‌وقت شل‌تر از خود نماینده نیست) |
| POST | `/sellers/{id}/credit`، `/credit/revoke` | sellers | انتقال اعتبار یا پس گرفتن آن |

ساخت مشتری:

```json
POST /api/v2/reseller/clients
Idempotency-Key: order-1001

{"name": "ali", "gb": 30, "days": 30, "max_ips": 2}
```

`plan` یا `volume` است (پیش‌فرض، `gb` لازم دارد) یا `unlimited` (هر ۳۰ روز یک واحد). دوره از اولین اتصال شروع می‌شود،
مگر `start_on_first_use` را `false` بدهید. با `product` (شناسهٔ پلن از `/plans`) همه چیز از روی همان پلن پر می‌شود؛
زیرفروشنده فقط همین‌ها را می‌فروشد. جواب: مشتری با `sub_url`، مقدار کسرشده (`charge`) و اعتبار باقی‌مانده (`balance`).

بقیهٔ قوانین پنل هم اینجا برقرار است: نماینده‌ای که قبض سررسیدگذشته دارد (`locked` در `/me`) تا پرداخت نکند نمی‌تواند
بفروشد، تمدید یا ریست کند (`policy_denied`). کاربر قدیمیِ منتقل‌شده از پنل دیگر تمدید نمی‌شود؛ فقط روشن/خاموش و محدودیت IP
تغییر می‌کند و روشن کردنش اعتبار حجمی لازم دارد. نام‌ها بدون توجه به حروف بزرگ و کوچک یکتا هستند: اگر `ali` باشد، `Ali`
گرفته شده است.

**اعتبار مصرفی.** مالک می‌تواند با یک تیک در تنظیمات نماینده، او را مصرفی کند: به جای حجمی که می‌فروشد، فقط ترافیک واقعی
کاربرهایش از اعتبار کم می‌شود. در این حالت `/me` فیلد `"billing": {"mode": "usage", …}` با مصرف این ماه، میانگین روزانه،
روزهای باقی‌مانده، درصد باقی‌مانده، بدهی و تعداد کاربرهای قطع‌شده دارد. ساخت، تمدید، افزایش حجم و ریست چیزی کم نمی‌کند
(`charge_gb` صفر و `billing: "usage"` در quote) و هر گزارش نود ترافیک مصرف‌شده را (با درصد ترافیک نود) کم می‌کند. با تمام
شدن اعتبار فروش بسته می‌شود (`insufficient_credit`) و کاربرها قطع می‌شوند (`credit.exhausted`)؛ شارژ اول مصرفِ بعد از
صفر (`debt_gb`) را می‌پردازد و بعد همان کاربرها را وصل می‌کند (`credit.restored`). در ۲۰، ۱۰ و ۵ درصد هشدار داده می‌شود
(`credit.low`). مصرف ساعتی با نوع `usage` در دفتر حساب ثبت می‌شود. روشن کردن حالت مصرفی حجم مصرف‌نشدهٔ کاربرهای فعلی را
برمی‌گرداند و خاموش کردنش دوباره کم می‌کند (نوع `billing`). زیرفروشنده‌های جدید همان حالت را می‌گیرند و پنل‌های پارتنر
حالت نمایندهٔ قالب کلید را. هدیهٔ مالک به کاربرهای این نماینده (پلن بعدی، تمدید رایگان) هم ترافیک است و کم می‌شود.

## رویدادها و وب‌هوک

هر کلید پارتنر و هر نماینده فهرست رویداد دارد (۳۰ روز نگه داشته می‌شود): `GET …/events?after=<آخرین id>`. با
`PUT …/webhook {"url": "https://…"}` رویدادها برایتان POST هم می‌شوند و کلید امضا یک بار نشان داده می‌شود. امضا
`X-Dark-Signature: sha256=<HMAC-SHA256 از "<timestamp>.<body>">` است و `X-Dark-Timestamp` زمان ارسال است:

```php
$want = "sha256=" . hash_hmac("sha256", $_SERVER["HTTP_X_DARK_TIMESTAMP"] . "." . $body, $secret);
$ok = hash_equals($want, $_SERVER["HTTP_X_DARK_SIGNATURE"]) && abs(time() - (int)$_SERVER["HTTP_X_DARK_TIMESTAMP"]) < 300;
```

حداکثر ۵۰ رویداد در هر ارسال، به ترتیب؛ هر جواب 2xx یعنی رسید. وگرنه بعد از ۱۰، ۲۰، ۴۰ ثانیه … تا یک ساعت فاصله دوباره
فرستاده می‌شود. آدرس وب‌هوک باید عمومی باشد.

رویدادهای پارتنر: `panel.created`، `panel.updated`، `panel.enabled`، `panel.disabled`، `panel.password_reset`،
`panel.credit_added`، `panel.credit_revoked`، `panel.credit_low`، `panel.deleted`، `panel.expiring`، `panel.expired`،
`panel.suspended`، `panel.renewed` (دورهٔ نمایندگی)، `panel.attached`، `panel.detached` (وصل و جدا شدن به دست مالک)، `panel.billing_changed` (تغییر حالت مصرفی: `usage_billing`، `back_gb`، `back_units`، `taken_gb`، `taken_units`)، `wallet.topped_up`، `wallet.charged`، `wallet.refunded` (کیف پول).

رویدادهای نماینده (برای هر مشتری، از هر راهی فروخته شده باشد: پنل، ربات، فروشگاه یا API): `client.created`،
`client.updated`، `client.enabled`، `client.disabled`، `client.revoked`، `client.deleted`، `client.renewed`،
`client.usage_reset`، `client.first_used`، `client.expired`، `client.volume_exhausted`، `client.expiring` (۳ روز یا کمتر
مانده)، `client.volume_low` (کمتر از ۱۰٪ مانده)، `credit.added`، `credit.removed`، `credit.low`، `term.expiring`،
`term.expired`، `term.suspended`، `term.renewed`، `credit.exhausted` و `credit.restored` (اعتبار مصرفی). جزئیات فیلدهای هر رویداد
در [نسخهٔ انگلیسی](README.md#events-and-webhooks) است.

## SDK

هر کدام یک فایل و بدون وابستگی: [PHP](../../sdk/php/DarkXrayPro.php) و [Python](../../sdk/python/darkxraypro.py). هر دو
روی هر تغییر `Idempotency-Key` می‌گذارند، خطای شبکه و 429 و 5xx را با همان کلید دوباره می‌فرستند، خطا را با `status` و
`code` و `request_id` برمی‌گردانند و امضای وب‌هوک را بررسی می‌کنند.

```php
$partner = new DarkXrayPro\Partner("https://panel.example.com:2087", "dp_…");
$panel = $partner->createPanel(["name" => "Shop A", "package" => "gold", "external_ref" => "order-77"], "order-77");
echo $panel["message"];   // آدرس، نام کاربری و رمز، آمادهٔ ارسال برای مشتری
$partner->renewPanel($panel["id"], ["days" => 30], "renew-77");   // یک ماه تمدید
print_r($partner->wallet());                                      // موجودی و گردش کیف پول
```

</div>
