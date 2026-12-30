// The owner's control room (hubcore/liverate.go, miniroom.go): how fast the
// whole panel is moving traffic right now, by group, node, reseller and
// user, and every user that is the owner's to manage. Only the panel's owner
// sees it (the hub refuses anyone else).
//
// The speed is an average of about fifteen seconds and runs ten to
// twenty-five behind the wire (the nodes report every five).
//
// The live page asks every few seconds and changes the numbers in place: the
// page is not drawn again, so nothing jumps under the finger.

const ROOM = { d: null, timer: 0, top: "reps", el: null, users: null, counts: {}, f: "", g: "", q: "" };
const ROOM_EVERY = 2500;

const roomMbit = (b) => { const v = (b * 8) / 1e6; return v >= 100 ? num(Math.round(v)) : num(Math.round(v * 10) / 10); };
const roomMB = (b) => num(Math.round((b / 1048576) * 10) / 10);
const roomStill = () => { try { return window.matchMedia("(prefers-reduced-motion: reduce)").matches; } catch { return false; } };

async function roomFetch(view) {
  if (view === "room") { ROOM.d = await api("GET", "m/room"); return; }
  if (!ROOM.d) { try { ROOM.d = await api("GET", "m/room"); } catch {} }
  const r = await api("GET", `m/room/users?g=${ROOM.g}&f=${ROOM.f}&q=${encodeURIComponent(ROOM.q)}`);
  ROOM.users = r.users || []; ROOM.counts = r.counts || {};
}

// roomEntry is the way in from the owner's dashboard.
function roomEntry() {
  return h("button", { class: "room-entry", onclick: () => mSet("room") },
    h("span", { class: "room-live" }, h("i"), "زنده"),
    h("span", { class: "room-entry-t" }, h("b", {}, "اتاق فرمان"), h("small", {}, "مصرف همین لحظه، سرورها و همهٔ کاربران")),
    h("span", { class: "room-entry-go", "aria-hidden": "true" }, "←"));
}

function roomLoop() {
  if (ROOM.timer) return;
  const here = () => tab === "manage" && M.view === "room";
  const step = async () => {
    ROOM.timer = 0;
    if (!here()) return; // the page was left: the asking stops with it
    if (!document.hidden) {
      try {
        const d = await api("GET", "m/room");
        ROOM.d = d;
        if (here() && ROOM.el && ROOM.el.big.isConnected) roomPaint(d, true);
      } catch {}
    }
    if (here()) ROOM.timer = setTimeout(step, ROOM_EVERY);
  };
  ROOM.timer = setTimeout(step, ROOM_EVERY);
}

// roomCount moves a number to its new value instead of swapping it.
function roomCount(el, to, fmt, move) {
  const from = el._v === undefined ? to : el._v;
  el._v = to;
  cancelAnimationFrame(el._raf || 0);
  if (!move || from === to || roomStill()) { el.textContent = fmt(to); return; }
  const t0 = performance.now(), ms = 700;
  const tick = (t) => {
    const k = Math.min(1, (t - t0) / ms), e = 1 - (1 - k) ** 3;
    el.textContent = fmt(from + (to - from) * e);
    if (k < 1) el._raf = requestAnimationFrame(tick);
  };
  el._raf = requestAnimationFrame(tick);
}

function roomChart(E, hist) {
  // The chart shows the rise and fall, not the distance from zero: its floor
  // sits under the lowest point, but never so close that a steady speed
  // looks like a storm (the band is at least a quarter of the highest).
  const W = 340, H = 84, hi = Math.max(1, ...hist), lo = Math.min(hi, ...hist);
  const band = Math.max(hi - lo, hi * 0.25), top = hi + band * 0.15, floor = Math.max(0, top - band * 1.45);
  const n = Math.max(2, hist.length);
  const pts = hist.map((v, i) => [((i * (W - 4)) / (n - 1)).toFixed(1), (H - 6 - ((Math.max(v, floor) - floor) / (top - floor)) * (H - 16)).toFixed(1)]);
  if (!pts.length) return;
  E.line.setAttribute("points", pts.map((p) => p.join(",")).join(" "));
  E.area.setAttribute("d", `M0,${H} L${pts.map((p) => p.join(",")).join(" L")} L${pts[pts.length - 1][0]},${H} Z`);
  E.tip.setAttribute("cx", pts[pts.length - 1][0]); E.tip.setAttribute("cy", pts[pts.length - 1][1]);
}

