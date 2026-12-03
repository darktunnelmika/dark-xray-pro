"use strict";
// The support desk: the ticket list and one ticket as a chat, with a card
// about the customer, suggested answers, pictures both ways and new
// messages arriving on their own. Loaded after manage2.js; replaces its
// simple ticket list (M2V.tickets) and adds the chat (M2V.ticket).

const D = { s: "active", q: "", list: [], counts: {}, id: 0, t: null, cust: null, seen: null, draft: {}, poll: 0, sig: "", photos: {}, open: false, more: false };

const deskTime = new Intl.DateTimeFormat("fa-IR", { hour: "2-digit", minute: "2-digit", timeZone: "Asia/Tehran" });
const deskDay = new Intl.DateTimeFormat("fa-IR-u-ca-persian", { year: "numeric", month: "2-digit", day: "2-digit", timeZone: "Asia/Tehran" });
const hm = (u) => deskTime.format(new Date(u * 1000));
const dayOf = (u) => deskDay.format(new Date(u * 1000));
function ago(u) {
  const d = Date.now() / 1000 - u;
  if (d < 60) return "همین الان";
  if (d < 3600) return `${num(Math.floor(d / 60))} دقیقه پیش`;
  if (d < 86400) return `${num(Math.floor(d / 3600))} ساعت پیش`;
  if (d < 7 * 86400) return `${num(Math.floor(d / 86400))} روز پیش`;
  return dayOf(u);
}
const idn = (n) => String(n).replace(/\d/g, (d) => "۰۱۲۳۴۵۶۷۸۹"[d]); // a number without grouping (ids)
const deskSt = { open: ["warn", "منتظر جواب"], answered: ["good", "جواب داده شد"], closed: ["", "بسته"] };
function initials(name) { const t = String(name || "").trim(); return t ? [...t][0].toUpperCase() : "؟"; }
function hue(n) { let x = 0; for (const c of String(n)) x = (x * 31 + c.charCodeAt(0)) % 360; return x; }
const deskAv = (name, chat) => h("span", { class: "dk-av", style: `--h:${hue(chat || name)}` }, initials(name));

// ---------- loading ----------
async function deskFetch(view) {
  if (view === "tickets") {
    const r = await api("GET", `m/desk?s=${encodeURIComponent(D.s)}&q=${encodeURIComponent(D.q)}`);
    D.list = r.tickets || []; D.counts = r.counts || {};
    return;
  }
  if (view === "ticket" && D.id) await deskLoadTicket(false);
}
async function deskLoadTicket(peek) {
  const r = await api("GET", `m/desk/ticket?id=${D.id}${peek ? "&peek=1" : ""}`);
  D.t = r.ticket; D.cust = r.customer; D.seen = r.seen;
  if (!M2.quick) { try { M2.quick = await api("GET", "m/quick"); } catch { M2.quick = []; } }
}
function deskOpen(id) { D.id = id; D.t = null; D.sig = ""; mSet("ticket"); }

// ---------- the list ----------
function deskList() {
  stopDeskPoll();
  const c = D.counts || {};
  const chip = (s, label, n) => h("button", { class: `chip ${D.s === s ? "on" : ""}`, onclick: () => { D.s = s; m2Reload(); } }, label, n ? h("b", { class: "dk-n" }, num(n)) : null);
  const q = h("input", { class: "search", type: "search", placeholder: "جست‌وجوی اسم، آیدی، شمارهٔ تیکت یا متن…", value: D.q, enterkeyhint: "search" });
  let tmr;
  q.addEventListener("input", () => { clearTimeout(tmr); tmr = setTimeout(() => { D.q = q.value.trim(); m2Reload(); }, 450); });
  const out = [backHead("پشتیبانی", h("span", { class: "dk-total muted small" }, c.open ? `${num(c.open)} منتظر` : "")),
    q,
    h("div", { class: "chips dk-chips" }, chip("open", "منتظر جواب", c.open), chip("active", "باز", (c.open || 0) + (c.answered || 0)), chip("answered", "جواب‌داده"), chip("closed", "بسته"), chip("", "همه"))];
  if (!D.list.length) {
    out.push(h("div", { class: "card empty dk-empty" }, h("div", { class: "dk-empty-ic" }, "💬"),
      h("p", {}, D.q ? "چیزی پیدا نشد." : D.s === "open" ? "همهٔ مشتری‌ها جواب گرفته‌اند ✨" : "تیکتی اینجا نیست.")));
    return out;
  }
  out.push(h("div", { class: "dk-list" }, D.list.map((t) => {
    const [tone, label] = deskSt[t.status] || ["", t.status];
    const prev = `${t.last_staff ? "شما: " : ""}${t.last_photo && !t.last_staff ? "📷 " : ""}${t.last || ""}`;
    return h("button", { class: `dk-row ${t.status}`, onclick: () => deskOpen(t.id) },
      deskAv(t.name, t.chat),
      h("div", { class: "dk-main" },
        h("div", { class: "dk-top" }, h("b", {}, t.name || `#${t.chat}`), h("small", { class: "muted" }, ago(t.updated))),
        h("div", { class: "dk-prev" }, prev),
        h("div", { class: "dk-meta" }, h("span", { class: `pill ${tone}` }, label),
          h("span", { class: "muted" }, `#${idn(t.id)}`), t.username ? h("span", { class: "muted ltr" }, "@" + t.username) : null,
          t.status === "open" && t.seen_by ? h("span", { class: "dk-seen" }, `👀 ${t.seen_by}`) : null)),
      t.status === "open" ? h("i", { class: "dk-dot", "aria-label": "منتظر جواب" }) : null);
  })));
  return out;
}

