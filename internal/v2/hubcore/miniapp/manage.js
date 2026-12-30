"use strict";
// Management inside the Mini App (resellers, their bot admins, the owner):
// dashboard, clients (create in one tap, renew, on/off, delete, link/QR,
// daily cap, bulk), orders and top-ups with receipts. Loaded only for
// managers; uses the helpers of app.js (h, icon, btn, sheet, api, …).

const M = { home: null, view: "dash", filter: "", q: "", list: [], count: 0, pick: null, inbox: [] };
const MIC = {
  home: "M3 11l9-8 9 8M5 10v10h14V10",
  users: "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75",
  inbox: "M22 12h-6l-2 3h-4l-2-3H2M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z",
  plus: "M12 5v14M5 12h14",
  power: "M18.36 6.64a9 9 0 1 1-12.73 0M12 2v10",
  trash: "M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6",
  share: "M4 12v8h16v-8M16 6l-4-4-4 4M12 2v13",
  panel: "M3 3h18v18H3zM3 9h18M9 21V9",
  check: "M20 6 9 17l-5-5",
  x: "M18 6 6 18M6 6l12 12",
  gauge: "M12 14l4-4M3.34 19a10 10 0 1 1 17.32 0",
  note: "M4 4h16v16H4zM8 9h8M8 13h6",
  grid: "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z",
  pen: "M12 20h9M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4z",
};
Object.assign(IC, MIC); // btn() takes icon names from IC
const mic = (k) => icon(IC[k]);

const daysLeft = (u) => Math.max(0, Math.ceil((u - Date.now() / 1000) / 86400));
const gbOf = (b) => (b < 0 ? "∞" : num(Math.round((b / 2 ** 30) * 10) / 10));
const stLabel = { active: ["good", "فعال"], soon: ["warn", "رو به اتمام"], ended: ["bad", "تمام شده"], off: ["", "خاموش"], waiting: ["", "منتظر اتصال"] };
const roleFa = { owner: "مالک", manager: "مدیر", sales: "فروش", support: "پشتیبانی" };
const roleLabel = (r) => (String(r || "").startsWith("custom:") ? "دسترسی سفارشی" : roleFa[r] || r);
const can = (k) => !!(M.home && M.home.can && M.home.can[k]);

async function mLoad(view) {
  try {
    M.home = await api("GET", "m/home");
    if (view) M.view = view;
    await mRefresh();
  } catch (e) { toast(e.message); }
}

async function mRefresh() {
  if (M.view === "users") {
    const r = await api("GET", `m/clients?f=${encodeURIComponent(M.filter)}&q=${encodeURIComponent(M.q)}`);
    M.list = r.clients || []; M.count = r.count || 0;
  } else if (M.view === "inbox" && can("orders")) {
    M.inbox = await api("GET", "m/inbox");
  } else if (typeof m2Fetch === "function") {
    await m2Fetch(M.view);
  }
  render();
}

function mSet(view, filter) {
  M.view = view;
  if (filter !== undefined) M.filter = filter;
  M.pick = null;
  try { tg.HapticFeedback.selectionChanged(); } catch {}
  mRefresh().catch((e) => toast(e.message));
  window.scrollTo({ top: 0 });
  if (typeof syncBack === "function") setTimeout(syncBack, 0);
}

// Manage is the tab's content (app.js calls it from render()).
function manageView() {
  if (!M.home) { mLoad(); return [h("div", { class: "boot" }, h("span", { class: "spinner" }))]; }
  const p = M.home.pending || {};
  const inboxN = (p.orders || 0) + (p.topups || 0) + (p.panels || 0);
  const more = typeof M2V === "object";
  const seg = h("div", { class: "seg", role: "tablist" },
    segBtn("dash", "داشبورد", "home"),
    segBtn("users", "کانفیگ‌ها", "users"),
    can("orders") ? segBtn("inbox", inboxN ? `صندوق (${num(inboxN)})` : "صندوق", "inbox") : null,
    more ? segBtn("more", M.home.tickets ? `بیشتر (${num(M.home.tickets)})` : "بیشتر", "grid", !["dash", "users", "inbox"].includes(M.view)) : null);
  const body = M.view === "users" ? usersView() : M.view === "inbox" ? inboxView() : more && M2V[M.view] ? M2V[M.view]() : dashView();
  // With the store open, the bottom bar carries these (layoutTabs in app.js).
  return [panelSwitch(), state ? null : seg, ...body].filter(Boolean);
}