const roomGroupTag = (g) => (g.stats_only ? "فقط آمار" : g.key === "reps" ? `${num(g.panels || 0)} پنل` : "ربات اصلی");
const roomGroupName = (g) => (g.key === "reps" ? "نماینده‌ها" : g.key === "own" ? "مشتری‌های خودم" : g.name);

function roomTopRows(d) {
  const list = ROOM.top === "reps" ? d.top_reps || [] : d.top_users || [];
  if (!list.length) return [h("p", { class: "muted small room-none" }, d.warm ? "الان مصرف قابل‌توجهی نیست." : "چند ثانیه بعد از راه‌افتادن هاب پر می‌شود.")];
  return list.map((t, i) => {
    const user = ROOM.top !== "reps";
    const sub = user ? (t.owner ? `نماینده ${t.name || t.owner}` : "ربات اصلی") : `${num(t.users || 0)} کاربر`;
    return h(user ? "button" : "div", { class: "room-top", onclick: user ? () => userSheet(t.id) : null },
      h("i", {}, num(i + 1)),
      h("span", { class: "room-top-t" }, h("b", { dir: "auto" }, user ? t.id : t.name || t.id), h("small", {}, sub)),
      h("span", { class: "room-sp" }, h("b", {}, roomMbit(t.bps)), h("small", {}, "Mbit/s")));
  });
}

// roomPaint puts a fresh answer into the page that is already drawn.
function roomPaint(d, move) {
  const E = ROOM.el;
  if (!E) return;
  roomCount(E.big, (d.bps * 8) / 1e6, (v) => num(Math.round(v)), move);
  E.mb.textContent = `${roomMB(d.bps)} مگابایت بر ثانیه`;
  E.peak.textContent = d.peak ? `اوج امروز ${roomMbit(d.peak)} مگابیت` : "اوج امروز —";
  E.today.textContent = size(d.today || 0);
  E.online.textContent = num(d.online || 0);
  E.users.textContent = num(d.users || 0);
  E.warm.hidden = !!d.warm;
  roomChart(E, d.hist || []);
  for (const g of d.groups || []) {
    const e = E.g[g.key];
    if (!e) continue;
    e.bps.textContent = roomMbit(g.bps);
    e.bar.style.setProperty("--w", `${d.bps > 0 ? Math.max(2, Math.min(100, (g.bps / d.bps) * 100)) : 0}%`);
    e.users.textContent = `${num(g.users)} کاربر`;
    e.online.textContent = `${num(g.online)} آنلاین`;
    e.today.textContent = `امروز ${size(g.today || 0)}`;
  }
  const most = Math.max(1, ...(d.nodes || []).map((n) => n.bps));
  for (const n of d.nodes || []) {
    const e = E.n[n.id];
    if (!e) continue;
    e.bps.textContent = n.down ? "قطع" : roomMbit(n.bps);
    e.row.classList.toggle("down", !!n.down);
    e.bar.style.setProperty("--w", `${n.down ? 0 : Math.max(2, (n.bps / most) * 100)}%`);
  }
  E.top.replaceChildren(...roomTopRows(d));
}