// ---------- suggested answers ----------
const DESK_REPLIES = [
  { k: ["وصل", "قطع", "کار نمیکن", "کار نمی کن", "نمیشه", "نمی شه", "اتصال", "پینگ", "ارور", "خطا"], t: "سلام، وقت بخیر 🌹\nلطفاً یک بار اشتراک را در برنامه به‌روزرسانی (Update) کنید و یک سرور دیگر را امتحان کنید. اگر باز وصل نشد، اسم برنامه و مدل گوشی را بفرستید تا دقیق بررسی کنیم." },
  { k: ["سرعت", "کند", "کنده", "اسلو", "ضعیف", "لگ"], t: "سلام 🌹\nسرورها بررسی شدند. لطفاً اشتراک را به‌روز کنید و سرور کشور دیگری را امتحان کنید؛ در ساعت‌های شلوغ معمولاً سرور نزدیک‌تر بهتر جواب می‌دهد." },
  { k: ["تحویل", "نیومد", "نیامد", "هنوز", "فعال نشد", "منتظر", "ساعت گذشته", "پیگیری"], t: "سلام، بابت تأخیر عذرخواهی می‌کنیم 🙏\nسفارش شما همین الان بررسی و پیگیری شد و تا چند دقیقهٔ دیگر فعال می‌شود." },
  { k: ["رسید", "واریز", "کارت", "پرداخت", "تراکنش", "پول"], t: "سلام 🌹\nرسید شما رسید و در حال بررسی است؛ معمولاً چند دقیقه طول می‌کشد. بعد از تأیید، سرویس خودکار برایتان فعال می‌شود." },
  { k: ["تمدید", "تموم", "تمام", "حجم", "اضافه", "شارژ"], t: "سلام 🌹\nبرای تمدید یا افزودن حجم، در ربات «سرویس‌های من» را بزنید و «تمدید» را انتخاب کنید؛ لینک اشتراک عوض نمی‌شود." },
  { k: ["آیفون", "ایفون", "ios", "اپل", "برنامه", "اپ", "اندروید", "ویندوز", "مک", "نصب"], t: "سلام 🌹\nآیفون: V2Box یا Streisand، اندروید: v2rayNG یا Hiddify. بعد لینک اشتراک را کپی کنید و در برنامه «افزودن از کلیپ‌بورد» را بزنید. آموزش تصویری در بخش «راهنما»ی ربات هست." },
  { k: ["پنل", "نمایندگی", "ربات", "پاسارگاد", "مرزبان", "میرزا", "api", "توکن"], t: "سلام 🌹\nلطفاً بفرمایید پنل را به چه رباتی (مثلاً میرزا) می‌خواهید وصل کنید تا راهنمای قدم‌به‌قدم همان را برایتان بفرستیم." },
  { k: ["ممنون", "مرسی", "حل شد", "اوکی", "درست شد", "دمت", "سپاس"], t: "خواهش می‌کنم 🌹 خوشحالیم که درست شد. اگر سؤال دیگری بود، همین‌جا پیام بدهید." },
];
const DESK_GENERIC = [
  "سلام، وقت بخیر 🌹 پیام شما را دیدیم و در حال بررسی هستیم.",
  "لطفاً یک اسکرین‌شات از خطا یا صفحهٔ برنامه بفرستید تا دقیق‌تر بررسی کنیم.",
  "مشکل برطرف شد ✅ لطفاً یک بار اشتراک را به‌روز کنید و دوباره امتحان کنید.",
];
const norm = (s) => String(s || "").toLowerCase().replace(/ي/g, "ی").replace(/ك/g, "ک").replace(/[‌‏]/g, " ");
function deskSuggest(t) {
  const msgs = t.msgs || [];
  let text = "";
  for (let i = msgs.length - 1; i >= 0 && !msgs[i].staff; i--) text = msgs[i].text + " " + text;
  if (!text && msgs.length) text = msgs[msgs.length - 1].text;
  text = norm(text);
  const pool = [...DESK_REPLIES, ...(M2.quick || []).map((q) => ({ k: norm(q).split(/\s+/).filter((w) => w.length > 3), t: q, own: true }))];
  const scored = pool.map((r) => ({ t: r.t, own: r.own, n: r.k.reduce((a, w) => a + (text.includes(norm(w)) ? 1 : 0), 0) })).filter((r) => r.n > 0)
    .sort((a, b) => b.n - a.n || (b.own ? 1 : 0) - (a.own ? 1 : 0));
  const out = [];
  for (const r of scored) if (!out.includes(r.t)) out.push(r.t);
  for (const g of DESK_GENERIC) if (out.length < 3 && !out.includes(g)) out.push(g);
  return out.slice(0, 3);
}
function allReplies(put) {
  const own = M2.quick || [];
  const row = (t) => h("button", { class: "dk-qrow", onclick: () => { put(t); close(); } }, t);
  const close = sheet(h("h2", {}, "پاسخ‌های آماده"),
    own.length ? h("div", { class: "section-title sub" }, "پاسخ‌های آمادهٔ شما") : null, ...own.map(row),
    h("div", { class: "section-title sub" }, "پاسخ‌های پیشنهادی"), ...[...DESK_REPLIES.map((r) => r.t), ...DESK_GENERIC].map(row),
    can("settings") ? btn("ویرایش پاسخ‌های آمادهٔ من", "ghost block", () => { close(); mSet("sale"); }, "gear") : null);
}