// panelSwitch: an account with several panels picks the one it works on
// (the bot follows the same pick).
function panelSwitch() {
  const ps = M.home.panels;
  if (!ps || ps.length < 2) return null;
  const cur = ps.find((p) => p.id === M.home.panel) || ps[0];
  const label = (p) => (p.name && p.name !== p.id ? p.name : p.id);
  return h("button", { class: "pswitch", onclick: () => panelSheet(ps, cur) },
    mic("panel"), h("span", { class: "pswitch-t" }, h("small", {}, `پنل فعال (${num(ps.length)} پنل)`), h("b", {}, label(cur))), h("span", { class: "pswitch-go" }, "تعویض"));
}
function panelSheet(ps, cur) {
  const close = sheet(h("h2", {}, "پنل‌های من"),
    h("p", { class: "muted small" }, "پنلی را که می‌خواهید با آن کار کنید انتخاب کنید. ربات هم روی همان پنل می‌رود."),
    h("div", { class: "ulist" }, ps.map((p) => h("button", { class: `urow ${p.id === cur.id ? "on" : ""}`, onclick: async () => {
      if (p.id === cur.id) { close(); return; }
      try {
        await api("POST", "m/panel", { id: p.id });
        close(); haptic("success");
        M.home = null; M.view = "dash"; M.pick = null; M.list = []; M.inbox = [];
        if (typeof m2Reset === "function") m2Reset();
        render(); window.scrollTo({ top: 0 });
      } catch (e) { toast(e.message); }
    } },
      h("div", { class: "u-main" }, h("b", {}, p.name && p.name !== p.id ? p.name : p.id), h("small", { class: "muted" }, `${p.id} · ${roleLabel(p.role)}`)),
      p.id === cur.id ? h("span", { class: "pill good" }, "فعال") : h("span", { class: "muted" }, "←")))));
}
function segBtn(v, label, ic, on) {
  on = on || M.view === v;
  return h("button", { class: on ? "on" : "", role: "tab", "aria-selected": on ? "true" : "false", onclick: () => mSet(v) }, mic(ic), h("span", {}, label));
}

