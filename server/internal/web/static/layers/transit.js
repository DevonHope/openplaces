// Public transit: lines and stops as vector tiles, departures, and vehicles on their way.
// The server follows the agencies' live data for the area on screen and pushes news over
// /events; this module only asks when the camera stops, or when such news says so.
const ID = "transit", MIN_ZOOM = 8;
const KINDS = { // drawn from the last to the first
  rail: ["Trains", "#475569", 3.2], subway: ["Subway", "#1d4ed8", 3.6], ferry: ["Ferries", "#0369a1", 2.4],
  tram: ["Trams and streetcars", "#b91c1c", 2.6], lift: ["Cable cars", "#7e22ce", 2.2], bus: ["Buses", "#0f766e", 1.9],
};
const ORDER = Object.keys(KINDS);
const VEHICLE = { rail: "Train", subway: "Train", ferry: "Ferry", tram: "Tram", lift: "Cable car", bus: "Bus" };
const FULL = ["Empty", "Many seats free", "Few seats free", "Standing room only", "Crowded", "Full", "Not taking passengers"];

let map, ctx, on = false, wired = false, info = null, timer = 0, request = null, watching = false, data = null;
let open = null;   // what the panel shows: {type, feed, …, root, data}
let trail = [];    // where "back" leads
let course = null; // the route or trip drawn on the map
let layerIds = [];

const hidden = new Set(JSON.parse(localStorage.getItem("transit.hidden") || "[]"));

// ---------------------------------------------------------------- pictures, drawn at double size
function canvas(w, h, draw) {
  const c = document.createElement("canvas");
  c.width = Math.ceil(w) * 2; c.height = Math.ceil(h) * 2;
  const g = c.getContext("2d");
  g.scale(2, 2); g.lineCap = g.lineJoin = "round";
  draw(g);
  return g.getImageData(0, 0, c.width, c.height);
}

const FONT = "system-ui, Roboto, sans-serif";
const measure = document.createElement("canvas").getContext("2d");
const widthOf = (text, font) => { measure.font = font; return measure.measureText(text).width; };

function sign(color, ink, text, size, dashed) { // a route's number on its colour; dashed: only about there
  const font = `bold ${size}px ${FONT}`, w = Math.max(widthOf(text, font) + size * 0.9, size * 1.7), h = size * 1.55;
  return canvas(w + 2, h + 2, (g) => {
    g.beginPath(); g.roundRect(0, 0, w + 2, h + 2, h / 2.8); g.fillStyle = "#fff"; g.fill();
    g.beginPath(); g.roundRect(1.2, 1.2, w - 0.4, h - 0.4, h / 3.2); g.fillStyle = color; g.fill();
    if (dashed) { g.setLineDash([3, 3]); g.lineCap = "butt"; g.lineWidth = 2; g.strokeStyle = "#fff"; g.stroke(); }
    g.fillStyle = ink; g.font = font; g.textAlign = "center"; g.textBaseline = "middle"; g.fillText(text, w / 2 + 1, h / 2 + 1.5);
  });
}

function glyph(g, kind, s) { // the front of a vehicle, or a boat; s is about its height
  g.save(); g.scale(s / 12, s / 12); g.strokeStyle = g.fillStyle = "#fff"; g.lineWidth = 1.3;
  const line = (...p) => { g.beginPath(); p.forEach(([x, y], i) => (i ? g.lineTo(x, y) : g.moveTo(x, y))); g.stroke(); };
  if (kind === "ferry") {
    line([-5, 1], [5, 1], [3.4, 4.6], [-3.4, 4.6], [-5, 1]); line([-3, 1], [-3, -2], [3, -2], [3, 1]); line([0, -2], [0, -5]);
  } else {
    g.beginPath(); g.roundRect(-4, -5, 8, 9.5, 2); g.stroke();
    line([-4, 0.3], [4, 0.3]);
    for (const x of [-2, 2]) { g.beginPath(); g.arc(x, 2.4, 0.75, 0, 7); g.fill(); }
    if (kind === "bus") { line([-2.6, 4.8], [-2.6, 5.8]); line([2.6, 4.8], [2.6, 5.8]); } else line([-2.4, 4.8], [-3.6, 6.4]), line([2.4, 4.8], [3.6, 6.4]);
    if (kind === "tram" || kind === "lift") line([-2, -6.6], [0, -5], [2, -6.6]);
  }
  g.restore();
}

