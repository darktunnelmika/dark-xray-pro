// Opening screen of the Mini App. A store with an exclusive theme
// (exclusivetheme.go; its bot opens the app with ?t=<theme>) gets its own
// picture brought to life (living, below). Otherwise, for the hub's own store only: its mark, an
// eclipse closing to a ring with one bright point, and the name under it. The
// hub's bot opens the app with ?h=1 (tgbot miniURL); a reseller's bot does
// not, so a reseller's store opens straight to its own page. Shown once per
// session until the account has loaded; a tap skips it.
(function () {
  var c = document.getElementById("splash");
  if (!c) return;
  var hub = /[?&]h=1(&|$)/.test(location.search), seen = false;
  var excl = (location.search.match(/[?&]t=([a-z]+)/) || [])[1] || "";
  try { seen = sessionStorage.getItem("splash") === "1"; sessionStorage.setItem("splash", "1"); } catch (e) {}
  var cv = document.createElement("canvas"), x = cv.getContext && cv.getContext("2d");
  var lt = livingThemes()[excl];
  if (lt && !seen && x && !matchMedia("(prefers-reduced-motion: reduce)").matches) { living(c, cv, x, lt); return; }
  if (!hub || seen || !x || matchMedia("(prefers-reduced-motion: reduce)").matches) { c.remove(); return; }
  var name = document.createElement("b"); name.innerHTML = "D<i>A</i>RK";
  c.append(cv, name);
  var S = 210, D = Math.min(window.devicePixelRatio || 1, 2), TAU = Math.PI * 2, done = false, t0 = performance.now();
  cv.width = cv.height = S * D;
  function clamp(v) { return Math.max(0, Math.min(1, v)); }
  function draw(ms) {
    var k = clamp(ms / 1100), e = 1 - Math.pow(1 - k, 3), dx = 40 - 38.5 * e, fl = clamp((ms - 950) / 400);
    x.setTransform(D * S / 100, 0, 0, D * S / 100, 0, 0); x.clearRect(0, 0, 100, 100);
    var g = x.createRadialGradient(50, 50, 0, 50, 50, 50);
    g.addColorStop(0.45, "rgba(255,43,68," + 0.55 * e + ")"); g.addColorStop(1, "rgba(255,43,68,0)");
    x.fillStyle = g; x.fillRect(0, 0, 100, 100);
    var sun = x.createLinearGradient(20, 80, 80, 20);
    sun.addColorStop(0, "#ff2b44"); sun.addColorStop(0.6, "#ff7a3c"); sun.addColorStop(1, "#ffd9a0");
    x.globalAlpha = 0.25 + 0.75 * e; x.fillStyle = sun; x.beginPath(); x.arc(50, 50, 30, 0, TAU); x.fill();
    x.globalAlpha = 1; x.fillStyle = "#0b0609"; x.beginPath(); x.arc(50 + dx, 50 - dx, 27.5, 0, TAU); x.fill();
    if (fl > 0) {
      x.save(); x.translate(29.5, 70.5); x.scale(fl, fl);
      x.globalAlpha = 0.35 * fl; x.fillStyle = "#ffb36b"; x.beginPath(); x.arc(0, 0, 9, 0, TAU); x.fill();
      x.globalAlpha = fl; x.fillStyle = "#fff3dc"; x.beginPath();
      x.moveTo(0, -17); x.lineTo(1.8, -1.8); x.lineTo(17, 0); x.lineTo(1.8, 1.8); x.lineTo(0, 17); x.lineTo(-1.8, 1.8); x.lineTo(-17, 0); x.lineTo(-1.8, -1.8); x.closePath(); x.fill();
      x.restore(); x.globalAlpha = 1;
    }
  }
  function finish() {
    if (done) return;
    done = true; c.classList.add("out");
    setTimeout(function () { c.remove(); }, 350);
  }
  // Leave once the account is on screen and the mark has closed (1.7 s). On a
  // slow line it stays up to 12 s (it left at 4 s onto a page still loading);
  // a tap skips it at any time.
  var app = document.getElementById("app"), ready = false;
  function check() { if (ready && performance.now() - t0 >= 1700) finish(); }
  if (app) new MutationObserver(function () { if (!app.querySelector(".boot0")) { ready = true; check(); } }).observe(app, { childList: true, subtree: true });
  setTimeout(finish, 12000);
  c.addEventListener("pointerdown", finish);
  (function loop(t) { if (c.isConnected) { draw(performance.now() - t0); if (!done) check(); requestAnimationFrame(loop); } })(0);
})();

// The exclusive themes' openings: the store's picture rises out of the dark,
// its visor lights and a scan crosses it, the lit letters behind flicker
// on, mist drifts and the blades glint, then the name comes up in neon.
// Layers moved by CSS (app.css #splash.living), which phones play smoothly;
// places are percentages of the picture's side.
// (A function, so the opening above can read it before this line runs.)
function livingThemes() {
  return {
    arda: { img: "arda.webp", title: "ArdaVPN", glowTop: 46, visor: [35.5, 28.5, 31, 7.5], glints: [[22.5, 24.5], [81, 24.5]] }
  };
}

function living(box, cv, x, cfg) {
  var done = false, t0 = 0;
  function el(tag, cls, st) { var e = document.createElement(tag); e.className = cls; if (st) e.setAttribute("style", st); return e; }
  var stage = el("div", "lv-stage"), v = cfg.visor;
  var img = el("img", "lv-img"); img.alt = "";
  var glow = el("img", "lv-glow", "clip-path:inset(0 0 " + (100 - cfg.glowTop) + "% 0)"); glow.alt = "";
  var visor = el("i", "lv-visor", "left:" + v[0] + "%;top:" + v[1] + "%;width:" + v[2] + "%;height:" + v[3] + "%");
  visor.append(el("i", "lv-scan"));
  stage.append(img, glow, visor, el("i", "lv-mist m1"), el("i", "lv-mist m2"), el("i", "lv-mist m3"));
  cfg.glints.forEach(function (p, n) { stage.append(el("i", "lv-glint", "left:" + p[0] + "%;top:" + p[1] + "%;animation-delay:" + (1 + n * 0.18) + "s")); });
  var name = el("b", "lv"); name.textContent = cfg.title;
  box.classList.add("living"); box.append(stage, name);
  function finish() {
    if (done) return;
    done = true; box.classList.add("out");
    setTimeout(function () { box.remove(); }, 450);
  }
  // Leave once the account is on screen and the opening has played (2.3 s);
  // on a slow line at most 12 s; a tap skips it.
  var app = document.getElementById("app"), ready = false;
  function check() { if (ready && t0 && performance.now() - t0 >= 2300) finish(); }
  if (app) new MutationObserver(function () { if (!app.querySelector(".boot0")) { ready = true; check(); } }).observe(app, { childList: true, subtree: true });
  setTimeout(finish, 12000);
  box.addEventListener("pointerdown", finish);
  img.onload = function () { t0 = performance.now(); box.classList.add("go"); setInterval(check, 150); };
  img.onerror = finish;
  img.src = glow.src = cfg.img;
}
