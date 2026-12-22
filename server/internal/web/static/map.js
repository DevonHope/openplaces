// OpenPlaces web map. Every piece of place data is put on the page with
// textContent or checked http(s) URLs, never as HTML.
import * as maplibregl from "/static/vendor/maplibre-gl.mjs";
import { layers as allLayers } from "/static/layers/index.js";
import { createAddresses } from "/static/addresses.js";
import { contributions } from "/static/contributions.js";
import { createDirections } from "/static/directions.js";
import { lists } from "/static/lists.js";
import { osmSection } from "/static/osm.js";

{
  const API = "/web/api/v1";
  const $ = (id) => document.getElementById(id);
  const results = $("results"), detail = $("detail"), hint = $("hint"), chips = $("chips");
  // Names this page to the server, which sends news about its view to it alone.
  const client = Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, "0")).join("");
  const pushed = []; // [event name, function] of layers that follow live data
  let map, cfg, layers = [], directions = null, addresses = null, category = "", lastResults = [], moveTimer = 0, inflight = null;

  const get = async (path, signal) => {
    const r = await fetch(API + path, { signal, credentials: "same-origin" });
    if (r.status === 401 || r.redirected) { location.reload(); throw new Error("signed out"); }
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    return r.json();
  };

  const send = async (method, path, body, signal) => {
    const r = await fetch(API + path, { method, body: body && JSON.stringify(body), headers: { "Content-Type": "application/json" }, signal, credentials: "same-origin" });
    if (r.status === 401 || r.redirected) { location.reload(); throw new Error("signed out"); }
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    return r.status === 204 ? null : r.json();
  };
  const post = (path, body, signal) => send("POST", path, body, signal);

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
    cfg = await get("/config");
    layers = allLayers.filter((l) => !l.needs || cfg[l.needs]);
    lists.start({ el, get, send, panel, openPlace, fly: (p) => map.flyTo({ center: [p.lon, p.lat], zoom: Math.max(map.getZoom(), 16) }), addresses: () => addresses, directions: () => directions,
      search: async (q, signal) => { const c = map.getCenter().wrap(); return (await get(`/places/search?q=${encodeURIComponent(q)}&lat=${c.lat.toFixed(4)}&lon=${c.lng.toFixed(4)}&limit=5`, signal)).places; } });
    pushed.push(["lists", lists.load], ["open", lists.load]);
    $("mine").addEventListener("click", () => lists.show());
    if (cfg.addresses) addresses = createAddresses({ el, link, get, openPlace, directions: () => directions, saver: lists.saver, panel }, cfg.addresses);
    if (cfg.directions) startDirections();
    map = new maplibregl.Map({
      container: "map", style: cfg.mapStyleUrl, center: [cfg.defaultCenter.lon, cfg.defaultCenter.lat],
      zoom: cfg.defaultZoom, hash: true, attributionControl: { compact: true },
      refreshExpiredTiles: false, // MapLibre would load tiles again on a timer
    });
    map.addControl(new maplibregl.NavigationControl(), "top-right");
    const me = new maplibregl.GeolocateControl({ positionOptions: { enableHighAccuracy: true } });
    map.addControl(me, "top-right");
    me.on("geolocate", (e) => addresses?.at(e.coords.latitude, e.coords.longitude, true));
    map.on("style.load", decorate);
    map.on("load", () => {
      map.on("click", clicked);
      map.on("mousemove", (e) => (map.getCanvas().style.cursor = placesAt(e.point, 4).length || layers.some((l) => l.hit?.(map, e.point)) ? "pointer" : ""));
      map.on("moveend", () => { clearTimeout(moveTimer); moveTimer = setTimeout(viewChanged, 300); });
      listen();
      viewChanged();
      addresses?.start(map);
    });
    layerSwitches();
    loadCategories();
  }

  const empty = () => ({ type: "FeatureCollection", features: [] });
  let selectedId = null;
  let visible = [];

  // ---------------------------------------------------------------- places on the map
  // Every place is its own marker with its name. Where they would overlap, the
  // better known one wins, so zooming in shows more; from ALL_ZOOM on every known
  // place has a marker, and only names still give way to each other.
  const ALL_ZOOM = 17;
  const KINDS = [
    ["food", "#c2410c", /restaurant|cafe|café|coffee|bakery|bar\b|pub\b|food|pizza|dessert|ice cream|tea|deli|diner|bistro|grill|steak|sushi/i],
    ["shop", "#1d4ed8", /store|shop|market|mall|supplier|dealer|boutique|florist|butcher|wholesaler|grocer/i],
    ["health", "#be123c", /hospital|clinic|doctor|dent|pharmac|medical|physio|optom|veterinar|health|therap|chiro/i],
    ["nature", "#15803d", /park\b|garden|playground|trail|beach|nature|field|zoo|lake|river|pond|creek|bay\b|island|woods|wetland|reservoir|recreation ground/i],
    ["culture", "#7e22ce", /museum|gallery|theat|cinema|library|attraction|venue|church|mosque|temple|synagogue|monument|art\b/i],
    ["travel", "#0369a1", /station|airport|parking|hotel|hostel|bus\b|transit|charging|gas|rental/i],
    ["public", "#475569", /government|office|school|college|university|police|fire|city hall|court|embassy|bank|atm|post/i],
    ["found", "#dc2626", /(?!)/], // search results, whatever they are
    ["other", "#0f766e", /./],
  ];
  const kindOf = (p) => (KINDS.find(([, , re]) => re.test(p.category || "")) || KINDS.at(-1))[0];

  function dot(color) { // drawn at double size for sharp screens
    const c = document.createElement("canvas");
    c.width = c.height = 36;
    const g = c.getContext("2d");
    for (const [radius, fill] of [[16, "#fff"], [12.5, color], [4.5, "#fff"]]) { g.beginPath(); g.arc(18, 18, radius, 0, 7); g.fillStyle = fill; g.fill(); }
    return g.getImageData(0, 0, 36, 36);
  }

  // Adds everything of ours to a freshly loaded base style.
  let base = new Set(); // sources of the base map
  function decorate() {
    base = new Set(Object.keys(map.getStyle().sources));
    const style = map.getStyle().layers;
    // Label with a font the style already uses: tile hosts only serve their own fonts.
    const fonts = style.map((l) => l.layout?.["text-font"]).filter((f) => Array.isArray(f) && typeof f[0] === "string");
    const font = fonts.find((f) => !/italic|oblique/i.test(f[0])) || fonts[0] || ["Noto Sans Regular"];
    // The base map's own shop symbols would show the same places twice.
    for (const l of style) if (l["source-layer"] === "poi" && !/transit/.test(l.id)) map.setLayoutProperty(l.id, "visibility", "none");
    for (const [kind, color] of KINDS) map.addImage("dot-" + kind, dot(color), { pixelRatio: 2 });
    map.addSource("places", { type: "geojson", data: empty(), attribution: '<a href="https://www.openstreetmap.org/copyright" target="_blank">© OpenStreetMap contributors</a>' });
    const color = ["match", ["get", "kind"], ...KINDS.slice(0, -1).flatMap(([k, c]) => [k, c]), KINDS.at(-1)[1]];
    const image = ["concat", "dot-", ["get", "kind"]];
    map.addLayer({ id: "places-all", type: "symbol", source: "places", minzoom: ALL_ZOOM,
      layout: { "icon-image": image, "icon-allow-overlap": true, "icon-ignore-placement": true, "symbol-sort-key": ["-", 0, ["get", "rank"]] } });
    map.addLayer({ id: "places", type: "symbol", source: "places",
      layout: { "icon-image": image, "text-field": ["get", "name"], "text-font": font, "text-size": ["interpolate", ["linear"], ["zoom"], 12, 11, 17, 13],
        "text-variable-anchor": ["left", "right", "top", "bottom"], "text-radial-offset": 0.85, "text-justify": "auto", "text-max-width": 9,
        "icon-padding": 1, "text-padding": 2, "symbol-sort-key": ["get", "rank"] },
      paint: { "text-color": color, "text-halo-color": "#fff", "text-halo-width": 1.6 } });
    map.addLayer({ id: "places-selected", type: "circle", source: "places", filter: ["==", ["get", "id"], selectedId ?? -1],
      paint: { "circle-color": "#dc2626", "circle-radius": 9, "circle-stroke-width": 3, "circle-stroke-color": "#fff" } });
    for (const l of layers) { l.add(map, { get, post, el, link, font, before: "places-all", panel, openPlace, cfg,
      placesAt: (pt) => (directions?.picking() ? [0] : placesAt(pt, 4)), // that click is not for the layers
      legend: $("legend-" + l.id), client, on: (name, fn) => pushed.push([name, fn]) }); l.show(map, isOn(l)); }
    directions?.add(map);
    draw();
  }

  function draw() {
    // What was searched for comes first, so every result has its marker.
    const found = results.hidden ? [] : lastResults, ids = new Set(found.map((p) => p.id));
    map.getSource("places")?.setData({ type: "FeatureCollection", features: [...found, ...visible.filter((p) => !ids.has(p.id))].map((p, i) => ({
      type: "Feature", geometry: { type: "Point", coordinates: [p.lon, p.lat] },
      properties: { id: p.id, name: p.name, kind: ids.has(p.id) ? "found" : kindOf(p), rank: i }, // the server sends the best known first
    })) });
    if (map.getLayer("places-selected")) map.setFilter("places-selected", ["==", ["get", "id"], selectedId ?? -1]);
  }

  function placesAt(pt, reach) {
    const found = map.queryRenderedFeatures([[pt.x - reach, pt.y - reach], [pt.x + reach, pt.y + reach]], { layers: ["places-selected", "places", "places-all"].filter((l) => map.getLayer(l)) });
    return [...new Set(found.map((f) => f.properties.id))];
  }

  function clicked(e) {
    const ids = placesAt(e.point, 4);
    if (directions?.click(e, visible.find((p) => p.id === ids[0]))) return;
    for (const l of layers) { const go = l.hit?.(map, e.point); if (go) return go(); }
    if (ids.length === 1) return openPlace(ids[0]);
    if (!ids.length) {
      // An empty spot has an address. A stop or a bike on it is for its layer.
      const { x, y } = e.point, at = e.lngLat.wrap();
      if (!map.queryRenderedFeatures([[x - 4, y - 4], [x + 4, y + 4]]).some((f) => !base.has(f.source))) addresses?.at(at.lat, at.lng);
      return;
    }
    // Several places on one spot, as in a mall: let the user pick.
    addresses?.clear(); saved = [];
    lastResults = visible.filter((p) => ids.includes(p.id));
    showResults();
  }

  // ---------------------------------------------------------------- directions
  function startDirections() {
    const root = $("directions"), go = $("go"), rest = ["search", "mine", "chips", "hint", "collecting", "searching"].map($);
    go.hidden = false;
    directions = createDirections({ el, link, get, post, root, addresses, saved: (q) => (q ? lists.find(q).items : lists.shortcuts()), opened: (open) => {
      go.textContent = directions?.trip ? "← Back to the directions" : "Directions";
      go.hidden = open;
      for (const n of rest) n.hidden = open;
      if (open) { leavePanel(); selectedId = null; draw(); detail.hidden = results.hidden = true; }
    } }, cfg.directions);
    go.addEventListener("click", () => directions.open());
    pushed.push(["closures", (e) => directions.closuresChanged(JSON.parse(e.data).bbox)]);
  }

  // ---------------------------------------------------------------- optional layers
  const isOn = (l) => { const v = localStorage.getItem("layer." + l.id); return v === null ? !!l.on : v === "1"; };

  const boxes = {}; // the switches, by layer
  const turnOn = (id) => { if (boxes[id] && !boxes[id].checked) boxes[id].click(); };

  function layerSwitches() {
    if (!layers.length) return;
    $("layers").hidden = false;
    for (const l of layers) {
      const box = el("input", { type: "checkbox" });
      box.checked = isOn(l);
      boxes[l.id] = box;
      box.addEventListener("change", () => { localStorage.setItem("layer." + l.id, box.checked ? "1" : "0"); l.show(map, box.checked); });
      $("layers").append(el("label", {}, box, " " + l.label), el("div", { class: "legend", id: "legend-" + l.id, hidden: "" }));
    }
  }

  let panelClosed = null; // tells a layer that its details are gone
  const leavePanel = () => { const f = panelClosed; panelClosed = null; f?.(); };
  const leaveDirections = () => { if (directions && !$("directions").hidden) directions.hide(); };

  // from, if given, says where the panel was opened from: { text, go }.
  function panel(nodes, closed, from) {
    leavePanel(); leaveDirections();
    panelClosed = closed;
    const back = backButton(from);
    selectedId = null; draw();
    results.hidden = true; detail.hidden = false;
    detail.replaceChildren(back, ...nodes);
    detail.scrollIntoView({ block: "start" });
  }

  function backButton(from) {
    const listed = lastResults.length || lines.results.length || saved.length || addresses?.items().length;
    const b = el("button", { class: "back", type: "button", text: from?.text || (listed ? "← Results" : "← Close") });
    b.addEventListener("click", () => { leavePanel(); selectedId = null; draw(); from ? from.go() : listed ? showResults() : (detail.hidden = true); });
    return b;
  }

  // Runs when the camera stops moving (event-driven, never on a timer).
  async function loadVisible() {
    inflight?.abort();
    inflight = new AbortController();
    const bbox = box().map((x) => x.toFixed(5)).join(",");
    try {
      const r = await get(`/places/in-bbox?bbox=${bbox}&limit=1000${category ? "&category=" + encodeURIComponent(category) : ""}`, inflight.signal);
      visible = r.places;
      hint.textContent = r.truncated ? "Zoom in to see more places." : "";
      draw();
    } catch (e) { if (e.name !== "AbortError") hint.textContent = "Couldn't load places: " + e.message; }
  }

  const box = () => {
    const b = map.getBounds(), within = (x, most) => Math.max(-most, Math.min(most, x));
    return [within(b.getWest(), 180), within(b.getSouth(), 90), within(b.getEast(), 180), within(b.getNorth(), 90)];
  };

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
    const es = new EventSource(API + "/events?client=" + client);
    for (const [name, fn] of pushed) es.addEventListener(name, fn);
    let lost = false;
    es.addEventListener("open", () => { if (lost) viewChanged(); lost = false; });
    es.addEventListener("error", () => { lost = true; });
    es.addEventListener("view", (e) => showCollecting(JSON.parse(e.data)));
    es.addEventListener("contributions", (e) => dispatchEvent(new CustomEvent("contributions", { detail: JSON.parse(e.data) })));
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
    clearTimeout(typed); guessing?.abort();
    const mine = (searching = new AbortController());
    const c = map.getCenter(), lat = +c.lat.toFixed(5), lon = +c.lng.toFixed(5);
    let stored = [];
    const own = lists.find(q);
    saved = own.items;
    if (saved.length) { lastResults = []; showResults(); }
    try {
      // What the text looks like decides which comes first.
      const [address] = await Promise.all([addresses?.search(q, mine.signal), findLines(q, mine.signal)]);
      const street = address && !lines.likely;
      if (street || lines.likely) { lastResults = []; showResults(); }
      if (street) addresses.go(addresses.first);
      // Addresses, lines and the user's own names are looked up here only; other searches also go to the source.
      const live = address || lines.likely || own.exact ? null : post("/places/search/live", { q, lat, lon }, mine.signal);
      live?.catch(() => {});
      stored = (await get(`/places/search?q=${encodeURIComponent(q)}&lat=${lat}&lon=${lon}&limit=60`, mine.signal)).places;
      if (stored.length || saved.length || addresses?.first || lines.results.length) { lastResults = stored; showResults(); if (!street && !lines.likely && !own.exact && stored.length) fit(stored); }
      if (!live) { $("searching").textContent = ""; return; }
      $("searching").textContent = "Searching live…";
      const slow = setTimeout(() => { if (searching === mine) $("searching").textContent = "Still searching. A place nobody here has looked for before can take 20 seconds."; }, 4000);
      live.catch(() => {}).finally(() => clearTimeout(slow));
      const fresh = (await live).places;
      const ids = new Set(fresh.flatMap((p) => [p.id, p.osmPlaceId])); // a place can just have absorbed its OSM twin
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

  // Lines of public transit that fit the text.
  const transit = allLayers.find((l) => l.find);
  let lines = { likely: false, results: [] };
  let saved = []; // on the user's lists, that fit the text
  async function findLines(q, signal) {
    lines = { likely: false, results: [] };
    const c = map.getCenter().wrap();
    try { lines = await transit.find(q.trim(), `lat=${c.lat.toFixed(4)}&lon=${c.lng.toFixed(4)}`, signal); } catch (e) { if (e.name === "AbortError") throw e; }
    return lines.likely;
  }

  // Addresses and lines are found while typing.
  let typed = 0, guessing = null;
  $("q").addEventListener("input", () => {
    clearTimeout(typed);
    guessing?.abort();
    typed = setTimeout(async () => {
      const q = $("q").value.trimStart();
      if (!q.trim()) return;
      searching?.abort();
      const mine = (guessing = new AbortController());
      try {
        const known = await Promise.all([q.trim().length < 3 ? addresses?.clear() : addresses?.search(q, mine.signal), findLines(q, mine.signal)]);
        saved = lists.find(q).items;
        if (known.some(Boolean) || saved.length) { lastResults = []; showResults(); }
      } catch { /* typed on */ }
    }, 200);
  });

  function fit(places) {
    // Only the nearest few: far-away hits would zoom the map out over everything.
    const c = map.getCenter(), away = (p) => Math.hypot(p.lat - c.lat, (p.lon - c.lng) * Math.cos((c.lat * Math.PI) / 180));
    const b = new maplibregl.LngLatBounds();
    [...places].sort((x, y) => away(x) - away(y)).slice(0, 8).forEach((p) => b.extend([p.lon, p.lat]));
    map.fitBounds(b, { padding: 60, maxZoom: 16 });
  }

  function showResults() {
    queueMicrotask(draw);
    leavePanel(); leaveDirections();
    detail.hidden = true; results.hidden = false;
    const streets = addresses?.items(lastResults.length) || [], first = addresses?.likely;
    const rows = lines.results.slice(0, lines.likely ? 8 : 2).map((r) => {
      const li = transit.item(r), go = () => { turnOn(transit.id); transit.open(r); };
      li.addEventListener("click", go);
      li.addEventListener("keydown", (e) => { if (e.key === "Enter") go(); });
      return li;
    });
    results.replaceChildren(...saved.map((i) => lists.row(i, () => lists.open(i))), ...rows, ...(first ? streets : []), ...(lastResults.length ? lastResults.map((p) => {
      const li = el("li", { tabindex: "0" }, el("div", { class: "name", text: p.name }), el("div", { class: "sub", text: subline(p) }));
      li.addEventListener("click", () => openPlace(p.id, true));
      li.addEventListener("keydown", (e) => { if (e.key === "Enter") openPlace(p.id, true); });
      return li;
    }) : streets.length || rows.length || saved.length ? [] : [el("li", { class: "sub", text: "No places found." })]), ...(first ? [] : streets));
  }

  // ---------------------------------------------------------------- details
  async function openPlace(id, fly, from) {
    let p;
    try { p = await get(`/places/${encodeURIComponent(id)}`); } catch (e) { hint.textContent = e.message; return; }
    leavePanel(); leaveDirections();
    selectedId = p.id;
    if (!visible.some((v) => v.id === p.id)) visible.push(p);
    draw();
    if (fly) map.flyTo({ center: [p.lon, p.lat], zoom: Math.max(map.getZoom(), 16) });
    results.hidden = true;
    detail.hidden = false;
    detail.replaceChildren(...renderDetail(p, from));
    detail.scrollIntoView({ block: "start" });
  }

  function renderDetail(p, from) {
    const save = lists.saver({ placeId: p.id });
    const out = [backButton(from), el("h2", { text: p.name })];
    const sub = el("div", { class: "sub" });
    if (p.rating) sub.append(stars(p.rating), ` ${p.rating.toFixed(1)} (${p.reviewCount}) · `);
    sub.append([p.category, p.priceRange].filter(Boolean).join(" · "));
    out.push(sub);
    if (p.status) out.push(el("p", { class: "sub", text: p.status }));

    const actions = el("div", { class: "actions" });
    const dir = directions ? el("button", { type: "button", text: "Directions" }) : link(`https://www.openstreetmap.org/directions?route=%3B${p.lat}%2C${p.lon}`, "Directions");
    if (directions) dir.addEventListener("click", () => directions.open(p));
    dir.className = "btn small primary";
    actions.append(dir, save.button);
    for (const [u, t] of [[p.website, "Website"], [p.links?.menu, "Menu"]]) { const a = u && link(u, t); if (a) { a.className = "btn small"; actions.append(a); } }
    if (p.phone) actions.append(el("a", { class: "btn small", href: "tel:" + p.phone.replace(/[^\d+]/g, ""), text: p.phone }));
    out.push(actions, save.section);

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
    out.push(contributions(p.id, { get, post, el }));
    if (p.reviews?.length) {
      const s = el("section", {}, el("h3", { text: `Reviews (${p.reviews.length} saved)` }));
      for (const r of p.reviews) {
        const head = el("div", { class: "sub" }, el("strong", { text: r.author || "Anonymous" }), " · ", stars(r.rating), r.when ? " · " + r.when : "");
        s.append(el("div", { class: "review" }, head, r.text ? el("p", { text: r.text }) : null));
      }
      out.push(s);
    }
    const osm = osmSection(p, { el, link });
    if (osm) out.push(osm);
    const src = p.links?.source && link(p.links.source, "View the original listing");
    out.push(el("section", { class: "sub" }, src, el("div", { text: "Updated " + p.updatedAt.slice(0, 10) })));
    return out;
  }

  start().catch((e) => { hint.textContent = "Couldn't start the map: " + e.message; });
}