const badge = (kind, size) => canvas(size, size, (g) => {
  g.beginPath(); g.roundRect(0, 0, size, size, size / 3.4); g.fillStyle = "#fff"; g.fill();
  g.beginPath(); g.roundRect(1.4, 1.4, size - 2.8, size - 2.8, size / 4); g.fillStyle = KINDS[kind][1]; g.fill();
  g.translate(size / 2, size / 2); glyph(g, kind, size * 0.62);
});

const bead = (kind) => canvas(10, 10, (g) => {
  g.beginPath(); g.arc(5, 5, 4.6, 0, 7); g.fillStyle = "#fff"; g.fill();
  g.beginPath(); g.arc(5, 5, 3, 0, 7); g.lineWidth = 1.8; g.strokeStyle = KINDS[kind][1]; g.stroke();
});

const arrow = () => canvas(52, 52, (g) => { // points out from the middle, turned by the bearing
  g.beginPath(); g.moveTo(26, 1.5); g.lineTo(32.5, 12); g.lineTo(26, 9.4); g.lineTo(19.5, 12); g.closePath();
  g.fillStyle = "#111827"; g.strokeStyle = "#fff"; g.lineWidth = 1.6; g.stroke(); g.fill();
});

// Tiles only say what is on a sign; it is painted when the map first needs it.
function paint(id) {
  const [what, color, ink, text] = id.split("|");
  if (what === "transit-sign" && !map.hasImage(id)) map.addImage(id, sign(color, ink, text, 10.5), { pixelRatio: 2 });
}

function vehicleImage(v) {
  const text = [...v.line].length > 12 ? [...v.line].slice(0, 11).join("") + "…" : v.line, id = `transit-vehicle|${v.color}|${v.textColor}|${text}|${v.estimated ? "about" : ""}`;
  if (!map.hasImage(id)) map.addImage(id, sign(v.color, v.textColor, text, 12, v.estimated), { pixelRatio: 2 });
  return id;
}

// ---------------------------------------------------------------- map layers
const empty = () => ({ type: "FeatureCollection", features: [] });
const wide = (f) => ["interpolate", ["exponential", 1.3], ["zoom"], 8, 0.55 * f, 11, 0.75 * f, 14, 1.15 * f, 17, 1.9 * f];

