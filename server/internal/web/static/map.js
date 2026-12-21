// OpenPlaces web map. Every piece of place data is put on the page with
// textContent or checked http(s) URLs, never as HTML.
import * as maplibregl from "/static/vendor/maplibre-gl.mjs";

{
  const API = "/web/api/v1";
  const $ = (id) => document.getElementById(id);
  const results = $("results"), detail = $("detail"), hint = $("hint"), chips = $("chips");
  let map, category = "", lastResults = [], moveTimer = 0, inflight = null;

  const get = async (path, signal) => {
    const r = await fetch(API + path, { signal, credentials: "same-origin" });
    if (r.status === 401 || r.redirected) { location.reload(); throw new Error("signed out"); }
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    return r.json();
  };

  const post = async (path, body, signal) => {
    const r = await fetch(API + path, { method: "POST", body: JSON.stringify(body), headers: { "Content-Type": "application/json" }, signal, credentials: "same-origin" });
    if (r.status === 401 || r.redirected) { location.reload(); throw new Error("signed out"); }
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    return r.json();
  };

  const el = (tag, props = {}, ...kids) => {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(props)) {
      if (k === "class") n.className = v; else if (k === "text") n.textContent = v; else n.setAttribute(k, v);
    }
    for (const k of kids) if (k) n.append(k);
    return n;
  };
  const safeURL = (u) => { try { const x = new URL(u); return x.protocol === "https:" || x.protocol === "http:" ? x.href : null; } catch { return null; } };
  const link = (u, text) => { const h = safeURL(u); return h ? el("a", { href: h, target: "_blank", rel: "noopener noreferrer", text }) : null; };
  const stars = (r) => el("span", { class: "stars", text: "★".repeat(Math.round(r)) + "☆".repeat(5 - Math.round(r)) });
  const subline = (p) => [p.category, p.rating ? `${p.rating.toFixed(1)} ★ (${p.reviewCount})` : null, p.address].filter(Boolean).join(" · ");

  // ---------------------------------------------------------------- map
  async function start() {
    const cfg = await get("/config");
    map = new maplibregl.Map({
      container: "map", style: cfg.mapStyleUrl, center: [cfg.defaultCenter.lon, cfg.defaultCenter.lat],
      zoom: cfg.defaultZoom, attributionControl: { compact: true },
    });
    map.addControl(new maplibregl.NavigationControl(), "top-right");
    map.addControl(new maplibregl.GeolocateControl({ positionOptions: { enableHighAccuracy: true } }), "top-right");
    map.on("load", () => {
      // Label with a font the style already uses: tile hosts only serve their own fonts.
      const font = map.getStyle().layers.map((l) => l.layout?.["text-font"]).find((f) => Array.isArray(f)) || ["Noto Sans Regular"];
      map.addSource("places", { type: "geojson", data: empty(), cluster: true, clusterRadius: 40, clusterMaxZoom: 15 });
      map.addLayer({ id: "clusters", type: "circle", source: "places", filter: ["has", "point_count"],
        paint: { "circle-color": "#0f766e", "circle-opacity": 0.85, "circle-radius": ["step", ["get", "point_count"], 14, 20, 18, 100, 24] } });
      map.addLayer({ id: "cluster-count", type: "symbol", source: "places", filter: ["has", "point_count"],
        layout: { "text-field": ["get", "point_count_abbreviated"], "text-size": 12, "text-font": font }, paint: { "text-color": "#fff" } });
      map.addLayer({ id: "place", type: "circle", source: "places", filter: ["!", ["has", "point_count"]],
        paint: { "circle-color": ["case", ["boolean", ["get", "selected"], false], "#dc2626", "#0f766e"],
                 "circle-radius": 7, "circle-stroke-width": 2, "circle-stroke-color": "#fff" } });
      map.addLayer({ id: "place-label", type: "symbol", source: "places", filter: ["!", ["has", "point_count"]], minzoom: 15,
        layout: { "text-field": ["get", "name"], "text-size": 12, "text-offset": [0, 1.1], "text-anchor": "top", "text-optional": true, "text-font": font },
        paint: { "text-halo-color": "#fff", "text-halo-width": 1.5 } });
      map.on("click", "place", (e) => openPlace(e.features[0].properties.id));
      map.on("click", "clusters", async (e) => {
        const f = e.features[0];
        const z = await map.getSource("places").getClusterExpansionZoom(f.properties.cluster_id);
        map.easeTo({ center: f.geometry.coordinates, zoom: z });
      });
      for (const id of ["place", "clusters"]) {
        map.on("mouseenter", id, () => (map.getCanvas().style.cursor = "pointer"));
        map.on("mouseleave", id, () => (map.getCanvas().style.cursor = ""));
      }
      map.on("moveend", () => { clearTimeout(moveTimer); moveTimer = setTimeout(viewChanged, 300); });
      listen();
      viewChanged();
    });
    loadCategories();
  }

  const empty = () => ({ type: "FeatureCollection", features: [] });
  let selectedId = null;
  let visible = [];

  function draw() {
    const src = map.getSource("places");
    if (!src) return;
    src.setData({ type: "FeatureCollection", features: visible.map((p) => ({
      type: "Feature", geometry: { type: "Point", coordinates: [p.lon, p.lat] },
      properties: { id: p.id, name: p.name, selected: p.id === selectedId },
    })) });
  }

  // Runs when the camera stops moving (event-driven, never on a timer).
  async function loadVisible() {
    const b = map.getBounds();
    if (b.getEast() - b.getWest() > 2 || b.getNorth() - b.getSouth() > 2) {
      hint.textContent = "Zoom in to see places.";
      visible = []; draw(); return;
    }
    inflight?.abort();
    inflight = new AbortController();
    const bbox = [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()].map((x) => x.toFixed(5)).join(",");
    try {
      const r = await get(`/places/in-bbox?bbox=${bbox}&limit=800${category ? "&category=" + encodeURIComponent(category) : ""}`, inflight.signal);
      visible = r.places;
      hint.textContent = r.truncated ? "Showing the best-known places here; zoom in for more." : "";
      draw();
    } catch (e) { if (e.name !== "AbortError") hint.textContent = "Couldn't load places: " + e.message; }
  }

  const box = () => { const b = map.getBounds(); return [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()]; };

  // ---------------------------------------------------------------- collecting what is on screen
  let collectTimer = 0, reloadTimer = 0;
  const showCollecting = (v) => {
    $("collecting").textContent = v.status === "too-large" ? "Zoom in further to collect places here automatically."
      : v.status === "collecting" ? `Collecting places here… ${((100 * v.done) / v.total).toFixed(1)}%` : "";
  };

  function viewChanged() {
    loadVisible();
    // Wait until the map has rested a moment, so passing over places doesn't collect them.
    clearTimeout(collectTimer);
    collectTimer = setTimeout(async () => {
      try { showCollecting(await post("/view", { bbox: box() })); } catch (e) { $("collecting").textContent = "Not collecting: " + e.message; }
    }, 1200);
  }

  // The server pushes news about freshly stored places; EventSource reconnects by itself.
  function listen() {
    const es = new EventSource(API + "/events");
    let lost = false;
    es.addEventListener("open", () => { if (lost) viewChanged(); lost = false; });
    es.addEventListener("error", () => { lost = true; });
    es.addEventListener("view", (e) => showCollecting(JSON.parse(e.data)));
    es.addEventListener("places", (e) => {
      const [w, s, ea, n] = JSON.parse(e.data).bbox, [vw, vs, ve, vn] = box();
      if (w > ve || ea < vw || s > vn || n < vs) return;
      clearTimeout(reloadTimer);
      reloadTimer = setTimeout(loadVisible, 300);
    });
  }

  async function loadCategories() {
    const { categories } = await get("/categories?limit=14");
    for (const c of categories) {
      const chip = el("li", { role: "button", tabindex: "0", "aria-pressed": "false", text: c.name });
      const toggle = () => {
        category = category === c.name ? "" : c.name;
        for (const x of chips.children) x.setAttribute("aria-pressed", String(x.textContent === category));
        loadVisible();
      };
      chip.addEventListener("click", toggle);
      chip.addEventListener("keydown", (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); toggle(); } });
      chips.append(chip);
    }
  }

  // ---------------------------------------------------------------- search
  // Stored results show at once; the live answer from the source follows a moment later.
  let searching = null;
  $("search").addEventListener("submit", async (e) => {
    e.preventDefault();
    const q = $("q").value.trim();
    if (!q) return;
    searching?.abort();
    const mine = (searching = new AbortController());
    const c = map.getCenter(), lat = +c.lat.toFixed(5), lon = +c.lng.toFixed(5);
    const live = post("/places/search/live", { q, lat, lon }, mine.signal);
    live.catch(() => {});
    let stored = [];
    try {
      stored = (await get(`/places/search?q=${encodeURIComponent(q)}&lat=${lat}&lon=${lon}&limit=30`, mine.signal)).places;
      if (stored.length) { lastResults = stored; showResults(); fit(stored); }
      $("searching").textContent = "Searching live…";
      const fresh = (await live).places;
      const ids = new Set(fresh.map((p) => p.id));
      lastResults = [...fresh, ...stored.filter((p) => !ids.has(p.id))];
      // Don't pull the page away from someone already reading a place.
      if (detail.hidden) { showResults(); if (fresh.length) fit(fresh); }
      $("searching").textContent = "";
    } catch (err) {
      if (err.name === "AbortError") return;
      lastResults = stored;
      if (detail.hidden) showResults();
      $("searching").textContent = "Showing saved places only: " + err.message;
    }
  });

  function fit(places) {
    // Only the nearest few: far-away hits would zoom the map out over everything.
    const c = map.getCenter(), away = (p) => Math.hypot(p.lat - c.lat, (p.lon - c.lng) * Math.cos((c.lat * Math.PI) / 180));
    const b = new maplibregl.LngLatBounds();
    [...places].sort((x, y) => away(x) - away(y)).slice(0, 8).forEach((p) => b.extend([p.lon, p.lat]));
    map.fitBounds(b, { padding: 60, maxZoom: 16 });
  }

  function showResults() {
    detail.hidden = true; results.hidden = false;
    results.replaceChildren(...(lastResults.length ? lastResults.map((p) => {
      const li = el("li", { tabindex: "0" }, el("div", { class: "name", text: p.name }), el("div", { class: "sub", text: subline(p) }));
      li.addEventListener("click", () => openPlace(p.id, true));
      li.addEventListener("keydown", (e) => { if (e.key === "Enter") openPlace(p.id, true); });
      return li;
    }) : [el("li", { class: "sub", text: "No places found." })]));
  }

  // ---------------------------------------------------------------- details
  async function openPlace(id, fly) {
    let p;
    try { p = await get(`/places/${encodeURIComponent(id)}`); } catch (e) { hint.textContent = e.message; return; }
    selectedId = p.id;
    if (!visible.some((v) => v.id === p.id)) visible.push(p);
    draw();
    if (fly) map.flyTo({ center: [p.lon, p.lat], zoom: Math.max(map.getZoom(), 16) });
    results.hidden = true;
    detail.hidden = false;
    detail.replaceChildren(...renderDetail(p));
    detail.scrollIntoView({ block: "start" });
  }

  function renderDetail(p) {
    const back = el("button", { class: "back", type: "button", text: lastResults.length ? "← Results" : "← Close" });
    back.addEventListener("click", () => { selectedId = null; draw(); lastResults.length ? showResults() : (detail.hidden = true); });
    const out = [back, el("h2", { text: p.name })];
    const sub = el("div", { class: "sub" });
    if (p.rating) sub.append(stars(p.rating), ` ${p.rating.toFixed(1)} (${p.reviewCount}) · `);
    sub.append([p.category, p.priceRange].filter(Boolean).join(" · "));
    out.push(sub);
    if (p.status) out.push(el("p", { class: "sub", text: p.status }));

    const actions = el("div", { class: "actions" });
    const dir = link(`https://www.openstreetmap.org/directions?route=%3B${p.lat}%2C${p.lon}`, "Directions");
    if (dir) { dir.className = "btn small primary"; actions.append(dir); }
    for (const [u, t] of [[p.website, "Website"], [p.links?.menu, "Menu"]]) { const a = u && link(u, t); if (a) { a.className = "btn small"; actions.append(a); } }
    if (p.phone) actions.append(el("a", { class: "btn small", href: "tel:" + p.phone.replace(/[^\d+]/g, ""), text: p.phone }));
    out.push(actions);

    const info = el("section");
    if (p.description) info.append(el("p", { text: p.description }));
    if (p.address) info.append(el("p", { text: "📍 " + p.address }));
    if (p.plusCode) info.append(el("p", { class: "sub", text: "Plus code " + p.plusCode }));
    out.push(info);

    if (p.hours?.length) {
      const t = el("table");
      for (const h of p.hours) t.append(el("tr", {}, el("td", { text: h.day }), el("td", { text: h.hours.join(", ") })));
      out.push(el("section", {}, el("h3", { text: "Hours" }), t));
    }
    const ext = [...(p.links?.reservations || []).map((l) => [l, "Book"]), ...(p.links?.orderOnline || []).map((l) => [l, "Order"])];
    if (ext.length) {
      const s = el("section", {}, el("h3", { text: "Book or order" }));
      for (const [l, verb] of ext) { const a = link(l.url, `${verb} on ${l.source || new URL(l.url).host}`); if (a) s.append(el("div", {}, a)); }
      out.push(s);
    }
    if (p.images?.length) {
      const s = el("div", { class: "photos" });
      for (const im of p.images.slice(0, 12)) { const u = safeURL(im.url); if (u) s.append(el("img", { src: u, alt: im.title || "", loading: "lazy" })); }
      out.push(el("section", {}, el("h3", { text: "Photos" }), s));
    }
    if (p.about?.length) {
      const s = el("section", {}, el("h3", { text: "Amenities" }));
      for (const g of p.about) {
        const on = g.options.filter((o) => o.enabled).map((o) => o.name);
        const off = g.options.filter((o) => !o.enabled).map((o) => "no " + o.name.toLowerCase());
        s.append(el("p", {}, el("strong", { text: g.name + ": " }), [...on, ...off].join(", ")));
      }
      out.push(s);
    }
    if (p.reviewsPerRating) {
      const total = Object.values(p.reviewsPerRating).reduce((a, b) => a + b, 0) || 1;
      const s = el("section", {}, el("h3", { text: "Ratings" }));
      for (const k of ["5", "4", "3", "2", "1"]) {
        const n = p.reviewsPerRating[k] || 0, bar = el("i");
        bar.style.width = Math.round((n / total) * 160) + "px";
        s.append(el("div", { class: "bar" }, el("span", { text: k + "★" }), bar, el("span", { class: "sub", text: String(n) })));
      }
      out.push(s);
    }
    if (p.reviews?.length) {
      const s = el("section", {}, el("h3", { text: `Reviews (${p.reviews.length} saved)` }));
      for (const r of p.reviews) {
        const head = el("div", { class: "sub" }, el("strong", { text: r.author || "Anonymous" }), " · ", stars(r.rating), r.when ? " · " + r.when : "");
        s.append(el("div", { class: "review" }, head, r.text ? el("p", { text: r.text }) : null));
      }
      out.push(s);
    }
    const src = p.links?.source && link(p.links.source, "View the original listing");
    out.push(el("section", { class: "sub" }, src, el("div", { text: "Updated " + p.updatedAt.slice(0, 10) })));
    return out;
  }

  start().catch((e) => { hint.textContent = "Couldn't start the map: " + e.message; });
}