// ---------- one ticket ----------
function stopDeskPoll() { if (D.poll) { clearInterval(D.poll); D.poll = 0; } D.open = false; }
function deskSig(t) { const m = t.msgs || []; return `${t.status}:${m.length}:${m.length ? m[m.length - 1].id : 0}:${m.filter((x) => x.delivered).length}`; }

function deskChat() {
  if (!D.t) return [backHead("پشتیبانی"), spin()];
  const t = D.t, cu = D.cust || {};
  const thread = h("div", { class: "dk-thread" });
  const status = h("div", { class: "dk-status" });
  const draw = () => {
    D.sig = deskSig(D.t);
    thread.replaceChildren(...deskBubbles(D.t));
    status.replaceChildren(...deskStatus());
    sugg.refresh();
  };
  // composer
  const txt = h("textarea", { rows: "1", placeholder: t.status === "closed" ? "با فرستادن پیام، تیکت دوباره باز می‌شود…" : "جواب برای مشتری…", maxlength: "3500", dir: "auto" });
  txt.value = D.draft[t.id] || "";
  const grow = () => { txt.style.height = "auto"; txt.style.height = Math.min(140, txt.scrollHeight) + "px"; D.draft[t.id] = txt.value; };
  txt.addEventListener("input", grow);
  const put = (s) => { txt.value = txt.value.trim() ? txt.value.trimEnd() + "\n" + s : s; grow(); txt.focus(); };
  const sendBtn = h("button", { class: "dk-send", "aria-label": "ارسال", onclick: () => send() }, mic("send"));
  const photoBtn = h("button", { class: "dk-pic", "aria-label": "فرستادن عکس", onclick: () => sendPhoto() }, mic("image"));
  const sugg = (() => {
    const box = h("div", { class: "dk-sugg" });
    const list = h("div", { class: "dk-sugg-list" });
    const toggle = h("button", { class: "dk-sugg-btn" });
    const allB = h("button", { class: "dk-all" }, `همه (${num((M2.quick || []).length + DESK_REPLIES.length + DESK_GENERIC.length)})`);
    allB.onclick = () => allReplies(put);
    toggle.onclick = () => { D.more = !D.more; box.classList.toggle("on", D.more); };
    box.append(h("div", { class: "dk-sugg-bar" }, toggle, allB), list);
    box.refresh = () => {
      const s = deskSuggest(D.t);
      toggle.replaceChildren(mic("bolt"), h("span", {}, `✨ ${num(s.length)} پاسخ پیشنهادی`), h("i", { class: "dk-caret" }, "▾"));
      list.replaceChildren(...s.map((x) => h("button", { class: "dk-chip", onclick: () => { put(x); D.more = false; box.classList.remove("on"); } }, x)));
      box.classList.toggle("on", D.more);
    };
    return box;
  })();
  const send = async () => {
    const v = txt.value.trim();
    if (!v) { txt.focus(); return; }
    sendBtn.disabled = true;
    try {
      if (D.t.status === "closed") await api("POST", "m/desk/reopen", { id: t.id });
      await api("POST", "m/ticket", { id: t.id, text: v });
      haptic("success"); txt.value = ""; D.draft[t.id] = ""; grow();
      await deskLoadTicket(true); draw(); toBottom();
    } catch (e) { haptic("error"); toast(e.message); }
    sendBtn.disabled = false;
  };
  const sendPhoto = async () => {
    let img;
    try { img = await fitImage(await pickImage(1280)); } catch (e) { if (e && e.message) toast(e.message); return; }
    const cap = h("textarea", { rows: "2", placeholder: "توضیح (اختیاری)", maxlength: "900" }, txt.value);
    const close = sheet(h("h2", {}, "فرستادن عکس به مشتری"), h("img", { class: "receipt", src: img, alt: "" }), cap,
      btn("بفرست", "primary block big", async (e) => {
        e.currentTarget.disabled = true;
        try {
          if (D.t.status === "closed") await api("POST", "m/desk/reopen", { id: t.id });
          await api("POST", "m/desk/photo", { id: t.id, image: img, caption: cap.value });
          close(); haptic("success"); toast("عکس در صف ارسال است");
          if (cap.value.trim() === txt.value.trim()) { txt.value = ""; D.draft[t.id] = ""; grow(); }
          await deskLoadTicket(true); draw(); toBottom();
        } catch (x) { e.currentTarget.disabled = false; toast(x.message); }
      }, "send"));
  };
  const toBottom = () => requestAnimationFrame(() => window.scrollTo({ top: document.documentElement.scrollHeight }));
  // header + customer card
  const head = h("div", { class: "dk-head" },
    h("button", { class: "iconbtn", "aria-label": "بازگشت", onclick: () => { stopDeskPoll(); mSet("tickets"); } }, mic("back")),
    deskAv(cu.name || t.name, t.chat),
    h("div", { class: "dk-head-t" }, h("b", {}, cu.name || t.name || `#${t.chat}`),
      h("small", { class: "muted" }, `تیکت #${idn(t.id)}`, cu.username ? " · " : "", cu.username ? ltr("@" + cu.username) : null)),
    h("button", { class: "iconbtn", "aria-label": "گزینه‌ها", onclick: () => deskMenu() }, mic("dots")));
  draw();
  D.redraw = draw; D.toBottom = toBottom;
  if (!D.open) { D.open = true; setTimeout(toBottom, 60); }
  // New messages and delivery ticks arrive on their own; only the thread is
  // redrawn, so the reply being typed keeps its place and the keyboard.
  if (!D.poll) D.poll = setInterval(async () => {
    if (M.view !== "ticket" || tab !== "manage") { stopDeskPoll(); return; }
    if (document.hidden) return;
    try {
      const before = D.sig, nearEnd = window.innerHeight + window.scrollY > document.documentElement.scrollHeight - 160;
      await deskLoadTicket(true);
      if (deskSig(D.t) !== before && D.redraw) { D.redraw(); if (nearEnd) D.toBottom(); }
    } catch {}
  }, 6000);
  setTimeout(grow, 0);
  return [head, deskCard(cu), h("div", { class: "dk-hint muted" }, "لمس پیام = کپی · نگه داشتن = گزینه‌ها"), thread, status,
    h("div", { class: "dk-compose" }, sugg, h("div", { class: "dk-input" }, photoBtn, txt, sendBtn))];
}