function addToMap() {
  layerIds = [];
  for (const k of ORDER) {
    map.addImage(`transit-badge-${k}`, badge(k, 19), { pixelRatio: 2 });
    map.addImage(`transit-bead-${k}`, bead(k), { pixelRatio: 2 });
  }
  map.addImage("transit-arrow", arrow(), { pixelRatio: 2 });
  map.addSource(ID, { type: "vector", tiles: [location.origin + info.tiles], minzoom: info.minZoom, maxzoom: info.maxZoom,
    attribution: 'Transit: the agencies\' timetables and live data, found through the <a href="https://mobilitydatabase.org/" target="_blank" rel="noopener">Mobility Database</a>' });
  map.addSource("transit-course", { type: "geojson", data: empty() });
  map.addSource("transit-vehicles", { type: "geojson", data: vehicles() });
  const add = (l, before) => { layerIds.push(l.id); map.addLayer({ ...l, layout: { visibility: "none", ...l.layout } }, before); };
  // Lines lie under the base map's names, so streets stay readable.
  const names = map.getStyle().layers.find((l) => l.type === "symbol")?.id || ctx.before;
  const round = { "line-join": "round", "line-cap": "round" };
  for (const edge of [true, false]) for (const k of [...ORDER].reverse()) {
    const f = KINDS[k][2], stops = wide(f);
    // slot counts half lines to the side, so lines of one street lie next to each other.
    const beside = stops.map((v, i) => (i > 2 && i % 2 === 0 ? ["*", ["get", "slot"], (v * 1.12) / 2] : v));
    add({ id: `transit-${edge ? "edge" : "line"}-${k}`, type: "line", source: ID, "source-layer": "lines", minzoom: MIN_ZOOM, filter: ["==", ["get", "kind"], k], layout: round,
      paint: { "line-color": edge ? "#fff" : ["get", "color"], "line-offset": beside, "line-width": edge ? stops.map((v, i) => (i > 2 && i % 2 === 0 ? v + 1.6 : v)) : stops, ...(edge ? { "line-opacity": 0.75 } : {}) } }, names);
  }
  add({ id: "transit-course-edge", type: "line", source: "transit-course", filter: ["==", ["geometry-type"], "LineString"], layout: round, paint: { "line-color": "#fff", "line-width": 10 } }, names);
  add({ id: "transit-course", type: "line", source: "transit-course", filter: ["==", ["geometry-type"], "LineString"], layout: round, paint: { "line-color": ["get", "color"], "line-width": 6 } }, names);
  add({ id: "transit-course-stops", type: "circle", source: "transit-course", filter: ["==", ["geometry-type"], "Point"], minzoom: 10,
    paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 10, 2.2, 14, 4.5, 17, 6.5], "circle-color": "#fff", "circle-stroke-color": ["get", "color"], "circle-stroke-width": 2 } }, ctx.before);
  for (const k of [...ORDER].reverse()) {
    add({ id: `transit-signs-${k}`, type: "symbol", source: ID, "source-layer": "lines", minzoom: MIN_ZOOM, filter: ["all", ["==", ["get", "kind"], k], ["has", "label"]],
      layout: { "symbol-placement": "line", "symbol-spacing": 260, "icon-image": ["concat", "transit-sign|", ["get", "color"], "|", ["get", "text"], "|", ["get", "label"]],
        "icon-rotation-alignment": "viewport", "icon-padding": 6 } }, ctx.before);
    // Stops come on top, and place names make room for them.
    const big = k === "bus" ? 16 : k === "tram" || k === "lift" ? 15 : 11;
    if (big > 14) add({ id: `transit-beads-${k}`, type: "symbol", source: ID, "source-layer": "stops", minzoom: 14, maxzoom: big, filter: ["==", ["get", "kind"], k], layout: { "icon-image": `transit-bead-${k}`, "icon-allow-overlap": true, "icon-padding": 0 } });
    add({ id: `transit-stops-${k}`, type: "symbol", source: ID, "source-layer": "stops", minzoom: big, filter: ["==", ["get", "kind"], k],
      layout: { "icon-image": `transit-badge-${k}`, "icon-size": ["interpolate", ["linear"], ["zoom"], 11, 0.7, 14, 1], "icon-allow-overlap": true, "icon-padding": 1,
        "text-field": ["step", ["zoom"], "", big < 14 ? 13 : 17, ["get", "name"]], "text-font": ctx.font, "text-size": 11.5, "text-optional": true, "text-anchor": "top", "text-offset": [0, 0.95], "text-max-width": 9 },
      paint: { "text-color": KINDS[k][1], "text-halo-color": "#fff", "text-halo-width": 1.6 } });
  }
  add({ id: "transit-chosen", type: "circle", source: "transit-course", filter: ["==", ["get", "chosen"], true], paint: { "circle-radius": 15, "circle-color": "#dc2626", "circle-opacity": 0.22, "circle-stroke-color": "#dc2626", "circle-stroke-width": 2 } }, "transit-stops-bus");
  add({ id: "transit-arrows", type: "symbol", source: "transit-vehicles", filter: ["has", "bearing"], layout: { "icon-image": "transit-arrow", "icon-size": ["interpolate", ["linear"], ["zoom"], 11, 0.6, 14, 1], "icon-rotate": ["get", "bearing"], "icon-rotation-alignment": "map", "icon-allow-overlap": true, "icon-ignore-placement": true } });
  add({ id: "transit-vehicles", type: "symbol", source: "transit-vehicles", layout: { "icon-image": ["get", "image"], "icon-size": ["interpolate", ["linear"], ["zoom"], 11, 0.6, 14, 1], "icon-allow-overlap": true, "icon-padding": 0, "symbol-sort-key": ["get", "rank"] } });
  drawCourse();
}

