"use strict";
// Dark VPN store inside Telegram. Every call carries Telegram's signed
// initData; the HUB checks it against the bot token.

const tg = window.Telegram && window.Telegram.WebApp;
const initData = (tg && tg.initData) || new URLSearchParams(location.hash.slice(1)).get("tgWebAppData") || "";
if (tg) {
  try { tg.ready(); tg.expand(); } catch {}
  // Pinch zoom: iOS ignores user-scalable=no, so stop its gestures here (double tap: touch-action in app.css).
  for (const ev of ["gesturestart", "gesturechange", "gestureend"]) document.addEventListener(ev, (e) => e.preventDefault(), { passive: false });
  document.addEventListener("touchmove", (e) => { if (e.scale !== undefined && e.scale !== 1) e.preventDefault(); }, { passive: false });
  if (tg.colorScheme === "light") document.documentElement.classList.add("light");
  try {
    const bg = tg.colorScheme === "light" ? "#eef1f8" : "#070a12";
    tg.setHeaderColor(bg); tg.setBackgroundColor(bg);
    if (tg.setBottomBarColor) tg.setBottomBarColor(bg);
  } catch {}
  try { tg.disableVerticalSwipes && tg.disableVerticalSwipes(); } catch {}
}

// The fingerprint this build's files are named with (?v=…, miniappstatic.go):
// a file asked for under it is kept by the phone and not downloaded again.
const VER = (() => { try { return new URL(document.currentScript.src).searchParams.get("v") || ""; } catch { return ""; } })();
const asset = (f) => (VER ? `${f}?v=${VER}` : f);

const app = document.getElementById("app");
const tabs = document.getElementById("tabs");
let state = null;
let tab = "services";
let role = { manage: false, store: true }; // GET role: management (manage.js) and whether the store is open

// The DOM writes a null or false child as the text "null"/"false"; every
// view builds its children with "cond ? el : null", so skip those everywhere.
for (const m of ["replaceChildren", "append", "prepend"]) {
  const f = Element.prototype[m];
  Element.prototype[m] = function (...kids) { return f.apply(this, kids.filter((k) => k != null && k !== false)); };
}
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "class") el.className = v;
    else if (k === "style") for (const d of String(v).split(";")) { const i = d.indexOf(":"); if (i > 0) el.style.setProperty(d.slice(0, i).trim(), d.slice(i + 1).trim()); } // CSSOM: allowed by the strict CSP
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const c of kids.flat()) if (c != null && c !== false) el.append(c instanceof Node ? c : String(c));
  return el;
}
const SVG = "http://www.w3.org/2000/svg";
function s(tag, attrs) { const el = document.createElementNS(SVG, tag); for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v); return el; }
function icon(d) { const v = s("svg", { viewBox: "0 0 24 24", "aria-hidden": "true" }); v.append(s("path", { d })); return v; }
const IC = {
  shield: "M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z",
  bolt: "M13 2 3 14h9l-1 8 10-12h-9z",
  copy: "M8 8h12v12H8zM4 16V4h12",
  qr: "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h3v3h-3zM20 14v3M14 20h3M20 20h1",
  renew: "M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5",
  wallet: "M3 7h18v13H3zM3 7l3-4h12l3 4M16 13.5h2",
  gift: "M20 12v10H4V12M2 7h20v5H2zM12 22V7M12 7H7.5a2.5 2.5 0 1 1 0-5C11 2 12 7 12 7zM12 7h4.5a2.5 2.5 0 1 0 0-5C13 2 12 7 12 7z",
  users: "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75",
  chat: "M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z",
  card: "M2 6h20v12H2zM2 10h20M6 15h4",
  pause: "M8 5v14M16 5v14",
  play: "M7 4l13 8-13 8z",
  globe: "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM2 12h20M12 2a15 15 0 0 1 0 20M12 2a15 15 0 0 0 0 20",
  home: "M3 11l9-8 9 8v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z",
  chart: "M4 20V10M10 20V4M16 20v-7M22 20H2",
  cal: "M3 9h18M5 5h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2zM8 3v4M16 3v4",
  book: "M4 19V5a2 2 0 0 1 2-2h14v16H6a2 2 0 0 0-2 2zM4 21a2 2 0 0 0 2 2",
  link: "M10 13a5 5 0 0 0 7.07 0l3-3a5 5 0 0 0-7.07-7.07l-1.5 1.5M14 11a5 5 0 0 0-7.07 0l-3 3a5 5 0 0 0 7.07 7.07l1.5-1.5",
};

const nf = new Intl.NumberFormat("fa-IR", { maximumFractionDigits: 1 });
const num = (n) => nf.format(n);
const ltr = (t) => h("span", { class: "ltr" }, t);
function size(b) {
  if (b < 0) return "نامحدود";
  const u = ["بایت", "کیلوبایت", "مگابایت", "گیگ", "ترابایت"];
  let i = 0;
  while (b >= 1024 && i < 3 && i < u.length - 1) { b /= 1024; i++; }
  if (i === 3 && b >= 1000 && u.length > 4) { b /= 1000; i++; } // a TB is 1000 GB
  return `${num(b)} ${u[i]}`;
}
// gbSize: a reseller's credit always in whole GB, never TB (resellers count in GB).
function gbSize(b) { if (b < 0) return "نامحدود"; return b >= 2 ** 30 ? `${num(Math.round(b / 2 ** 30))} گیگ` : size(b); }
const toman = (n) => new Intl.NumberFormat("fa-IR").format(n);
const date = (u) => new Intl.DateTimeFormat("fa-IR-u-ca-persian", { dateStyle: "medium" }).format(new Date(u * 1000));

function toast(msg) {
  const t = document.getElementById("toast");
  t.textContent = msg; t.hidden = false;
  clearTimeout(toast.t); toast.t = setTimeout(() => { t.hidden = true; }, 2600);
}
function haptic(kind) { try { tg && tg.HapticFeedback.notificationOccurred(kind); } catch {} }
function tap() { try { tg && tg.HapticFeedback.impactOccurred("light"); } catch {} }

async function api(method, path, body) {
  const res = await fetch("api/" + path, { method, headers: { "X-Init-Data": initData, "Content-Type": "application/json" }, body: body ? JSON.stringify(body) : undefined });
  const text = await res.text();
  if (!res.ok) throw Object.assign(new Error(text.trim() || res.statusText), { status: res.status });
  return text ? JSON.parse(text) : null;
}

async function copy(text) {
  try { await navigator.clipboard.writeText(text); toast("کپی شد"); haptic("success"); }
  catch { prompt("کپی کنید:", text); }
}

function openBot() {
  // Back to the chat, where the receipt photo goes.
  try { if (state.bot) tg.openTelegramLink(`https://t.me/${state.bot}`); tg.close(); } catch { if (state.bot) location.href = `https://t.me/${state.bot}`; }
}

// ---------- pieces ----------
// A ring: share is what is LEFT (a full ring = untouched).
function ring(share, big, small, tone) {
  const r = 34, c = 2 * Math.PI * r;
  const svg = s("svg", { viewBox: "0 0 80 80", "aria-hidden": "true" });
  const val = s("circle", { class: "val", cx: "40", cy: "40", r: String(r), "stroke-dasharray": String(c), "stroke-dashoffset": String(c) });
  svg.append(s("circle", { class: "track", cx: "40", cy: "40", r: String(r) }), val);
  requestAnimationFrame(() => requestAnimationFrame(() => val.setAttribute("stroke-dashoffset", String(c * (1 - Math.max(0, Math.min(1, share)))))));
  return h("div", { class: `ring ${tone || ""}` }, svg, h("div", { class: "num" }, h("b", {}, big), h("small", {}, small)));
}

function spark(days) {
  if (!days || !days.length) return null;
  const top = Math.max(1, ...days);
  const total = days.reduce((a, b) => a + b, 0);
  return h("div", { class: "spark" },
    h("div", { class: "bars", "aria-hidden": "true" }, days.map((d, i) => h("i", { style: `--h:${Math.max(4, Math.round((d / top) * 100))}%;--d:${i * 40}ms`, title: size(d) }))),
    h("div", { class: "spark-k" }, `مصرف ۷ روز: ${size(total)}`));
}

function statusPill(sv) {
  const map = { active: ["good", sv.online ? "آنلاین" : "فعال"], ended: ["bad", "حجم تمام شد"], expired: ["bad", "منقضی"], disabled: ["warn", "غیرفعال"], paused: ["warn", "خاموش"] };
  const [cls, label] = map[sv.status] || ["", sv.status];
  return h("span", { class: "pill " + cls }, sv.status === "active" ? h("span", { class: sv.online ? "dot live" : "dot" }) : null, label);
}

// Telegram's back button closes the top sheet, then leaves a management
// page for "more"; it hides when there is nothing to go back to.
const sheets = [];
function backTarget() {
  for (let i = sheets.length - 1; i >= 0; i--) if (!sheets[i].el.isConnected) sheets.splice(i, 1);
  return sheets.length || !onBar(tab) || (tab === "manage" && typeof M === "object" && !["dash", "users", "inbox", "more"].includes(M.view));
}
function syncBack() { try { backTarget() ? tg.BackButton.show() : tg.BackButton.hide(); } catch {} }
try {
  tg.BackButton.onClick(() => {
    backTarget();
    const top = sheets.pop();
    if (top) top.close();
    else if (!onBar(tab)) setTab(setTab.from || "set");
    else if (tab === "manage" && typeof mSet === "function") mSet(M.view === "ticket" ? "tickets" : M.view === "roomusers" ? "room" : "more");
    syncBack();
  });
} catch {}
function sheet(...content) {
  const back = h("div", { class: "sheet-back", onclick: (e) => { if (e.target === back) close(); } });
  const close = () => {
    if (back.classList.contains("out")) return;
    back.classList.add("out"); setTimeout(() => { back.remove(); syncBack(); }, 180);
    const i = sheets.findIndex((x) => x.el === back);
    if (i >= 0) sheets.splice(i, 1);
  };
  back.append(h("div", { class: "sheet", role: "dialog", "aria-modal": "true" }, h("div", { class: "grip", "aria-hidden": "true" }), ...content));
  document.body.append(back);
  sheets.push({ el: back, close });
  syncBack();
  return close;
}

// A short tour, once per app part (and again from its "راهنما" button).
const TOURS = {
  shop: [["خانه", "حجم و روز باقی‌مانده و دکمهٔ «اتصال و QR» همین‌جاست."],
    ["سرویس‌ها", "همهٔ سرویس‌ها و سفارش‌هایتان؛ روی هر سرویس بزنید تا مصرف، QR، تمدید و آموزش اتصال را ببینید."],
    ["خرید", "دکمهٔ وسط: پلن را انتخاب کنید، اگر کد تخفیف دارید بزنید و با کیف پول یا کارت‌به‌کارت بپردازید؛ رسید را همان‌جا بفرستید."],
    ["تنظیمات", "کیف پول، راهنمای اتصال، وضعیت سرورها، ظاهر و پشتیبانی همه در «تنظیمات» است."]],
  manage: [["خانه", "اعتبار، فروش و درآمد امروز و ماه، و کارهای منتظر شما."],
    ["کانفیگ‌ها", "جست‌وجو، روشن و خاموش با سوییچ، تمدید، افزودن حجم و روز، و کار گروهی. دکمهٔ وسط کانفیگ تازه می‌سازد."],
    ["صندوق", "رسیدهای پرداخت را ببینید و با یک لمس تأیید کنید؛ پیام خودکار به مشتری می‌رود."],
    ["تنظیمات", "ربات، کارت‌ها، پلن‌ها، کد تخفیف، تیکت‌ها، مشتری‌ها، زیرمجموعه‌ها و گزارش؛ «حالت مشتری» هم همین‌جاست."]],
};
function tour(name, force) {
  const key = "tour_" + name + "_v2"; // v2: the bar every store wears
  try { if (!force && localStorage.getItem(key)) return; localStorage.setItem(key, "1"); } catch { if (!force) return; }
  const steps = TOURS[name];
  let i = 0;
  const box = h("div", {});
  const draw = () => {
    const [t, d] = steps[i];
    box.replaceChildren(h("div", { class: "tour-dots" }, steps.map((_, k) => h("i", { class: k === i ? "on" : "" }))),
      h("h2", {}, t), h("p", {}, d),
      h("div", { class: "row" }, i ? btn("قبلی", "ghost", () => { i--; draw(); }) : null,
        i < steps.length - 1 ? btn("بعدی", "primary", () => { i++; draw(); }) : btn("شروع کنیم", "primary", () => close(), "check")));
  };
  draw();
  const close = sheet(h("div", { class: "tour" }, h("div", { class: "muted small" }, "راهنمای سریع"), box));
}

function btn(label, cls, onclick, ic) {
  return h("button", { class: `btn ${cls || ""}`, onclick: (e) => { tap(); onclick(e); } }, ic ? icon(IC[ic]) : null, h("span", {}, label));
}

// ---------- views ----------
function serviceCard(sv) {
  const now = Date.now() / 1000;
  const unl = sv.total < 0;
  const leftB = unl ? -1 : Math.max(0, sv.total - sv.used);
  const volShare = unl ? 1 : leftB / Math.max(1, sv.total);
  let daysBig = "∞", daysSmall = "بدون انقضا", dayShare = 1;
  if (sv.until > now) {
    const d = Math.ceil((sv.until - now) / 86400);
    daysBig = num(d); daysSmall = "روز مانده"; dayShare = Math.min(1, d / 30);
  } else if (sv.until === 0 && sv.days_on_use) {
    daysBig = num(sv.days_on_use); daysSmall = "روز از اولین اتصال";
  } else if (sv.until > 0) {
    daysBig = "۰"; daysSmall = "تمام شده"; dayShare = 0;
  }
  const tone = (x) => (x < 0.1 ? "bad" : x < 0.25 ? "warn" : "");
  return h("div", { class: "card svc" },
    h("div", { class: "svc-head" }, h("div", { class: "svc-name" }, icon(IC.shield), ltr(sv.email)), statusPill(sv)),
    h("div", { class: "rings" },
      ring(volShare, unl ? "∞" : size(leftB), unl ? "حجم نامحدود" : `مانده از ${size(sv.total)}`, unl ? "" : tone(volShare)),
      ring(dayShare, daysBig, daysSmall, sv.until > 0 ? tone(dayShare) : "alt")),
    sv.until > now ? h("div", { class: "muted small center" }, `تا ${date(sv.until)}`) : null,
    spark(sv.days),
    h("div", { class: "actions" },
      btn("اتصال و QR", "primary", () => connect(sv), "qr"),
      btn("کپی لینک", "", () => copy(sv.sub_url), "copy"),
      state.products.length ? btn("تمدید", "", () => renew(sv), "renew") : null),
    sv.paused ? h("div", { class: "paused-note" }, "🔌 این سرویس را خودتان خاموش کرده‌اید؛ با دکمهٔ زیر همان لحظه وصل می‌شود.") : null,
    sv.enabled || sv.paused ? btn(sv.enabled ? "خاموش کردن موقت" : "روشن کردن دوباره", sv.enabled ? "ghost block danger" : "primary block", () => powerService(sv, !sv.enabled), sv.enabled ? "pause" : "play") : null,
    btn("انتخاب کشورها", "ghost block", () => serversSheet(sv), "globe"),
    btn("آموزش اتصال / وصل نمی‌شوم", "ghost block", () => helpSheet(sv), "chat"));
}

// powerService turns the customer's own service off (after asking) or back on.
function powerService(sv, on) {
  const go = async () => {
    try {
      await api("POST", "service/power", { service: sv.email, on });
      haptic("success"); toast(on ? "سرویس روشن شد ✅" : "سرویس خاموش شد 🔌");
      document.querySelectorAll(".sheet-back").forEach((e) => e.remove()); syncBack();
      load(false);
    } catch (e) { haptic("error"); toast(e.message); }
  };
  if (on) { go(); return; }
  const close = sheet(h("h2", {}, "🔌 خاموش کردن موقت"),
    h("p", {}, "سرویس ", ltr(sv.email), " خاموش می‌شود و تا وقتی خودتان روشنش نکنید وصل نمی‌شود."),
    h("p", { class: "muted small" }, "⚠️ زمان سرویس در این مدت متوقف نمی‌شود؛ حجم مصرف نمی‌شود."),
    h("div", { class: "row" }, btn("خاموش شود", "danger", () => { close(); go(); }, "pause"), btn("انصراف", "", () => close())));
}

// serversSheet: which countries this service's link lists (GET/POST servers).
async function serversSheet(sv) {
  let d;
  try { d = await api("GET", `servers?service=${encodeURIComponent(sv.email)}`); } catch (e) { toast(e.message); return; }
  const list = d.servers || [];
  if (!list.length) { toast("برای این سرویس کشوری برای انتخاب نیست."); return; }
  const on = Object.fromEntries(list.map((x) => [x.id, !x.hidden]));
  const count = h("span", { class: "muted small" });
  const box = h("div", { class: "srv-list" });
  const draw = () => {
    const n = Object.values(on).filter(Boolean).length;
    count.textContent = `${num(n)} از ${num(list.length)} کشور روشن است`;
    box.replaceChildren(...list.map((x) => h("button", { class: `srv ${on[x.id] ? "on" : ""}`, role: "switch", "aria-checked": String(on[x.id]),
      onclick: () => {
        if (on[x.id] && n === 1) { toast("حداقل یک کشور باید روشن بماند."); haptic("warning"); return; }
        on[x.id] = !on[x.id]; tap(); draw();
      } },
      h("span", { class: "srv-flag" }, x.flag), h("span", { class: "srv-name" }, x.name),
      h("span", { class: `srv-dot ${x.online ? "live" : ""}`, title: x.online ? "آنلاین" : "قطع" }),
      h("i", { class: "tgl", "aria-hidden": "true" }))));
  };
  draw();
  const save = btn("ذخیره", "primary block", async () => {
    save.disabled = true;
    try {
      await api("POST", "servers", { service: sv.email, hidden: list.filter((x) => !on[x.id]).map((x) => x.id) });
      haptic("success"); close();
      const done = sheet(h("h2", {}, "✅ ذخیره شد"), h("p", {}, "حالا در برنامهٔ اتصال، اشتراک را به‌روز کنید (Update subscription) تا فقط همین کشورها بیایند."), btn("باشه", "primary block", () => done()));
    } catch (e) { save.disabled = false; haptic("error"); toast(e.message); }
  }, "check");
  const close = sheet(h("h2", {}, "🌍 انتخاب کشورها"), h("p", { class: "muted small" }, "کشورهایی را که نمی‌خواهید خاموش کنید تا در لینک اشتراک نیایند. سرعت و حجم فرقی نمی‌کند."),
    count, box,
    h("div", { class: "row" }, btn("همه روشن", "", () => { for (const k in on) on[k] = true; draw(); }), btn("فقط آنلاین‌ها", "", () => { for (const x of list) on[x.id] = x.online || false; if (!Object.values(on).some(Boolean)) on[list[0].id] = true; draw(); })),
    save);
}