// ---------- dashboard ----------
// dashView: what matters first. The credit (the hub's owner: the month's
// income) with how long it lasts, three numbers, the things waiting for an
// answer, making a user, and shortcuts.
const DASH = { owed: null, asked: false, st: null, stAsked: false };
function dashView() {
  const d = M.home, st = d.stats || {}, out = [];
  const f = d.forecast, mo = d.month || {};
  if (d.owner && typeof roomEntry === "function") out.push(roomEntry()); // the owner's control room (room.js)
  if (d.trial) {
    const t = d.trial, left = t.end ? t.end - Date.now() / 1000 : 0;
    const when = !t.end ? "" : left < 86400 ? `${num(Math.max(1, Math.ceil(left / 3600)))} ساعت` : `${num(Math.ceil(left / 86400))} روز`;
    out.push(h("div", { class: `card trialbar ${t.frozen ? "bad" : left < 86400 && t.end ? "warn" : ""}` },
      h("div", {}, h("b", {}, t.frozen ? "⛔️ مهلت پنل تستی تمام شد" : `🎁 پنل تستی${when ? `، ${when} مانده` : ""}`),
        h("p", { class: "muted small" }, t.frozen ? "کانفیگ‌ها خاموش‌اند و ساخت و تمدید قفل است. با یک شارژ، همه‌چیز همان لحظه برمی‌گردد." : "با اولین شارژ، همین پنل با همهٔ کانفیگ‌هایش دائمی می‌شود.")),
      can("credit") ? btn("شارژ و دائمی کردن", "primary", () => mSet("wallet"), "wallet") : null));
  }
  // The big card: what the panel has left (a reseller) or earned (the owner),
  // with the one thing done from here.
  const low = !d.owner && f && f.days_left >= 0 && f.days_left <= 3;
  const td = d.today || {};
  const who = h("p", { class: "rcard-who" }, d.name || "", h("span", {}, roleLabel(d.role)));
  if (d.owner) {
    out.push(h("div", { class: "rcard" }, h("i", { class: "mbig-glow", "aria-hidden": "true" }),
      h("div", { class: "rcard-h" }, h("small", {}, "درآمد این ماه"), can("reports") && typeof M2V === "object" ? h("button", { class: "rcard-go", onclick: () => { tap(); mSet("report"); } }, icon(IC.chart), "گزارش") : null),
      h("h2", {}, toman(mo.toman || 0), h("span", {}, " تومان")),
      h("p", {}, `${num(mo.orders || 0)} سفارش · فروش ${size((mo.sold || 0) + (mo.used || 0))} · امروز ${toman(d.toman_today || 0)} تومان`), who));
  } else {
    const cr = gbSize(d.credit || 0).split(" ");
    out.push(h("div", { class: `rcard ${low ? "bad" : ""}` }, h("i", { class: "mbig-glow", "aria-hidden": "true" }),
      h("div", { class: "rcard-h" }, h("small", {}, d.usage_billing ? "اعتبار مصرفی (ترافیک)" : "اعتبار پنل"),
        can("credit") ? h("button", { class: "rcard-go", onclick: () => { tap(); mSet("wallet"); } }, icon(IC.bolt), "شارژ") : null),
      h("h2", {}, cr[0], h("span", {}, ` ${cr.slice(1).join(" ")}${d.units ? ` + ${num(d.units)} واحد نامحدود` : ""}`)),
      f && f.days_left >= 0 ? h("p", {}, `${d.usage_billing ? "مصرف" : "فروش"} این هفته ${size(f.daily_bytes)} در روز · حدود `,
        h("b", {}, f.days_left < 1 ? "کمتر از یک روز" : `${num(Math.floor(f.days_left))} روز`), " کافی است") : null,
      f && f.days_left >= 0 ? h("div", { class: "rcard-bar", "aria-hidden": "true" }, h("i", { style: `--w:${Math.max(4, Math.min(100, Math.round((f.days_left / 30) * 100)))}%` })) : null,
      f && f.package ? h("p", { class: "dim" }, `پیشنهاد شارژ برای یک ماه: ${f.package.name} (${num(f.package.gb)} گیگ)`) : null, who));
  }
  // Four shortcuts to the pages used most.
  const c0 = d.can || {}, more = typeof M2V === "object", special = more && !d.owner && !!d.resale;
  const ib = (v, label, ic, tone) => h("button", { class: "ib2", onclick: () => { tap(); mSet(v); } }, h("i", { class: tone }, icon(ic)), h("span", {}, label));
  const ibs = [
    !d.owner && c0.credit && more ? ib("wallet", "شارژ", IC.bolt, "gold") : null,
    // A special reseller (it sells panels): its own resellers first.
    special ? h("button", { class: "ib2", onclick: () => { tap(); M2.sellNew = true; mSet("resale"); } }, h("i", { class: "teal" }, icon(IC.plus)), h("span", {}, "ساخت نماینده")) : null,
    special ? ib("resale", "نماینده‌های من", IC.users, "pink") : null,
    c0.sellers && !d.sub_seller && more && !special ? ib("sellers", d.owner ? "نماینده‌ها" : "زیرمجموعه‌ها", IC.users, "pink") : null, // a special reseller finds it in the settings
    c0.bot && !d.owner && more ? ib("bot", "ربات من", IC.bot, "teal") : null,
    c0.plans && more ? ib("plans", "پلن و قیمت", IC.tag, "violet") : null,
    c0.reports && more ? ib("report", "گزارش", IC.chart, "blue") : null,
    c0.settings && d.owner && more ? ib("broadcast", "پیام همگانی", IC.send, "teal") : null,
    c0.tickets && more ? ib("tickets", "تیکت‌ها", IC.chat, "blue") : null,
  ].filter(Boolean).slice(0, 4);
  if (ibs.length > 1) out.push(h("div", { class: "ibs2" }, ibs));
  // Four numbers.
  if (d.owner && !DASH.asked) {
    DASH.asked = true;
    api("GET", "m/report/reps?days=30").then((r) => { DASH.owed = r; if (tab === "manage" && M.view === "dash") render(); }).catch(() => {});
  }
  const tile = (ic, tone, val, label, fn) => h(fn ? "button" : "div", { class: "tile2m", onclick: fn ? () => { tap(); fn(); } : null },
    h("i", { class: tone }, icon(ic)), h("span", {}, h("b", {}, val), h("small", {}, label)));
  const sold = d.usage_billing ? td.used || 0 : td.sold || 0, owed = DASH.owed ? shortToman(DASH.owed.owed || 0) : ["…", ""];
  const inc = shortToman(d.toman_today || 0);
  out.push(h("div", { class: "tiles2m" },
    tile("M2.5 9a14 14 0 0 1 19 0M6 12.700a9 9 0 0 1 12 0M9.300 16.200a4 4 0 0 1 5.400 0M12 19.500h.010", "green", num(st.online || 0), `آنلاین از ${num(st.active || 0)}`, () => mSet("users", "online")),
    d.owner
      ? tile(IC.users, "gold", `${owed[0]} ${owed[1].replace(" تومان", "")}`.trim(), "طلب از نماینده‌ها", more ? () => mSet("sellers") : null)
      : tile("M3 12h4l3-8 4 16 3-8h4", "blue", size(sold), d.usage_billing ? "مصرف امروز" : "فروش امروز", () => mSet("users", "")),
    tile("M9 15A6 6 0 1 0 9 3a6 6 0 0 0 0 12zM14.500 10a6 6 0 1 1-4.500 9.800", "gold", `${inc[0]} ${inc[1].replace(" تومان", "")}`.trim(), "درآمد امروز", can("reports") && more ? () => mSet("report") : null),
    tile("M12 4 2.500 20h19zM12 10v4.500M12 17.500v.100", st.soon ? "orange" : "muted", num(st.soon || 0), "رو به اتمام", () => mSet("users", "soon"))));
  // The hub's servers at a glance.
  if (d.owner) {
    if (!DASH.stAsked) { DASH.stAsked = true; api("GET", "status").then((r) => { DASH.st = r; if (tab === "manage" && M.view === "dash") render(); }).catch(() => {}); }
    const list = (DASH.st && DASH.st.servers) || [];
    if (list.length) {
      const ups = list.filter((x) => x.up).length;
      out.push(h("div", { class: "card msrv" },
        h("div", { class: "row between" }, h("small", { class: "muted" }, "سرورها"), h("b", {}, ups === list.length ? `همهٔ ${num(ups)} سرور پایدار` : `${num(ups)} پایدار · ${num(list.length - ups)} در حال ارتقا`)),
        h("div", { class: "msrv-row" }, list.map((x) => h("i", { class: x.up ? "" : "upg", title: x.name }, x.flag)))));
    }
  }
  // What waits for an answer.
  const pend = d.pending || {};
  const pendN = (pend.orders || 0) + (pend.topups || 0) + (pend.panels || 0);
  const todo = (n, title, sub, fn, tone) => h("button", { class: "todo2", onclick: () => { tap(); fn(); } },
    h("span", { class: `todo2-n ${tone || ""}` }, num(n)), h("span", { class: "todo2-t" }, h("b", {}, title), h("small", {}, sub)), h("span", { class: "todo2-go", "aria-hidden": "true" }, "‹"));
  const todos = [
    can("orders") && pendN ? todo(pendN, "پرداخت منتظر تأیید", [pend.orders ? `${num(pend.orders)} سفارش` : "", pend.topups ? `${num(pend.topups)} شارژ کیف پول` : "", pend.panels ? `${num(pend.panels)} سفارش پنل` : ""].filter(Boolean).join(" · "), () => mSet("inbox")) : null,
    d.tickets && typeof M2V === "object" ? todo(d.tickets, "تیکت منتظر جواب", "مشتری منتظر پاسخ شماست", () => mSet("tickets"), "warn") : null,
    st.soon ? todo(st.soon, "سرویس رو به اتمام", "حجم یا زمانشان کم مانده؛ تمدید کنید", () => mSet("users", "soon"), "warn") : null,
    st.ended ? todo(st.ended, "سرویس تمام‌شده", "منتظر تمدید", () => mSet("users", "ended"), "bad") : null,
  ].filter(Boolean);
  if (todos.length) out.push(h("div", { class: "section-title" }, "کارهای منتظر شما"), h("div", { class: "todo2-list" }, todos));
  if (can("new")) {
    const plans = (d.plans || []).slice(0, 6);
    if (plans.length) {
      out.push(h("div", { class: "section-title" }, "ساخت سریع با یک لمس"),
        h("div", { class: "qplans" }, plans.map((pl) => h("button", { class: "qplan", onclick: () => quickCreate(pl) },
          h("b", {}, pl.name), h("span", {}, `${pl.plan === "unlimited" ? "نامحدود" : num(pl.gb) + " گیگ"} · ${num(pl.days)} روز`)))));
    }
  }
  if (d.temp) {
    out.push(h("div", { class: "card setupcard", onclick: () => mSet("bot") },
      h("b", {}, "🤖 ربات خودتان را بسازید"),
      h("p", { class: "muted small" }, "این مدیریت موقت است. با وصل کردن ربات خودتان، همهٔ کارهای پنل با برند خودتان به همان ربات می‌رود و اینجا فقط حجم و خرید حجم می‌ماند.")));
  }
  const su = d.setup;
  if (su && su.total && !su.hidden && su.done < su.total) {
    out.push(h("button", { class: "card setupcard", onclick: () => mSet("setup") },
      h("div", { class: "row between" }, h("b", {}, "🚀 راه‌اندازی پنل"), h("span", { class: "pill" }, `${num(su.done)} از ${num(su.total)}`)),
      h("div", { class: "u-bar" }, h("i", { style: `--w:${Math.round((su.done / su.total) * 100)}%` })),
      h("p", { class: "muted small" }, "اسم و لوگو، پشتیبانی، کارت، پلن‌ها و ادمین‌ها؛ همه در یک صفحه، قدم‌به‌قدم.")));
  }
  out.push(h("div", { class: "kpis money two" },
    d.usage_billing // a usage panel sells by traffic: the month is what its users used from the credit
      ? h("div", { class: "kpi" }, h("b", {}, size(mo.used || 0)), h("span", {}, `مصرف ماه از اعتبار · ${num(mo.new || 0)} کانفیگ جدید`))
      : h("div", { class: "kpi" }, h("b", {}, size((mo.sold || 0) + (d.owner ? mo.used || 0 : 0))), h("span", {}, `فروش ماه · ${num(mo.sales || 0)} مورد${d.owner && mo.used ? ` · ${size(mo.used)} مصرفی` : ""}`)),
    h("div", { class: "kpi" }, h("b", {}, toman(mo.toman || 0)), h("span", {}, `درآمد ماه · ${num(mo.orders || 0)} سفارش`))));
  return out;
}
// shortToman: a sum for a small tile, as [number, unit]: ۲٫۴ میلیون تومان.
function shortToman(v) { return v >= 1e6 ? [num(Math.round(v / 1e5) / 10), "میلیون تومان"] : v >= 1e4 ? [num(Math.round(v / 1000)), "هزار تومان"] : [toman(v), "تومان"]; }