const kindOf = (id) => ORDER.find((k) => id.endsWith("-" + k));
const stopLayers = () => layerIds.filter((l) => /^transit-(stops|beads)-/.test(l));

function apply() {
  ctx.legend.hidden = !on;
  for (const id of layerIds) if (map.getLayer(id)) map.setLayoutProperty(id, "visibility", on && !hidden.has(kindOf(id)) ? "visible" : "none");
}

function vehicles() {
  return { type: "FeatureCollection", features: (data?.vehicles || []).filter((v) => !hidden.has(v.kind)).map((v) => ({
    type: "Feature", geometry: { type: "Point", coordinates: [v.lon, v.lat] },
    properties: { image: vehicleImage(v), rank: -ORDER.indexOf(v.kind), key: v.feed + "|" + v.id, ...(v.bearing === null ? {} : { bearing: v.bearing }) },
  })) };
}

function drawCourse() {
  const features = [], point = (s, more) => ({ type: "Feature", geometry: { type: "Point", coordinates: [s.lon, s.lat] }, properties: { color: course?.color || "#dc2626", ...more } });
  for (const l of course?.lines || []) features.push({ type: "Feature", geometry: { type: "LineString", coordinates: l }, properties: { color: course.color } });
  for (const s of course?.stops || []) features.push(point(s));
  if (open?.at) features.push(point(open.at, { chosen: true }));
  map.getSource("transit-course")?.setData({ type: "FeatureCollection", features });
}

// ---------------------------------------------------------------- asking and listening
async function look() {
  if (!on || !info?.feeds.length) return;
  request?.abort();
  if (!info.feeds.some((f) => f.realtime) || map.getZoom() < MIN_ZOOM) { stop(); data = null; draw(); return; }
  const mine = (request = new AbortController());
  const b = map.getBounds(), within = (x, most) => Math.max(-most, Math.min(most, x));
  watching = true;
  try {
    const answer = await ctx.post("/transit/view", { client: ctx.client, zoom: map.getZoom(), estimated: true, feeds: open ? [open.feed] : [],
      bbox: [within(b.getWest(), 180), within(b.getSouth(), 90), within(b.getEast(), 180), within(b.getNorth(), 90)] }, mine.signal);
    if (!on) return;
    data = answer;
    draw();
  } catch (e) { if (e.name !== "AbortError") say("Couldn't load live positions: " + e.message); }
}

function stop() {
  request?.abort();
  if (!watching) return;
  watching = false;
  ctx.post("/transit/view", { client: ctx.client, bbox: null }).catch(() => {}); // it lapses by itself anyway
}

let status = null;
const say = (t) => { if (status) status.textContent = t; };

function draw() {
  map.getSource("transit-vehicles")?.setData(vehicles());
  if (!data) return say("");
  const shown = data.vehicles.filter((v) => !hidden.has(v.kind)), n = shown.length, about = shown.some((v) => v.estimated);
  say(data.loading ? "Fetching live positions…" : data.feeds.length ? `${n} on the move here${map.getZoom() < 13 ? "; zoom in for buses" : ""}${about ? ". Dashed signs: estimated positions" : ""}` : "No live positions here.");
}