// ---------- connection help ----------
const GUIDE = {
  android: { name: "اندروید", apps: [
    { name: "Hiddify", link: (u) => "hiddify://import/" + u, store: "https://play.google.com/store/apps/details?id=app.hiddify.com" },
    { name: "v2rayNG", link: (u) => "v2rayng://install-config?url=" + encodeURIComponent(u), store: "https://play.google.com/store/apps/details?id=com.v2ray.ang" }],
    steps: ["برنامه را نصب کنید.", "دکمهٔ «افزودن به برنامه» را بزنید (یا لینک را کپی و در برنامه از کلیپ‌بورد وارد کنید).", "در برنامه «به‌روزرسانی اشتراک» را بزنید.", "یکی از سرورها را انتخاب و وصل شوید."] },
  ios: { name: "آیفون", apps: [
    { name: "Streisand", link: (u) => "streisand://import/" + u, store: "https://apps.apple.com/app/streisand/id6450534064" },
    { name: "V2Box", link: (u) => "v2box://install-sub?url=" + encodeURIComponent(u) + "&name=VPN", store: "https://apps.apple.com/app/v2box-v2ray-client/id6446814690" },
    { name: "Hiddify", link: (u) => "hiddify://import/" + u, store: "https://apps.apple.com/app/hiddify-proxy-vpn/id6596777532" }],
    steps: ["برنامه را از اپ‌استور نصب کنید.", "دکمهٔ «افزودن به برنامه» را بزنید یا لینک را کپی کنید و در برنامه با + وارد کنید.", "اجازهٔ افزودن VPN را بدهید.", "یکی از سرورها را انتخاب و وصل شوید."] },
  windows: { name: "ویندوز", apps: [
    { name: "Hiddify", link: (u) => "hiddify://import/" + u, store: "https://github.com/hiddify/hiddify-app/releases/latest" },
    { name: "v2rayN", store: "https://github.com/2dust/v2rayN/releases/latest" }],
    steps: ["برنامه را نصب و باز کنید.", "لینک را کپی کنید و در برنامه «افزودن از کلیپ‌بورد» را بزنید.", "اشتراک را به‌روز کنید.", "حالت VPN یا System Proxy را روشن کنید و وصل شوید."] },
  mac: { name: "مک", apps: [
    { name: "Hiddify", link: (u) => "hiddify://import/" + u, store: "https://github.com/hiddify/hiddify-app/releases/latest" },
    { name: "V2Box", link: (u) => "v2box://install-sub?url=" + encodeURIComponent(u) + "&name=VPN", store: "https://apps.apple.com/app/v2box-v2ray-client/id6446814690" }],
    steps: ["برنامه را نصب کنید.", "دکمهٔ «افزودن به برنامه» را بزنید یا لینک را کپی و در برنامه وارد کنید.", "اشتراک را به‌روز کنید.", "یکی از سرورها را انتخاب و وصل شوید."] },
};
const TIPS = ["اشتراک را در برنامه به‌روز کنید؛ سرورها گاهی عوض می‌شوند.", "یک سرور دیگر از فهرست را امتحان کنید.", "تاریخ و ساعت گوشی روی «خودکار» باشد.", "یک بار حالت هواپیما را روشن و خاموش کنید.", "اگر حجم یا روزتان تمام شده، اول تمدید کنید."];
function guessDevice() {
  const ua = navigator.userAgent || "";
  return /iPhone|iPad|iPod/i.test(ua) ? "ios" : /Android/i.test(ua) ? "android" : /Mac/i.test(ua) ? "mac" : /Win/i.test(ua) ? "windows" : "android";
}
function helpSheet(sv) {
  let dev = guessDevice(), app = "";
  const box = h("div", {});
  const open = (url) => { try { tg.openLink(url); } catch { location.href = url; } };
  const draw = () => {
    const g = GUIDE[dev];
    box.replaceChildren(
      h("div", { class: "chips" }, Object.entries(GUIDE).map(([k, v]) => h("button", { class: `chip ${k === dev ? "on" : ""}`, onclick: () => { dev = k; app = ""; draw(); } }, v.name))),
      h("div", { class: "section-title" }, "۱. یکی از این برنامه‌ها"),
      ...g.apps.map((a) => h("div", { class: "card guide-app" }, h("b", {}, a.name),
        h("div", { class: "row" }, a.link ? btn("افزودن به برنامه", "primary", () => { app = a.name; open(a.link(sv.sub_url)); }, "link") : btn("کپی لینک", "primary", () => { app = a.name; copy(sv.sub_url); }, "copy"),
          btn("دانلود", "", () => open(a.store))))),
      h("div", { class: "section-title" }, "۲. قدم‌ها"),
      h("ol", { class: "steps" }, g.steps.map((t) => h("li", {}, t))),
      btn("کپی لینک اشتراک", "block ghost", () => copy(sv.sub_url), "copy"),
      h("details", { class: "more" }, h("summary", {}, "وصل نمی‌شوم 😕"),
        h("ol", { class: "steps" }, TIPS.map((t) => h("li", {}, t))),
        (() => {
          const note = h("textarea", { rows: "3", maxlength: "1000", placeholder: "اگر خطایی می‌بینید یا توضیحی دارید بنویسید (اختیاری)" });
          const go = btn("باز هم وصل نمی‌شوم — به پشتیبانی بگو", "primary block", async () => {
            go.disabled = true;
            try {
              const r = await api("POST", "help", { service: sv.email, device: g.name, app, note: note.value });
              haptic("success"); celebrate(`تیکت #${num(r.ticket)} ثبت شد؛ جواب در ربات می‌آید`);
            } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
          }, "chat");
          return h("div", {}, h("p", { class: "muted small" }, "وضعیت سرویس، دستگاه و برنامهٔ شما خودکار برای پشتیبانی فرستاده می‌شود."), note, go);
        })()));
  };
  draw();
  const close = sheet(h("h2", {}, "آموزش اتصال"), h("p", { class: "muted small ltr" }, sv.email), box, btn("بستن", "ghost block", () => close()));
}

function serviceRow(sv) {
  const now = Date.now() / 1000, unl = sv.total < 0;
  const left = unl ? -1 : Math.max(0, sv.total - sv.used);
  const pct = unl ? 100 : Math.round((left / Math.max(1, sv.total)) * 100);
  const days = sv.until > now ? `${num(Math.ceil((sv.until - now) / 86400))} روز` : sv.until === 0 && sv.days_on_use ? `${num(sv.days_on_use)} روز از اتصال` : sv.until > 0 ? "تمام شده" : "بی‌زمان";
  const tone = pct < 10 ? "bad" : pct < 25 ? "warn" : "";
  return h("div", { class: `svc-row ${tone} ${sv.paused ? "off" : ""}`, role: "button", tabindex: "0", onclick: () => { const close = sheet(serviceCard(sv), btn("بستن", "ghost block", () => close())); } },
    h("div", { class: "sr-main" },
      h("div", { class: "sr-top" }, ltr(sv.email), statusPill(sv)),
      h("div", { class: "sr-bar", "aria-hidden": "true" }, h("i", { style: `--w:${pct}%` })),
      h("div", { class: "sr-meta" }, h("span", {}, unl ? "حجم نامحدود" : `${size(left)} مانده از ${size(sv.total)}`), h("span", {}, days))),
    h("button", { class: "sr-copy", "aria-label": "کپی لینک", onclick: (e) => { e.stopPropagation(); copy(sv.sub_url); } }, icon(IC.copy)));
}

// ---------- the daily wheel of fortune (GET wheel, POST wheel/spin) ----------
let wheel;
async function loadWheel() {
  try { wheel = await api("GET", "wheel"); } catch { wheel = { on: false }; }
  if (tab === "services") render();
}
const WHEEL_C = ["#28f7a0", "#4bb9ff", "#b36cff", "#f59e0b", "#f43f5e", "#22d3ee", "#a3e635", "#ec4899", "#818cf8", "#fb923c", "#2dd4bf", "#e879f9"];
function shortMoney(v) { return v >= 1e6 ? `${num(v / 1e6)} میلیون` : v >= 1000 ? `${num(v / 1000)} هزار` : num(v); }
function prizeShort(x) { return { gb: `${num(x.value)} گیگ`, days: `${num(x.value)} روز`, wallet: `${shortMoney(x.value)} ت`, discount: `${num(x.value)}٪ تخفیف`, none: "پوچ" }[x.kind] || ""; }
function prizeLong(x) { return { gb: `${num(x.value)} گیگ حجم هدیه`, days: `${num(x.value)} روز اضافه`, wallet: `${toman(x.value)} تومان کیف پول`, discount: `کد ${num(x.value)}٪ تخفیف`, none: "پوچ" }[x.kind] || ""; }
const PRIZE_E = { gb: "📶", days: "⏳", wallet: "💰", discount: "🎟", none: "🙃" };
function clock(sec) { const hh = Math.floor(sec / 3600), mm = Math.floor((sec % 3600) / 60); return hh ? `${num(hh)} ساعت و ${num(mm)} دقیقه` : `${num(mm)} دقیقه`; }

// wheelCard: the entry on the services page.
function wheelCard() {
  if (!wheel || !wheel.on) return null;
  if (wheel.today) {
    return h("div", { class: "wcard done" }, h("span", { class: "wcard-ic" }, PRIZE_E[wheel.today.kind] || "🎡"),
      h("span", { class: "wcard-t" }, h("b", {}, wheel.today.kind === "none" ? "گردونهٔ امروز: پوچ" : `جایزهٔ امروز: ${prizeLong(wheel.today)}`),
        h("small", {}, `گردونهٔ بعدی تا ${clock(wheel.next || 0)} دیگر`)));
  }
  return h("button", { class: "wcard", onclick: () => wheelSheet() }, h("span", { class: "wcard-ic spin" }, "🎡"),
    h("span", { class: "wcard-t" }, h("b", {}, "گردونهٔ شانس امروز"), h("small", {}, wheel.need_service ? "با خرید اولین سرویس فعال می‌شود" : "روزی یک بار بچرخان و جایزه ببر")),
    h("span", { class: "wcard-go" }, "بچرخان"));
}

function wheelSVG(slices, themed) {
  const n = slices.length, seg = 360 / n, R = 150, C = 160;
  const pt = (a, r) => { const t = (a * Math.PI) / 180; return [C + r * Math.sin(t), C - r * Math.cos(t)]; };
  const g = s("svg", { viewBox: "0 0 320 320", class: "wheel-svg", "aria-hidden": "true" });
  const rot = s("g", { class: "wheel-rot" });
  slices.forEach((x, i) => {
    const [x1, y1] = pt(i * seg, R), [x2, y2] = pt((i + 1) * seg, R);
    // On its own page the wheel wears the store's two colours (a third closes an odd count).
    const tone = n % 2 && i === n - 1 ? "c" : i % 2 ? "b" : "a";
    rot.append(themed ? s("path", { d: `M${C},${C} L${x1},${y1} A${R},${R} 0 ${seg > 180 ? 1 : 0} 1 ${x2},${y2} Z`, class: `wh-${tone}` })
      : s("path", { d: `M${C},${C} L${x1},${y1} A${R},${R} 0 ${seg > 180 ? 1 : 0} 1 ${x2},${y2} Z`, fill: WHEEL_C[i % WHEEL_C.length], "fill-opacity": i % 2 ? ".85" : "1", stroke: "#0b1033", "stroke-width": "2" }));
    const mid = i * seg + seg / 2, [tx, ty] = pt(mid, R * 0.62);
    const t = s("text", { x: tx, y: ty, transform: `rotate(${mid > 180 ? mid + 90 : mid - 90} ${tx} ${ty})`, "text-anchor": "middle", "dominant-baseline": "middle", class: themed ? `wheel-txt on-${tone}` : "wheel-txt" });
    t.textContent = `${PRIZE_E[x.kind] || ""} ${prizeShort(x)}`;
    rot.append(t);
  });
  rot.append(s("circle", { cx: C, cy: C, r: R, fill: "none", stroke: "rgb(255 255 255 / .35)", "stroke-width": "4", class: "wheel-rim" }));
  for (let i = 0; i < n * 2; i++) { const [bx, by] = pt(i * (seg / 2), R - 6); rot.append(s("circle", { cx: bx, cy: by, r: 3, fill: "#fff", "fill-opacity": i % 2 ? ".5" : ".95" })); }
  g.append(rot);
  return { svg: g, rot, seg };
}

function wheelSheet(page) {
  const w = wheel;
  if (!w || !w.on) return page ? [] : undefined;
  const { svg, rot, seg } = wheelSVG(w.slices, !!page);
  const result = h("div", { class: "wheel-result", "aria-live": "polite" });
  // In a sheet the middle of the wheel turns it; on its own page the store's
  // mark sits there and a wide button under the wheel turns it.
  const hub = page ? h("button", { class: "btn primary block big wheel-go" }, "بچرخون") : h("button", { class: "wheel-hub", "aria-label": "چرخاندن گردونه" }, "بچرخان");
  const stage = h("div", { class: "wheel-stage" }, h("i", { class: "wheel-pin", "aria-hidden": "true" }), svg, page ? h("span", { class: "wheel-core", "aria-hidden": "true" }, brandMark()) : hub);
  let busy = false, close = () => {};
  const go = async () => {
    if (busy) return;
    if (w.need_service) { toast("برای چرخاندن گردونه اول یک سرویس بخرید."); return; }
    busy = true; hub.disabled = true; tap();
    let r;
    try { r = await api("POST", "wheel/spin"); }
    catch (e) { busy = false; hub.disabled = false; haptic("error"); toast(e.message); return; }
    const jitter = (Math.random() - 0.5) * seg * 0.6;
    const to = 360 * 7 + (360 - (r.index * seg + seg / 2)) + jitter;
    rot.style.transition = "transform 5.2s cubic-bezier(.12,.72,.08,1)";
    rot.style.transform = `rotate(${to}deg)`;
    w.rot = to % 360; // the page is drawn again when the account reloads: the wheel stays where it stopped
    const ticks = [80, 160, 260, 380, 520, 700, 920, 1200, 1550, 1950, 2450, 3050, 3750, 4500];
    ticks.forEach((t) => setTimeout(() => { try { tg.HapticFeedback.selectionChanged(); } catch {} }, t));
    setTimeout(() => {
      wheel.today = r;
      const x = w.slices[r.index] || r;
      if (r.kind === "none") { haptic("warning"); result.replaceChildren(h("h3", {}, "این بار پوچ بود 😅"), h("p", { class: "muted" }, "فردا دوباره شانست را امتحان کن!")); }
      else {
        haptic("success"); celebrate(`🎉 ${prizeLong(x)}`);
        result.replaceChildren(...[h("div", { class: "wheel-win" }, h("span", {}, PRIZE_E[r.kind]), h("b", {}, prizeLong(x))),
          r.kind === "gb" || r.kind === "days" ? h("p", { class: "muted small" }, "به سرویس ", ltr(r.target || ""), " اضافه شد.") : null,
          r.kind === "wallet" ? h("p", { class: "muted small" }, "به کیف پولت اضافه شد؛ برای خرید و تمدید استفاده کن.") : null,
          r.kind === "discount" ? h("div", {}, h("p", { class: "muted small" }, "کد تخفیف تو (سه روز اعتبار، یک بار):"), h("button", { class: "code-chip", onclick: () => copy(r.code) }, ltr(r.code), icon(IC.copy))) : null,
          r.kind === "wallet" ? btn("دیدن کیف پول", "primary block", () => { close(); setTab("wallet"); }, "wallet")
            : r.kind === "discount" ? btn("استفاده در خرید", "primary block", () => { close(); setTab("shop"); }, "bolt") : null].filter(Boolean));
      }
      hub.textContent = page ? "گردونهٔ بعدی فردا" : "فردا";
      w.keep = [...result.childNodes]; // and what was won stays on the page
      load(false);
    }, 5400);
  };
  hub.addEventListener("click", go);
  const parts = [h("div", { class: "wheel-head" }, h("h2", {}, "🎡 گردونهٔ شانس"), h("p", { class: "muted small" }, "روزی یک بار؛ جایزه همان لحظه به حسابت اضافه می‌شود.")),
    stage, result,
    h("div", { class: "chips wheel-legend" }, w.slices.map((x, i) => h("span", { class: "chip" }, h("i", { class: "swatch", style: `background:${WHEEL_C[i % WHEEL_C.length]}` }), prizeShort(x))))];
  if (page) { // the wheel's own page (the bar's «گردونه»): today's turn already taken shows as done
    if (w.today) { hub.textContent = "گردونهٔ بعدی فردا"; hub.disabled = true; }
    if (w.rot) rot.style.transform = `rotate(${w.rot}deg)`;
    if (w.keep) result.replaceChildren(...w.keep);
    return [h("section", { class: "wheel-page" }, h("div", { class: "wheel-head" }, h("h2", {}, "گردونهٔ شانس"), h("p", { class: "muted small" }, "روزی یک بار؛ جایزه همان لحظه به حسابت اضافه می‌شود.")),
      stage, result, hub, w.today && !w.keep ? wheelCard() : null,
      h("div", { class: "card wheel-prizes" }, h("b", {}, "جایزه‌ها"), h("div", { class: "chips wheel-legend" }, w.slices.map((x, i) => h("span", { class: "chip" }, PRIZE_E[x.kind] || "", " ", prizeShort(x))))))];
  }
  close = sheet(...parts, btn("بستن", "ghost block", () => close()));
}
function wheelPage() { return wheel && wheel.on ? wheelSheet(true) : [h("div", { class: "card empty" }, h("h2", {}, "گردونه خاموش است"), h("p", { class: "muted" }, "این فروشگاه فعلاً گردونهٔ شانس ندارد."))]; }

// skyCard: the "night sky" summary over the services — what is left in all
// of them, the nearest end, and the two things people come for.
// homeHero is the top of the home page: the volume left in a ring with the
// state of the service, the two things people come for (connect, copy the
// link), the week's use next to when it ends, and four shortcuts.
function homeHero() {
  const now = Date.now() / 1000;
  const live = state.services.filter((sv) => sv.status === "active");
  const list = live.length ? live : state.services;
  const unl = list.some((sv) => sv.total < 0);
  const total = list.reduce((a, sv) => a + (sv.total > 0 ? sv.total : 0), 0);
  const left = list.reduce((a, sv) => a + (sv.total > 0 ? Math.max(0, sv.total - sv.used) : 0), 0);
  const share = unl ? 1 : left / Math.max(1, total);
  const pct = Math.round(share * 100);
  const ending = list.filter((sv) => sv.until > now).sort((x, y) => x.until - y.until)[0];
  const soon = ending ? Math.ceil((ending.until - now) / 86400) : null;
  const tone = !live.length || pct < 10 ? "bad" : pct < 25 || (soon !== null && soon <= 3) ? "warn" : "";
  const [big, unit] = unl ? ["∞", "نامحدود"] : (() => { const t = size(left).split(" "); return [t[0], t.slice(1).join(" ")]; })();
  const first = live[0] || state.services[0];
  const online = live.some((sv) => sv.online);
  const kv = (b, t) => h("div", {}, h("b", {}, b), h("span", {}, t));
  const rg = ring(share, big, unl ? "حجم نامحدود" : `${unit} مانده`, tone);
  if (livingTheme() && !unl && render.last !== tab) countUp(rg.querySelector(".num b"), left, (v) => size(v).split(" ")[0]);
  const hero = h("div", { class: `hero2 ${tone}` },
    h("i", { class: "hero2-glow", "aria-hidden": "true" }),
    rg,
    h("div", { class: "hero2-info" },
      h("span", { class: `hero2-st ${live.length ? (online ? "on" : "") : "off"}` }, h("i", {}), !live.length ? "غیرفعال" : online ? "آنلاین" : "فعال"),
      list.length > 1 ? h("h3", {}, `${num(live.length || list.length)} سرویس${live.length ? " فعال" : ""}`) : h("h3", { class: "ltr" }, first.email),
      h("div", { class: "hero2-kv" },
        soon !== null ? kv(`${num(soon)} روز`, "تا پایان") : first.until === 0 && first.days_on_use ? kv(`${num(first.days_on_use)} روز`, "از اولین اتصال") : kv("∞", "بدون انقضا"),
        unl ? null : kv(`${num(pct)}٪`, `از ${size(total)}`))));
  const out = [hero, h("div", { class: "hero2-cta" },
    btn("اتصال و QR", "primary", () => connect(first), "qr"),
    btn("کپی لینک", "", () => copy(first.sub_url), "copy"))];

  // The week's use, and whether the volume lasts until the end.
  const week = [0, 0, 0, 0, 0, 0, 0];
  let hasDays = false;
  for (const sv of list) if (sv.days && sv.days.length) { hasDays = true; sv.days.slice(-7).forEach((d, i) => { week[i] += d; }); }
  const used7 = week.reduce((a, b) => a + b, 0), top = Math.max(1, ...week);
  const tiles = [];
  if (hasDays) tiles.push(h("div", { class: "card tile2" },
    h("small", {}, icon(IC.chart), "مصرف ۷ روز"), h("b", {}, size(used7)),
    h("div", { class: "tile2-bars", "aria-hidden": "true" }, week.map((d, i) => h("i", { class: i >= 5 ? "on" : "", style: `--h:${Math.max(6, Math.round((d / top) * 100))}%` })))));
  let note = "";
  if (!unl && used7 > 0 && live.length) {
    const lasts = Math.floor(left / (used7 / 7));
    if (soon !== null) note = lasts >= soon ? "با این مصرف، حجم تا آخر می‌رسد ✓" : `با این مصرف، حجم حدود ${num(Math.max(1, lasts))} روز دیگر تمام می‌شود`;
    else note = `با این مصرف، حجم حدود ${num(Math.max(1, lasts))} روز دیگر تمام می‌شود`;
  }
  const short = !unl && used7 > 0 && live.length && soon !== null && Math.floor(left / (used7 / 7)) < soon;
  tiles.push(h("div", { class: `card tile2 ${short ? "warn" : ""}` },
    h("small", {}, icon(IC.cal), "پایان سرویس"),
    h("b", {}, ending ? date(ending.until) : first.until === 0 && first.days_on_use ? "با اولین اتصال" : first.until > 0 ? "تمام شده" : "بدون انقضا"),
    note ? h("em", {}, note) : null));
  out.push(h("div", { class: `bento2 ${tiles.length === 1 ? "one" : ""}` }, tiles));

  const open = (url) => { try { tg.openLink(url); } catch { location.href = url; } };
  const qa = (label, ic, fn) => h("button", { class: "qa2-b", onclick: () => { tap(); fn(); } }, icon(IC[ic]), h("span", {}, label));
  out.push(h("div", { class: "qa2" },
    state.products.length ? qa("تمدید", "renew", () => renew(first)) : null,
    state.products.length ? qa("خرید حجم", "bolt", () => setTab("shop")) : null,
    qa("آموزش", "book", () => helpSheet(first)),
    qa("پشتیبانی", "chat", () => (state.support ? open(state.support) : openBot()))));
  if (livingTheme()) out.splice(2, 0, liveCard()); // right under the buttons
  else { const strip = serversStrip(); if (strip) out.push(strip); }
  return out;
}

