{
  // The map moves on its own: a pause button, and no motion for people who
  // asked their device for less. The status refreshes every 30 seconds.
  const box = document.querySelector(".mapbox");
  const svg = box && box.querySelector("svg.map");
  const btn = document.getElementById("motion");
  const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (svg && btn) {
    let on = !still;
    const apply = () => {
      try { on ? svg.unpauseAnimations() : svg.pauseAnimations(); } catch (e) {}
      box.classList.toggle("still", !on);
      btn.textContent = on ? btn.dataset.pause : btn.dataset.play;
    };
    if (still) { svg.querySelectorAll(".pk").forEach((p) => p.remove()); btn.hidden = true; }
    btn.addEventListener("click", () => { on = !on; apply(); });
    apply();
  }
  const list = document.querySelector("ul.status");
  const live = document.querySelector(".live");
  if (list && live) {
    const lang = document.documentElement.lang === "en" ? "en" : "fa";
    const refresh = async () => {
      if (document.hidden) return;
      try {
        const r = await fetch("/status.json?lang=" + lang, { cache: "no-store" });
        if (!r.ok) return;
        const d = await r.json();
        live.querySelector(".line").textContent = d.line;
        live.querySelector(".when").textContent = d.updated;
        live.classList.toggle("some", !d.all_up);
        for (const sv of d.servers || []) {
          const li = list.querySelector('[data-id="' + CSS.escape(sv.id) + '"]');
          if (li) {
            const st = li.querySelector(".st");
            st.className = "st " + (sv.up ? "up" : "upg");
            st.textContent = sv.up ? list.dataset.up : list.dataset.upg;
          }
          if (svg) {
            for (const g of svg.querySelectorAll('[data-id="' + CSS.escape(sv.id) + '"]')) g.classList.toggle("upg", !sv.up);
          }
        }
      } catch (e) {}
    };
    setInterval(refresh, 30000);
    document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
  }
}