function roomView() {
  const d = ROOM.d;
  if (!d) return [h("div", { class: "boot" }, h("span", { class: "spinner" }))];
  roomLoop();
  const E = (ROOM.el = { g: {}, n: {} });
  E.big = h("b", { class: "room-big" }, "۰");
  E.mb = h("span", {}); E.peak = h("span", {});
  E.today = h("b", {}); E.online = h("b", {}); E.users = h("b", {});
  E.warm = h("p", { class: "muted small room-warm", hidden: true }, "هاب تازه راه افتاده؛ عددها تا چند ثانیهٔ دیگر کامل می‌شوند.");
  const svg = s("svg", { viewBox: "0 0 340 84", role: "img", "aria-label": "سرعت در پنج دقیقهٔ اخیر", class: "room-chart" });
  const defs = s("defs", {});
  const fill = s("linearGradient", { id: "roomfill", x1: "0", y1: "0", x2: "0", y2: "1" });
  fill.append(s("stop", { offset: "0", class: "room-s1" }), s("stop", { offset: "1", class: "room-s2" }));
  defs.append(fill);
  E.area = s("path", { fill: "url(#roomfill)" }); E.line = s("polyline", { class: "room-line" }); E.tip = s("circle", { r: "4", class: "room-tip" });
  svg.append(defs, E.area, E.line, E.tip);
  const hero = h("div", { class: "room-hero" },
    h("div", { class: "room-hero-h" }, h("span", {}, "مصرف همین لحظهٔ کل دارک"), h("span", { class: "room-live" }, h("i"), "زنده")),
    h("div", { class: "room-now" }, E.big, h("span", {}, "مگابیت بر ثانیه")),
    h("div", { class: "room-pills" }, E.mb, E.peak),
    svg,
    h("div", { class: "room-axis" }, h("span", {}, "۵ دقیقه پیش"), h("span", {}, "الان")),
    h("div", { class: "room-trio" },
      h("div", {}, E.today, h("small", {}, "مصرف امروز")),
      h("div", {}, E.online, h("small", {}, "آنلاین")),
      h("div", {}, E.users, h("small", {}, "کل کاربران"))),
    E.warm);
  const groups = (d.groups || []).map((g, i) => {
    const e = (E.g[g.key] = { bps: h("b", {}), bar: h("i", {}), users: h("span", {}), online: h("span", {}), today: h("span", {}) });
    return h("div", { class: `room-g c${Math.min(i, 2)} ${g.stats_only ? "shop" : g.key}` },
      h("div", { class: "room-g-h" },
        h("span", { class: "room-g-n" }, h("i"), h("b", {}, roomGroupName(g)), h("small", {}, roomGroupTag(g))),
        h("span", { class: "room-sp" }, e.bps, h("small", {}, "Mbit/s"))),
      h("div", { class: "room-bar" }, e.bar),
      h("div", { class: "room-g-m" }, e.users, e.online, e.today));
  });
  const nodes = [...(d.nodes || [])].sort((a, b) => (a.id < b.id ? -1 : 1)); // by name: a row keeps its place while speeds change
  const nodeCard = h("div", { class: "card room-card" },
    h("div", { class: "room-card-h" }, h("b", {}, "سرورها"), h("small", {}, `${num(nodes.length)} نود · سرعت الان`)),
    h("div", { class: "room-nodes" }, nodes.map((n) => {
      const e = (E.n[n.id] = { bps: h("b", {}), bar: h("i", {}) });
      e.row = h("div", { class: "room-node" }, h("div", {}, h("span", { class: "ltr" }, n.id), e.bps), h("div", { class: "room-bar thin" }, e.bar));
      return e.row;
    })));
  E.top = h("div", { class: "room-tops" });
  const chip = (k, label) => h("button", { class: ROOM.top === k ? "on" : "", onclick: (ev) => {
    ROOM.top = k; tap();
    for (const b of ev.currentTarget.parentNode.children) b.classList.toggle("on", b === ev.currentTarget);
    E.top.replaceChildren(...roomTopRows(ROOM.d));
  } }, label);
  const topCard = h("div", { class: "card room-card" },
    h("div", { class: "room-card-h" }, h("b", {}, "پرمصرف‌های الان"), h("div", { class: "room-chips" }, chip("reps", "نماینده‌ها"), chip("users", "کاربران"))),
    E.top);
  const go = h("button", { class: "room-go", onclick: () => { ROOM.users = null; mSet("roomusers"); } }, h("span", {}, "مدیریت همهٔ کاربران"), h("span", { "aria-hidden": "true" }, "←"));
  roomPaint(d, false);
  return [hero, ...groups, nodeCard, topCard, go];
}

// ---------- every user that is the owner's to manage ----------