// serversStrip: the servers and whether each is up, read once (GET status);
// a touch opens the live page.
const HS = { data: null, asked: false };
function serversStrip() {
  if (!HS.asked) {
    HS.asked = true;
    api("GET", "status").then((d) => { HS.data = d; if (tab === "services") render(); }).catch(() => {});
  }
  const list = (HS.data && HS.data.servers) || [];
  if (!list.length) return null;
  return h("div", { class: "srv2", role: "button", tabindex: "0", onclick: () => { tap(); setTab("status"); } },
    h("div", { class: "srv2-head" }, h("b", {}, "سرورها"), h("span", {}, list.every((x) => x.up) ? `همهٔ ${num(list.length)} سرور پایدار ‹` : "وضعیت زنده ‹")),
    h("div", { class: "srv2-row" }, list.map((x) => h("span", { class: `srv2-c ${x.up ? "" : "upg"}` }, h("i", {}), `${x.flag} ${x.name}`))));
}

// hubCards: my panels that run in their own bots; here only their volume,
// buying more and the way to that bot.
function hubCards() {
  const hp = (role && role.hub) || [];
  if (!hp.length) return [];
  return [h("div", { class: "section-title" }, hp.length > 1 ? "پنل‌های نمایندگی من" : "پنل نمایندگی من"),
    ...hp.map((p) => h("div", { class: "card hubc" },
      h("div", { class: "hubc-top" }, h("div", { class: "hubc-name" }, h("b", {}, p.name), h("small", { class: "ltr muted" }, p.id)),
        h("div", { class: "hubc-vol" }, h("small", { class: "muted" }, "حجم باقی‌مانده"), h("b", {}, size(p.credit * 1)), p.units ? h("small", { class: "muted" }, `${num(p.units)} واحد نامحدود`) : null)),
      h("p", { class: "muted small" }, "همهٔ کارهای پنل (کانفیگ‌ها، پلن‌ها، سفارش‌ها و تنظیمات) داخل ربات خودتان است."),
      h("div", { class: "row" },
        p.bot ? btn("ربات من", "primary", () => { const u = `https://t.me/${p.bot}`; try { tg.openTelegramLink(u); } catch { location.href = u; } }, "chat") : null,
        p.topup ? btn("خرید حجم", "", () => hubTopup(p), "bolt") : null)))];
}
async function hubTopup(p) {
  if (!panelSale) await loadPanels();
  const list = (panelSale && panelSale.packages) || [];
  if (!list.length) { toast("فروش حجم فعلاً فعال نیست."); return; }
  const close = sheet(h("h2", {}, "خرید حجم برای ", h("span", { class: "ltr" }, p.id)),
    h("p", { class: "muted small" }, "یک بسته انتخاب کنید؛ بعد از پرداخت و تأیید، حجم به اعتبار پنل اضافه می‌شود."),
    h("div", { class: "hubpks" }, list.map((k) => h("button", { class: "hubpk", onclick: async () => {
      try {
        const r = await api("POST", "panel", { package: k.id, rep: p.id });
        close(); haptic("success");
        const done = sheet(h("h2", {}, `سفارش #${num(r.id)} ثبت شد`), h("p", { class: "muted small" }, `${num(r.gb)} گیگ برای پنل `, ltr(p.id)),
          ...payParts(r, "panel", () => done()));
      } catch (e) { haptic("error"); toast(e.message); }
    } }, h("span", { class: "hubpk-gb" }, k.gb >= 1024 && k.gb % 1024 === 0 ? `${num(k.gb / 1024)} ترابایت` : `${num(k.gb)} گیگ`),
      h("span", { class: "hubpk-price" }, k.base > k.price ? h("s", {}, toman(k.base)) : null, h("b", {}, `${toman(k.price)} تومان`))))));
}

function services() {
  const out = [...hubCards()];
  const has = state.services.length > 0;
  if (!has && livingTheme()) out.push(...controlRoomEmpty());
  else if (!has) {
    const input = h("input", { placeholder: "https://…/sub/…", "aria-label": "لینک اشتراک", dir: "ltr" });
    out.push(h("div", { class: "card empty hero-empty" },
      h("div", { class: "glow-mark", "aria-hidden": "true" }, icon(IC.shield)),
      h("h2", {}, "هنوز سرویسی ندارید"),
      h("p", {}, "یک پلن بخرید یا اگر سرویس دارید، لینک اشتراکش را اینجا بگذارید."),
      btn("دیدن پلن‌ها", "primary block", () => setTab("shop"), "bolt"),
      h("div", { class: "field" }, input, btn("اتصال", "", () => link(input.value), "link"))));
  }
  // The sections in the store's order (applook.go); by default: the volume
  // and its three actions, the services, the wheel, the history, the trial.
  // A payment still waiting comes first, under the volume card.
  const L = curLook();
  const order = (L.home && L.home.length ? L.home : HOME_DEFAULT).filter((x) => x.on).map((x) => x.id);
  const cr = crOn(); // the hub's own home: the control room over the usual sections
  const part = {
    sky: () => (has ? (cr ? controlRoom() : homeHero()) : []),
    services: () => [], // «سرویس‌ها» on the bar
    wheel: () => [], // «گردونه» on the bar
    history: () => ordersPart(false),
    trial: () => extras(),
    links: () => [linksCard()],
    panel: () => [panelTeaser()],
    guide: () => [], // in «تنظیمات»
  };
  let waiting = false;
  for (const id of order) {
    if (!waiting && !(id === "sky" && has)) { out.push(...ordersPart(true)); waiting = true; }
    out.push(...(part[id] ? part[id]() : []).filter(Boolean));
    if (!waiting) { out.push(...ordersPart(true)); waiting = true; }
  }
  if (!waiting) out.push(...ordersPart(true));
  return out;
}

// connect is everything needed to get online on one sheet: the QR and the
// link, the apps for this device with a one-tap import, the countries, and
// the way to the step-by-step help.
function connect(sv) {
  let dev = guessDevice();
  const open = (url) => { try { tg.openLink(url); } catch { location.href = url; } };
  const box = h("div", { class: "conn2" });
  const draw = () => {
    const g = GUIDE[dev];
    box.replaceChildren(
      h("div", { class: "chips pick" }, Object.entries(GUIDE).map(([k, v]) => h("button", { class: `chip ${k === dev ? "on" : ""}`, onclick: () => { tap(); dev = k; draw(); } }, v.name))),
      ...g.apps.map((a, i) => h("div", { class: "app2" },
        h("span", { class: "app2-l", "aria-hidden": "true" }, a.name.slice(0, 1)),
        h("div", { class: "app2-t" }, h("b", { class: "ltr" }, a.name), h("small", {}, i === 0 ? `پیشنهاد ما برای ${g.name}` : a.link ? "افزودن خودکار" : "با کپی لینک")),
        btn("نصب", "ghost small", () => open(a.store)),
        a.link ? btn("افزودن", i === 0 ? "primary small" : "small", () => open(a.link(sv.sub_url)), "link") : btn("کپی", "small", () => copy(sv.sub_url), "copy"))));
  };
  draw();
  const close = sheet(
    h("h2", {}, "اتصال"), h("p", { class: "muted small ltr" }, sv.email),
    h("div", { class: "qr-wrap" }, h("img", { class: "qr", src: new URL(sv.sub_url).pathname + "?qr=1", alt: "QR", width: "200", height: "200" })),
    h("div", { class: "link2" }, h("code", {}, sv.sub_url), btn("کپی", "primary small", () => copy(sv.sub_url), "copy")),
    box,
    btn("انتخاب کشورها", "block", () => serversSheet(sv), "globe"),
    btn("آموزش قدم‌به‌قدم / وصل نمی‌شوم", "ghost block", () => helpSheet(sv), "chat"),
    btn("بستن", "ghost block", () => close()));
}

function chips(p) {
  return h("div", { class: "chips" },
    h("span", { class: "chip" }, p.plan === "unlimited" ? "♾ نامحدود" : `📶 ${size(p.gb * 2 ** 30)}`),
    h("span", { class: "chip" }, `⏳ ${num(p.days)} روز`),
    p.max_ips ? h("span", { class: "chip" }, `📱 ${num(p.max_ips)} دستگاه`) : null,
    p.first_use ? h("span", { class: "chip" }, "شروع از اولین اتصال") : null);
}

// payButtons are a plan's ways to pay (step 3 of the checkout).
function payButtons(p, renewEmail) {
  const stars = p.price_stars > 0 && state.stars;
  const buttons = [];
  if (p.price > 0 && state.toman >= p.price) buttons.push(btn(`پرداخت از کیف پول (${toman(state.toman)} تومان)`, "primary block", () => payToman(p, renewEmail), "wallet"));
  if (p.price > 0 && state.card) buttons.push(btn(renewEmail ? "تمدید با کارت به کارت" : "خرید با کارت به کارت", buttons.length ? "block" : "primary block", () => buy(p, renewEmail, true), "card"));
  if (stars) buttons.push(btn(`${renewEmail ? "تمدید" : "خرید"} با ${num(p.price_stars)} استارز`, buttons.length ? "ghost block" : "primary block", () => payStars(p, renewEmail)));
  if (p.price_stars > 0 && state.wallet >= p.price_stars) buttons.push(btn(`از کیف پول استارز (${num(state.wallet)}⭐)`, "ghost block", () => payWallet(p, renewEmail)));
  if (!buttons.length) buttons.push(btn(renewEmail ? "تمدید" : "ثبت سفارش", "primary block", () => buy(p, renewEmail, true)));
  return buttons;
}

function productCard(p, renewEmail, featured) {
  const stars = p.price_stars > 0 && state.stars;
  const price = p.price ? [h("b", {}, toman(p.price)), h("small", {}, "تومان")] : stars ? [h("b", {}, `${num(p.price_stars)} ⭐`), h("small", {}, "استارز")] : [h("b", {}, "رایگان")];
  return h("div", { class: `card product ${featured ? "featured" : ""}` },
    featured ? h("span", { class: "ribbon" }, "پیشنهاد ویژه") : null,
    p.category ? h("div", { class: "cat" }, p.category) : null,
    h("h3", {}, p.name), chips(p),
    h("div", { class: "price" }, ...price),
    btn(renewEmail ? "تمدید با این پلن" : "خرید", "primary block", () => checkout(p, renewEmail), "bolt"));
}

// planRow: a plan in the shop's list: its volume, what it is, the price of
// each gigabyte and the price. A tap chooses it; the bar at the bottom buys.
const SHOP = { sel: "", days: 0, kind: "cfg", sell: "" }; // kind: cfg (plans) or panel (the reseller offer)
function daysLabel(d) { return d % 30 === 0 && d <= 360 ? `${num(d / 30)} ماهه` : `${num(d)} روزه`; }
function planRow(p, featured, pick) {
  const stars = p.price_stars > 0 && state.stars;
  const unl = p.plan === "unlimited";
  const vol = unl ? ["∞", "نامحدود"] : (() => { const t = size(p.gb * 2 ** 30).split(" "); return [t[0], t.slice(1).join(" ")]; })();
  const meta = [daysLabel(p.days), p.max_ips ? `${num(p.max_ips)} دستگاه` : ""].filter(Boolean).join(" · ");
  const per = !unl && p.price > 0 && p.gb >= 1 ? `هر گیگ ${toman(Math.round(p.price / p.gb))} تومان` : "";
  const plain = p.name && !/^[\d۰-۹\s.,٫]+(گیگ|GB|G)?$/i.test(p.name.trim());
  // In the shop a tap chooses the plan; with pick (the renew sheet) it buys.
  const on = !pick && SHOP.sel === p.id;
  return h("button", { class: `prow ${featured ? "featured" : ""} ${on ? "sel" : ""}`, "aria-pressed": String(on), onclick: () => { tap(); if (pick) pick(p); else { SHOP.sel = p.id; render(); } } },
    featured ? h("span", { class: "ribbon" }, "🔥 پرفروش‌ترین") : null,
    h("span", { class: "prow-v" }, h("b", {}, vol[0]), h("small", {}, vol[1])),
    h("span", { class: "prow-t" }, h("b", {}, plain ? p.name : unl ? "حجم نامحدود" : `${vol[0]} ${vol[1]}`), h("small", {}, meta), per ? h("small", { class: "prow-per" }, per) : null),
    h("span", { class: "prow-p" }, p.price ? [h("b", {}, toman(p.price)), h("small", {}, "تومان")] : stars ? [h("b", {}, `${num(p.price_stars)} ⭐`), h("small", {}, "استارز")] : [h("b", {}, "رایگان")]));
}

// checkout is the three-step purchase: the plan, a discount code, the payment.
function checkout(p, renewEmail) {
  closeRenew();
  let step = 1, cur = p, code = "";
  const body = h("div", {});
  const dots = () => h("div", { class: "stepper" }, ["پلن", "تخفیف", "پرداخت"].map((t, i) => h("span", { class: i + 1 < step ? "done" : i + 1 === step ? "on" : "" }, h("i", {}, num(i + 1)), t)));
  const priceRow = () => h("div", { class: "kv" }, h("span", {}, "مبلغ"), h("b", {}, cur.price ? `${toman(cur.price)} تومان` : cur.price_stars ? `${num(cur.price_stars)} ⭐` : "رایگان",
    cur.price !== p.price ? h("s", { class: "muted small" }, ` ${toman(p.price)}`) : null));
  const draw = () => {
    const parts = [dots(), h("div", { class: "summary" }, h("div", {}, h("b", {}, p.name)), chips(p), renewEmail ? h("div", { class: "muted small" }, "برای: ", ltr(renewEmail)) : null), priceRow()];
    if (step === 1) parts.push(btn("ادامه", "primary block big", () => { step = p.price > 0 ? 2 : 3; draw(); }, "bolt"));
    if (step === 2) {
      const inp = h("input", { dir: "ltr", placeholder: "کد تخفیف (اختیاری)", value: code, autocapitalize: "characters" });
      parts.push(h("div", { class: "field" }, inp, btn("اعمال", "", async () => {
        try {
          const r = await api("POST", "coupon", { code: inp.value.trim(), product: p.id });
          code = r.code; cur = { ...p, price: r.price, price_stars: r.price_stars }; haptic("success"); toast("کد اعمال شد"); draw();
        } catch (e) { haptic("error"); toast(e.message); }
      })), btn(code ? "ادامه با تخفیف" : "ادامه بدون کد", "primary block big", () => { step = 3; draw(); }, "bolt"), btn("قبلی", "ghost block", () => { step = 1; draw(); }));
    }
    if (step === 3) parts.push(h("div", { class: "section-title" }, "روش پرداخت"), ...payButtons(cur, renewEmail), btn("قبلی", "ghost block", () => { step = p.price > 0 ? 2 : 1; draw(); }));
    body.replaceChildren(...parts);
  };
  draw();
  const close = sheet(h("h2", {}, renewEmail ? "تمدید سرویس" : "خرید سرویس"), body);
  renew.close = close; // a payment closes the checkout like the renew sheet
}

async function payStars(p, renewEmail) {
  closeRenew();
  try {
    const r = await api("POST", "pay", { product: p.id, renew: renewEmail, method: "stars" });
    const done = async (status) => {
      if (status === "paid") { haptic("success"); celebrate("پرداخت شد — سرویس فعال است"); await load(false); setTab("services"); }
      else if (status === "failed") { haptic("error"); toast("پرداخت انجام نشد"); }
    };
    if (tg && tg.openInvoice) tg.openInvoice(r.invoice, done); else location.href = r.invoice;
  } catch (e) { haptic("error"); toast(e.message); }
}

async function payWallet(p, renewEmail) {
  closeRenew();
  try {
    const r = await api("POST", "pay", { product: p.id, renew: renewEmail, method: "wallet" });
    haptic("success"); celebrate(`پرداخت شد — موجودی ${num(r.wallet)}⭐`);
    await load(false); setTab("services");
  } catch (e) { haptic("error"); toast(e.message); }
}