async function fullPanel() {
  try {
    const res = await fetch("/tgapp/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ init_data: initData }) });
    if (!res.ok) throw new Error((await res.text()).trim() || "ورود ممکن نشد");
    const j = await res.json();
    location.href = j.go || "/";
  } catch (e) { toast(e.message); }
}

// ---------- clients ----------
function usersView() {
  const out = [];
  const q = h("input", { class: "search", type: "search", placeholder: "جست‌وجوی نام کانفیگ یا یادداشت…", value: M.q, enterkeyhint: "search" });
  let t;
  q.addEventListener("input", () => { clearTimeout(t); t = setTimeout(() => { M.q = q.value; mRefresh().catch((e) => toast(e.message)); }, 300); });
  const st = (M.home && M.home.stats) || {};
  const chip = (f, label, n) => h("button", { class: M.filter === f ? "on" : "", role: "tab", onclick: () => mSet("users", f) }, label, n ? h("em", {}, num(n)) : null);
  out.push(h("div", { class: "searchbar" }, q));
  out.push(h("div", { class: "seg2 ufilt", role: "tablist" }, chip("", "همه", st.total), chip("online", "آنلاین", st.online), chip("soon", "رو به اتمام", st.soon), chip("ended", "تمام‌شده", st.ended), chip("off", "خاموش")));
  const picking = M.pick !== null;
  out.push(h("div", { class: "row between small muted listhead" },
    h("span", {}, `${num(M.count)} کانفیگ${M.count > M.list.length ? ` (${num(M.list.length)} تای اول)` : ""}`),
    M.list.length && (can("renew") || can("edit")) ? h("button", { class: "linkbtn", onclick: () => { M.pick = picking ? null : new Set(); render(); } }, picking ? "لغو انتخاب" : "انتخاب چندتایی") : null));
  if (!M.list.length) out.push(h("div", { class: "card empty" }, h("p", {}, M.q || M.filter ? "کانفیگی با این شرط نیست." : "هنوز کانفیگی نساخته‌اید. دکمهٔ وسط نوار پایین را بزنید.")));
  out.push(h("div", { class: "ulist" }, M.list.map(userRow)));
  if (picking && M.pick.size) out.push(bulkBar());
  return out;
}

function userRow(c) {
  const [tone, label] = stLabel[c.status] || ["", c.status];
  const pct = c.total > 0 ? Math.min(100, Math.round((c.used / c.total) * 100)) : 0;
  const until = c.until ? `${num(daysLeft(c.until))} روز` : c.start_days ? `${num(c.start_days)} روز از اتصال` : "بی‌زمان";
  const picking = M.pick !== null;
  const box = picking ? h("input", { type: "checkbox", class: "pickbox", checked: M.pick.has(c.name), "aria-label": c.name }) : null;
  const open = () => {
    if (picking) { M.pick.has(c.name) ? M.pick.delete(c.name) : M.pick.add(c.name); render(); return; }
    userSheet(c.name);
  };
  const stop = (f) => (e) => { e.stopPropagation(); tap(); f(); };
  const acts = picking ? null : h("div", { class: "u-acts" },
    can("edit") ? h("button", { class: `sw ${c.enabled ? "on" : ""}`, role: "switch", "aria-checked": c.enabled ? "true" : "false", "aria-label": c.enabled ? "خاموش کردن" : "روشن کردن",
      onclick: stop(() => setMany([c.name], c.enabled ? "off" : "on")) }, h("i")) : null,
    can("delete") ? h("button", { class: "iconbtn mini danger", "aria-label": "حذف", onclick: stop(() => confirmDelete([c.name])) }, mic("trash")) : null);
  return h("div", { class: `urow ${tone} ${c.enabled ? "" : "off"}`, role: "button", tabindex: "0", onclick: open },
    box,
    picking ? null : h("span", { class: `u-av ${c.online ? "on" : ""}`, "aria-hidden": "true" }, (c.name || "?").slice(0, 1).toUpperCase()),
    h("div", { class: "u-main" },
      h("div", { class: "u-top" }, c.online ? h("span", { class: "dot live" }) : null, h("b", { class: "ltr" }, c.name), h("span", { class: `pill ${tone}` }, label)),
      h("div", { class: "u-bar", "aria-hidden": "true" }, h("i", { style: `--w:${c.total < 0 ? 0 : pct}%` })),
      h("div", { class: "u-meta" }, h("span", {}, `${size(c.used)} از ${c.total < 0 ? "نامحدود" : size(c.total)}`), h("span", {}, until))),
    acts);
}

function bulkBar() {
  const names = [...M.pick];
  return h("div", { class: "bulkbar" }, h("b", {}, `${num(names.length)} انتخاب`),
    can("renew") ? btn("تمدید", "primary", () => renewSheet(names), "renew") : null,
    can("renew") ? btn("افزودن", "", () => addSheet(names), "plus") : null,
    can("edit") ? btn("خاموش", "", () => setMany(names, "off"), "power") : null,
    can("edit") ? btn("روشن", "", () => setMany(names, "on"), "power") : null,
    can("delete") ? btn("حذف", "danger", () => confirmDelete(names), "trash") : null);
}

async function setMany(names, action, extra) {
  try {
    const r = await api("POST", "m/set", { emails: names, action, ...(extra || {}) });
    haptic("success"); toast(`${num(r.done)} مورد انجام شد${r.refund ? ` · برگشت ${gbSize(r.refund)} به اعتبار` : ""}`);
    M.pick = null; await mLoad();
  } catch (e) { haptic("error"); toast(e.message); }
}

function confirmDelete(names) {
  const close = sheet(h("h2", {}, names.length > 1 ? `${num(names.length)} کانفیگ حذف شوند؟` : `«${names[0]}» حذف شود؟`),
    h("p", { class: "muted" }, "برای همیشه پاک می‌شود. حجم مصرف‌نشده طبق قوانین به اعتبارتان برمی‌گردد."),
    h("div", { class: "row" }, btn("بله، حذف", "danger", () => { close(); setMany(names, "delete"); }, "trash"), btn("انصراف", "", () => close())));
}

async function userSheet(name) {
  let r;
  try { r = await api("GET", `m/client?e=${encodeURIComponent(name)}`); } catch (e) { toast(e.message); return; }
  const c = r.client, [tone, label] = stLabel[c.status] || ["", c.status];
  const share = () => { try { tg.openTelegramLink(`https://t.me/share/url?url=${encodeURIComponent(r.sub)}`); } catch { copy(r.sub); } };
  const close = sheet(
    h("div", { class: "row between" }, h("h2", { class: "ltr" }, c.name), h("span", { class: `pill ${tone}` }, label)),
    r.qr ? h("img", { class: "qr", src: r.qr, alt: "QR" }) : null,
    h("div", { class: "sublink ltr", onclick: () => copy(r.sub) }, r.sub),
    h("div", { class: "row" }, btn("کپی لینک", "primary", () => copy(r.sub), "copy"), btn("ارسال", "", share, "share")),
    h("div", { class: "kv" }, h("span", {}, "مصرف"), h("b", {}, `${size(c.used)} از ${c.total < 0 ? "نامحدود" : size(c.total)}`)),
    h("div", { class: "kv" }, h("span", {}, "زمان"), h("b", {}, c.until ? `${num(daysLeft(c.until))} روز (تا ${date(c.until)})` : c.start_days ? `${num(c.start_days)} روز از اولین اتصال` : "بی‌زمان")),
    c.daily_cap ? h("div", { class: "kv" }, h("span", {}, "سقف روزانه"), h("b", {}, `${size(c.daily_used)} از ${size(c.daily_cap)} امروز`)) : null,
    c.note ? h("div", { class: "kv" }, h("span", {}, "یادداشت"), h("b", {}, c.note)) : null,
    r.links && r.links.length ? h("details", { class: "more" }, h("summary", {}, `کانفیگ‌ها جدا (${num(r.links.length)})`),
      h("div", { class: "cfgs" }, r.links.map((l) => h("button", { class: "cfg", onclick: () => copy(l.link) },
        h("span", { class: "pill" }, l.kind), h("span", { class: "ltr" }, l.name || l.kind), mic("copy")))),
      btn("کپی همه", "block ghost", () => copy(r.links.map((l) => l.link).join("\n")), "copy")) : null,
    h("div", { class: "actions" },
      can("renew") ? btn("تمدید", "primary", () => { close(); renewSheet([c.name]); }, "renew") : null,
      can("renew") ? btn("افزودن حجم / روز", "", () => { close(); addSheet([c.name], c); }, "plus") : null,
      can("edit") ? btn(c.enabled ? "خاموش" : "روشن", "", () => { close(); setMany([c.name], c.enabled ? "off" : "on"); }, "power") : null,
      can("edit") ? btn("سقف روزانه", "", () => { close(); dailySheet(c); }, "gauge") : null,
      can("edit") ? btn("یادداشت", "", () => { close(); noteSheet(c); }, "note") : null,
      can("edit") ? btn("تغییر نام", "", () => { close(); renameSheet(c); }, "pen") : null,
      can("delete") ? btn("حذف", "danger", () => { close(); confirmDelete([c.name]); }, "trash") : null));
}

function dailySheet(c) {
  const v = h("input", { type: "number", min: "0", step: "0.5", inputmode: "decimal", value: c.daily_cap ? Math.round((c.daily_cap / 2 ** 30) * 10) / 10 : "" , placeholder: "۰ = بی‌سقف" });
  const close = sheet(h("h2", {}, "سقف مصرف روزانه"), h("p", { class: "muted small" }, "با رسیدن به سقف، کانفیگ تا شروع روز بعد (۳:۳۰ بامداد) قطع می‌شود."),
    h("label", { class: "field" }, h("span", {}, "گیگ در روز"), v),
    btn("ذخیره", "primary block", () => { close(); setMany([c.name], "daily", { daily_gb: Math.max(0, +v.value || 0) }); }, "check"));
}
// renameSheet: a new name for a client; its link and configs keep working.
function renameSheet(c) {
  const v = h("input", { class: "ltr", value: c.name, maxlength: "64", autocapitalize: "off", autocorrect: "off", spellcheck: "false" });
  const go = btn("ذخیره", "primary block", async () => {
    const name = v.value.trim().toLowerCase();
    if (!name || name === c.name) { close(); return; }
    go.disabled = true;
    try {
      await api("POST", "m/rename", { email: c.name, name });
      close(); haptic("success"); toast("اسم عوض شد"); await mLoad();
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
  }, "check");
  const close = sheet(h("h2", {}, "تغییر نام کانفیگ"),
    h("p", { class: "muted small" }, "لینک ساب و کانفیگ‌های مشتری عوض نمی‌شوند و بدون کار اضافه کار می‌کنند."),
    h("label", { class: "field" }, h("span", {}, "اسم تازه (حروف کوچک انگلیسی، عدد و . _ -)"), v), go);
  setTimeout(() => v.focus(), 250);
}
function noteSheet(c) {
  const v = h("input", { value: c.note || "", maxlength: "200", placeholder: "مثلاً اسم یا شمارهٔ مشتری" });
  const close = sheet(h("h2", {}, "یادداشت"), h("label", { class: "field" }, v),
    btn("ذخیره", "primary block", () => { close(); setMany([c.name], "note", { note: v.value }); }, "check"));
}

// addSheet: more volume and/or days on the current term (no reset).
function addSheet(names, c) {
  const unl = c && c.total < 0;
  const gb = h("input", { type: "number", min: "0", step: "1", inputmode: "decimal", placeholder: unl ? "نامحدود" : "۰", disabled: unl ? "" : null });
  const days = h("input", { type: "number", min: "0", step: "1", inputmode: "numeric", placeholder: "۰" });
  const quick = (g, d) => h("button", { class: "chip", onclick: () => { if (!unl) gb.value = g || ""; days.value = d || ""; } }, [g ? `${num(g)} گیگ` : "", d ? `${num(d)} روز` : ""].filter(Boolean).join(" + "));
  const go = btn(names.length > 1 ? `افزودن به ${num(names.length)} کانفیگ` : "افزودن", "primary block big", async () => {
    go.disabled = true;
    try {
      const r = await api("POST", "m/add", { emails: names, gb: +gb.value || 0, days: Math.round(+days.value || 0) });
      close(); haptic("success"); celebrate(`به ${num(r.done)} کانفیگ اضافه شد`); M.pick = null; await mLoad();
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
  }, "plus");
  const close = sheet(h("h2", {}, "افزودن حجم یا روز"),
    h("p", { class: "muted small" }, "به همین دوره اضافه می‌شود؛ مصرف صفر نمی‌شود. فقط حجم اضافه از اعتبار کم می‌شود."),
    h("div", { class: "chips" }, unl ? null : quick(10, 0), unl ? null : quick(20, 0), unl ? null : quick(50, 0), quick(0, 7), quick(0, 30)),
    h("div", { class: "two" }, h("label", { class: "field" }, h("span", {}, "حجم (گیگ)"), gb), h("label", { class: "field" }, h("span", {}, "روز"), days)), go);
}

// planPicker: ready plans and (when allowed) a custom volume and term.
function planPicker(forRenew) {
  const d = M.home, pol = d.policy || {};
  const plans = (d.plans || []).filter((p) => !(forRenew && p.no_renew));
  const st = { plan: plans.length ? plans[0].id : "", custom: !plans.length };
  const gb = h("input", { type: "number", min: "1", step: "1", inputmode: "numeric", value: "30" });
  const days = h("input", { type: "number", min: "1", step: "1", inputmode: "numeric", value: "30" });
  const ips = h("input", { type: "number", min: "0", step: "1", inputmode: "numeric", value: "0" });
  const unl = h("input", { type: "checkbox" }), first = h("input", { type: "checkbox" });
  const box = h("div", { class: "picker" });
  const draw = () => {
    box.replaceChildren(...[
      plans.length ? h("div", { class: "plist" }, plans.map((p) => h("button", { class: `popt ${!st.custom && st.plan === p.id ? "on" : ""}`, onclick: () => { st.plan = p.id; st.custom = false; draw(); } },
        h("b", {}, p.name), h("span", {}, `${p.plan === "unlimited" ? "نامحدود" : num(p.gb) + " گیگ"} · ${num(p.days)} روز${p.ips ? ` · ${num(p.ips)} کاربر` : ""}`)))) : null,
      d.custom ? h("button", { class: `popt ${st.custom ? "on" : ""}`, onclick: () => { st.custom = true; draw(); } }, h("b", {}, "حجم و زمان دلخواه")) : null,
      st.custom ? h("div", { class: "custom" },
        h("div", { class: "two" }, h("label", { class: "field" }, h("span", {}, "حجم (گیگ)"), gb), h("label", { class: "field" }, h("span", {}, "روز"), days)),
        !forRenew ? h("label", { class: "field" }, h("span", {}, "حداکثر کاربر هم‌زمان (۰ = بی‌سقف)"), ips) : null,
        pol.allow_unlimited !== false ? h("label", { class: "check" }, unl, h("span", {}, "حجم نامحدود")) : null,
        !forRenew ? h("label", { class: "check" }, first, h("span", {}, "زمان از اولین اتصال شروع شود")) : null) : null].filter(Boolean)); // replaceChildren writes a null as the text "null"
  };
  draw();
  const value = () => st.custom ? { gb: unl.checked ? 0 : +gb.value || 0, days: +days.value || 0, ips: +ips.value || 0, unlimited: unl.checked, first_use: first.checked } : { plan_id: st.plan };
  return { el: box, value };
}

function createSheet() {
  const pk = planPicker(false);
  const name = h("input", { class: "ltr", placeholder: "خالی = خودکار", autocapitalize: "off", autocomplete: "off", spellcheck: "false" });
  const count = h("input", { type: "number", min: "1", max: "50", value: "1", inputmode: "numeric" });
  const daily = h("input", { type: "number", min: "0", step: "0.5", inputmode: "decimal", placeholder: "۰ = بی‌سقف" });
  const note = h("input", { placeholder: "اختیاری" });
  const more = h("details", { class: "more" }, h("summary", {}, "تنظیمات بیشتر"),
    h("label", { class: "field" }, h("span", {}, "تعداد (ساخت گروهی، تا ۵۰)"), count),
    h("label", { class: "field" }, h("span", {}, "سقف مصرف روزانه (گیگ)"), daily),
    h("label", { class: "field" }, h("span", {}, "یادداشت"), note));
  const go = btn("بساز", "primary block big", async () => {
    go.disabled = true;
    try {
      const n = Math.max(1, Math.min(50, +count.value || 1));
      const r = await api("POST", "m/create", { ...pk.value(), name: name.value.trim(), count: n, daily_gb: +daily.value || 0, note: note.value });
      close(); haptic("success");
      if (r.names) { celebrate(`${num(r.names.length)} کانفیگ ساخته شد`); M.view = "users"; M.filter = ""; await mLoad(); return; }
      resultSheet(r); mLoad();
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
  }, "check");
  const close = sheet(h("h2", {}, "ساخت کانفیگ"), pk.el, h("label", { class: "field" }, h("span", {}, "نام کانفیگ"), name), more, go);
}

async function quickCreate(pl) {
  try {
    const r = await api("POST", "m/create", { plan_id: pl.id });
    haptic("success"); resultSheet(r); mLoad();
  } catch (e) { haptic("error"); toast(e.message); }
}

function resultSheet(r) {
  celebrate(`${r.name} ساخته شد`);
  const share = () => { try { tg.openTelegramLink(`https://t.me/share/url?url=${encodeURIComponent(r.sub)}`); } catch { copy(r.sub); } };
  sheet(h("h2", {}, "✅ کانفیگ آماده است"), h("p", { class: "muted ltr center" }, r.name),
    r.qr ? h("img", { class: "qr", src: r.qr, alt: "QR" }) : null,
    h("div", { class: "sublink ltr", onclick: () => copy(r.sub) }, r.sub),
    h("div", { class: "row" }, btn("کپی لینک", "primary", () => copy(r.sub), "copy"), btn("ارسال برای مشتری", "", share, "share")),
    can("new") ? btn("یکی دیگر بساز", "block", () => { document.querySelector(".sheet-back")?.remove(); createSheet(); }, "plus") : null);
}

function renewSheet(names) {
  const pk = planPicker(true);
  const go = btn(names.length > 1 ? `تمدید ${num(names.length)} کانفیگ` : "تمدید", "primary block big", async () => {
    go.disabled = true;
    try {
      const r = await api("POST", "m/renew", { ...pk.value(), emails: names });
      close(); haptic("success");
      celebrate(`${num(r.done)} کانفیگ تمدید شد · از اعتبار ${gbSize(r.charged)}${r.refund ? ` · برگشت ${gbSize(r.refund)}` : ""}`);
      M.pick = null; await mLoad();
    } catch (e) { go.disabled = false; haptic("error"); toast(e.message); }
  }, "renew");
  const close = sheet(h("h2", {}, "تمدید"), h("p", { class: "muted small" }, "دورهٔ تازه از امروز شروع می‌شود و مصرف صفر می‌شود؛ حجم مصرف‌نشدهٔ قبلی به اعتبار برمی‌گردد."), pk.el, go);
}

// ---------- inbox: orders and top-ups ----------
function inboxView() {
  // Payments with a receipt wait for this seller; orders without one wait
  // for their buyer, so they sit folded away below.
  const ready = M.inbox.filter((it) => it.receipt), waiting = M.inbox.filter((it) => !it.receipt);
  const out = [];
  if (!ready.length) out.push(h("div", { class: "card empty" }, h("p", {}, "رسیدی منتظر تأیید شما نیست ✨")));
  else out.push(h("div", { class: "ibx-sum" }, h("span", { class: "ibx-n" }, num(ready.length)),
    h("div", {}, h("b", {}, "پرداخت منتظر تأیید"), h("small", {}, `جمع ${toman(ready.reduce((a, it) => a + (it.amount || 0), 0))} تومان · اول رسید را ببینید، بعد تأیید کنید`))));
  out.push(inboxList(ready));
  if (waiting.length) out.push(h("details", { class: "more" }, h("summary", {}, `منتظر رسید خریدار (${num(waiting.length)})`),
    h("p", { class: "muted small" }, "این سفارش‌ها هنوز رسید ندارند. اگر خریدار پرداخت نکرده، با «رد» لغوشان کنید."), inboxList(waiting)));
  return out;
}

function inboxList(items) {
  const kind = { topup: ["wallet", "شارژ کیف پول"], panel: ["users", "پنل نمایندگی"] };
  return h("div", { class: "ulist" }, items.map((it) => {
    const [ic, what] = kind[it.kind] || ["card", "سفارش"];
    return h("div", { class: `card ibx ${it.receipt ? "" : "wait"}` },
      h("div", { class: "ibx-top" },
        h("span", { class: "ibx-ic", "aria-hidden": "true" }, mic(ic)),
        h("div", { class: "ibx-t" }, h("b", {}, it.title), h("small", {}, `${what} #${num(it.id)} · ${date(it.unix)}`)),
        h("div", { class: "ibx-amt" }, h("b", {}, toman(it.amount)), h("small", {}, "تومان"))),
      h("div", { class: "ibx-meta" },
        it.buyer ? h("span", {}, `👤 ${it.buyer}`) : null,
        it.renew ? h("span", {}, "🔄 تمدید ", h("span", { class: "ltr" }, it.renew)) : null,
        it.card ? h("span", {}, `💳 به کارت …${it.card}`) : null,
        it.last4 ? h("span", {}, `۴ رقم آخر واریزکننده: ${it.last4}`) : null,
        it.receipt ? null : h("span", { class: "muted" }, "هنوز رسیدی نفرستاده")),
      h("div", { class: "ibx-act" },
        btn("تأیید", "primary", () => decide(it, true), "check"),
        it.receipt ? btn("رسید", "", () => showReceipt(it), "card") : null,
        btn("رد", "danger", () => decide(it, false), "x")));
  }));
}

async function showReceipt(it) {
  try {
    const r = await api("GET", `m/receipt?k=${it.kind}&id=${it.id}`);
    sheet(h("h2", {}, `رسید #${num(it.id)}`), h("img", { class: "receipt", src: r.image, alt: "رسید" }),
      h("div", { class: "row" }, btn("تأیید", "primary", () => { document.querySelector(".sheet-back")?.remove(); decide(it, true); }, "check"),
        btn("رد", "danger", () => { document.querySelector(".sheet-back")?.remove(); decide(it, false); }, "x")));
  } catch (e) { toast(e.message); }
}

async function decide(it, ok) {
  try {
    await api("POST", "m/decide", { kind: it.kind, id: it.id, ok });
    haptic("success"); toast(ok ? "تأیید شد؛ برای مشتری فرستاده می‌شود" : "رد شد");
    await mLoad();
  } catch (e) { haptic("error"); toast(e.message); }
}