function deskCard(cu) {
  const facts = [
    cu.reseller ? h("span", { class: "dk-fact vip" }, `💎 نماینده · ${cu.reseller}`) : null,
    h("span", { class: "dk-fact" }, `🛒 ${num(cu.orders || 0)} خرید`),
    cu.spent ? h("span", { class: "dk-fact" }, `💰 ${toman(cu.spent)} تومان`) : null,
    cu.wallet ? h("span", { class: "dk-fact" }, `👛 ${toman(cu.wallet)}`) : null,
    h("span", { class: "dk-fact" }, `🎫 ${num(cu.tickets || 1)} تیکت`),
    cu.since ? h("span", { class: "dk-fact" }, `📅 از ${dayOf(cu.since)}`) : null,
    cu.blocked ? h("span", { class: "dk-fact bad" }, "⛔️ ربات را بسته") : null,
  ];
  const svcs = (cu.services || []).map((c) => {
    const [tone, label] = stLabel[c.status] || ["", c.status];
    const unl = c.total < 0, left = unl ? -1 : Math.max(0, c.total - c.used);
    const pct = unl ? 100 : Math.round((left / Math.max(1, c.total)) * 100);
    const days = c.until > 0 ? (c.until > Date.now() / 1000 ? `${num(daysLeft(c.until))} روز` : "تمام شده") : c.start_days ? `${num(c.start_days)} روز از اتصال` : "بی‌زمان";
    return h("button", { class: "dk-svc", onclick: () => userSheet(c.name) },
      h("div", { class: "dk-svc-top" }, ltr(c.name), h("span", { class: `pill ${tone}` }, c.online ? "آنلاین" : label)),
      h("div", { class: "u-bar" }, h("i", { style: `--w:${pct}%` })),
      h("div", { class: "dk-svc-meta muted" }, h("span", {}, unl ? "نامحدود" : `${size(left)} مانده از ${size(c.total)}`), h("span", {}, days)));
  });
  return h("details", { class: "card dk-card", open: !(cu.services || []).length ? null : true },
    h("summary", {}, h("span", {}, "👤 مشتری"), h("span", { class: "dk-id ltr", onclick: (e) => { e.preventDefault(); copy(String(cu.chat)); } }, String(cu.chat)), h("span", { class: "dk-more" }, "جزئیات")),
    h("div", { class: "dk-facts" }, facts),
    svcs.length ? h("div", { class: "dk-svcs" }, svcs) : h("p", { class: "muted small" }, "سرویسی از این فروشگاه ندارد."));
}