async function payToman(p, renewEmail) {
  closeRenew();
  const go = btn(`پرداخت ${toman(p.price)} تومان`, "primary", async () => {
    go.disabled = true;
    try {
      const r = await api("POST", "pay", { product: p.id, renew: renewEmail, method: "toman" });
      close(); haptic("success"); celebrate(`پرداخت شد — موجودی ${toman(r.toman)} تومان`);
      await load(false); setTab("services");
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
  }, "wallet");
  const close = sheet(h("h2", {}, renewEmail ? "تمدید از کیف پول" : "خرید از کیف پول"),
    h("div", { class: "summary" }, h("div", {}, p.name), chips(p), renewEmail ? h("div", { class: "muted small" }, "برای: ", ltr(renewEmail)) : null),
    h("div", { class: "kv" }, h("span", {}, "موجودی فعلی"), h("b", {}, `${toman(state.toman)} تومان`)),
    h("div", { class: "kv" }, h("span", {}, "بعد از پرداخت"), h("b", {}, `${toman(state.toman - p.price)} تومان`)),
    h("div", { class: "row" }, go, btn("انصراف", "", () => close())));
}

function cardBox(amount, card) {
  const c = card || state.card;
  const digits = (c.number || "").replace(/\D/g, "");
  const pretty = digits.replace(/(\d{4})(?=\d)/g, "$1 ");
  return h("div", { class: "bank-card" },
    h("div", { class: "bc-top" }, h("span", {}, c.bank || "کارت به کارت"), icon(IC.card)),
    h("div", { class: "bc-num ltr" }, pretty),
    h("div", { class: "bc-bottom" }, h("span", {}, c.holder || ""), amount ? h("b", {}, `${toman(amount)} تومان`) : null),
    h("div", { class: "row" }, btn("کپی شماره کارت", "", () => copy(digits), "copy"), amount ? btn("کپی مبلغ", "ghost", () => copy(String(amount))) : null));
}

// dpPay is a DarkPay payment (the owner's phone reads the bank's SMS): the
// exact amount to transfer, the card and the time left. It watches for the
// deposit and calls paid() once it arrived; no receipt is needed.
function dpPay(d, paid) {
  const left = h("b", { class: "ltr" }, "");
  const status = h("div", { class: "dp-status" }, h("span", { class: "dp-dot" }), "منتظر واریز شما…");
  const box = h("div", { class: "dp" },
    h("div", { class: "dp-head" }, "⚡️ پرداخت خودکار"),
    h("div", { class: "dp-amount" }, h("b", {}, toman(d.amount)), " تومان"),
    h("div", { class: "muted small" }, "به ریال: ", ltr(String(d.rial))),
    d.price > d.amount ? h("div", { class: "dp-gift small" }, `🎁 ${toman(d.price - d.amount)} تومان کمتر از قیمت: هدیهٔ پرداخت خودکار`) : null,
    cardBox(0, { number: d.card, holder: d.holder, bank: d.bank }),
    h("div", { class: "row" }, btn("کپی مبلغ (ریال)", "primary", () => copy(String(d.rial)), "copy"), btn("کپی مبلغ (تومان)", "ghost", () => copy(String(d.amount)))),
    h("ol", { class: "steps" }, h("li", {}, "دقیقاً همین مبلغ را به کارت بالا کارت‌به‌کارت کنید؛ گرد نکنید."),
      h("li", {}, "چند ثانیه بعد از واریز، خودکار تأیید می‌شود؛ رسید لازم نیست.")),
    h("div", { class: "muted small" }, "⏳ زمان باقی‌مانده: ", left),
    status);
  const end = Date.now() / 1000 + (d.left || 0);
  const tick = () => {
    const s = Math.max(0, Math.round(end - Date.now() / 1000));
    left.textContent = s ? `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}` : "تمام شد";
  };
  tick();
  const iv = setInterval(() => { if (!box.isConnected) { clearInterval(iv); return; } tick(); }, 1000);
  let done = false;
  const poll = async () => {
    if (done || !box.isConnected) return;
    try {
      const r = await api("GET", "darkpay/" + d.id);
      if (["paid", "applying", "done"].includes(r.state)) {
        done = true; clearInterval(iv);
        box.classList.add("ok");
        status.replaceChildren("✅ پرداخت رسید و تأیید شد");
        haptic("success"); celebrate("پرداخت تأیید شد ✅");
        if (paid) setTimeout(paid, 1800);
        return;
      }
      if (r.state === "failed") {
        done = true;
        status.replaceChildren("✅ پرداخت رسید؛ تحویل با کمی تأخیر انجام می‌شود و نتیجه در ربات می‌آید.");
        return;
      }
      if (r.state === "expired") status.replaceChildren("⌛ مهلت تمام شد. اگر همین مبلغ را واریز کرده‌اید، تا ۲۴ ساعت خودکار تأیید می‌شود.");
    } catch {}
    setTimeout(poll, 4000);
  };
  setTimeout(poll, 3000);
  return box;
}

// payParts is how to pay a payment in a sheet: DarkPay when the reply has
// it, else the card, the steps and the receipt button.
function payParts(r, kind, done) {
  if (r.darkpay) return [dpPay(r.darkpay, done), h("div", { class: "muted small" }, "مبلغ دیگری زدید؟ عکس رسید را بفرستید تا دستی بررسی شود:"), receiptButton(kind, r.id, done, "ghost block")];
  return [r.card && r.card.number ? cardBox(r.price, r.card) : h("div", { class: "pay" }, "پشتیبانی برای پرداخت با شما تماس می‌گیرد."),
    receiptSteps(), receiptButton(kind, r.id, done), btn("یا در ربات بفرستید", "ghost block", openBot, "chat")];
}

function receiptSteps() {
  return h("ol", { class: "steps" },
    h("li", {}, "مبلغ را به کارت بالا واریز کنید."),
    h("li", {}, "از رسید پرداخت عکس بگیرید (یا اسکرین‌شات)."),
    h("li", {}, "با دکمهٔ پایین عکس را همین‌جا بفرستید؛ بعد از تأیید، خودکار انجام می‌شود."));
}

// pickImage asks for a photo and returns it as a JPEG data URL, at most
// 1600 px on its long side (receipts stay readable and small).
function pickImage(maxSide) {
  const side = maxSide || 1600;
  return new Promise((res, rej) => {
    const inp = h("input", { type: "file", accept: "image/*", style: "position:fixed;inset-inline-start:-999px" });
    document.body.append(inp);
    inp.addEventListener("change", () => {
      const f = inp.files && inp.files[0];
      inp.remove();
      if (!f) { rej(new Error("عکسی انتخاب نشد")); return; }
      const fr = new FileReader();
      fr.onerror = () => rej(new Error("خواندن عکس ممکن نشد"));
      fr.onload = () => {
        const img = new Image();
        img.onerror = () => res(fr.result);
        img.onload = () => {
          try {
            const k = Math.min(1, side / Math.max(img.width, img.height));
            const c = document.createElement("canvas");
            c.width = Math.max(1, Math.round(img.width * k)); c.height = Math.max(1, Math.round(img.height * k));
            c.getContext("2d").drawImage(img, 0, 0, c.width, c.height);
            res(c.toDataURL("image/jpeg", 0.85));
          } catch { res(fr.result); }
        };
        img.src = fr.result;
      };
      fr.readAsDataURL(f);
    });
    inp.click();
  });
}

// receiptButton uploads the receipt photo of a payment from the app (kind:
// order | topup | panel); the bot takes it as if it were sent in the chat.
function receiptButton(kind, id, done, cls) {
  const label = "فرستادن عکس رسید";
  const b = btn(label, cls || "primary block big", async () => {
    let data;
    try { data = await pickImage(); } catch { return; }
    b.disabled = true; b.querySelector("span").textContent = "در حال فرستادن…";
    try {
      await api("POST", "receipt", { kind, id, image: data });
      haptic("success"); celebrate("رسید فرستاده شد ✅ بعد از بررسی خبرتان می‌کنیم");
      if (done) done();
    } catch (e) { haptic("error"); toast(e.message); b.disabled = false; b.querySelector("span").textContent = label; }
  }, "card");
  return b;
}

// showPay shows how to pay an order: its own card (several cards: each
// order keeps one), or the phone check first, or that no card is free today.
function showPay(p, renewEmail, r) {
  const paid = state.card && p.price;
  const title = h("h2", {}, `سفارش #${num(r.id)} ${r.existing ? "از قبل ثبت شده" : "ثبت شد"}`);
  if (paid && r.phone_needed) {
    const close = sheet(title,
      h("div", { class: "pay" }, "برای امنیت پرداخت، یک بار شمارهٔ موبایل این حساب تلگرام را تأیید کنید تا شمارهٔ کارت نمایش داده شود."),
      btn("تأیید شمارهٔ من", "primary block", () => {
        try {
          tg.requestContact(async (ok) => {
            if (!ok) return;
            close();
            await new Promise((res) => setTimeout(res, 1500)); // the bot keeps the number first
            try { showPay(p, renewEmail, await api("POST", "order", { product: p.id, renew: renewEmail })); } catch (e) { toast(e.message); }
          });
        } catch { openBot(); }
      }, "chat"));
    return;
  }
  if (paid && r.no_card) {
    sheet(title, h("div", { class: "pay" }, "امروز امکان پرداخت کارت‌به‌کارت نیست؛ کمی بعد دوباره امتحان کنید یا به پشتیبانی پیام دهید."), btn("رفتن به ربات", "primary block", openBot, "chat"));
    return;
  }
  if (paid && r.darkpay) {
    const close = sheet(title, ...payParts(r, "order", () => { close(); load(false); }));
    return;
  }
  const close = sheet(title,
    paid ? cardBox(p.price, r.card) : h("div", { class: "pay" }, state.pay_text || "پشتیبانی برای پرداخت با شما تماس می‌گیرد."),
    paid ? receiptSteps() : null,
    paid ? receiptButton("order", r.id, () => { close(); load(false); }) : null,
    btn("یا در ربات بفرستید", paid ? "ghost block" : "primary block", openBot, "chat"));
}

async function buy(p, renewEmail, direct) {
  closeRenew();
  if (direct) { // the checkout already showed the plan and the price
    try {
      const r = await api("POST", "order", { product: p.id, renew: renewEmail });
      haptic("success"); await load(false); setTab("services"); showPay(p, renewEmail, r);
    } catch (e) { haptic("error"); toast(e.message); }
    return;
  }
  const go = btn("ثبت سفارش", "primary", async () => {
    go.disabled = true;
    try {
      const r = await api("POST", "order", { product: p.id, renew: renewEmail });
      haptic("success"); close(); await load(false); setTab("services");
      showPay(p, renewEmail, r);
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
  }, "card");
  const close = sheet(
    h("h2", {}, renewEmail ? "تمدید سرویس" : "خرید ", p.name),
    h("div", { class: "summary" }, chips(p), renewEmail ? h("div", { class: "muted small" }, "برای: ", ltr(renewEmail)) : null),
    h("div", { class: "kv" }, h("span", {}, "مبلغ"), h("b", {}, p.price ? `${toman(p.price)} تومان` : "رایگان")),
    h("div", { class: "row" }, go, btn("انصراف", "", () => close())));
}

function extras() {
  const out = [];
  if (state.trial) out.push(h("div", { class: "card promo" },
    h("div", { class: "promo-ic" }, icon(IC.gift)),
    h("div", {}, h("h3", {}, "تست رایگان"), h("p", { class: "muted" }, `${state.trial.mb ? size(state.trial.mb * 2 ** 20) : state.trial.gb ? size(state.trial.gb * 2 ** 30) : "حجم نامحدود"} برای ${num(state.trial.hours)} ساعت — یک بار برای هر حساب.`)),
    btn("فعال کردن", "primary", async (e) => {
      e.currentTarget.disabled = true;
      try { await api("POST", "trial"); haptic("success"); celebrate("تست رایگان فعال شد"); await load(false); }
      catch (x) { toast(x.status === 409 ? "تست رایگان قبلاً استفاده شده" : x.message); }
    })));
  return out;
}

// The customer's own volume and days (GET custom); loaded once.
let customPlan;
function customCard(renewEmail) {
  if (customPlan === undefined) {
    customPlan = null;
    api("GET", "custom").then((r) => { customPlan = r; render(); }).catch(() => { customPlan = { enabled: false }; });
    return null;
  }
  const c = customPlan;
  if (!c || !c.enabled) return null;
  const step = (lo, hi) => (hi - lo >= 100 ? 5 : 1);
  const gb = h("input", { type: "range", min: c.min_gb, max: c.max_gb, step: step(c.min_gb, c.max_gb), value: Math.min(c.max_gb, Math.max(c.min_gb, 30)) });
  const days = h("input", { type: "range", min: c.min_days, max: c.max_days, step: 1, value: Math.min(c.max_days, Math.max(c.min_days, 30)) });
  const gbL = h("b", {}), dL = h("b", {}), price = h("div", { class: "price" });
  const draw = () => {
    const g = +gb.value, d = +days.value;
    gbL.textContent = `${num(g)} گیگ`; dL.textContent = `${num(d)} روز`;
    price.replaceChildren(h("b", {}, toman(g * c.price_gb + Math.ceil(d / 10) * c.price_10d)), h("small", {}, "تومان"));
  };
  gb.addEventListener("input", draw); days.addEventListener("input", draw); draw();
  return h("div", { class: "card product custom-plan" },
    h("h3", {}, "🧩 حجم و زمان دلخواه"),
    h("div", { class: "slide" }, h("div", { class: "row between" }, h("span", {}, "حجم"), gbL), gb),
    h("div", { class: "slide" }, h("div", { class: "row between" }, h("span", {}, "مدت"), dL), days),
    c.ips ? h("div", { class: "muted small" }, `تا ${num(c.ips)} کاربر هم‌زمان`) : null,
    price,
    btn(renewEmail ? "تمدید با این حجم و زمان" : "ادامهٔ خرید", "primary block", async () => {
      try {
        const p = await api("POST", "custom", { gb: +gb.value, days: +days.value, renew: renewEmail || "", quote: true });
        closeRenew();
        checkout(p, renewEmail || "");
      } catch (e) { toast(e.message); }
    }, "bolt"));
}

// ---------- reseller panels: the raised middle tab ----------
// GET panels: the packages on sale in this bot, at this bot's prices, and the
// seller's banner (promo). Loaded once at start; the tab shows only if on.
let panelSale;
async function loadPanels() {
  try { panelSale = await api("GET", "panels"); } catch { panelSale = { on: false }; }
  layoutTabs();
  if (tab === "shop" || tab === "panel") render();
}
const PROMO_C = { violet: ["#8b5cf6", "#ec4899"], gold: ["#f59e0b", "#ef4444"], green: ["#10b981", "#0ea5e9"], rose: ["#f43f5e", "#a855f7"], blue: ["#3b82f6", "#06b6d4"] };
function left(until) {
  const s = Math.max(0, until - Math.floor(Date.now() / 1000));
  const d = Math.floor(s / 86400), hh = Math.floor((s % 86400) / 3600), mm = Math.floor((s % 3600) / 60), ss = s % 60;
  return d ? `${num(d)} روز و ${num(hh)} ساعت` : `${num(hh)}:${String(mm).padStart(2, "0")}:${String(ss).padStart(2, "0")}`.replace(/\d/g, (c) => "۰۱۲۳۴۵۶۷۸۹"[c]);
}
// promoBanner: the seller's banner (picture, colour, badge, countdown).
function promoBanner(pr, onclick) {
  const c = PROMO_C[pr.color] || PROMO_C.violet;
  const timer = pr.until ? h("span", { class: "offer-timer" }, "⏳ ", h("b", {}, left(pr.until)), " مانده") : null;
  if (timer) {
    const t = setInterval(() => { if (!timer.isConnected) { clearInterval(t); return; } timer.querySelector("b").textContent = left(pr.until); }, 1000);
  }
  return h(onclick ? "button" : "div", { class: `offer ${pr.image ? "has-img" : ""}`, style: `--p1:${c[0]};--p2:${c[1]}`, onclick: onclick || null },
    pr.image && /^data:image\//.test(pr.image) ? h("img", { class: "offer-img", src: pr.image, alt: "" }) : null,
    h("div", { class: "offer-body" },
      h("div", { class: "offer-top" }, pr.badge ? h("span", { class: "offer-badge" }, pr.badge) : null, timer),
      pr.title ? h("h2", {}, pr.title) : null,
      pr.text ? h("p", {}, pr.text) : null,
      pr.percent ? h("div", { class: "offer-pct" }, h("b", {}, `${num(pr.percent)}٪`), h("span", {}, "تخفیف روی همهٔ بسته‌ها")) : null),
    h("i", { class: "offer-glow", "aria-hidden": "true" }));
}
// panelTeaser: the big entry to the panel page from the shop.
function panelTeaser() {
  if (!panelSale || !panelSale.on) return null;
  const pr = panelSale.promo, tr = panelSale.trial;
  if (pr) return promoBanner(pr, () => setTab("panel"));
  return h("button", { class: "teaser", onclick: () => setTab("panel") },
    h("span", { class: "teaser-ic" }, icon(IC.users)),
    h("span", { class: "teaser-t" }, h("b", {}, tr ? "🎁 پنل نمایندگی تستی رایگان" : "پنل نمایندگی بگیر"),
      h("small", {}, tr ? `${num(tr.gb)} گیگ اعتبار${tr.days ? ` برای ${num(tr.days)} روز` : ""}؛ بدون پرداخت امتحان کن` : "خودت بفروش و سود کن؛ همه‌چیز داخل همین ربات")),
    h("span", { class: "teaser-go" }, "←"));
}
function panelView() {
  if (!panelSale) return [h("div", { class: "card skel" })];
  if (!panelSale.on) return [h("div", { class: "card empty" }, h("h2", {}, "فروش پنل فعلاً فعال نیست"), h("p", {}, "کمی بعد دوباره سر بزنید."))];
  const out = [];
  const pr = panelSale.promo;
  if (pr) out.push(promoBanner(pr));
  out.push(h("section", { class: "phero" }, brandMark("big"), h("h2", {}, "پنل فروش کانفیگ"), h("p", { class: "muted" }, "نمایندگی فروش با پنل آماده؛ خودت بفروش و سود ببر")));
  const tr = panelSale.trial;
  if (tr) {
    out.push(h("button", { class: "ptrial", onclick: () => { tap(); claimTrial(); } },
      h("span", { class: "ptrial-t" }, h("b", {}, "پنل تستی رایگان"),
        h("small", {}, `${num(tr.gb)} گیگ${tr.days ? `، ${num(tr.days)} روز` : ""}${tr.max_clients ? `، تا ${num(tr.max_clients)} کانفیگ` : ""} — همین الان، بدون پرداخت`)),
      h("span", { class: "ptrial-ic", "aria-hidden": "true" }, icon("M14 4.500c3-1 5.500-1 5.500-1s0 2.500-1 5.500l-6 6-4.500-4.500 6-6zM9 10.500l-3.500.500L3 13.500l4 1M13.500 15l-.500 3.500-2.500 2.500-1-4"))));
  }
  out.push(h("div", { class: "card gets" }, h("h3", {}, "چه چیزهایی می‌گیری؟"),
    ["پنل تو همین‌جا داخل تلگرام، با نام کاربری خودت", "ساخت کانفیگ با نام دلخواه، حجم، روز و تعداد دستگاه", "لینک اشتراک و QR برای مشتری", "ربات فروش با برند خودت", "قیمت فروش و سود با خودت",
      tr ? "اگر بعد از تست شارژ کنی، همان پنل با همهٔ کانفیگ‌هایش می‌ماند" : "یک لینک برای همهٔ سرورها"].map((t) => h("div", { class: "gets-r" }, t))));
  // A new panel is bought with these; the rest only charge a panel that exists.
  const every = panelSale.packages || [];
  const list = every.filter((p) => !p.topup_only);
  const small = every.filter((p) => p.topup_only).sort((a, b) => a.gb - b.gb)[0];
  const feat = list.length >= 3 ? list[Math.floor(list.length / 2)].id : "";
  // The caps (panellimits.go): this account's panels, and the store's room.
  const capped = panelSale.max && panelSale.owned >= panelSale.max;
  const blocked = capped || panelSale.full;
  if (panelSale.max && panelSale.owned > 0 || blocked) {
    out.push(h("div", { class: `capbar ${blocked ? "bad" : ""}` },
      h("div", { class: "row between" }, h("b", {}, capped ? "به سقف خرید پنل رسیده‌اید" : panelSale.full ? "ظرفیت فروش پنل پر شده" : "پنل‌های شما"),
        panelSale.max ? h("span", {}, `${num(panelSale.owned || 0)} از ${num(panelSale.max)}`) : null),
      panelSale.max ? h("div", { class: "capbar-bar" }, h("i", { style: `--w:${Math.min(100, Math.round(((panelSale.owned || 0) / panelSale.max) * 100))}%` })) : null,
      blocked ? h("p", { class: "muted small" }, capped ? "پنل تازه نمی‌توانید بخرید؛ پنل‌های فعلی‌تان را از «حالت فروش» یا ربات شارژ کنید." : "فعلاً پنل تازه فروخته نمی‌شود؛ با پشتیبانی در تماس باشید.") : null));
  }
  if (!list.length) return out;
  const gbT = (p) => (p.gb >= 1024 && p.gb % 1024 === 0 ? `${num(p.gb / 1024)} ترابایت` : `${num(p.gb)} گیگ`);
  const per = (p) => (p.gb > 0 ? Math.round(p.price / p.gb) : 0);
  // What people ask before they buy (the bot's panelFacts): only what holds
  // for every package on sale is said.
  const all = (f) => list.every(f);
  out.push(h("div", { class: "card gets" }, h("h3", {}, "قبل از خرید بدانید"),
    [all((p) => !p.max_clients) ? "تعداد کاربر نامحدود است؛ فقط حجم حساب می‌شود." : "",
      "دو نوع پنل دارید: «حجمی» و «مصرفی»؛ موقع خرید انتخاب می‌کنید و بعداً هم قابل تغییر است.",
      all((p) => p.refund && p.can_delete) ? "سرویسی را که حذف کنید، حجم مصرف‌نشده‌اش به اعتبارتان برمی‌گردد." : "",
      all((p) => !p.days) ? "اعتبار پنل تاریخ انقضا ندارد." : "",
      small ? `بعد از خرید، شارژ با بسته‌های کوچک‌تر هم ممکن است (از ${gbT(small)}).` : "هر وقت بخواهید از همین‌جا دوباره شارژ می‌کنید."]
      .filter(Boolean).map((t) => h("div", { class: "gets-r" }, t))));
  out.push(h("div", { class: "card ptable" }, h("h3", {}, "بسته‌های حجمی"),
    list.map((p) => {
      const off = p.base > p.price;
      const notes = [p.unlimited ? "فروش نامحدود" : "", p.max_clients ? `تا ${num(p.max_clients)} کانفیگ` : "کانفیگ بی‌سقف", p.can_delete ? "حذف کانفیگ" : ""].filter(Boolean).join(" · ");
      return h("button", { class: `ptable-r ${p.id === feat ? "feat" : ""}`, onclick: () => { tap(); if (blocked) toast(capped ? `هر حساب حداکثر ${num(panelSale.max)} پنل` : "ظرفیت فروش پر شده است"); else buyPanel(p); } },
        h("span", { class: "ptable-n" }, h("b", {}, gbT(p), p.id === feat ? h("em", {}, "پیشنهاد ما") : off ? h("em", { class: "hot" }, `${num(Math.round((1 - p.price / p.base) * 100))}٪ تخفیف`) : null), h("small", {}, [p.name, notes].filter(Boolean).join(" · "))),
        h("span", { class: "ptable-p" }, h("b", {}, off ? h("s", {}, toman(p.base)) : null, toman(p.price)), h("small", {}, `گیگی ${toman(per(p))} تومان`)),
        h("span", { class: "ptable-go", "aria-hidden": "true" }, "‹"));
    })));
  // What is left for the reseller at their own price.
  const cheap = list.slice().sort((a, b) => a.gb - b.gb)[0];
  const calcOut = h("div", { class: "pcalc-out" });
  const draw = () => {
    const v = +String(SHOP.sell).replace(/[^\d]/g, "");
    if (!v) { calcOut.replaceChildren(h("p", { class: "muted small" }, "عدد را بنویس تا سود هر گیگ و هر بسته را ببینی.")); return; }
    calcOut.replaceChildren(...list.map((p) => { const g = v - per(p); return h("div", { class: `pcalc-r ${g > 0 ? "" : "neg"}` }, h("span", {}, gbT(p)), h("b", {}, g > 0 ? `${toman(g * p.gb)} تومان سود` : "سودی نمی‌ماند"), h("small", {}, g > 0 ? `هر گیگ ${toman(g)}` : "")); }));
  };
  const inp = h("input", { type: "text", inputmode: "numeric", dir: "ltr", placeholder: "مثلاً 8000", value: SHOP.sell, "aria-label": "قیمت فروش هر گیگ (تومان)", oninput: (e) => { SHOP.sell = e.target.value; draw(); } });
  draw();
  out.push(h("div", { class: "card pcalc" }, h("h3", {}, "ماشین‌حساب سود"),
    h("p", { class: "muted" }, "هر گیگ برای تو ", h("b", {}, toman(per(cheap))), ` تومان می‌افتد (بستهٔ ${gbT(cheap)}).`), h("p", { class: "muted" }, "تو هر گیگ را چند می‌فروشی؟ (تومان)"), inp, calcOut));
  out.push(h("div", { class: "section-title" }, "چطور کار می‌کند؟"),
    h("ol", { class: "steps card" }, h("li", {}, "یک بسته انتخاب کنید و نام کاربری پنل را بنویسید."), h("li", {}, "مبلغ را کارت‌به‌کارت کنید و رسید را همین‌جا بفرستید."),
      h("li", {}, "بعد از تأیید، پنل فعال می‌شود و مدیریتش همین‌جا در «تنظیمات ← حالت فروش» است.")));
  return out;
}

// claimTrial opens the free trial panel (POST paneltrial) and shows its login.
function claimTrial() {
  const tr = panelSale.trial;
  const go = btn("بساز", "primary", async () => {
    go.disabled = true;
    try {
      const r = await api("POST", "paneltrial");
      close(); haptic("success"); celebrate("🎉 پنل تستی تو آماده است");
      const end = r.trial && r.trial.end ? h("p", { class: "muted small" }, `تا ${date(r.trial.end)} فعال است؛ با یک شارژ دائمی می‌شود.`) : null;
      sheet(h("h2", {}, "🎉 پنل نمایندگی تو آماده است"),
        h("div", { class: "summary" }, h("div", { class: "kv" }, h("span", {}, "نام کاربری"), ltr(r.username)), h("div", { class: "kv" }, h("span", {}, "رمز"), ltr(r.password)),
          r.address ? h("div", { class: "kv" }, h("span", {}, "آدرس پنل وب"), ltr(r.address)) : null),
        h("p", { class: "muted small" }, "رمز را جایی نگه دار؛ همین یک بار نشان داده می‌شود. لازم نیست وارد پنل وب شوی: همه‌چیز در تب «مدیریت» همین مینی‌اپ است."), end,
        btn("کپی رمز", "", () => copy(r.password), "copy"),
        btn("باز کردن مدیریت پنل", "primary block", () => { location.search = "?m=1"; }, "users"));
      panelSale = undefined;
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
  }, "gift");
  const close = sheet(h("h2", {}, "🎁 پنل نمایندگی تستی"),
    h("p", {}, `یک پنل نمایندگی با ${num(tr.gb)} گیگ اعتبار رایگان می‌گیری تا کانفیگ بسازی و امتحان کنی.`),
    h("ol", { class: "steps" }, tr.days ? h("li", {}, `${num(tr.days)} روز فرصت داری؛ یک روز قبل از پایان خبرت می‌کنیم.`) : null,
      tr.max_clients ? h("li", {}, `تا ${num(tr.max_clients)} کانفیگ می‌توانی بسازی.`) : null,
      h("li", {}, "با اولین شارژ، همین پنل با همهٔ کانفیگ‌هایش دائمی می‌شود."), h("li", {}, "هر حساب تلگرام فقط یک بار.")),
    h("div", { class: "row" }, go, btn("انصراف", "", () => close())));
}

// BILLING_INFO says how each panel type pays for what it sells.
const BILLING_INFO = {
  volume: ["📦 حجمی", "هر کانفیگی که می‌سازی، کل حجمش همان لحظه از اعتبار کم می‌شود."],
  usage: ["📊 مصرفی", "ساختن کانفیگ چیزی کم نمی‌کند؛ فقط ترافیکی که واقعاً مصرف می‌شود کم می‌شود. با تمام شدن اعتبار، فروش بسته و کانفیگ‌ها قطع می‌شوند تا شارژ کنی."],
};

// billingPick is the two panel types side by side; get() is the one picked.
function billingPick(start) {
  let v = start || "volume";
  const info = h("p", { class: "muted small" });
  const box = h("div", { class: "bill-pick" });
  const draw = () => {
    box.replaceChildren(...Object.entries(BILLING_INFO).map(([k, [label]]) => h("button", { class: `chip ${v === k ? "on" : ""}`, onclick: () => { v = k; tap(); draw(); } }, label)));
    info.textContent = BILLING_INFO[v][1];
  };
  draw();
  return { el: h("div", { class: "bill-box" }, h("div", { class: "muted small" }, "نوع پنل (بعداً هم قابل تغییر است):"), box, info), get: () => v };
}

function buyPanel(p) {
  const name = h("input", { dir: "ltr", placeholder: "مثلاً ali-shop", autocapitalize: "off", autocomplete: "off", spellcheck: "false", "aria-label": "نام کاربری پنل" });
  const bill = billingPick();
  const go = btn("ثبت سفارش", "primary", async () => {
    go.disabled = true;
    try {
      const r = await api("POST", "panel", { package: p.id, name: name.value.trim().toLowerCase(), billing: bill.get() === "usage" ? "usage" : "" });
      close(); haptic("success");
      const done = sheet(h("h2", {}, `سفارش پنل #${num(r.id)} ثبت شد`), h("p", { class: "muted small" }, "نام کاربری پنل: ", ltr(r.username)),
        ...payParts(r, "panel", () => done()));
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message.includes("گرفته شده") ? "این نام کاربری گرفته شده؛ نام دیگری بنویسید." : e.message); }
  }, "card");
  const close = sheet(h("h2", {}, "خرید پنل نمایندگی"),
    h("div", { class: "summary" }, h("div", {}, p.name), h("div", { class: "muted small" }, `${num(p.gb)} گیگ اعتبار · `, p.base > p.price ? h("s", {}, toman(p.base)) : null, ` ${toman(p.price)} تومان`)),
    h("p", { class: "muted small" }, "یک نام کاربری انگلیسی برای پنل بنویسید (حروف کوچک و عدد، ۳ تا ۲۴ حرف)."),
    h("div", { class: "field" }, name), bill.el, h("div", { class: "row" }, go, btn("انصراف", "", () => close())));
}

// ---------- guide: connecting, support and the tour ----------
function guideView() {
  let dev = guessDevice();
  const box = h("div", { class: "conn2" });
  const open = (url) => { try { tg.openLink(url); } catch { location.href = url; } };
  const first = state.services.find((sv) => sv.status === "active") || state.services[0];
  const draw = () => {
    const g = GUIDE[dev];
    box.replaceChildren(
      h("div", { class: "seg2", role: "tablist" }, Object.entries(GUIDE).map(([k, v]) => h("button", { class: k === dev ? "on" : "", role: "tab", onclick: () => { tap(); dev = k; draw(); } }, v.name))),
      ...g.apps.map((a, i) => h("div", { class: "app2" },
        h("span", { class: "app2-l", "aria-hidden": "true" }, a.name.slice(0, 1)),
        h("div", { class: "app2-t" }, h("b", { class: "ltr" }, a.name), h("small", {}, i === 0 ? `پیشنهاد ما برای ${g.name}` : "جایگزین")),
        btn("نصب", i === 0 ? "primary small" : "small", () => open(a.store), "link"))),
      h("ol", { class: "steps2" }, g.steps.map((t, i) => h("li", {}, h("i", {}, num(i + 1)), h("span", {}, t)))),
      first ? btn(state.services.length > 1 ? "اتصال یکی از سرویس‌ها" : "اتصال سرویس من", "primary block", () => (state.services.length > 1 ? pick() : connect(first)), "qr") : null);
  };
  // With several services, choose which one to connect.
  const pick = () => { const close = sheet(h("h2", {}, "کدام سرویس؟"),
    ...state.services.slice(0, 12).map((sv) => h("button", { class: "todo2x", onclick: () => { close(); connect(sv); } }, ltr(sv.email), h("span", { "aria-hidden": "true" }, "‹"))),
    btn("بستن", "ghost block", () => close())); };
  draw();
  const out = [h("div", { class: "section-title" }, "آموزش اتصال"), box];
  const qa = (label, ic, fn) => h("button", { class: "qa2-b", onclick: () => { tap(); fn(); } }, icon(IC[ic]), h("span", {}, label));
  out.push(h("div", { class: "section-title" }, "ابزارها"), h("div", { class: "qa2" },
    qa("سرورها", "globe", () => setTab("status")),
    first ? qa("وصل نشد؟", "shield", () => helpSheet(first)) : null,
    qa("پشتیبانی", "chat", () => (state.support ? open(state.support) : openBot())),
    qa("راهنما", "gift", () => tour("shop", true))));
  if (livingTheme()) {
    const [row, box] = (() => { const b = h("input", { type: "checkbox" }); b.checked = liveBg.lite(); return [h("label", { class: "lite-row" }, h("span", {}, h("b", {}, "حالت سبک"), h("small", {}, "پس‌زمینهٔ متحرک خاموش؛ برای گوشی کند یا باتری کم")), b), b]; })();
    box.addEventListener("change", () => { try { localStorage.setItem("dk_lite", box.checked ? "1" : "0"); } catch {} applyLook(curLook()); });
    out.push(h("div", { class: "card" }, row));
  }
  const input = h("input", { placeholder: "https://…/sub/…", "aria-label": "لینک اشتراک دیگر", dir: "ltr" });
  out.push(h("div", { class: "card" },
    h("b", {}, "سرویس دیگری دارید؟"),
    h("p", { class: "muted small" }, "لینک اشتراکش را بگذارید تا اینجا دیده شود:"),
    h("div", { class: "field" }, input, btn("افزودن", "", () => link(input.value), "link"))));
  out.push(h("div", { class: "section-title" }, "سؤال‌های رایج"),
    h("div", { class: "card faq" },
      ...[["یک سرویس روی چند دستگاه کار می‌کند؟", "بله، تا سقفی که روی پلن نوشته شده. اگر سقف ندارد، محدودیتی نیست."],
        ["حجم یا روزم تمام شد، چه کنم؟", "در «خانه» دکمهٔ «تمدید» را بزنید؛ لینک عوض نمی‌شود."],
        ["سرورها کار نمی‌کنند؟", "در برنامه اشتراک را به‌روز کنید و سرور دیگری را امتحان کنید. اگر درست نشد، «وصل نمی‌شوم» را بزنید تا به پشتیبانی خبر بدهیم."]]
        .map(([q, a]) => h("details", {}, h("summary", {}, q), h("p", { class: "muted" }, a)))));
  return out;
}

// layoutTabs: the bottom bar. A customer: سرویس من, کیف پول, «خرید» raised in
// the middle, then نمایندگی (while panels are on sale here) and راهنما or
// مدیریت. Inside management the bar is management's own: داشبورد, کاربرها, a
// raised «ساخت کاربر», صندوق and بیشتر (with the way back to the store).
const TAB_GUIDE = "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM9.1 9a3 3 0 0 1 5.8 1c0 2-3 3-3 3M12 17h.01";
const IC_GEAR = "M12 15.2a3.2 3.2 0 1 0 0-6.4 3.2 3.2 0 0 0 0 6.4zM12 2.8l1.6 2.2 2.7-.4.8 2.6 2.5 1.1-.6 2.7 1.8 2-1.8 2 .6 2.7-2.5 1.1-.8 2.6-2.7-.4L12 21.2l-1.6-2.2-2.7.4-.8-2.6-2.5-1.1.6-2.7-1.8-2 1.8-2-.6-2.7 2.5-1.1.8-2.6 2.7.4z";
const IC_WHEEL = "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 14.2a2.2 2.2 0 1 0 0-4.4 2.2 2.2 0 0 0 0 4.4zM12 3v6.8M12 14.2V21M3 12h6.8M14.2 12H21M5.6 5.6l4.8 4.8M13.6 13.6l4.8 4.8M18.4 5.6l-4.8 4.8M10.4 13.6l-4.8 4.8";
const IC_LAYERS = "M12 3l9 5-9 5-9-5 9-5zM3 13l9 5 9-5";
const IC_SWAP = "M4 8h14l-3-3M20 16H6l3 3";
const IC_MOON = "M20 14.5A8.5 8.5 0 0 1 9.500 4a8.500 8.500 0 1 0 10.500 10.500z";
const IC_HEAD = "M4 14v-2a8 8 0 0 1 16 0v2M3 13h4v6H4.500A1.500 1.500 0 0 1 3 17.500zM17 13h4v4.500a1.500 1.500 0 0 1-1.500 1.500H17z";

// ---------- the frame every store wears ----------
// One bar for everyone: خانه، سرویس‌ها، خرید (the raised button in the
// middle), گردونه (راهنما where the store has no wheel) and تنظیمات. The
// wallet, the reseller offer, the help, the servers' page and the way into
// management are rows of «تنظیمات»; a manager's bar is the same shape:
// خانه، کانفیگ‌ها، ساخت (middle), صندوق، تنظیمات.
function barTabs() { return ["services", "svcs", "shop", wheel && wheel.on ? "wheel" : "guide", "set"]; }
function onBar(t) { return t === "manage" || barTabs().includes(t); }
// The hub's own mark: an eclipse with its diamond ring. A reseller's store
// shows its own logo, or the first letter of its name.
function eclipse(cls) {
  const d = h("span", { class: `ecl ${cls || ""}`, "aria-hidden": "true" });
  d.innerHTML = '<svg viewBox="0 0 100 100"><defs><radialGradient id="ecl-c"><stop offset=".45" stop-color="#ff2b44" stop-opacity=".55"/><stop offset="1" stop-color="#ff2b44" stop-opacity="0"/></radialGradient><linearGradient id="ecl-s" x1="0" y1="1" x2="1" y2="0"><stop offset="0" stop-color="#ff2b44"/><stop offset=".6" stop-color="#ff7a3c"/><stop offset="1" stop-color="#ffd9a0"/></linearGradient></defs><circle cx="50" cy="50" r="50" fill="url(#ecl-c)"/><circle cx="50" cy="50" r="30" fill="url(#ecl-s)"/><circle cx="51.5" cy="48.5" r="27.5" fill="#0b0609"/><circle cx="29.5" cy="70.5" r="8" fill="#ffb36b" opacity=".35"/><path d="M29.5 53.5l1.800 15.200 15.200 1.800-15.200 1.800-1.800 15.200-1.800-15.200-15.200-1.800 15.200-1.800z" fill="#fff3dc"/></svg>';
  return d;
}
function hubStore() { return !!state && !state.reseller; }
function brandMark(cls) {
  if (state.logo && /^data:image\//.test(state.logo)) return h("img", { class: `bmark ${cls || ""}`, src: state.logo, alt: "" });
  if (hubStore() && curLook().theme === "signature") return eclipse(cls);
  return h("span", { class: `bmark letter ${cls || ""}`, "aria-hidden": "true" }, (state.title || "D").replace(/^[^\p{L}\p{N}]+/u, "").slice(0, 1) || "D");
}
function support() { const u = state.support; if (!u) { openBot(); return; } try { tg.openTelegramLink(u); } catch { location.href = u; } }
function helloHead() {
  const u = state.user || {}, name = u.first_name || "";
  return h("header", { class: "hello" },
    h("span", { class: "av-ring" }, avatar(u, (name || "D").slice(0, 1))),
    h("div", { class: "hello-t" }, h("p", {}, "سلام،"), h("h1", {}, name || "دوست من")),
    h("div", { class: "hello-b" }, h("span", {}, state.title || (state.reseller ? "فروشگاه" : "Dark VPN")), brandMark()),
    h("button", { class: "hello-sup", "aria-label": "پشتیبانی", onclick: () => { tap(); support(); } }, icon(IC_HEAD)));
}
const IC_BUY = "M6 6h15l-1.6 9H7.4zM6 6 5.2 3H2M9.5 20.5a1.2 1.2 0 1 0 0-2.4 1.2 1.2 0 0 0 0 2.4zM17.5 20.5a1.2 1.2 0 1 0 0-2.4 1.2 1.2 0 0 0 0 2.4z"; // «خرید» on the bar: a cart
function layoutTabs() {
  const have = {};
  for (const b of tabs.querySelectorAll("button[data-tab]")) have[b.dataset.tab] = b;
  const make = (id, label, d, mid) => {
    const b = have[id] || (have[id] = h("button", { "data-tab": id }, icon(d), h("span", {}, label)));
    const pth = b.querySelector("svg path"); if (pth && pth.getAttribute("d") !== d) pth.setAttribute("d", d);
    const sp = b.querySelector("span:not(.mid-ic)"); if (sp && sp.textContent !== label) sp.textContent = label;
    b.className = mid ? "mid" : "";
    b.setAttribute("aria-label", label);
    const ic = b.querySelector(".mid-ic");
    if (mid && !ic) { const sv = b.querySelector("svg"); b.prepend(h("span", { class: "mid-ic" }, sv)); }
    if (!mid && ic) { ic.replaceWith(ic.querySelector("svg")); }
    return b;
  };
  const badge = (b, text, cls) => { const old = b.querySelector(".tab-badge"); if (old) old.remove(); if (text) b.append(h("i", { class: `tab-badge ${cls || ""}` }, text)); return b; };
  let order;
  if (tab === "manage" && role.manage && state && typeof M === "object" && M.home) {
    const p = M.home.pending || {}, inboxN = (p.orders || 0) + (p.topups || 0) + (p.panels || 0);
    const c = M.home.can || {};
    order = [
      make("m:dash", "خانه", IC.home),
      make("m:users", "کانفیگ‌ها", IC_LAYERS),
      c.new ? make("m:new", "ساخت", IC.plus, true) : null,
      c.orders ? badge(make("m:inbox", "صندوق", IC.inbox), inboxN ? num(inboxN) : "") : null,
      typeof M2V === "object" ? badge(make("m:more", "تنظیمات", IC_GEAR), M.home.tickets ? num(M.home.tickets) : "") : null,
    ].filter(Boolean);
  } else {
    const wh = wheel && wheel.on;
    order = [
      make("services", "خانه", IC.home),
      make("svcs", "سرویس‌ها", IC_LAYERS),
      make("shop", "خرید", IC_BUY, true),
      wh ? badge(make("wheel", "گردونه", IC_WHEEL), wheel.today || wheel.need_service ? "" : "۱", "gold") : make("guide", "راهنما", TAB_GUIDE),
      badge(make("set", "تنظیمات", IC_GEAR), !role.manage && panelSale && panelSale.on && panelSale.trial ? "•" : "", "gold dot"),
    ];
  }
  tabs.replaceChildren(...order);
  tabs.classList.toggle("has-mid", order.some((b) => b.classList.contains("mid")));
}

// «سرویس‌ها»: every service with what is waiting to be paid.
function svcsView() {
  const out = [...ordersPart(true)];
  if (!state.services.length) {
    out.push(h("div", { class: "card empty" }, h("div", { class: "glow-mark", "aria-hidden": "true" }, icon(IC.shield)), h("h2", {}, "هنوز سرویسی ندارید"),
      h("p", { class: "muted" }, "یک پلن بخرید تا سرویس‌تان همین‌جا بیاید."), btn("دیدن پلن‌ها", "primary block", () => setTab("shop"), "bolt")));
    return out;
  }
  out.push(h("div", { class: "section-title" }, `سرویس‌های من · ${num(state.services.length)}`), h("div", { class: "svc-list" }, state.services.map(serviceRow)),
    btn("خرید سرویس تازه", "ghost block", () => setTab("shop"), "bolt"), ...ordersPart(false));
  return out;
}

// What the customer chose for their own eyes (light or dark); "" follows the
// store, which follows Telegram unless its owner fixed it.
function userScheme() { try { const v = localStorage.getItem("dk_scheme"); return v === "light" || v === "dark" ? v : ""; } catch { return ""; } }
function lookSheet() {
  const sig = curLook().theme === "signature";
  if (sig) { // the hub's living theme is always dark; its one choice is the moving background
    const lite = liveBg.lite();
    const row = (v, t, sub) => h("button", { class: `opt ${lite === (v === "1") ? "on" : ""}`, onclick: () => { tap(); try { localStorage.setItem("dk_lite", v); } catch {} close(); render(); } }, h("b", {}, t), h("small", { class: "muted" }, sub));
    const close = sheet(h("h2", {}, "ظاهر"), row("0", "حرکت روشن", "پس‌زمینهٔ زنده و انیمیشن‌ها"), row("1", "حالت سبک", "برای گوشی ضعیف یا باتری کم"));
    return;
  }
  const cur = userScheme();
  const row = (k, t, sub) => h("button", { class: `opt ${cur === k ? "on" : ""}`, onclick: () => { tap(); try { k ? localStorage.setItem("dk_scheme", k) : localStorage.removeItem("dk_scheme"); } catch {} close(); render(); } }, h("b", {}, t), h("small", { class: "muted" }, sub));
  const close = sheet(h("h2", {}, "ظاهر"), row("", "خودکار", "مثل تلگرام خودتان"), row("dark", "تیره", "همیشه تیره"), row("light", "روشن", "همیشه روشن"));
}
// modeKeep remembers whether a manager last worked in the store or in
// management, so the app opens there next time.
function modeKey() { return `dk_mode:${role.rep || ""}`; }
function modeKeep(m) { try { localStorage.setItem(modeKey(), m); } catch {} }
function modeLast() { try { return localStorage.getItem(modeKey()) || ""; } catch { return ""; } }

// «تنظیمات»: who you are here, the wallet, and the ways to everything that
// is not on the bar.
function setView() {
  const u = state.user || {}, name = u.first_name || "";
  const tu = (tg && tg.initDataUnsafe && tg.initDataUnsafe.user) || {};
  const uname = u.username || tu.username || "", id = u.id || tu.id || 0;
  const row = (ic, tone, title, sub, fn, tag) => h("button", { class: "srow2", onclick: () => { tap(); fn(); } },
    h("i", { class: `srow2-ic ${tone}` }, icon(ic)), h("span", { class: "srow2-t" }, h("b", {}, title), sub ? h("small", {}, sub) : null),
    tag ? h("em", { class: "srow2-tag" }, tag) : null, h("span", { class: "srow2-go", "aria-hidden": "true" }, "‹"));
  const sig = curLook().theme === "signature", um = userScheme();
  const ps = panelSale && panelSale.on ? panelSale : null;
  const rows = [
    row(IC.wallet, "blue", "کیف پول و تراکنش‌ها", state.wallet > 0 ? `استارز: ${num(state.wallet)}⭐` : "", () => setTab("wallet")),
    role.manage ? row(IC_SWAP, "red", "حالت فروش", "کانفیگ‌ها، رسیدها و ربات خودت", () => setTab("manage")) : null,
    ps ? row(IC.users, "gold", role.manage ? "پنل نمایندگی" : "نمایندگی", role.manage ? "خرید و شارژ پنل" : "بفروش و درآمد داشته باش؛ پنل و ربات خودت", () => setTab("panel"),
      ps.promo && ps.promo.percent ? `${num(ps.promo.percent)}٪` : ps.trial ? "تست رایگان" : "") : null,
    state.referral ? row(IC.gift || IC.users, "pink", "دعوت از دوستان", `${num(state.referral.invited)} دعوت`, () => setTab("wallet")) : null,
    barTabs().includes("guide") ? null : row(TAB_GUIDE, "teal", "راهنمای اتصال", "برنامه‌ها و قدم‌به‌قدم", () => setTab("guide")),
    row("M3 12h4l3-8 4 16 3-8h4", "green", "وضعیت سرورها", "", () => setTab("status")),
    row(IC_MOON, "violet", "ظاهر", sig ? (liveBg.lite() ? "حالت سبک" : "حرکت روشن") : um === "dark" ? "تیره" : um === "light" ? "روشن" : "خودکار (مثل تلگرام)", () => lookSheet()),
    row(IC_HEAD, "teal", "پشتیبانی", "", () => support()),
  ].filter(Boolean);
  const av = h("div", { class: "set-av" }, hubStore() && sig && !(state.logo && /^data:image\//.test(state.logo)) ? eclipse("big") : h("i", { class: "set-halo", "aria-hidden": "true" }),
    h("span", { class: "av-ring big" }, avatar(u, (name || "D").slice(0, 1))));
  return [
    h("section", { class: "set-top" }, av, h("h2", {}, name || "دوست من"), uname ? h("p", { class: "ltr muted" }, "@" + uname) : null,
      id ? h("button", { class: "set-id ltr", onclick: () => copy(String(id)) }, icon(IC.copy), `ID ${id}`) : null),
    h("div", { class: "set-wallet" }, h("div", {}, h("small", {}, "موجودی کیف پول"), h("b", {}, toman(state.toman || 0), h("span", {}, " تومان"))),
      h("button", { onclick: () => { tap(); setTab("wallet"); } }, "افزایش موجودی")),
    h("div", { class: "card set-rows" }, rows),
  ];
}

// en is a price in Latin digits for the terminal-style figures.
function en(v) { return Number(v || 0).toLocaleString("en-US"); }
// buySteps: where the customer is in a purchase (the payment is the sheet).
function buySteps(first) {
  return h("div", { class: "bsteps", "aria-hidden": "true" }, h("span", { class: "on" }, `۱ ${first}`), h("i", {}), h("span", {}, "۲ پرداخت"));
}
// planTile is one plan in the shop's grid: the volume, the price, the length.
function planTile(p, tag) {
  const stars = p.price_stars > 0 && state.stars;
  const unl = p.plan === "unlimited";
  const vol = unl ? ["∞", "نامحدود"] : (() => { const t = size(p.gb * 2 ** 30).split(" "); return [t[0], t.slice(1).join(" ")]; })();
  const meta = [daysLabel(p.days), p.max_ips ? `${num(p.max_ips)} دستگاه` : ""].filter(Boolean).join(" · ");
  const plain = p.name && !/^[\d۰-۹\s.,٫]+(گیگ|GB|G)?$/i.test(p.name.trim());
  const on = SHOP.sel === p.id;
  return h("button", { class: `ptile ${on ? "sel" : ""} ${tag ? "tagged" : ""}`, "aria-pressed": String(on), onclick: () => { tap(); SHOP.sel = p.id; render(); } },
    tag ? h("span", { class: `ptile-tag ${tag[1]}` }, tag[0]) : null,
    plain ? h("small", { class: "ptile-n" }, p.name) : null,
    h("span", { class: "ptile-v" }, h("b", {}, vol[0]), h("span", {}, vol[1])),
    h("span", { class: "ptile-p" }, p.price ? [h("b", { class: "mono" }, en(p.price)), h("small", {}, "تومان")] : stars ? [h("b", {}, `${num(p.price_stars)} ⭐`)] : [h("b", {}, "رایگان")]),
    h("small", { class: "ptile-m" }, meta));
}
function shop() {
  const ps = panelSale && panelSale.on;
  if (!ps) SHOP.kind = "cfg";
  const panel = SHOP.kind === "panel";
  const out = [buySteps(panel ? "انتخاب بسته" : "انتخاب پلن")];
  if (ps) {
    const pr = panelSale.promo, mark = pr && pr.percent ? `${num(pr.percent)}٪` : panelSale.trial ? "تست رایگان" : "";
    const seg = (k, label, badge) => h("button", { class: SHOP.kind === k || (k === "cfg" && !panel) ? "on" : "", role: "tab", onclick: () => { tap(); SHOP.kind = k; render(); window.scrollTo({ top: 0 }); } }, label, badge ? h("em", {}, badge) : null);
    out.push(h("div", { class: "seg2 kind2", role: "tablist" }, seg("cfg", "کانفیگ"), seg("panel", "پنل نمایندگی", mark)));
  }
  if (panel) return [...out, ...panelView()];
  if (!state.products.length) {
    const cc = customCard();
    return [...out, cc || h("div", { class: "card empty" }, h("h2", {}, "فعلاً پلنی برای فروش نیست"), h("p", {}, "کمی بعد دوباره سر بزنید."))];
  }
  if (state.shop_text) out.push(h("div", { class: "card shop-text" }, state.shop_text));
  const lens = [...new Set(state.products.map((p) => p.days))].sort((a, b) => a - b);
  if (!lens.includes(SHOP.days)) SHOP.days = 0;
  const shown = state.products.filter((p) => !SHOP.days || p.days === SHOP.days);
  // The middle-priced plan is suggested, and chosen until the customer picks;
  // the cheapest gigabyte is pointed out too.
  const priced = shown.filter((p) => p.price > 0).sort((a, b) => a.price - b.price);
  const feat = priced.length >= 3 ? priced[Math.floor(priced.length / 2)].id : "";
  const perGb = priced.filter((p) => p.plan !== "unlimited" && p.gb >= 1).sort((a, b) => a.price / a.gb - b.price / b.gb);
  const best = perGb.length >= 3 && perGb[0].id !== feat ? perGb[0].id : "";
  if (!shown.some((p) => p.id === SHOP.sel)) SHOP.sel = feat || (shown[0] && shown[0].id) || "";
  const term = h("div", { class: "term" },
    h("div", { class: "term-bar" }, h("span", { class: "term-dots", "aria-hidden": "true" }, h("i", {}), h("i", {}), h("i", {})),
      h("span", { class: "term-t" }, `${state.title || (state.reseller ? "فروشگاه" : "Dark VPN")} — خرید کانفیگ`), h("span", { class: "term-ok" }, "اتصال امن")),
    h("div", { class: "term-p" }, h("span", { class: "mono" }, hubStore() ? "dark:~$" : "~$"), " انتخاب پلن ", h("i", { class: "term-cur", "aria-hidden": "true" })));
  if (lens.length > 1) term.append(h("div", { class: "seg2 term-seg", role: "tablist" }, [0, ...lens].map((d) => h("button", { class: SHOP.days === d ? "on" : "", role: "tab", onclick: () => { tap(); SHOP.days = d; render(); } }, d ? daysLabel(d) : "همه"))));
  const cats = [...new Set(shown.map((p) => p.category || ""))];
  for (const c of cats) {
    if (cats.length > 1) term.append(h("div", { class: "term-cat" }, c || "سایر"));
    term.append(h("div", { class: "ptiles" }, shown.filter((p) => (p.category || "") === c).map((p) => planTile(p, p.id === feat ? ["محبوب", ""] : p.id === best ? ["به‌صرفه‌ترین", "alt"] : null))));
  }
  out.push(term);
  const cc = customCard();
  if (cc) out.push(cc);
  const pick = shown.find((p) => p.id === SHOP.sel);
  if (pick) {
    const stars = pick.price_stars > 0 && state.stars;
    const what = pick.plan === "unlimited" ? "نامحدود" : size(pick.gb * 2 ** 30);
    out.push(h("div", { class: "chk2-space buy2-space", "aria-hidden": "true" }), h("div", { class: "chk2 buy2" },
      h("div", { class: "buy2-ok" }, h("span", { class: "mono" }, "[ OK ]"), h("span", {}, "لینک اشتراک و QR بعد از پرداخت همین‌جا می‌آید")),
      h("button", { class: "btn primary block buy2-go", onclick: () => { tap(); checkout(pick, ""); } },
        h("span", {}, `خرید ${what}`), pick.price ? h("b", {}, h("span", { class: "mono" }, en(pick.price)), " تومان") : h("b", {}, stars ? `${num(pick.price_stars)} ⭐` : "رایگان"))));
  }
  return out;
}

function closeRenew() { if (renew.close) { renew.close(); renew.close = null; } }
function renew(sv) {
  const some = state.products.filter((p) => !p.no_renew);
  const list = some.length ? some : state.products;
  const left = sv.total > 0 ? `${size(Math.max(0, sv.total - sv.used))} مانده` : sv.total < 0 ? "نامحدود" : "";
  const close = sheet(h("h2", {}, "تمدید"), h("p", { class: "muted small" }, ltr(sv.email), left ? ` · ${left}` : ""),
    h("p", { class: "muted" }, "یک پلن را بزنید؛ لینک اشتراک همان می‌ماند."),
    h("div", { class: "plist" }, list.map((p) => planRow(p, false, (x) => checkout(x, sv.email)))),
    customCard(sv.email), btn("انصراف", "ghost block", () => close()));
  renew.close = close;
}

function wallet() {
  const out = [];
  out.push(h("div", { class: "whero" }, h("i", { class: "whero-glow", "aria-hidden": "true" }),
    h("small", {}, "موجودی کیف پول"),
    h("h2", {}, toman(state.toman || 0), h("span", {}, " تومان")),
    state.wallet > 0 ? h("p", {}, `استارز: ${num(state.wallet)}⭐`) : null,
    h("p", { class: "dim" }, "با موجودی کیف پول، خرید و تمدید فوری و بدون انتظار انجام می‌شود.")));
  if (state.card) {
    const amount = h("input", { type: "number", inputmode: "numeric", min: "1000", step: "1000", placeholder: "مبلغ دلخواه (تومان)", dir: "ltr" });
    const presets = [100000, 200000, 500000, 1000000];
    const tiles = presets.map((v) => h("button", { class: "amt2", onclick: () => { tap(); amount.value = v; tiles.forEach((t) => t.classList.toggle("on", t === tile(v))); } }, h("b", {}, toman(v)), h("small", {}, "تومان")));
    const tile = (v) => tiles[presets.indexOf(v)];
    amount.addEventListener("input", () => tiles.forEach((t) => t.classList.remove("on")));
    out.push(h("div", { class: "section-title" }, "شارژ کیف پول"),
      h("div", { class: "amt2-grid" }, tiles),
      h("div", { class: "card" }, h("div", { class: "field" }, amount, btn("شارژ", "primary", () => topup(+amount.value), "wallet"))));
  }
  if (state.referral) {
    const rf = state.referral;
    const reward = [rf.percent ? `${num(rf.percent)}٪ مبلغ` : "", rf.fixed ? `${num(rf.fixed)}⭐` : ""].filter(Boolean).join(" + ");
    const url = state.bot ? `https://t.me/${state.bot}?start=ref_${rf.code}` : `/start ref_${rf.code}`;
    out.push(h("div", { class: "section-title" }, "دعوت دوستان"),
      h("div", { class: "card promo" },
        h("div", { class: "promo-ic" }, icon(IC.users)),
        h("div", {}, h("h3", {}, `${num(rf.invited)} دعوت · ${num(rf.earned)}⭐ پاداش`),
          h("p", { class: "muted" }, `برای هر خرید دوستانتان ${reward}${rf.first_only ? " (فقط اولین خرید)" : ""} به کیف پول شما اضافه می‌شود.`)),
        h("div", { class: "row" },
          btn("ارسال لینک دعوت", "primary", () => { try { tg.openTelegramLink(`https://t.me/share/url?url=${encodeURIComponent(url)}&text=${encodeURIComponent("با این لینک اینترنت آزاد و پرسرعت بگیر 🚀")}`); } catch { copy(url); } }, "users"),
          btn("کپی", "", () => copy(url), "copy"))));
  }
  if (state.support) out.push(h("div", { class: "card promo" },
    h("div", { class: "promo-ic" }, icon(IC.chat)),
    h("div", {}, h("h3", {}, "پشتیبانی"), h("p", { class: "muted" }, "سؤال یا مشکلی دارید؟ همین حالا بپرسید.")),
    btn("گفتگو با پشتیبانی", "", () => { try { tg.openTelegramLink(state.support); } catch { location.href = state.support; } }, "chat")));
  return out;
}

async function topup(amount) {
  if (!(amount >= 1000)) { toast("مبلغ را وارد کنید (حداقل ۱٬۰۰۰ تومان)"); return; }
  try {
    const r = await api("POST", "topup", { amount });
    haptic("success");
    const close = sheet(h("h2", {}, `شارژ #${num(r.id)} ثبت شد`), ...payParts({ ...r, price: amount }, "topup", () => { close(); load(false); }));
  } catch (e) { haptic("error"); toast(e.message); }
}

const orderStatus = { pending: ["warn", "در انتظار پرداخت"], fulfilled: ["good", "تحویل شد"], cancelled: ["", "لغو شد"] };
// ordersPart: open orders (waiting for payment) go above the services;
// past ones fold away below them.
function ordersPart(open) {
  const list = (state.orders || []).filter((o) => (o.status === "pending") === open);
  if (!list.length) return [];
  const cards = list.map(orderCard);
  if (open) return [h("div", { class: "section-title" }, "⏳ سفارش‌های در انتظار پرداخت"), ...cards];
  return [h("details", { class: "more past-orders" }, h("summary", {}, `سفارش‌های قبلی (${num(list.length)})`), ...cards)];
}
function orderCard(o) {
  {
    const [cls, label] = orderStatus[o.status] || ["", o.status];
    return h("div", { class: "card order" },
      h("div", {}, h("div", { class: "what" }, `#${num(o.id)} · ${o.product}`),
        h("div", { class: "muted small" }, date(o.created), o.amount ? ` · ${toman(o.amount)} تومان` : "", o.renew ? [" · تمدید ", ltr(o.renew)] : "")),
      h("div", { class: "order-side" }, h("span", { class: "pill " + cls }, label),
        o.needs_receipt ? receiptButton("order", o.id, () => load(false), "small") : null,
        o.status === "pending" ? btn("لغو", "ghost small", async () => {
          try { await api("POST", "cancel/" + o.id); toast("لغو شد"); await load(false); } catch (e) { toast(e.message); }
        }) : null));
  }
}

async function link(value) {
  value = (value || "").trim();
  if (!value) return;
  try { const r = await api("POST", "link", { link: value }); celebrate(`${r.email} اضافه شد`); haptic("success"); await load(false); setTab("services"); }
  catch (e) { haptic("error"); toast(e.status === 404 ? "این لینک پیدا نشد" : e.message); }
}

// celebrate: a short confetti burst with the message.
function celebrate(msg) {
  toast(msg);
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const box = h("div", { class: "confetti", "aria-hidden": "true" });
  for (let i = 0; i < 26; i++) box.append(h("i", { style: `--x:${Math.random() * 100}%;--r:${Math.random() * 360}deg;--d:${Math.random() * 300}ms;--c:${["var(--ion)", "var(--ember)", "var(--good)", "#c084fc"][i % 4]}` }));
  document.body.append(box);
  setTimeout(() => box.remove(), 1600);
}

// avatar: the customer's own Telegram photo, else a coloured initial. The
// photo comes through the hub (api/avatar): the link Telegram gives is on
// t.me, which a phone in Iran cannot open without a VPN, so it never showed.
// The phone keeps the photo for a day (as a data: address) and shows it at
// once the next time; Telegram's own link is the second choice.
const AV = { url: "", asked: false };
function avatarFetch() {
  if (AV.asked) return;
  AV.asked = true;
  const key = "dk_av:" + ((state && state.user && state.user.id) || (tg && tg.initDataUnsafe && tg.initDataUnsafe.user && tg.initDataUnsafe.user.id) || "");
  let c = null;
  try { c = JSON.parse(localStorage.getItem(key) || "null"); } catch {}
  if (c && c.d) AV.url = c.d;
  if (c && Date.now() - c.t < 864e5) return; // asked today (photo or none)
  fetch("api/avatar", { headers: { "X-Init-Data": initData } }).then(async (r) => {
    let d = "";
    if (r.ok) {
      const blob = await r.blob();
      d = await new Promise((res) => { const fr = new FileReader(); fr.onload = () => res(String(fr.result || "")); fr.onerror = () => res(""); fr.readAsDataURL(blob); });
      if (!/^data:image\//.test(d)) return;
    } else if (r.status !== 404) return; // a passing failure: ask again next time
    try { localStorage.setItem(key, JSON.stringify({ t: Date.now(), d })); } catch {}
    if (d === AV.url) return;
    AV.url = d;
    for (const el of document.querySelectorAll(".av[data-av]")) el.replaceWith(avatar(null, el.dataset.av));
  }).catch(() => {});
}
function avatar(u, initials) {
  avatarFetch();
  const plain = () => h("div", { class: "av", "data-av": initials }, initials);
  const tme = (tg && tg.initDataUnsafe && tg.initDataUnsafe.user && tg.initDataUnsafe.user.photo_url) || "";
  const url = AV.url || (/^https:\/\/t\.me\//.test(tme) ? tme : "");
  if (!url) return plain();
  const img = h("img", { class: "av photo", "data-av": initials, src: url, alt: "" });
  img.addEventListener("error", () => img.replaceWith(plain()));
  return img;
}

// ---------- live server status (GET status) ----------
// Two states only: stable (green), or upgrading (blue) while a server or its
// tunnel is down. One map, the suggestion, each server, and the customer's
// own service; refreshed every few seconds while the page is in sight.
const ST = { data: null, err: "", timer: 0, root: null, sig: "", tick: 0 };
function stName(x) { return `${x.flag} ${x.name}`; }
function stMap(list) {
  const W = 340, n = list.length, H = n > 6 ? 300 : 260, cx = W / 2, cy = H / 2;
  const rx = n > 1 ? 122 : 0, ry = n > 1 ? (H / 2 - 44) : 0;
  const svg = s("svg", { viewBox: `0 0 ${W} ${H}`, class: "st-map", role: "img", "aria-label": "نقشهٔ سرورها" });
  for (let r = 34; r < 200; r += 34) svg.append(s("circle", { cx, cy, r: String(r), class: "st-orbit" }));
  const links = s("g", {}), dots = s("g", {});
  svg.append(links, dots);
  list.forEach((x, i) => {
    const a = -Math.PI / 2 + (2 * Math.PI * i) / Math.max(1, n);
    const nx = n === 1 ? cx : cx + rx * Math.cos(a), ny = n === 1 ? cy - 86 : cy + ry * Math.sin(a);
    const mx = (cx + nx) / 2 + (ny - cy) * 0.18, my = (cy + ny) / 2 - (nx - cx) * 0.18;
    const d = `M${cx} ${cy} Q ${mx.toFixed(1)} ${my.toFixed(1)} ${nx.toFixed(1)} ${ny.toFixed(1)}`;
    const g = s("g", { class: `st-route ${x.up ? "up" : "upg"}` });
    g.append(s("path", { d, class: "st-link base" }), s("path", { d, class: "st-link flow" }));
    if (x.up) {
      for (let k = 0; k < 2; k++) {
        const pk = s("circle", { r: "2.6", class: "st-packet" });
        pk.append(s("animateMotion", { dur: "2.4s", repeatCount: "indefinite", path: d, begin: `${(-k * 1.2 - i * 0.3).toFixed(1)}s` }));
        g.append(pk);
      }
    }
    links.append(g);
    const dot = s("g", { class: `st-node ${x.up ? "up" : "upg"} ${x.best ? "best" : ""}`, transform: `translate(${nx.toFixed(1)} ${ny.toFixed(1)})` });
    dot.append(s("circle", { r: "15", class: "halo" }), s("circle", { r: "9", class: "core" }));
    if (!x.up) dot.append(s("circle", { r: "13", class: "spin" }));
    const below = ny >= cy - 4 || n === 1;
    const t = s("text", { y: below ? "30" : "-21", "text-anchor": "middle", class: "st-label" }); t.textContent = stName(x);
    dot.append(t);
    dots.append(dot);
  });
  const hub = s("g", { class: "st-hub", transform: `translate(${cx} ${cy})` });
  hub.append(s("circle", { r: "26", class: "ring" }), s("circle", { r: "19", class: "core" }));
  const ic = s("path", { d: "M0 -10 l8 3 v5 c0 6 -8 10 -8 10 s-8 -4 -8 -10 v-5z", class: "mark" });
  hub.append(ic);
  svg.append(hub);
  return svg;
}
function stPill(x) {
  return x.up ? h("span", { class: "pill good" }, h("span", { class: "dot live" }), "پایدار")
    : h("span", { class: "pill upg" }, h("span", { class: "st-spin", "aria-hidden": "true" }), "در حال ارتقا");
}
function stDraw() {
  if (!ST.root) return;
  const d = ST.data;
  if (!d) { ST.root.replaceChildren(h("div", { class: "card skel st-skel" }), h("div", { class: "card skel" }), h("div", { class: "card skel" })); return; }
  const list = d.servers || [], ups = list.filter((x) => x.up).length, best = list.find((x) => x.best);
  const names = Object.fromEntries(list.map((x) => [x.id, stName(x)]));
  const sig = JSON.stringify([list, d.services]);
  if (sig === ST.sig && ST.root.childElementCount) { stClock(); return; } // nothing changed: the map keeps its motion
  ST.sig = sig;
  const head = h("div", { class: `card st-hero ${ups === list.length ? "" : "some"}` },
    h("div", { class: "st-top" },
      h("span", { class: "st-live" }, h("span", { class: "dot live" }), "زنده"),
      h("span", { class: "st-ago muted small" })),
    list.length ? stMap(list) : null,
    h("div", { class: "st-sum" }, list.length ? (ups === list.length ? `همهٔ ${num(list.length)} سرور پایدارند` : `${num(ups)} سرور پایدار، ${num(list.length - ups)} در حال ارتقا`) : "سروری برای نمایش نیست"));
  const out = [head];
  if (best) out.push(h("div", { class: "card st-best" }, h("div", { class: "st-best-ic" }, icon(IC.bolt)),
    h("div", {}, h("div", { class: "muted small" }, "پیشنهاد الان"), h("b", {}, stName(best))), h("span", { style: "flex:1" }), stPill(best)));
  const here = new Set((d.services || []).filter((v) => v.online && v.server).map((v) => v.server));
  if (list.length) out.push(h("div", { class: "section-title" }, "سرورها"), h("div", { class: "st-list" }, list.map((x) => h("div", { class: `card st-row ${x.up ? "" : "upg"}` },
    h("span", { class: "st-flag", "aria-hidden": "true" }, x.flag),
    h("div", { class: "st-name" }, h("b", {}, x.name), here.has(x.id) ? h("small", { class: "st-here" }, "شما الان اینجایید") : x.best ? h("small", { class: "muted" }, "پیشنهاد الان") : null),
    stPill(x)))));
  const svs = (d.services || []).filter((v) => v.active);
  if (svs.length) out.push(h("div", { class: "section-title" }, svs.length > 1 ? "سرویس‌های من" : "سرویس من"), ...svs.map((v) => h("div", { class: "card st-svc" },
    h("div", { class: "st-svc-top" }, h("b", {}, v.name), v.online ? h("span", { class: "pill good" }, h("span", { class: "dot live" }), names[v.server] ? `وصل به ${names[v.server]}` : "وصل") : h("span", { class: "pill" }, "وصل نیست")),
    h("div", { class: "st-svc-k" },
      h("div", {}, h("small", { class: "muted" }, "مصرف امروز"), h("b", {}, size(v.today))),
      h("div", {}, h("small", { class: "muted" }, "حجم مانده"), h("b", {}, v.left < 0 ? "نامحدود" : size(v.left))),
      h("div", {}, h("small", { class: "muted" }, "روز مانده"), h("b", {}, v.until ? num(Math.max(0, Math.ceil((v.until - Date.now() / 1000) / 86400))) : "از اولین اتصال"))))));
  out.push(h("p", { class: "muted small center" }, `هر ${num(d.every || 5)} ثانیه خودکار تازه می‌شود`));
  ST.root.replaceChildren(...out);
  stClock();
}
function stClock() {
  const el = ST.root && ST.root.querySelector(".st-ago");
  if (!el || !ST.data) return;
  const ago = Math.max(0, Math.round(Date.now() / 1000 - ST.got));
  el.textContent = ago < 2 ? "همین الان" : `${num(ago)} ثانیه پیش`;
}
async function stPoll() {
  clearTimeout(ST.timer); ST.timer = 0;
  if (tab !== "status") return;
  if (!document.hidden) {
    try { ST.data = await api("GET", "status"); ST.got = Date.now() / 1000; ST.err = ""; stDraw(); }
    catch (e) { if (!ST.data) { ST.root && ST.root.replaceChildren(h("div", { class: "card empty" }, h("p", {}, e.message))); } }
  }
  if (tab === "status") ST.timer = setTimeout(stPoll, ((ST.data && ST.data.every) || 5) * 1000);
}
setInterval(() => { if (tab === "status" && !document.hidden) stClock(); }, 1000);
document.addEventListener("visibilitychange", () => { if (!document.hidden && tab === "status") stPoll(); });
function statusView() {
  if (!ST.root) ST.root = h("div", { class: "st" });
  ST.sig = ""; stDraw();
  if (!ST.timer) setTimeout(stPoll, 0);
  return [h("div", { class: "st-head" }, h("h2", {}, "وضعیت سرورها"), btn("بازگشت", "ghost", () => setTab("services"))), ST.root];
}

// ---------- the store's look (applook.go; themes in app.css) ----------
// The first themes were only colours; a store that chose one has the
// default theme in that colour.
const LEGACY_COLORS = ["teal", "emerald", "rose", "coral"];
const ACCENTS = { teal: ["#22d3ee", "#3b82f6", "#fff"], emerald: ["#34d399", "#059669", "#fff"], rose: ["#fb7185", "#e11d48", "#fff"],
  coral: ["#fb923c", "#f43f5e", "#fff"], violet: ["#a78bfa", "#7c3aed", "#fff"], amber: ["#fbbf24", "#f97316", "#1a1000"] };
const HOME_DEFAULT = ["sky", "services", "wheel", "history", "trial", "links", "panel", "guide"].map((id) => ({ id, on: id !== "panel" }));
let lookPreview = null; // the look being edited (مدیریت ← ظاهر مینی‌اپ), worn live meanwhile
function storeLook() {
  const lk = Object.assign({ mode: "auto", accent: "", tabs: null, mid: "", home: null, links: [] }, (state && state.look) || {});
  let theme = (state && state.theme) || "";
  if (LEGACY_COLORS.includes(theme)) { if (!lk.accent) lk.accent = theme; theme = ""; }
  return { ...lk, theme, brand: (state && state.accent) || "" };
}
function curLook() {
  if (tab === "manage" && typeof M === "object" && M.view === "look" && lookPreview) return lookPreview;
  return storeLook();
}
// ---------- the "signature" theme (the hub's own store): a living page ----------
// liveBg draws a slow network of points and lines behind the page, with a
// packet now and then. It measures itself: a phone that cannot keep up gets
// fewer points, then none; it rests while the page is hidden or a sheet is
// open, and never starts with "reduce motion" or the light mode (dk_lite).
const liveBg = {
  on: false, cv: null, raf: 0, pts: [], pk: [], slow: 0, last: 0, n: 0,
  lite() { try { return localStorage.getItem("dk_lite") === "1"; } catch { return false; } },
  sync(want) {
    want = want && !this.lite() && !matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (want === this.on) return;
    this.on = want;
    if (!want) { cancelAnimationFrame(this.raf); if (this.cv) { this.cv.remove(); this.cv = null; } return; }
    this.cv = document.createElement("canvas"); this.cv.id = "livebg"; this.cv.setAttribute("aria-hidden", "true");
    document.body.prepend(this.cv);
    this.n = Math.min(34, Math.round((innerWidth * innerHeight) / 11000));
    this.size(); this.seed(); this.slow = 0; this.last = 0;
    this.raf = requestAnimationFrame((t) => this.frame(t));
  },
  size() { const d = Math.min(1.5, devicePixelRatio || 1); this.d = d; this.w = innerWidth; this.h = innerHeight; this.cv.width = this.w * d; this.cv.height = this.h * d; },
  seed() { this.pts = Array.from({ length: this.n }, () => ({ x: Math.random() * this.w, y: Math.random() * this.h, vx: (Math.random() - 0.5) * 0.22, vy: (Math.random() - 0.5) * 0.22 })); this.pk = []; },
  frame(t) {
    if (!this.on) return;
    this.raf = requestAnimationFrame((x) => this.frame(x));
    if (document.hidden || document.querySelector(".sheet-back")) { this.last = 0; return; }
    const dt = this.last ? t - this.last : 16; this.last = t;
    // Too slow for a while: fewer points, then stop for good on this phone.
    if (dt > 34) { if (++this.slow > 45) { this.slow = 0; this.n = Math.floor(this.n / 2); if (this.n < 10) { this.sync(false); return; } this.seed(); } } else if (this.slow > 0) this.slow--;
    const c = this.cv.getContext("2d"), d = this.d, k = Math.min(3, dt / 16);
    c.setTransform(d, 0, 0, d, 0, 0); c.clearRect(0, 0, this.w, this.h);
    const col = this.col || (this.col = getComputedStyle(document.documentElement).getPropertyValue("--ion").trim() || "#2de2e6");
    const P = this.pts, R = 118;
    for (const p of P) { p.x += p.vx * k; p.y += p.vy * k; if (p.x < -20) p.x = this.w + 20; if (p.x > this.w + 20) p.x = -20; if (p.y < -20) p.y = this.h + 20; if (p.y > this.h + 20) p.y = -20; }
    c.strokeStyle = col; c.fillStyle = col; c.lineWidth = 1;
    for (let i = 0; i < P.length; i++) for (let j = i + 1; j < P.length; j++) {
      const dx = P[i].x - P[j].x, dy = P[i].y - P[j].y, q = dx * dx + dy * dy;
      if (q < R * R) { c.globalAlpha = 0.16 * (1 - Math.sqrt(q) / R); c.beginPath(); c.moveTo(P[i].x, P[i].y); c.lineTo(P[j].x, P[j].y); c.stroke();
        if (this.pk.length < 5 && Math.random() < 0.0009 * k) this.pk.push({ a: i, b: j, t: 0 }); }
    }
    c.globalAlpha = 0.5; for (const p of P) { c.beginPath(); c.arc(p.x, p.y, 1.4, 0, 6.3); c.fill(); }
    for (const m of this.pk) { m.t += 0.012 * k; const a = P[m.a], b = P[m.b]; if (!a || !b) { m.t = 2; continue; }
      c.globalAlpha = 0.9 * Math.sin(Math.min(1, m.t) * Math.PI); c.beginPath(); c.arc(a.x + (b.x - a.x) * m.t, a.y + (b.y - a.y) * m.t, 2.2, 0, 6.3); c.fill(); }
    this.pk = this.pk.filter((m) => m.t < 1); c.globalAlpha = 1;
  },
};
addEventListener("resize", () => { if (liveBg.on) { liveBg.size(); liveBg.seed(); } });
function signature() { return !!state && curLook().theme === "signature"; }
// livingTheme: the hub's own living theme, and an exclusive store theme made
// in its likeness (ArdaVPN, exclusivetheme.go): the control room on the home
// page, the moving network behind it and the live card.
const LIVING = ["signature", "arda"];
function livingTheme() { return !!state && LIVING.includes(curLook().theme); }
// countUp runs a number up to its value when its page opens.
function countUp(el, to, draw, from) {
  if (matchMedia("(prefers-reduced-motion: reduce)").matches || !(to > 0)) return;
  const t0 = from || performance.now(), ms = 900;
  const step = (t) => { const x = Math.min(1, (t - t0) / ms), e = 1 - Math.pow(1 - x, 3); el.textContent = draw(to * e); if (x < 1 && el.isConnected) requestAnimationFrame(step); else el.textContent = draw(to); };
  step(performance.now());
}
// liveCard (signature): what the service does right now, and the servers on
// their map; read again every few seconds while the home page is in sight.
const LIVE = { timer: 0, line: null, map: null, sig: "" };
function liveText() {
  const d = HS.data; if (!d) return "در حال خواندن وضعیت…";
  const names = Object.fromEntries((d.servers || []).map((x) => [x.id, `${x.flag} ${x.name}`]));
  const v = (d.services || []).find((x) => x.active) || (d.services || [])[0];
  if (!v) return (d.servers || []).every((x) => x.up) ? "همهٔ سرورها پایدارند" : "وضعیت زندهٔ سرورها";
  return `${v.online ? (names[v.server] ? `وصل به ${names[v.server]}` : "وصل") : "الان وصل نیستید"} · مصرف امروز ${size(v.today || 0)}`;
}
function liveDraw() {
  if (LIVE.line) LIVE.line.textContent = liveText();
  const list = (HS.data && HS.data.servers) || [], sig = JSON.stringify(list);
  if (LIVE.map && sig !== LIVE.sig && list.length) { LIVE.sig = sig; LIVE.map.replaceChildren(stMap(list)); }
  crDraw();
}
async function livePoll() {
  clearTimeout(LIVE.timer); LIVE.timer = 0;
  if (tab !== "services" || !livingTheme()) return;
  if (!document.hidden) { try { const t0 = performance.now(); HS.data = await api("GET", "status"); CR.ms = Math.round(performance.now() - t0); liveDraw(); } catch {} }
  LIVE.timer = setTimeout(livePoll, Math.max(5, ((HS.data && HS.data.every) || 5) * 2) * 1000);
}
function liveCard() {
  LIVE.line = h("span", {}, liveText());
  LIVE.map = h("div", { class: "live-map" }); LIVE.sig = "";
  const card = h("div", { class: "card live2", role: "button", tabindex: "0", onclick: () => { tap(); setTab("status"); } },
    h("div", { class: "live2-top" }, h("span", { class: "live2-dot" }, h("i", {}), "زنده"), LIVE.line), LIVE.map);
  liveDraw();
  if (!LIVE.timer) LIVE.timer = setTimeout(livePoll, 50);
  return card;
}

// ---------- the control room: the hub's own home page (signature) ----------
// One core in the middle instead of cards: the volume left as an arc with
// the days as a second one, the servers around it in their live state (GET
// status; the one in use filled) and a sweep like a radar; under it, in the
// page, the way to connect and the four things people come for, three
// numbers and the week's use. The bottom bar is the same as on every page.
// The page is drawn again when data arrives, so everything that moves in
// starts from one clock (CR.t0): a second drawing goes on where the first
// was, and coming back to the page later shows it finished.
const CR = { t0: 0, ms: 0, sig: "", pill: null, nodes: null, links: null, today: null, ping: null };
function crOn() { return livingTheme() && tab === "services" && !!state && state.services.length > 0; }
function crDraw() {
  if (!CR.nodes || !CR.nodes.isConnected) return;
  const d = HS.data || {}, list = d.servers || [];
  const mine = (d.services || []).filter((x) => x.active);
  const v = mine.find((x) => x.online);
  const on = v ? v.server : "";
  const names = Object.fromEntries(list.map((x) => [x.id, x.name]));
  if (CR.pill) { CR.pill.className = `cr-pill ${v ? "on" : ""}`; CR.pill.replaceChildren(h("i", {}), v ? (names[on] ? `وصل · ${names[on]}` : "وصل") : "آماده"); }
  if (CR.today && d.services) CR.today.textContent = size(mine.reduce((a, x) => a + (x.today || 0), 0));
  if (CR.ping) CR.ping.textContent = CR.ms ? num(CR.ms) : "—";
  const sig = JSON.stringify(list) + on;
  if (sig === CR.sig) return;
  CR.sig = sig;
  const pick = list.length > 8 ? [...list.filter((x) => x.id === on), ...list.filter((x) => x.id !== on)].slice(0, 8) : list;
  const nodes = [], links = [], age = Math.round(performance.now() - CR.t0);
  pick.forEach((x, i) => {
    const deg = -70 + (360 * i) / pick.length, a = (deg * Math.PI) / 180;
    const cls = (x.id === on ? "on" : !x.up ? "down" : "") + (Math.sin(a) < -0.2 ? " up" : "");
    nodes.push(h("div", { class: `cr-node ${cls}`, style: `left:${(50 + (Math.cos(a) * 164 / 390) * 100).toFixed(2)}%;top:${(50 + (Math.sin(a) * 164 / 390) * 100).toFixed(2)}%;--d:${i * 70 - age}ms` },
      h("b", {}, x.flag || "•"), h("span", {}, x.up ? x.name : "در حال ارتقا")));
    const g = s("g", { transform: `rotate(${deg.toFixed(1)})`, class: `cr-link ${cls}` });
    g.append(s("line", { x1: "118", y1: "0", x2: "144", y2: "0" }));
    if (x.up) { const pk = s("circle", { r: cls === "on" ? "3" : "1.8", cy: "0", cx: "118" }); pk.style.animationDelay = `${-i * 0.37}s`; g.append(pk); }
    links.push(g);
  });
  CR.nodes.replaceChildren(...nodes); CR.links.replaceChildren(...links);
}
function controlRoom() {
  const now = Date.now() / 1000;
  const live = state.services.filter((sv) => sv.status === "active");
  const list = live.length ? live : state.services;
  const unl = list.some((sv) => sv.total < 0);
  const total = list.reduce((a, sv) => a + (sv.total > 0 ? sv.total : 0), 0);
  const left = list.reduce((a, sv) => a + (sv.total > 0 ? Math.max(0, sv.total - sv.used) : 0), 0);
  const share = unl ? 1 : left / Math.max(1, total);
  const ending = list.filter((sv) => sv.until > now).sort((x, y) => x.until - y.until)[0];
  const soon = ending ? Math.ceil((ending.until - now) / 86400) : null;
  const first = live[0] || state.services[0];
  const tone = !live.length || share < 0.1 ? "bad" : share < 0.25 || (soon !== null && soon <= 3) ? "warn" : "";
  const [big, unit] = unl ? ["∞", ""] : (() => { const t = size(left).split(" "); return [t[0], t.slice(1).join(" ")]; })();

  // The core.
  const svg = s("svg", { viewBox: "0 0 390 390", class: "cr-svg", "aria-hidden": "true" });
  const defs = s("defs", {}), lg = s("linearGradient", { id: "crg", x1: "0", y1: "0", x2: "1", y2: "1" });
  const st0 = s("stop", { offset: "0" }), st1 = s("stop", { offset: "1" }); st0.style.stopColor = "var(--ion)"; st1.style.stopColor = "var(--ion-2)";
  lg.append(st0, st1); defs.append(lg);
  const g = s("g", { transform: "translate(195 195)" });
  if (!CR.t0) CR.t0 = performance.now();
  const age = Math.round(performance.now() - CR.t0);
  const sweep = s("g", { class: "cr-sweep" });
  sweep.style.animationDelay = `${-(Math.round(performance.now()) % 5200)}ms`; // the sweep goes on from where it was
  sweep.append(s("path", { d: "M0 0 L150 0 A150 150 0 0 0 106 -106 Z" }), s("line", { x1: "0", y1: "0", x2: "150", y2: "0" }));
  CR.links = s("g", {});
  const ticks = s("g", { class: "cr-ticks" });
  for (let i = 0; i < 60; i++) ticks.append(s("line", { x1: "0", y1: "-122", x2: "0", y2: i % 5 ? "-118" : "-115", transform: `rotate(${i * 6})`, class: i % 5 ? "" : "big" }));
  const arc = (r, cls, part, wait) => {
    const c = 2 * Math.PI * r, el = s("circle", { r: String(r), class: cls, transform: "rotate(-90)", "stroke-dasharray": `${c}`, "stroke-dashoffset": String(c * (1 - Math.max(0, Math.min(1, part)))) });
    el.style.setProperty("--c", String(c)); el.style.animationDelay = `${wait - age}ms`;
    return el;
  };
  g.append(s("circle", { r: "176", class: "cr-o1" }), s("circle", { r: "150", class: "cr-o2" }), sweep, CR.links,
    s("circle", { r: "112", class: "cr-hole" }), s("circle", { r: "104", class: "cr-track" }), arc(104, "cr-vol", share, 0),
    s("circle", { r: "89", class: "cr-track2" }), arc(89, "cr-day", soon === null ? 1 : Math.min(1, soon / 30), 150), ticks);
  svg.append(defs, g);
  const numB = h("b", {}, big);
  if (!unl && age < 900) countUp(numB, left, (v) => size(v).split(" ")[0], CR.t0);
  CR.nodes = h("div", { class: "cr-nodes" }); CR.sig = "";
  // ArdaVPN's core: its ninja watches from the middle, the visor lit.
  const ninja = curLook().theme === "arda" ? h("div", { class: "cr-ninja", "aria-hidden": "true" }, h("img", { src: "arda.webp", alt: "" }), h("i", {})) : null;
  const core = h("div", { class: `cr-core ${tone}` },
    svg, ninja, CR.nodes,
    h("div", { class: "cr-mid" }, h("small", {}, unl ? "حجم" : "حجم مانده"), numB, h("em", {}, unl ? "نامحدود" : `${unit} از ${size(total)}`)));

  // Three numbers: the days, today, and the round trip to the hub.
  CR.today = h("b", {}, "—"); CR.ping = h("b", { class: "ltr" }, "—");
  const cell = (b, t) => h("div", {}, b, h("small", {}, t));
  const read = h("div", { class: "cr-read" },
    cell(h("b", {}, soon !== null ? `${num(soon)} روز` : first.until === 0 && first.days_on_use ? `${num(first.days_on_use)} روز` : first.until > 0 ? "تمام" : "∞"), soon !== null ? "تا پایان" : first.until === 0 && first.days_on_use ? "از اولین اتصال" : "انقضا"),
    cell(CR.today, "مصرف امروز"), cell(CR.ping, hubStore() ? "پینگ تا دارک (ms)" : "پینگ (ms)"));

  // The week.
  const week = [0, 0, 0, 0, 0, 0, 0];
  let hasDays = false;
  for (const sv of list) if (sv.days && sv.days.length) { hasDays = true; sv.days.slice(-7).forEach((x, i) => { week[i] += x; }); }
  const used7 = week.reduce((a, b) => a + b, 0), top = Math.max(1, ...week);
  CR.pill = h("button", { class: "cr-pill", "aria-label": "وضعیت سرورها", onclick: () => { tap(); setTab("status"); } });
  const acts = crActions(first);
  const out = [h("div", { class: "cr-card" }, h("div", { class: "cr-card-h" }, CR.pill, h("span", { class: "cr-chip ltr" }, first.email)), core, acts[0]), acts[1], read];
  if (hasDays) out.push(h("div", { class: "cr-week" },
    h("div", { class: "cr-week-h" }, h("span", {}, `مصرف ۷ روز · ${size(used7)}`), h("em", {}, h("i", {}), "زنده")),
    h("div", { class: "cr-bars", "aria-hidden": "true" }, week.map((x, i) => h("i", { class: i === 6 ? "now" : "", style: `--h:${Math.max(7, Math.round((x / top) * 100))}%;--d:${400 + i * 45 - age}ms` })))));
  if (!LIVE.timer) LIVE.timer = setTimeout(livePoll, 50);
  setTimeout(crDraw, 0);
  return out;
}
// controlRoomEmpty: the control room before the first service — the same
// core with the servers live around it and the sweep, the welcome in the
// middle, the way to the plans (and the free trial), and a field for a
// subscription bought elsewhere.
function controlRoomEmpty() {
  const svg = s("svg", { viewBox: "0 0 390 390", class: "cr-svg", "aria-hidden": "true" });
  const g = s("g", { transform: "translate(195 195)" });
  if (!CR.t0) CR.t0 = performance.now();
  const sweep = s("g", { class: "cr-sweep" });
  sweep.style.animationDelay = `${-(Math.round(performance.now()) % 5200)}ms`;
  sweep.append(s("path", { d: "M0 0 L150 0 A150 150 0 0 0 106 -106 Z" }), s("line", { x1: "0", y1: "0", x2: "150", y2: "0" }));
  CR.links = s("g", {});
  const ticks = s("g", { class: "cr-ticks" });
  for (let i = 0; i < 60; i++) ticks.append(s("line", { x1: "0", y1: "-122", x2: "0", y2: i % 5 ? "-118" : "-115", transform: `rotate(${i * 6})`, class: i % 5 ? "" : "big" }));
  g.append(s("circle", { r: "176", class: "cr-o1" }), s("circle", { r: "150", class: "cr-o2" }), sweep, CR.links,
    s("circle", { r: "112", class: "cr-hole" }), s("circle", { r: "104", class: "cr-track cr-idle" }), s("circle", { r: "89", class: "cr-track2" }), ticks);
  svg.append(g);
  const ninja = curLook().theme === "arda" ? h("div", { class: "cr-ninja", "aria-hidden": "true" }, h("img", { src: "arda.webp", alt: "" }), h("i", {})) : null;
  CR.nodes = h("div", { class: "cr-nodes" }); CR.sig = ""; CR.today = null; CR.ping = null;
  const core = h("div", { class: "cr-core" }, svg, ninja, CR.nodes,
    h("div", { class: "cr-mid" }, h("small", {}, "خوش آمدید"), h("b", { class: "cr-hi" }, "آماده‌اید"), h("em", {}, "هنوز سرویسی ندارید")));
  CR.pill = h("button", { class: "cr-pill", "aria-label": "وضعیت سرورها", onclick: () => { tap(); setTab("status"); } });
  const input = h("input", { placeholder: "https://…/sub/…", "aria-label": "لینک اشتراک", dir: "ltr" });
  const act = (label, ic, fn) => h("button", { class: "cr-act", onclick: () => { tap(); fn(); } }, icon(IC[ic]), h("span", {}, label));
  const open = (url) => { try { tg.openLink(url); } catch { location.href = url; } };
  const out = [
    h("div", { class: "cr-card" }, h("div", { class: "cr-card-h" }, CR.pill, h("span", { class: "cr-chip" }, state.title || "")), core,
      h("button", { class: "cr-go", onclick: () => { tap(); setTab("shop"); } }, h("span", {}, icon(IC.bolt), "دیدن پلن‌ها"))),
    h("div", { class: "cr-acts" },
      act("سرورها", "globe", () => setTab("status")),
      act("راهنما", "book", () => setTab("guide")),
      act("پشتیبانی", "chat", () => (state.support ? open(state.support) : openBot()))),
    h("div", { class: "card" }, h("b", {}, "سرویس دارید؟"), h("p", { class: "muted small" }, "لینک اشتراکش را بگذارید تا اینجا دیده شود."),
      h("div", { class: "field" }, input, btn("اتصال", "", () => link(input.value), "link")))];
  if (!LIVE.timer) LIVE.timer = setTimeout(livePoll, 50);
  setTimeout(crDraw, 0);
  return out;
}

// crActions: the way to connect and the four things people come for, in the
// page under the core.
function crActions(first) {
  const open = (url) => { try { tg.openLink(url); } catch { location.href = url; } };
  const act = (label, ic, fn) => h("button", { class: "cr-act", onclick: () => { tap(); fn(); } }, icon(IC[ic]), h("span", {}, label));
  return [
    h("button", { class: "cr-go", onclick: () => { tap(); connect(first); } }, h("span", {}, icon(IC.qr), "اتصال و QR")),
    h("div", { class: "cr-acts" },
      state.products.length ? act("تمدید", "renew", () => renew(first)) : null,
      act("کپی لینک", "copy", () => copy(first.sub_url)),
      act("راهنما", "book", () => setTab("guide")),
      act("پشتیبانی", "chat", () => (state.support ? open(state.support) : openBot())))];
}

// onColor is the text colour for a button filled with a..b: dark on light
// colours (yellow, mint), white on dark ones.
function onColor(a, b) {
  const lum = (hex) => {
    const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
    return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
  };
  const l = (lum(a) + lum(b || a)) / 2;
  return l > 0.3 ? "#07130f" : "#ffffff";
}
function applyLook(L) {
  const root = document.documentElement;
  for (const c of [...root.classList]) if (c.startsWith("th-")) root.classList.remove(c);
  if (L.theme) root.classList.add("th-" + L.theme);
  // The hub's own living theme is always dark.
  const um = lookPreview ? "" : userScheme(), mode = um || L.mode;
  // So is an exclusive store theme made for the night (exclusivetheme.go).
  root.classList.toggle("light", L.theme !== "signature" && L.theme !== "arda" && (mode === "light" || (mode !== "dark" && !!tg && tg.colorScheme === "light")));
  liveBg.col = ""; liveBg.sync(LIVING.includes(L.theme) && !crOn());
  const st = root.style;
  for (const p of ["--ion", "--ion-2", "--on-ion"]) st.removeProperty(p);
  let acc = ACCENTS[L.accent];
  const brand = /^#[0-9a-f]{6}$/i.test(L.brand || "") ? L.brand : "";
  // The shop's own colour: when asked for, or on the default theme with no other.
  if (!acc && brand && (L.accent === "brand" || (!L.accent && !L.theme))) acc = [brand, brand, "#fff"];
  if (acc) acc = [acc[0], acc[1], onColor(acc[0], acc[1])]; // text on the colour must stay readable
  if (acc) { st.setProperty("--ion", acc[0]); st.setProperty("--ion-2", acc[1]); st.setProperty("--on-ion", acc[2]); }
  else {
    // A theme's own colours: the same check, so no theme has pale text on a pale button.
    const cs = getComputedStyle(root), a = cs.getPropertyValue("--ion").trim(), b2 = cs.getPropertyValue("--ion-2").trim();
    if (/^#[0-9a-f]{6}$/i.test(a) && /^#[0-9a-f]{6}$/i.test(b2 || a)) st.setProperty("--on-ion", onColor(a, b2 || a));
  }
  // Telegram's own bar and background follow the page.
  const bg = getComputedStyle(root).getPropertyValue("--bg").trim();
  if (tg && /^#[0-9a-f]{6}$/i.test(bg) && bg !== applyLook.bg) {
    applyLook.bg = bg;
    try { tg.setHeaderColor(bg); tg.setBackgroundColor(bg); if (tg.setBottomBarColor) tg.setBottomBarColor(bg); } catch {}
  }
}
if (tg && tg.onEvent) tg.onEvent("themeChanged", () => { if (state) applyLook(curLook()); });
// openOut opens a link the store added: Telegram's own inside Telegram.
function openOut(u) {
  try { if (/^https:\/\/t\.me\//i.test(u) || /^tg:/i.test(u)) tg.openTelegramLink(u); else tg.openLink(u); } catch { location.href = u; }
}
function linkIcon(u) {
  if (/^https:\/\/t\.me\/|^tg:/i.test(u)) return "M22 2 11 13M22 2l-7 20-4-9-9-4z";
  if (/instagram\.com/i.test(u)) return "M4 4h16v16H4zM12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM17.5 6.5h.01";
  if (/youtube\.com|youtu\.be/i.test(u)) return "M2 7a3 3 0 0 1 3-3h14a3 3 0 0 1 3 3v10a3 3 0 0 1-3 3H5a3 3 0 0 1-3-3zM10 9l5 3-5 3z";
  return IC.globe;
}
function linksCard() {
  const ls = curLook().links || [];
  if (!ls.length) return null;
  return h("div", { class: "links-row" }, ls.map((l) => h("button", { class: "link-tile", onclick: () => { tap(); openOut(l.url); } },
    h("span", { class: "link-ic" }, icon(linkIcon(l.url))), h("span", {}, l.title))));
}

function render() {
  if (!state) { // management only (the store is closed)
    app.replaceChildren(h("header", { class: "hello" }, h("div", { class: "av" }, (role.first_name || "D").slice(0, 1)),
      h("div", { class: "hello-t" }, h("p", {}, role.first_name ? `سلام ${role.first_name} 👋` : "سلام 👋"), h("h1", {}, "مدیریت"))),
      h("div", { class: "view" }, ...manageView()));
    tabs.hidden = true;
    return;
  }
  // The store wears its look: theme, light or dark, colour (and its logo below).
  applyLook(curLook());
  const head = tab === "set" ? "" : helloHead();
  const body = tab === "manage" && role.manage && typeof manageView === "function" ? manageView() : ({ services, svcs: svcsView, shop, wheel: wheelPage, set: setView, wallet, panel: panelView, guide: guideView, status: statusView }[tab] || services)();
  const enter = render.last !== tab; render.last = tab; // a new tab slides in; a refresh of the same tab does not
  // A refresh of the same tab (data arriving in the background) keeps the
  // page where it is: same scroll, no entrance animations played again.
  const y = window.scrollY;
  app.classList.toggle("quiet", !enter);
  app.replaceChildren(head, state.announce ? h("div", { class: "announce" }, state.announce) : "", h("div", { class: `view ${enter ? "enter" : ""}` }, ...body));
  if (!enter && y > 0) window.scrollTo({ top: y });
  tabs.hidden = false;
  layoutTabs();
  // The support chat has its own bar at the bottom (desk.js).
  document.documentElement.classList.toggle("desk-chat", tab === "manage" && typeof M === "object" && M.view === "ticket");
  const mv = typeof M === "object" ? M.view : "";
  const cur = (id) => (id.startsWith("m:") ? tab === "manage" && (id === "m:" + mv || (id === "m:more" && !["dash", "users", "inbox"].includes(mv))) : id === (onBar(tab) ? tab : "set"));
  for (const b of tabs.querySelectorAll("button")) b.setAttribute("aria-current", cur(b.dataset.tab) ? "page" : "false");
}

function setTab(t) {
  if (t === "panel") { SHOP.kind = "panel"; t = "shop"; } else if (t === "shop") SHOP.kind = "cfg"; // the reseller offer is the shop's second half
  if (!onBar(t) && onBar(tab) && tab !== "manage") setTab.from = tab; // a page off the bar goes back to where it was opened
  if (role.manage && state) modeKeep(t === "manage" ? "sell" : "use");
  tab = t; render(); window.scrollTo({ top: 0 }); syncBack(); if (t === "manage") setTimeout(() => tour("manage"), 400);
}
tabs.addEventListener("click", (e) => {
  const b = e.target.closest("button[data-tab]"); if (!b) return;
  try { tg.HapticFeedback.selectionChanged(); } catch {}
  const t = b.dataset.tab;
  if (t === "m:new") { createSheet(); return; }
  if (t.startsWith("m:")) { if (tab !== "manage") { tab = "manage"; } mSet(t.slice(2)); return; }
  setTab(t);
});

// loadManage brings in the management screens (managers only).
// The three scripts download together and run in order (async = false), so a
// manager does not wait for them one after another. Asked for once.
function loadManage() {
  if (loadManage.p) return loadManage.p;
  return (loadManage.p = new Promise((res) => {
    const css = document.createElement("link"); css.rel = "stylesheet"; css.href = asset("manage.css"); document.head.append(css);
    const files = ["manage.js", "manage2.js", "desk.js", "room.js"]; // manage2.js: credit, sellers, bot, cards, plans, reports; desk.js: support; room.js: the owner's control room
    let left = files.length;
    for (const f of files) {
      const js = document.createElement("script"); js.async = false; js.src = asset(f);
      js.onload = js.onerror = () => { if (!--left) res(); };
      document.head.append(js);
    }
  }));
}
// A manager's phone remembers it is one, so its screens start loading with
// the very first request instead of after the answer to it.
const mgrSeen = () => { try { return localStorage.getItem("dk_mgr") === "1"; } catch { return false; } };
const mgrKeep = (on) => { try { on ? localStorage.setItem("dk_mgr", "1") : localStorage.removeItem("dk_mgr"); } catch {} };

async function load(first = true) {
  // The first opening asks for the role and the account together (they were
  // one after the other), and a known manager's screens with them.
  let me1 = null;
  if (first) {
    me1 = api("GET", "me"); me1.catch(() => {});
    if (mgrSeen()) loadManage();
    try { role = await api("GET", "role"); } catch { role = { manage: false, store: true }; }
    mgrKeep(!!role.manage);
    if (role.manage) {
      await loadManage();
      if (new URLSearchParams(location.search).get("m") === "1" || !role.store || modeLast() === "sell") tab = "manage";
      if (new URLSearchParams(location.search).get("v") === "setup" && typeof M === "object") { tab = "manage"; M.view = "setup"; }
      const qv = new URLSearchParams(location.search);
      if (qv.get("v") === "tickets" && typeof M === "object") { tab = "manage"; M.view = "tickets"; }
      if (qv.get("v") === "ticket" && +qv.get("id") > 0 && typeof D === "object") { tab = "manage"; M.view = "ticket"; D.id = +qv.get("id"); }
      if (!role.store) { state = null; render(); return; }
    }
  }
  if (first && new URLSearchParams(location.search).get("v") === "status") tab = "status";
  try { state = await (me1 || api("GET", "me")); render(); syncBack(); if (first) { loadPanels(); loadWheel(); } if (tab !== "status") setTimeout(() => tour(tab === "manage" ? "manage" : "shop"), 600); }
  catch (e) {
    if (!first) { toast(e.message); return; }
    if (role.manage) { state = null; tab = "manage"; render(); return; }
    const msg = e.status === 401 ? "این صفحه را از داخل ربات تلگرام باز کنید." : e.status === 503 ? "فروشگاه فعلاً بسته است." : e.message;
    app.replaceChildren(h("div", { class: "error-page" }, h("div", { class: "glow-mark" }, icon(IC.shield)), h("h1", {}, "Dark VPN"), h("p", {}, msg)));
  }
}
load();