function drawLegend() {
  const { el, link } = ctx, nodes = [];
  if (!info.feeds.length) {
    ctx.legend.replaceChildren(el("div", { text: "No timetables yet. The server's owner adds them with “openplaces transit”." }));
    return;
  }
  const kinds = el("div", { class: "keys" });
  for (const k of ORDER.filter((k) => info.feeds.some((f) => f.kinds.includes(k)))) {
    const box = el("input", { type: "checkbox" }), dot = el("i");
    box.checked = !hidden.has(k);
    dot.style.background = KINDS[k][1];
    box.addEventListener("change", () => {
      if (box.checked) hidden.delete(k); else hidden.add(k);
      localStorage.setItem("transit.hidden", JSON.stringify([...hidden]));
      apply(); draw();
    });
    kinds.append(el("label", { class: "key" }, box, dot, KINDS[k][0]));
  }
  status = el("div", { role: "status" });
  const from = el("details", {}, el("summary", { text: `${info.feeds.length} timetable${info.feeds.length === 1 ? "" : "s"}` }));
  for (const f of info.feeds) {
    from.append(el("div", {}, (f.url && link(f.url, f.name)) || f.name, f.over ? `: ended on ${f.until}, no departures` : `: until ${f.until}`, f.realtime ? ", live" : "", f.licence ? " · " : "", (f.licence && link(f.licence, "terms")) || ""));
  }
  nodes.push(kinds, status, from);
  ctx.legend.replaceChildren(...nodes);
}

function news(e) {
  const m = JSON.parse(e.data);
  if (!m.changed) return;
  look();
  if (open && m.feeds?.[open.feed]) load(open);
}

// ---------------------------------------------------------------- the panel
function clicked(e) {
  if (!on || ctx.placesAt(e.point).length) return;
  const box = [[e.point.x - 4, e.point.y - 4], [e.point.x + 4, e.point.y + 4]];
  const [v] = map.queryRenderedFeatures(box, { layers: ["transit-vehicles"] });
  if (v) {
    const x = data?.vehicles.find((x) => x.feed + "|" + x.id === v.properties.key);
    if (x) return show({ type: "vehicle", feed: x.feed, id: x.id, vehicle: x }, true);
  }
  const [s] = map.queryRenderedFeatures(box, { layers: stopLayers() });
  if (s) show({ type: "stop", feed: s.properties.feed, id: s.properties.stop }, true);
}

// show puts something in the panel; first starts a new trail to go back on.
function show(next, first) {
  if (first) trail = []; else if (open) trail.push(open);
  begin(next);
}

function begin(next) {
  const { el } = ctx, before = open?.feed;
  open = next;
  open.root = el("div");
  open.root.append(el("p", { class: "sub", text: "Loading…" }));
  const mine = open, nodes = [];
  const last = trail.at(-1);
  if (last) {
    const back = el("button", { class: "back", type: "button", text: "‹ " + (last.title || "Back") });
    back.addEventListener("click", () => { trail.pop(); begin(last); });
    nodes.push(back);
  }
  ctx.panel([...nodes, open.root], () => { if (open === mine) { open = null; course = null; drawCourse(); look(); } }, trail.length === 0 && next.found);
  load(open);
  if (before !== open.feed) look();
}

const query = (o) => new URLSearchParams(Object.fromEntries(Object.entries(o).filter(([, v]) => v)));

async function load(mine) {
  const { feed, id, type } = mine, { el, get } = ctx;
  mine.busy?.abort();
  const busy = (mine.busy = new AbortController());
  let nodes;
  try {
    if (type === "stop") {
      mine.data = await get("/transit/stop?" + query({ feed, stop: id, limit: 30 }), busy.signal);
      mine.at = mine.data.stop; mine.title = mine.data.stop.name;
      nodes = renderStop(mine);
      if (open === mine) course = null;
    } else if (type === "route") {
      const fresh = !mine.data;
      mine.data = await get("/transit/route?" + query({ feed, route: id }), busy.signal);
      mine.title = mine.data.route.short || mine.data.route.long;
      nodes = renderRoute(mine);
      if (open === mine) course = { color: mine.data.route.color, lines: mine.data.lines, stops: (mine.data.directions[0]?.stops || []).concat(mine.data.directions[1]?.stops || []) };
      if (fresh && open === mine) fit(mine.data.lines.flat());
    } else {
      let v = mine.vehicle;
      if (type === "vehicle") v = mine.vehicle = data?.vehicles.find((x) => x.feed === feed && x.id === id) || v;
      const trip = v ? v.trip : id;
      mine.at = v;
      mine.data = trip ? await get("/transit/trip?" + query({ feed, trip, date: v ? v.date : mine.date, start: v ? v.start : mine.start }), busy.signal).catch((e) => { if (e.name === "AbortError") throw e; return null; }) : null;
      mine.title = v ? v.line : mine.data?.route.short || "Trip";
      nodes = renderTrip(mine);
      if (open === mine) course = mine.data && { color: mine.data.route.color, lines: [], stops: mine.data.calls.map((c) => c.stop) };
    }
  } catch (e) {
    if (e.name === "AbortError") return;
    nodes = [el("p", { text: e.message })];
  }
  if (mine !== open) return;
  const unfolded = [...mine.root.querySelectorAll("details")].map((d) => d.open);
  mine.root.replaceChildren(...nodes);
  mine.root.querySelectorAll("details").forEach((d, i) => { if (unfolded[i] !== undefined) d.open = unfolded[i]; });
  drawCourse();
}