function roomUserRow(c) {
  const [tone, label] = stLabel[c.status] || ["", c.status];
  const pct = c.total > 0 ? Math.min(100, Math.round((c.used / c.total) * 100)) : 0;
  const until = c.until ? `${num(daysLeft(c.until))} روز` : c.start_days ? `${num(c.start_days)} روز از اتصال` : "بی‌زمان";
  return h("div", { class: `urow ${tone} ${c.enabled ? "" : "off"}`, role: "button", tabindex: "0", onclick: () => userSheet(c.name) },
    h("span", { class: `u-av ${c.online ? "on" : ""}`, "aria-hidden": "true" }, (c.name || "?").slice(0, 1).toUpperCase()),
    h("div", { class: "u-main" },
      h("div", { class: "u-top" }, c.online ? h("span", { class: "dot live" }) : null, h("b", { class: "ltr" }, c.name), h("span", { class: `pill ${tone}` }, label)),
      h("div", { class: "u-bar", "aria-hidden": "true" }, h("i", { style: `--w:${c.total < 0 ? 0 : pct}%` })),
      h("div", { class: "u-meta" },
        h("span", {}, c.seller ? `نماینده ${c.seller_name || c.seller}` : "ربات اصلی"),
        h("span", {}, `${size(c.used)} از ${c.total < 0 ? "نامحدود" : size(c.total)}`),
        h("span", {}, c.bps > 0 ? `${roomMbit(c.bps)} Mbit/s` : until))));
}

function roomUsersView() {
  if (!ROOM.users) return [h("div", { class: "boot" }, h("span", { class: "spinner" }))];
  const out = [];
  const list = h("div", { class: "ulist" });
  const head = h("div", { class: "row between small muted listhead" });
  const filters = h("div", { class: "seg2 ufilt", role: "tablist" });
  const groups = h("div", { class: "seg2 ufilt", role: "tablist" });
  const again = async () => {
    try { await roomFetch("roomusers"); paint(); } catch (e) { toast(e.message); }
  };
  const pick = (key, v) => () => { ROOM[key] = v; tap(); again(); };
  function paint() {
    const c = ROOM.counts || {};
    const chip = (key, v, label, n) => h("button", { class: ROOM[key] === v ? "on" : "", role: "tab", onclick: pick(key, v) }, label, n ? h("em", {}, num(n)) : null);
    groups.replaceChildren(chip("g", "", "همه"), chip("g", "reps", "نماینده‌ها"), chip("g", "own", "ربات اصلی"));
    filters.replaceChildren(chip("f", "", "همه", c.all), chip("f", "online", "آنلاین", c.online), chip("f", "soon", "رو به اتمام", c.soon), chip("f", "ended", "تمام‌شده", c.ended), chip("f", "off", "خاموش", c.off));
    const shown = ROOM.users.length, total = ROOM.f ? c[ROOM.f] || shown : c.all || shown;
    head.replaceChildren(h("span", {}, `${num(total)} کاربر${total > shown ? ` (${num(shown)} تای اول، پرسرعت‌ترها بالاتر)` : ""}`),
      h("button", { class: "linkbtn", onclick: () => { tap(); again(); } }, "به‌روزرسانی"));
    list.replaceChildren(...(shown ? ROOM.users.map(roomUserRow) : [h("div", { class: "card empty" }, h("p", {}, "کاربری با این شرط نیست."))]));
  }
  const q = h("input", { class: "search", type: "search", placeholder: "نام کاربر، یادداشت یا نماینده…", value: ROOM.q, enterkeyhint: "search", "aria-label": "جست‌وجوی کاربر" });
  let t;
  q.addEventListener("input", () => { clearTimeout(t); t = setTimeout(() => { ROOM.q = q.value; again(); }, 300); });
  out.push(h("div", { class: "searchbar" }, q), groups, filters);
  for (const g of (ROOM.d && ROOM.d.groups) || []) {
    if (!g.stats_only) continue;
    out.push(h("div", { class: "room-shop" },
      h("div", {}, h("b", {}, g.name), h("small", {}, `${num(g.users)} کاربر · ${num(g.online)} آنلاین · فقط آمار`)),
      h("span", { class: "room-sp" }, h("b", {}, roomMbit(g.bps)), h("small", {}, "Mbit/s"))));
  }
  out.push(head, list);
  paint();
  return out;
}

if (typeof M2V === "object") { M2V.room = roomView; M2V.roomusers = roomUsersView; }