function deskBubbles(t) {
  const out = [];
  let day = "";
  for (const m of t.msgs || []) {
    const d = dayOf(m.unix);
    if (d !== day) { day = d; out.push(h("div", { class: "dk-day" }, d)); }
    const photo = m.photo ? h("div", { class: "dk-photo" }, h("span", { class: "muted small" }, "📷 در حال بارگذاری…")) : null;
    if (photo) deskPhoto(m.id, photo);
    const text = m.photo && (m.text === "📷 عکس" || !m.text) ? null : h("div", { class: "dk-text" }, m.text);
    const b = h("div", { class: `dk-msg ${m.staff ? "me" : "them"}` },
      m.staff ? h("div", { class: "dk-author" }, m.author || "پشتیبانی") : null,
      photo, text,
      h("div", { class: "dk-foot" }, h("span", {}, hm(m.unix)), m.staff ? h("span", { class: `dk-tick ${m.delivered ? "ok" : ""}`, title: m.delivered ? "به مشتری رسید" : "در صف ارسال" }, m.delivered ? "✓✓" : "✓") : null));
    deskPress(b, m);
    out.push(b);
  }
  return out;
}

// deskPhoto loads a picture once and keeps it for redraws.
async function deskPhoto(id, box) {
  const show = (src) => box.replaceChildren(h("img", { src, alt: "عکس", loading: "lazy", onclick: (e) => { e.stopPropagation(); sheet(h("img", { class: "receipt", src, alt: "عکس" })); } }));
  if (D.photos[id]) { show(D.photos[id]); return; }
  try { const r = await api("GET", `m/ticket/photo?msg=${id}`); D.photos[id] = r.image; show(r.image); }
  catch { box.replaceChildren(h("span", { class: "muted small" }, "📷 عکس در دسترس نیست")); }
}