function fit(points) {
  if (!points.length) return;
  const [w, s, e, n] = points.reduce(([w, s, e, n], [x, y]) => [Math.min(w, x), Math.min(s, y), Math.max(e, x), Math.max(n, y)], [180, 90, -180, -90]);
  map.fitBounds([[w, s], [e, n]], { padding: 50, maxZoom: 15 });
}

function signOf(r) {
  const s = ctx.el("span", { class: "sign", text: r.short || r.line || r.long });
  s.style.background = r.color; s.style.color = r.textColor;
  return s;
}

function button(kids, act, cls) {
  const b = ctx.el("button", { type: "button", class: cls }, ...kids);
  b.addEventListener("click", act);
  return b;
}

// Times arrive in the stop's own time zone and are shown as they are.
const clock = (t) => t.slice(11, 16);
const today = (zone) => new Intl.DateTimeFormat("en-CA", { timeZone: zone }).format(new Date());

function late(sec) {
  const m = Math.round(sec / 60);
  return m === 0 ? "on time" : m > 0 ? `${m} min late` : `${-m} min early`;
}

function alerts(list) {
  if (!list.length) return null;
  const { el, link } = ctx, box = el("details", { class: "alerts" }, el("summary", { text: `⚠ ${list.length} notice${list.length === 1 ? "" : "s"}: ${list[0].title}` }));
  for (const a of list) box.append(el("p", {}, el("strong", { text: a.title }), a.text ? el("div", { text: a.text }) : null, a.url ? link(a.url, "More") : null));
  return box;
}

function zoneNote(zone) {
  const mine = Intl.DateTimeFormat().resolvedOptions().timeZone, at = (z) => new Intl.DateTimeFormat("en-GB", { timeZone: z, dateStyle: "short", timeStyle: "short" }).format(new Date());
  return at(zone) === at(mine) ? null : ctx.el("p", { class: "sub", text: `Times are local there (${zone.replaceAll("_", " ")}, now ${at(zone).slice(-5)}).` });
}

function source(s, liveAt) {
  const { el, link } = ctx;
  return el("section", { class: "sub" }, el("div", {}, "Timetable: ", (s.url && link(s.url, s.name)) || s.name, s.licence ? " · " : "", (s.licence && link(s.licence, "terms")) || ""),
    s.realtime ? el("div", { text: liveAt ? "Live data from " + new Date(liveAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }) : "No live data at the moment; times are planned." }) : el("div", { text: "Planned times; this agency offers no open live data." }));
}

