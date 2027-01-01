// OpenPlaces web map. Every piece of place data is put on the page with
// textContent or checked http(s) URLs, never as HTML.
import * as maplibregl from "/static/vendor/maplibre-gl.mjs";
import { layers as allLayers } from "/static/layers/index.js";
import { createAddresses } from "/static/addresses.js";
import { createBrowse } from "/static/browse.js";
import { contributions } from "/static/contributions.js";
import { createDirections } from "/static/directions.js";
import { lists } from "/static/lists.js";
import { createLooks } from "/static/looks.js";
import { osmSection } from "/static/osm.js";
import { createRegions } from "/static/regions.js";
import { drawSettings } from "/static/settings.js";
import { createShell } from "/static/shell.js";
import { createStream } from "/static/stream.js";
import { button, el, icon, iconButton, link, safeURL } from "/static/ui.js";

{
  const API = "/web/api/v1";
  const $ = (id) => document.getElementById(id);
  const results = $("results"), detail = $("detail"), hint = $("hint"), chips = $("chips");
  // Names this page to the server, which sends news about its view to it alone.
  const client = Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, "0")).join("");
  const news = createStream(API + "/events?client=" + client);
  let map, cfg, looks, layers = [], directions = null, addresses = null, regions = null, category = "", lastResults = [], moveTimer = 0, inflight = null, me = null;

  const send = async (method, path, body, signal) => {
    const r = await fetch(API + path, { method, body: body && JSON.stringify(body), headers: body && { "Content-Type": "application/json" }, signal, credentials: "same-origin" });
    if (r.status === 401 || r.redirected) { location.reload(); throw new Error("signed out"); }
    if (!r.ok) throw Object.assign(new Error((await r.json().catch(() => ({}))).error || r.statusText), { status: r.status });
    return r.status === 204 ? null : r.json();
  };
  const get = (path, signal) => send("GET", path, undefined, signal);
  const post = (path, body, signal) => send("POST", path, body, signal);

  const count = new Intl.NumberFormat();
  const stars = (r) => el("span", { class: "stars", text: "★".repeat(Math.round(r)) + "☆".repeat(5 - Math.round(r)) });

  // ---------------------------------------------------------------- the frame
  const shell = createShell({
    at: { explore: () => explore(), directions: () => directions.open(), saved: () => lists.show(), settings: () => settings() },
    again(place) {
      if (place === "explore") { forget(); explore(); } else if (place === "saved") lists.show();
      $("panel").scrollTo({ top: 0, behavior: "smooth" });
    },
    moved: () => writeSpot(),
  });
  const browse = createBrowse({ kindOf: (p) => kindOf(p), openPlace: (id) => openPlace(id, true), shell, filtered: () => draw(),
    middle: () => { if (me) return { ...me, mine: true }; const c = map.getCenter(); return { lat: c.lat, lon: c.lng }; } });

  const listed = () => lastResults.length || lines.results.length || saved.length || addresses?.items().length;
  // Explore: the results if something was searched for, else the places around.
  function explore() {
    leavePanel(); leaveDirections();
    selectedId = null; draw();
    if (listed()) return showResults();
    shell.back = null;
    shell.show("here");
  }
  function forget() {
    searching?.abort(); clearTimeout(typed); guessing?.abort();
    $("q").value = ""; $("clear").hidden = true; $("searching").textContent = "";
    lastResults = []; saved = []; lines = { likely: false, results: [] }; addresses?.clear();
  }

  function settings() {
    leavePanel(); leaveDirections();
    drawSettings($("settings"), { ...$("shell").dataset, layers: () => showLayers(true), regions: regions && (() => regions.open({ text: "Settings", go: settings, at: "settings" })) });
    shell.back = explore;
    shell.show("settings", "settings", "page");
  }

  // Where the map is stands in the address, to share it and to find it again after a reload.
  const spotOf = (hash) => { const m = hash.match(/^#(\d+(?:\.\d+)?)\/(-?\d+(?:\.\d+)?)\/(-?\d+(?:\.\d+)?)/); return m && Math.abs(m[2]) <= 90 ? { zoom: +m[1], center: [+m[3], +m[2]] } : null; };
  function writeSpot() {
    if (!map) return;
    const c = map.getCenter().wrap();
    history.replaceState(history.state, "", `${location.pathname}#${+map.getZoom().toFixed(2)}/${c.lat.toFixed(5)}/${c.lng.toFixed(5)}`);
  }
  addEventListener("hashchange", () => {
    const s = spotOf(location.hash), c = map?.getCenter();
    if (s && c && Math.hypot(s.center[0] - c.lng, s.center[1] - c.lat) > 1e-4) map.jumpTo(s);
  });

  // Moves the map so that its target is seen, not hidden by the sheet or the panel.
  function mindful(m) {
    const fly = m.flyTo.bind(m), fit = m.fitBounds.bind(m);
    let fitting = false;
    m.flyTo = (o, data) => { const c = shell.covered(); return fly(fitting ? o : { offset: [c.left / 2, (c.top - c.bottom) / 2], ...o }, data); };
    m.fitBounds = (b, o, data) => {
      const c = shell.covered(), p = o.padding;
      fitting = true;
      try { return fit(b, { ...o, padding: { top: p + c.top, bottom: p + c.bottom, left: p + c.left, right: p } }, data); } finally { fitting = false; }
    };
  }

  // ---------------------------------------------------------------- map
  async function start() {
    const linked = new URLSearchParams(location.search); // a shared place or spot
    cfg = await get("/config");
    looks = createLooks(cfg.looks);
    layers = allLayers.filter((l) => !l.needs || cfg[l.needs]);
    lists.start({ el, get, send, panel, openPlace, fly: (p) => map.flyTo({ center: [p.lon, p.lat], zoom: Math.max(map.getZoom(), 16) }), addresses: () => addresses, directions: () => directions,
      search: async (q, signal) => { const c = map.getCenter().wrap(); return (await get(`/places/search?q=${encodeURIComponent(q)}&lat=${c.lat.toFixed(4)}&lon=${c.lng.toFixed(4)}&limit=5`, signal)).places; } });
    news.on("lists", lists.load); news.on("open", lists.load);
    if (cfg.addresses) addresses = createAddresses({ el, link, get, openPlace, directions: () => directions, saver: lists.saver, panel, begin: shell.begin }, cfg.addresses);
    if (cfg.areas) {
      regions = createRegions({ get, post, send, panel, credit: cfg.areas.credit, map: () => map, middle: () => map.getCenter().wrap(),
        fit: ([w, s, e, n]) => map.fitBounds([[w, s], [e, n]], { padding: 40, maxZoom: 14 }) });
      news.on("region", regions.changed);
    }
    if (cfg.directions) startDirections();
    map = new maplibregl.Map({
      container: "map", style: looks.now.styleUrl, center: [cfg.defaultCenter.lon, cfg.defaultCenter.lat], zoom: cfg.defaultZoom, ...spotOf(location.hash),
      attributionControl: { compact: true },
      pixelRatio: Math.min(devicePixelRatio, 2), // three or four pixels to a point can't be seen in a map, but have to be drawn
      refreshExpiredTiles: false, // MapLibre would load tiles again on a timer
    });
    mindful(map);
    looks.use(map);
    addresses?.use(map);
    map.addControl(new maplibregl.NavigationControl(), "top-right");
    const here = new maplibregl.GeolocateControl({ positionOptions: { enableHighAccuracy: true }, trackUserLocation: false });
    map.addControl(here, "top-right");
    here.on("geolocate", (e) => { me = { lat: e.coords.latitude, lon: e.coords.longitude }; browse.draw(); addresses?.at(me.lat, me.lon, true); });
    map.on("style.load", decorate);
    map.on("error", (e) => {
      if (looks.ready || e.error?.url !== looks.now.styleUrl) return;
      if (!looks.undo()) $("searching").textContent = "Couldn't load the map's background. The list works; choose another look, or reload the page.";
    });
    map.on("click", (e) => { if (looks.ready) clicked(e); });
    map.on("mousemove", (e) => { if (looks.ready) map.getCanvas().style.cursor = placesAt(e.point, 4).length || layers.some((l) => l.hit?.(map, e.point)) ? "pointer" : ""; });
    map.on("moveend", () => { clearTimeout(moveTimer); moveTimer = setTimeout(viewChanged, 300); });
    // Small screens: the credits are read, then make room. The (i) brings them back.
    if (shell.small()) setTimeout(() => { const c = map.getContainer().querySelector(".maplibregl-ctrl-attrib"); if (c?.matches(".maplibregl-compact-show")) c.querySelector(".maplibregl-ctrl-attrib-button").click(); }, 6000);
    map.on("rotate", () => map.getContainer().classList.toggle("turned", Math.abs(map.getBearing()) > 0.5)); // then there is a button to turn it back
    layerSheet();
    loadCategories().catch((e) => { hint.textContent = "Couldn't load the kinds of places: " + e.message; });
    listen();
    viewChanged();
    const at = linked.get("at")?.match(/^(-?\d{1,2}(?:\.\d+)?),(-?\d{1,3}(?:\.\d+)?)$/);
    if (/^\d+$/.test(linked.get("place") || "")) openPlace(linked.get("place"), true);
    else if (at && addresses && Math.abs(at[1]) <= 90 && Math.abs(at[2]) <= 180) { map.jumpTo({ center: [+at[2], +at[1]], zoom: 17 }); addresses.at(+at[1], +at[2]); }
  }

  const empty = () => ({ type: "FeatureCollection", features: [] });
  let selectedId = null;
  let visible = [];

  // ---------------------------------------------------------------- places on the map
  // Every place is its own marker with its name. Where they would overlap, the
  // better known one wins, so zooming in shows more; from ALL_ZOOM on every known
  // place has a marker, and only names still give way to each other.
  const ALL_ZOOM = 17;
  const NAMED = 300; // how many of the best known try for a name on a small screen, where some 80 fit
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
    // The lowest of the names that lie above all roads and buildings; lines of ours go under it.
    const drawn = map.getStyle().layers, names = drawn[drawn.findLastIndex((l) => l.type !== "symbol") + 1]?.id;
    looks.dress(names);
    for (const s of Object.keys(map.getStyle().sources)) base.add(s);
    const style = map.getStyle().layers;
    // Label with a font the style already uses: tile hosts only serve their own fonts.
    const fonts = style.map((l) => l.layout?.["text-font"]).filter((f) => Array.isArray(f) && typeof f[0] === "string");
    const font = fonts.find((f) => !/italic|oblique/i.test(f[0])) || fonts[0] || ["Noto Sans Regular"];
    // The base map's own shop symbols would show the same places twice.
    for (const l of style) if (l["source-layer"] === "poi" && !/transit/.test(l.id)) map.setLayoutProperty(l.id, "visibility", "none");
    for (const [kind, color] of KINDS) map.addImage("dot-" + kind, dot(color), { pixelRatio: 2 });
    map.addSource("places", { type: "geojson", data: empty(), attribution: '<a href="https://www.openstreetmap.org/copyright" target="_blank">© OpenStreetMap contributors</a>' });
    const color = ["match", ["get", "kind"], ...KINDS.slice(0, -1).flatMap(([k, c]) => [k, c]), KINDS.at(-1)[1]];
    const ink = looks.ink;
    const image = ["concat", "dot-", ["get", "kind"]];
    map.addLayer({ id: "places-all", type: "symbol", source: "places", minzoom: ALL_ZOOM,
      layout: { "icon-image": image, "icon-allow-overlap": true, "icon-ignore-placement": true, "symbol-sort-key": ["-", 0, ["get", "rank"]] } });
    map.addLayer({ id: "places", type: "symbol", source: "places", filter: ["<", ["get", "rank"], shell.small() ? NAMED : 1000],
      layout: { "icon-image": image, "text-field": ["get", "name"], "text-font": font, "text-size": ["interpolate", ["linear"], ["zoom"], 12, 11, 17, 13],
        "text-variable-anchor": ["left", "right", "top", "bottom"], "text-radial-offset": 0.85, "text-justify": "auto", "text-max-width": 9,
        "icon-padding": 1, "text-padding": 2, "symbol-sort-key": ["get", "rank"] },
      paint: ink(color) });
    map.addLayer({ id: "places-selected", type: "circle", source: "places", filter: ["==", ["get", "id"], selectedId ?? -1],
      paint: { "circle-color": "#dc2626", "circle-radius": 9, "circle-stroke-width": 3, "circle-stroke-color": "#fff" } });
    for (const l of layers) { l.add(map, { get, post, el, link, font, ink, names: names || "places-all", before: "places-all", top: () => map.getLayer("directions-veil")?.id, panel, begin: shell.begin, openPlace, cfg,
      placesAt: (pt) => (directions?.picking() ? [0] : placesAt(pt, 4)), // that click is not for the layers
      legend: $("legend-" + l.id), client, on: news.on }); l.show(map, isOn(l)); }
    regions?.add(map);
    directions?.add(map, looks.now.dark);
    draw();
  }

  function draw() {
    // What was searched for comes first, so every result has its marker.
    if (!map) return;
    const found = shell.page === "results" ? lastResults : [], ids = new Set(found.map((p) => p.id));
    map.getSource("places")?.setData({ type: "FeatureCollection", features: [...found, ...visible.filter((p) => !ids.has(p.id) && (browse.fits(p) || p.id === selectedId))].map((p, i) => ({
      type: "Feature", geometry: { type: "Point", coordinates: [p.lon, p.lat] },
      properties: { id: p.id, name: p.name, kind: ids.has(p.id) ? "found" : kindOf(p), rank: i }, // the server sends the best known first
    })) });
    if (map.getLayer("places-selected")) map.setFilter("places-selected", ["==", ["get", "id"], selectedId ?? -1]);
  }

  // Back to the place that directions were opened from, or to Explore; the trip stays on the map.
  function beforeDirections() {
    const id = shell.page === "detail" ? selectedId : null;
    return id ? () => openPlace(id) : explore;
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
      if (shell.lower()) return;
      // An empty spot has an address. A stop or a bike on it is for its layer.
      const { x, y } = e.point, at = e.lngLat.wrap();
      if (!map.queryRenderedFeatures([[x - 4, y - 4], [x + 4, y + 4]]).some((f) => !base.has(f.source))) addresses?.at(at.lat, at.lng);
      return;
    }
    // Several places on one spot, as in a mall: let the user pick.
    forget();
    lastResults = visible.filter((p) => ids.includes(p.id));
    showResults();
  }

  // ---------------------------------------------------------------- directions
  function startDirections() {
    const entry = document.querySelector('.nav [data-to="directions"]');
    entry.hidden = false;
    directions = createDirections({ el, link, get, post, root: $("directions"), addresses, saved: (q) => (q ? lists.find(q).items : lists.shortcuts()),
      opened() {
        if (shell.page === "directions") return;
        const back = beforeDirections();
        leavePanel(); selectedId = null; draw(); shell.back = back; shell.show("directions", "directions");
      },
      closed: explore,
      planned: (is) => entry.classList.toggle("live", is), // a trip is on the map
    }, cfg.directions);
    news.on("closures", (e) => directions.closuresChanged(JSON.parse(e.data).bbox));
  }

  // ---------------------------------------------------------------- optional layers
  const isOn = (l) => { const v = localStorage.getItem("layer." + l.id); return v === null ? !!l.on : v === "1"; };

  const boxes = {}; // the switches, by layer
  const turnOn = (id) => { if (boxes[id] && !boxes[id].checked) boxes[id].click(); };

  const sheet = $("layers"), opener = $("openlayers");
  function showLayers(on) {
    if (on === sheet.open) return;
    if (on) sheet.show(); else sheet.close();
    opener.setAttribute("aria-expanded", String(on));
    (on ? sheet.querySelector("[aria-checked=true]") : opener)?.focus({ preventScroll: true });
  }
  opener.addEventListener("click", () => showLayers(!sheet.open));
  sheet.addEventListener("keydown", (e) => { if (e.key === "Escape") { e.stopPropagation(); showLayers(false); } });

  function layerSheet() {
    const rows = layers.map((l) => {
      const box = el("input", { type: "checkbox", class: "switch", role: "switch" });
      box.checked = isOn(l);
      boxes[l.id] = box;
      box.addEventListener("change", () => { localStorage.setItem("layer." + l.id, box.checked ? "1" : "0"); if (looks.ready) l.show(map, box.checked); });
      return el("div", {}, el("label", { class: "switchrow" }, el("span", { class: "name", text: l.label }), box), el("div", { class: "legend", id: "legend-" + l.id, hidden: "" }));
    });
    sheet.append(el("div", { class: "head" }, el("h2", { text: "Map" }), iconButton("close", "Close", () => showLayers(false))),
      el("h3", { text: "Look" }), looks.picker(), el("h3", { text: "Layers" }), ...rows);
  }

  let panelClosed = null; // tells a layer that its details are gone
  const leavePanel = () => { const f = panelClosed; panelClosed = null; f?.(); };
  const leaveDirections = () => { if (shell.page === "directions") directions.hide(); };

  // from, if given, says where the panel was opened from: { text, go, at }, or that it is
  // the start of a place of its own: { start }. at is the entry of the navigation it belongs to.
  function panel(nodes, closed, from) {
    shell.begin();
    leavePanel(); leaveDirections();
    panelClosed = closed;
    selectedId = null; draw();
    const back = backButton(from);
    detail.replaceChildren(...(from?.start ? [] : [back]), ...nodes);
    shell.show("detail", from?.at || from?.start, from?.start ? "page" : from?.size);
  }

  function backButton(from) {
    const b = button(from?.text || (listed() ? "Results" : "Explore"), "text back" + (from ? "" : " home"), "arrow_back", () => (from?.go || explore)());
    shell.back = from?.go || explore;
    return b;
  }

  // Runs when the camera stops moving (event-driven, never on a timer).
  async function loadVisible(same) {
    inflight?.abort();
    inflight = new AbortController();
    const bbox = box().map((x) => x.toFixed(5)).join(",");
    try {
      const r = await get(`/places/in-bbox?bbox=${bbox}&limit=1000${category ? "&category=" + encodeURIComponent(category) : ""}`, inflight.signal);
      visible = r.places;
      hint.textContent = "";
      browse.set(visible, r.truncated, same);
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
    writeSpot();
    loadVisible();
    // Wait until the map has rested a moment, so passing over places doesn't collect them.
    clearTimeout(collectTimer);
    collectTimer = setTimeout(async () => {
      try { showCollecting(await post("/view", { bbox: box() })); } catch (e) { $("collecting").textContent = "Not collecting: " + e.message; }
    }, 1200);
  }

  // The server pushes news about freshly stored places.
  function listen() {
    let lost = false;
    news.on("open", () => { if (lost) viewChanged(); lost = false; });
    news.on("error", () => { lost = true; });
    news.on("view", (e) => showCollecting(JSON.parse(e.data)));
    news.on("contributions", (e) => dispatchEvent(new CustomEvent("contributions", { detail: JSON.parse(e.data) })));
    news.on("places", (e) => {
      const [w, s, ea, n] = JSON.parse(e.data).bbox, [vw, vs, ve, vn] = box();
      if (w > ve || ea < vw || s > vn || n < vs) return;
      clearTimeout(reloadTimer);
      reloadTimer = setTimeout(() => loadVisible(true), 300);
    });
    news.start();
  }

  async function loadCategories() {
    const { categories } = await get("/categories?limit=14");
    for (const c of categories) {
      const chip = el("button", { type: "button", class: "chip", "aria-pressed": "false" }, icon("check"), el("span", { text: c.name }));
      chip.addEventListener("click", () => {
        category = category === c.name ? "" : c.name;
        for (const x of chips.children) x.setAttribute("aria-pressed", String(x.textContent === category));
        loadVisible();
      });
      chips.append(chip);
    }
    const all = $("allchips");
    all.hidden = chips.scrollWidth <= chips.clientWidth + 4;
    all.addEventListener("click", () => { const on = chips.classList.toggle("all"); all.setAttribute("aria-expanded", String(on)); all.setAttribute("aria-label", on ? "Fewer kinds" : "All kinds"); });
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
    lastResults = []; showResults("waiting");
    try {
      // What the text looks like decides which comes first.
      const [address] = await Promise.all([addresses?.search(q, mine.signal), findLines(q, mine.signal)]);
      const street = address && !lines.likely;
      if (street || lines.likely) { lastResults = []; showResults("more"); }
      if (street) addresses.go(addresses.first);
      // Addresses, lines and the user's own names are looked up here only; other searches also go to the source.
      const live = address || lines.likely || own.exact ? null : post("/places/search/live", { q, lat, lon }, mine.signal);
      live?.catch(() => {});
      stored = (await get(`/places/search?q=${encodeURIComponent(q)}&lat=${lat}&lon=${lon}&limit=60`, mine.signal)).places;
      if (stored.length || saved.length || addresses?.first || lines.results.length) { lastResults = stored; showResults("more"); if (!street && !lines.likely && !own.exact && stored.length) fit(stored, q); }
      if (!live) { $("searching").textContent = ""; return; }
      $("searching").textContent = "Searching live…";
      const slow = setTimeout(() => { if (searching === mine) $("searching").textContent = "Still searching. A place nobody here has looked for before can take 20 seconds."; }, 4000);
      live.catch(() => {}).finally(() => clearTimeout(slow));
      const fresh = (await live).places;
      const ids = new Set(fresh.flatMap((p) => [p.id, p.osmPlaceId])); // a place can just have absorbed its OSM twin
      lastResults = [...fresh, ...stored.filter((p) => !ids.has(p.id))];
      // Don't pull the page away from someone already reading a place.
      if (shell.page === "results") { showResults("more"); if (fresh.length) fit(lastResults, q); }
      $("searching").textContent = "";
    } catch (err) {
      if (err.name === "AbortError") return;
      lastResults = stored;
      if (shell.page === "results") showResults("more");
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
  $("clear").addEventListener("click", () => { forget(); explore(); $("q").focus(); });
  $("q").addEventListener("input", () => {
    $("clear").hidden = !$("q").value;
    clearTimeout(typed);
    guessing?.abort();
    if (!$("q").value) { forget(); explore(); return; }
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

  // What was found stays local (docs/DESIGN.md, Search): the map goes no farther than the nearest few around
  // its middle, and not at all when it already shows some. Only a single result may be elsewhere.
  const near = (places) => { const c = map.getCenter().wrap(); return places.map((p) => [c.distanceTo(new maplibregl.LngLat(p.lon, p.lat)), p]).sort((a, b) => a[0] - b[0]); };
  const REACH = 30000;
  // The one result, or the only one called just what was searched for; the same place can be there twice.
  function single(places, q) {
    if (places.length === 1) return places;
    const named = places.filter((p) => p.name.toLowerCase() === q.toLowerCase());
    return named.some((p) => new maplibregl.LngLat(p.lon, p.lat).distanceTo(new maplibregl.LngLat(named[0].lon, named[0].lat)) > 1000) ? [] : named;
  }
  function fit(places, q) {
    const seen = map.getBounds(), inView = places.filter((p) => seen.contains([p.lon, p.lat])).length;
    if (places.length > 1 && inView >= Math.min(3, places.length) && map.getZoom() >= 11) return;
    let to = near(places).filter(([m]) => m <= REACH).slice(0, 8).map(([, p]) => p);
    if (!to.length || places.length === 1) to = single(places, q);
    if (!to.length) return;
    const b = new maplibregl.LngLatBounds();
    for (const p of to) b.extend([p.lon, p.lat]);
    map.fitBounds(b, { padding: 60, maxZoom: 16 });
  }

  // state: "waiting" for the first answer, or "more" when it adds to what is shown.
  function showResults(state) {
    leavePanel(); leaveDirections();
    shell.back = () => { forget(); explore(); };
    shell.show("results", "explore", state === "more" ? "same" : "half");
    draw();
    const streets = addresses?.items(lastResults.length) || [], first = addresses?.likely;
    const rows = [...saved.map((i) => lists.row(i, () => lists.open(i))), ...lines.results.slice(0, lines.likely ? 8 : 2).map((r) => transit.item(r, () => { turnOn(transit.id); transit.open(r); })),
      ...(first ? streets : []), ...lastResults.map((p) => browse.item(p)), ...(first ? [] : streets)];
    const q = $("q").value.trim(), waiting = state === "waiting";
    const title = !rows.length ? (waiting ? "Searching…" : "Nothing found") : q ? `${count.format(rows.length)} for “${q}”` : `${count.format(rows.length)} places here`;
    const nearest = lastResults.length && !single(lastResults, q).length ? near(lastResults)[0][0] : 0;
    results.replaceChildren(el("div", { class: "head" }, el("h2", { text: title })), ...(nearest > REACH ? [el("p", { class: "hint", text: `None near the map. The nearest is ${Math.round(nearest / 1000)} km away.` })] : []),
      el("ol", { class: "rows" }, ...(rows.length || waiting ? rows : [el("li", { class: "empty", text: "Check the spelling, or try the name of a street or a kind of place." })])));
  }

  // ---------------------------------------------------------------- details
  async function openPlace(id, fly, from) {
    const wanted = shell.begin();
    let p;
    try { p = await get(`/places/${encodeURIComponent(id)}`); } catch (e) { if (wanted()) hint.textContent = "Couldn't open that place: " + e.message; return; }
    if (!wanted()) return;
    leavePanel(); leaveDirections();
    selectedId = p.id;
    if (!visible.some((v) => v.id === p.id)) visible.push(p);
    detail.replaceChildren(...renderDetail(p, from));
    shell.show("detail", from?.at);
    draw();
    const c = shell.covered(), { x, y } = map.project([p.lon, p.lat]), size = map.getCanvas();
    const seen = x > c.left + 20 && y > c.top + 20 && x < size.clientWidth - 20 && y < size.clientHeight - c.bottom - 20;
    if (fly || !seen) map.flyTo({ center: [p.lon, p.lat], zoom: Math.max(map.getZoom(), fly ? 16 : 0) });
  }

  function renderDetail(p, from) {
    const save = lists.saver({ placeId: p.id });
    const out = [backButton(from), el("h2", { text: p.name })];
    const sub = el("div", { class: "sub" });
    if (p.rating) sub.append(el("strong", { text: p.rating.toFixed(1) }), " ", stars(p.rating), ` (${count.format(p.reviewCount)}) · `);
    sub.append([p.category, p.priceRange].filter(Boolean).join(" · "));
    out.push(sub);
    if (p.status) out.push(el("p", { class: "sub", text: p.status }));

    const actions = el("div", { class: "actions" });
    actions.append(directions ? button("Directions", "filled", "directions", () => directions.open(p)) : button("Directions", "filled", "directions", `https://www.openstreetmap.org/directions?route=%3B${p.lat}%2C${p.lon}`), save.button);
    if (p.phone) actions.append(button("Call", "tonal", "call", "tel:" + p.phone.replace(/[^\d+]/g, "")));
    if (safeURL(p.website)) actions.append(button("Website", "tonal", "language", safeURL(p.website)));
    actions.append(shareButton(p));
    if (safeURL(p.links?.menu)) actions.append(button("Menu", "tonal", "menu_book", safeURL(p.links.menu)));
    out.push(actions, save.section);

    const info = el("section", { class: "facts" }), fact = (name, ...kids) => info.append(el("div", {}, icon(name), el("div", {}, ...kids)));
    if (p.description) info.append(el("p", { text: p.description }));
    if (p.address) fact("location_on", el("div", { text: p.address }), p.plusCode ? el("div", { class: "sub", text: "Plus code " + p.plusCode }) : null);
    if (p.phone) fact("call", el("div", { text: p.phone }));
    if (info.childElementCount) out.push(info);

    if (p.hours?.length) {
      const today = new Intl.DateTimeFormat("en", { weekday: "long" }).format(new Date()), now = p.hours.find((h) => h.day === today), t = el("table");
      for (const h of p.hours) t.append(el("tr", h === now ? { class: "today" } : {}, el("td", { text: h.day }), el("td", { text: h.hours.join(", ") })));
      out.push(el("section", {}, el("h3", { text: "Hours" }), now ? el("details", {}, el("summary", { text: `Today: ${now.hours.join(", ")}` }), t) : t));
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
    const src = safeURL(p.links?.source) && link(p.links.source, "View the original listing");
    out.push(el("section", { class: "sub" }, src, el("div", { text: "Updated " + p.updatedAt.slice(0, 10) })));
    return out;
  }

  function shareButton(p) {
    const b = button("Share", "tonal", "share", async () => {
      const url = `${location.origin}/map?place=${p.id}#17/${p.lat.toFixed(5)}/${p.lon.toFixed(5)}`, text = b.lastChild;
      if (navigator.share && shell.small()) { navigator.share({ title: p.name, url }).catch(() => {}); return; }
      try { await navigator.clipboard.writeText(url); text.textContent = "Link copied"; } catch { text.textContent = "Couldn't copy"; }
      setTimeout(() => (text.textContent = "Share"), 2000);
    });
    return b;
  }

  shell.show("here");
  start().catch((e) => { hint.textContent = "Couldn't start the map: " + e.message; });
}
