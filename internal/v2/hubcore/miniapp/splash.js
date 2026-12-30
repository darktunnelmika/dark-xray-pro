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
// Places are fractions of the picture's side.
// (A function, so the opening above can read it before this line runs.)
function livingThemes() {
  return {
    arda: { img: "arda.webp", title: "ArdaVPN", rgb: "34,240,210", glowTop: 0.46, visor: { x: 0.355, y: 0.285, w: 0.31, h: 0.075 }, glints: [[0.225, 0.245], [0.81, 0.245]] }
  };
}

function living(box, cv, x, cfg) {
  var img = new Image(), done = false, t0 = 0, TAU = Math.PI * 2;
  var name = document.createElement("b"); name.className = "lv"; name.textContent = cfg.title;
  box.classList.add("living"); box.append(cv, name);
  var D = Math.min(window.devicePixelRatio || 1, 2), S = Math.min(innerWidth - 48, 320), W = S * D;
  cv.width = cv.height = W; cv.style.inlineSize = cv.style.blockSize = S + "px";
  var mist = [];
  for (var i = 0; i < 9; i++) mist.push({ x: Math.random(), y: 0.78 + Math.random() * 0.2, r: 0.12 + Math.random() * 0.14, v: (Math.random() - 0.5) * 0.00006 });
  function c01(v) { return Math.max(0, Math.min(1, v)); }
  function draw(ms) {
    x.setTransform(1, 0, 0, 1, 0, 0); x.clearRect(0, 0, W, W);
    var k = 1 - Math.pow(1 - c01(ms / 900), 3), sc = 1.1 - 0.1 * k;
    x.save(); x.globalAlpha = k;
    x.translate(W / 2, W / 2); x.scale(sc, sc); x.translate(-W / 2, -W / 2);
    x.filter = "brightness(" + (0.35 + 0.65 * k) + ")"; x.drawImage(img, 0, 0, W, W); x.filter = "none";
    var f = ms > 650 ? [0, 1, 0, 1, 1, 0, 1][Math.floor((ms - 650) / 70)] : 0;
    if (f === undefined) f = 1;
    if (f) { x.save(); x.beginPath(); x.rect(0, 0, W, W * cfg.glowTop); x.clip(); x.globalCompositeOperation = "lighter"; x.globalAlpha = 0.28 * k; x.drawImage(img, 0, 0, W, W); x.restore(); }
    x.restore();
    var v = cfg.visor, vk = c01((ms - 500) / 500);
    if (vk > 0) {
      var cx = (v.x + v.w / 2) * W, cy = (v.y + v.h / 2) * W;
      x.save(); x.globalCompositeOperation = "lighter";
      var g = x.createRadialGradient(cx, cy, 0, cx, cy, v.w * W * 0.75);
      g.addColorStop(0, "rgba(" + cfg.rgb + "," + 0.55 * vk * (0.85 + 0.15 * Math.sin(ms / 140)) + ")"); g.addColorStop(1, "rgba(" + cfg.rgb + ",0)");
      x.fillStyle = g; x.fillRect(0, 0, W, W);
      var sk = c01((ms - 800) / 650);
      if (sk > 0 && sk < 1) {
        x.beginPath(); x.ellipse(cx, cy, v.w * W / 2, v.h * W / 2, 0, 0, TAU); x.clip();
        var sx = (v.x + (v.w + 0.1) * sk - 0.05) * W, sg = x.createLinearGradient(sx - 0.05 * W, 0, sx + 0.05 * W, 0);
        sg.addColorStop(0, "rgba(255,255,255,0)"); sg.addColorStop(0.5, "rgba(230,255,250,0.9)"); sg.addColorStop(1, "rgba(255,255,255,0)");
        x.fillStyle = sg; x.fillRect(0, 0, W, W);
      }
      x.restore();
    }
    x.save(); x.globalCompositeOperation = "lighter";
    for (var j = 0; j < mist.length; j++) {
      var m = mist[j], mx = ((m.x + m.v * ms) % 1 + 1) % 1 * W, my = m.y * W, mr = m.r * W;
      var mg = x.createRadialGradient(mx, my, 0, mx, my, mr);
      mg.addColorStop(0, "rgba(" + cfg.rgb + "," + 0.16 * k + ")"); mg.addColorStop(1, "rgba(" + cfg.rgb + ",0)");
      x.fillStyle = mg; x.fillRect(mx - mr, my - mr, mr * 2, mr * 2);
    }
    x.restore();
    cfg.glints.forEach(function (p, n) {
      var s = Math.sin(c01((ms - 1000 - n * 180) / 260) * Math.PI);
      if (s <= 0) return;
      var gx = p[0] * W, gy = p[1] * W, r = 0.07 * W * s;
      x.save(); x.globalCompositeOperation = "lighter"; x.globalAlpha = s; x.fillStyle = "#e9fffb"; x.beginPath();
      x.moveTo(gx, gy - r); x.lineTo(gx + r * 0.12, gy - r * 0.12); x.lineTo(gx + r, gy); x.lineTo(gx + r * 0.12, gy + r * 0.12);
      x.lineTo(gx, gy + r); x.lineTo(gx - r * 0.12, gy + r * 0.12); x.lineTo(gx - r, gy); x.lineTo(gx - r * 0.12, gy - r * 0.12); x.closePath(); x.fill(); x.restore();
    });
    var eg = x.createRadialGradient(W / 2, W / 2, W * 0.3, W / 2, W / 2, W * 0.66);
    eg.addColorStop(0, "rgba(3,8,9,0)"); eg.addColorStop(1, "rgba(3,8,9,1)");
    x.fillStyle = eg; x.fillRect(0, 0, W, W);
    if (ms > 1150) name.classList.add("on");
  }
  function finish() {
    if (done) return;
    done = true; box.classList.add("out");
    setTimeout(function () { box.remove(); }, 450);
  }
  // Leave once the account is on screen and the opening has played (2.2 s);
  // on a slow line at most 12 s; a tap skips it.
  var app = document.getElementById("app"), ready = false;
  function check() { if (ready && t0 && performance.now() - t0 >= 2200) finish(); }
  if (app) new MutationObserver(function () { if (!app.querySelector(".boot0")) { ready = true; check(); } }).observe(app, { childList: true, subtree: true });
  setTimeout(finish, 12000);
  box.addEventListener("pointerdown", finish);
  img.onload = function () {
    t0 = performance.now();
    (function loop() { if (done || !box.isConnected) return; draw(performance.now() - t0); check(); requestAnimationFrame(loop); })();
  };
  img.onerror = finish;
  img.src = cfg.img;
}