function renderStop(mine) {
  const { el } = ctx, { stop, routes, departures, timezone } = mine.data, out = [el("h2", { text: stop.name })];
  out.push(el("div", { class: "sub", text: [stop.code ? "Stop " + stop.code : null, stop.platforms > 1 ? `${stop.platforms} platforms` : null, stop.wheelchair ? "step-free" : stop.wheelchair === false ? "not step-free" : null].filter(Boolean).join(" · ") }));
  const chips = el("div", { class: "signs" });
  for (const r of routes) {
    const b = button([signOf(r)], () => show({ type: "route", feed: r.feed, id: r.id }), "textbtn");
    b.title = r.long || r.short;
    chips.append(b);
  }
  out.push(chips, alerts(mine.data.alerts), zoneNote(timezone));
  const list = el("ol", { class: "departures" }), day = today(timezone);
  for (const d of departures) {
    const when = d.expected || d.planned, min = Math.round((new Date(when) - Date.now()) / 60000);
    if (min < -1) continue;
    const other = when.slice(0, 10) !== day ? new Intl.DateTimeFormat([], { weekday: "short", timeZone: timezone }).format(new Date(when)) + " " : "";
    const gone = d.status === "cancelled" || d.status === "skipped";
    const time = el("span", { class: "when" + (d.expected ? " live" : "") + (gone ? " gone" : "") }, el("strong", { text: gone ? clock(d.planned) : min < 60 ? (min < 1 ? "now" : `${min} min`) : other + clock(when) }),
      el("small", { text: d.status === "cancelled" ? "cancelled" : d.status === "skipped" ? "doesn't stop here" : d.status === "added" ? "extra run" : d.expected ? (d.delay === null ? clock(when) : Math.abs(d.delay) < 45 ? `${clock(when)} on time` : `${clock(when)} · ${late(d.delay)}`) : min < 60 ? (d.loose ? "about " : "") + clock(when) : d.loose ? "about" : "planned" }));
    const row = el("li", { tabindex: "0" }, signOf(d.route), el("span", { class: "to" }, d.headsign || "", d.platform || d.number ? el("small", { text: [d.number ? "No. " + d.number : null, d.platform].filter(Boolean).join(" · ") }) : null), time);
    const go = () => show({ type: "trip", feed: d.route.feed, id: d.trip, date: d.date, start: d.start });
    row.addEventListener("click", go);
    row.addEventListener("keydown", (e) => { if (e.key === "Enter") go(); });
    list.append(row);
  }
  out.push(list.children.length ? list : el("p", { text: mine.data.source.over ? `This timetable ended on ${mine.data.source.until}, and the agency's new one isn't here yet.` : "Nothing leaves here in the next 24 hours." }), source(mine.data.source, mine.data.liveAt));
  return out.filter(Boolean);
}

function stopList(stops, feed) {
  const list = ctx.el("ol", { class: "course" });
  for (const s of stops) list.append(ctx.el("li", {}, button([s.name], () => show({ type: "stop", feed, id: s.id }), "textbtn")));
  return list;
}

function renderRoute(mine) {
  const { el, link } = ctx, { route, directions, agency, agencyUrl, url, vehicles } = mine.data;
  const out = [el("h2", {}, signOf(route), " " + (route.short ? route.long || "" : "")), el("div", { class: "sub" }, KINDS[route.kind][0] + " · ", (agencyUrl && link(agencyUrl, agency)) || agency, vehicles ? ` · ${vehicles} on the road` : "")];
  out.push(alerts(mine.data.alerts));
  directions.forEach((d, i) => {
    const box = el("details", {}, el("summary", { text: `To ${d.headsign} (${d.stops.length} stops)` }), d.variants ? el("p", { class: "sub", text: `The usual course; ${d.variants} other${d.variants === 1 ? "" : "s"} differ a little.` }) : null, stopList(d.stops, route.feed));
    if (i < 1) box.open = true;
    out.push(el("section", {}, box));
  });
  const more = url && link(url, "Route page");
  out.push(more, source(mine.data.source, null));
  if (mine.data.source.realtime) out.at(-1).lastChild.remove();
  return out.filter(Boolean);
}