// Tap = copy; hold (or right click) = options.
function deskPress(el, m) {
  let timer = 0, held = false;
  const opts = () => {
    held = true; haptic("success");
    const close = sheet(h("h2", {}, "پیام"), h("p", { class: "dk-quote" }, m.text),
      btn("کپی متن", "block", () => { copy(m.text); close(); }, "copy"),
      !m.staff ? btn("نقل در جواب", "block", () => { close(); const ta = document.querySelector(".dk-input textarea"); if (ta) { ta.value = `«${m.text.slice(0, 140)}»\n` + ta.value; ta.dispatchEvent(new Event("input")); ta.focus(); } }, "chat") : null,
      btn("بستن", "ghost block", () => close()));
  };
  el.addEventListener("touchstart", () => { held = false; timer = setTimeout(opts, 480); }, { passive: true });
  for (const ev of ["touchend", "touchmove", "touchcancel"]) el.addEventListener(ev, () => clearTimeout(timer), { passive: true });
  el.addEventListener("contextmenu", (e) => { e.preventDefault(); clearTimeout(timer); if (!held) opts(); });
  el.addEventListener("click", () => { if (held) { held = false; return; } if (m.text) copy(m.text); });
}

function deskStatus() {
  const t = D.t, s = D.seen || {};
  const out = [];
  if (t.status === "open") {
    out.push(h("div", { class: "dk-pill" }, s.unix ? `👀 در حال بررسی${s.by && !s.me ? ` توسط ${s.by}` : ""} · ${hm(s.unix)}` : `⏳ منتظر جواب از ${ago(t.updated)}`));
  } else if (t.status === "answered") {
    out.push(h("div", { class: "dk-pill good" }, "✅ جواب داده شد · منتظر پیام مشتری"));
  } else {
    out.push(h("div", { class: "dk-pill" }, "🔒 این تیکت بسته است"));
  }
  if (t.status !== "closed") out.push(btn("بستن نهایی تیکت", "dk-close", () => deskClose(), "lock"));
  else out.push(btn("باز کردن دوباره", "dk-close re", async () => { try { await api("POST", "m/desk/reopen", { id: t.id }); await deskLoadTicket(true); render(); } catch (e) { toast(e.message); } }, "chat"));
  return out;
}

function deskClose() {
  const t = D.t;
  const close = sheet(h("h2", {}, "🔒 بستن تیکت"), h("p", {}, "تیکت بسته می‌شود و به مشتری پیام «تیکت بسته شد» می‌رود. اگر مشتری دوباره پیام بدهد، تیکت تازه باز می‌شود."),
    h("div", { class: "row" }, btn("ببند", "danger", async () => {
      try { await api("POST", "m/ticket", { id: t.id, close: true }); close(); haptic("success"); toast("تیکت بسته شد"); await deskLoadTicket(true); render(); mLoad(); }
      catch (e) { toast(e.message); }
    }, "lock"), btn("انصراف", "", () => close())));
}

function deskMenu() {
  const t = D.t, cu = D.cust || {};
  const close = sheet(h("h2", {}, cu.name || t.name || "مشتری"),
    btn("کپی آیدی عددی", "block", () => { copy(String(t.chat)); close(); }, "copy"),
    cu.username ? btn("باز کردن پروفایل تلگرام", "block", () => { close(); try { tg.openTelegramLink("https://t.me/" + cu.username); } catch { location.href = "https://t.me/" + cu.username; } }, "link") : null,
    t.status !== "closed" ? btn("بستن تیکت", "block danger", () => { close(); deskClose(); }, "lock") : null,
    btn("همهٔ تیکت‌ها", "ghost block", () => { close(); stopDeskPoll(); mSet("tickets"); }, "chat"));
}

// fitImage shrinks a picture until its data: URL fits a request.
async function fitImage(src) {
  let out = src, side = 1280, q = 0.82;
  for (let i = 0; i < 5 && out.length > 240000; i++) {
    out = await new Promise((res) => {
      const img = new Image();
      img.onload = () => { const k = Math.min(1, side / Math.max(img.width, img.height)); const c = document.createElement("canvas"); c.width = Math.round(img.width * k); c.height = Math.round(img.height * k); c.getContext("2d").drawImage(img, 0, 0, c.width, c.height); res(c.toDataURL("image/jpeg", q)); };
      img.onerror = () => res(out);
      img.src = src;
    });
    side = Math.round(side * 0.8); q = Math.max(0.6, q - 0.06);
  }
  if (out.length > 250000) throw new Error("عکس خیلی بزرگ است");
  return out;
}

Object.assign(IC, {
  image: "M3 5h18v14H3zM3 16l5-5 4 4 3-3 6 6M15.5 9.5h.01",
  dots: "M5 12h.01M12 12h.01M19 12h.01",
  lock: "M6 11h12v10H6zM8 11V7a4 4 0 0 1 8 0v4",
  bolt: "M13 2 3 14h9l-1 8 10-12h-9z",
});
M2V.tickets = deskList;
M2V.ticket = deskChat;