function renderTrip(mine) {
  const { el } = ctx, v = mine.vehicle, d = mine.data, route = d?.route, out = [];
  const r = route || { short: v?.line, color: v?.color, textColor: v?.textColor };
  const name = button([signOf(r)], () => show({ type: "route", feed: mine.feed, id: route?.id || v.route }), "textbtn");
  const headsign = d?.headsign || v?.headsign;
  out.push(el("h2", {}, name, headsign ? " to " + headsign : ""));
  const facts = [];
  if (v) {
    facts.push(VEHICLE[v.kind] + (v.label ? " " + v.label : ""));
    if (v.delay !== null) facts.push(late(v.delay));
    if (v.occupancy !== null) facts.push(FULL[v.occupancy]);
    if (!v.estimated) facts.push("seen " + new Date(v.at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }));
  } else if (d?.number) facts.push("No. " + d.number);
  if (d?.status === "cancelled") facts.push("cancelled");
  out.push(el("div", { class: "sub", text: facts.join(" · ") }));
  if (v?.estimated) out.push(el("p", { class: "sub", text: "Where it is on the map is an estimate, from when it is due at the next stops. This line's vehicles don't report their positions." }));
  if (!d) return [...out, el("p", { class: "sub", text: "The timetable here doesn't know this run, so its stops can't be listed." })];
  out.push(alerts(d.alerts), zoneNote(d.timezone));
  const list = el("ol", { class: "course times" }), passed = d.calls.filter((c) => c.passed), item = (c) => {
    const li = el("li", { class: (c.passed ? "passed" : "") + (c.skipped || d.status === "cancelled" ? " gone" : "") }, el("span", { class: "when" + (c.expected ? " live" : ""), text: clock(c.expected || c.planned) }), button([c.stop.name], () => show({ type: "stop", feed: mine.feed, id: c.stop.id }), "textbtn"),
      el("small", { text: c.skipped ? "doesn't stop" : c.delay !== null && Math.abs(c.delay) >= 45 && !c.passed ? late(c.delay) : "" }));
    return li;
  };
  if (passed.length > 1 && passed.length < d.calls.length) {
    out.push(el("details", {}, el("summary", { text: `${passed.length} stops passed` }), el("ol", { class: "course times" }, ...passed.map(item))));
    list.append(...d.calls.slice(passed.length).map(item));
  } else list.append(...d.calls.map(item));
  out.push(list, source(d.source, d.liveAt));
  return out.filter(Boolean);
}

export default {
  id: ID,
  label: "Public transit",
  on: false,

  async add(m, c) {
    map = m; ctx = c;
    if (!wired) {
      wired = true;
      map.setMissingStyleImageResolver(paint);
      map.on("click", clicked);
      map.on("mousemove", (e) => map.getContainer().classList.toggle("over-transit", on && map.queryRenderedFeatures(e.point, { layers: [...stopLayers(), "transit-vehicles"].filter((l) => map.getLayer(l)) }).length > 0));
      map.on("moveend", () => { clearTimeout(timer); timer = setTimeout(look, 300); });
      ctx.on("transit", news);
      ctx.on("open", look); // also after a lost connection, when news was missed
      // Counts the minutes down without asking; a stop is asked again only when its list runs out.
      setInterval(() => {
        if (open?.type !== "stop" || !open.data) return;
        const left = open.data.departures.filter((d) => new Date(d.expected || d.planned) > Date.now()).length;
        if (left < 5 && open.data.departures.length >= 30) load(open); else open.root.replaceChildren(...renderStop(open));
      }, 20000);
    }
    if (!info) {
      try { info = await ctx.get("/transit"); } catch (e) { ctx.legend.replaceChildren(ctx.el("div", { text: "Couldn't load: " + e.message })); return; }
      drawLegend();
    }
    if (!info.feeds.length || map.getSource(ID)) return apply();
    addToMap();
    apply();
    look();
  },

  // Lines that fit a text, to list among the search results.
  find: (q, near, signal) => ctx.get(`/transit/search?q=${encodeURIComponent(q)}&${near}`, signal),
  item(r) {
    const { el } = ctx, far = r.distance > 3000 ? `${Math.round(r.distance / 1000)} km away` : null;
    const name = r.short && r.long ? r.long : r.long || r.short;
    return el("li", { class: "line", tabindex: "0" }, el("div", { class: "name" }, signOf(r), " " + name),
      el("div", { class: "sub", text: [KINDS[r.kind]?.[0] || "Line", r.agency, r.vehicles ? `${r.vehicles} on the road` : null, far].filter(Boolean).join(" · ") }));
  },
  open(r) { show({ type: "route", feed: r.feed, id: r.id, found: true }, true); },

  show(_, visible) {
    on = visible;
    apply();
    if (on) look(); else { stop(); data = null; map.getContainer().classList.remove("over-transit"); }
  },
};
