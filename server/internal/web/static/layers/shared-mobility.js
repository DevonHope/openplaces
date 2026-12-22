// Shared bikes and scooters. The server follows the operators' feeds for the area on
// screen and pushes news over /events; this module only asks when the camera stops,
// or when such news says the numbers in view changed.
const MIN_ZOOM = 9;
const LEVELS = { none: "#b91c1c", few: "#b45309", some: "#15803d", off: "#64748b" };
const KINDS = {
  bike: ["Bike", "#15803d"], ebike: ["E-bike", "#15803d"], cargo: ["Cargo bike", "#15803d"], scooter: ["Scooter", "#6d28d9"],
  moped: ["Moped", "#be185d"], other: ["Vehicle", "#be185d"],
};
const layerIds = ["shared-mobility-chosen", "shared-mobility-marks"];

let map, ctx, on = false, wired = false, timer = 0, request = null, watching = false, data = null, open = null;

// ---------------------------------------------------------------- symbols, drawn at double size
function canvas(w, h, draw) {
  const c = document.createElement("canvas");
  c.width = w * 2; c.height = h * 2;
  const g = c.getContext("2d");
  g.scale(2, 2); g.lineCap = g.lineJoin = "round";
  draw(g);
  return g.getImageData(0, 0, c.width, c.height);
}

function glyph(g, kind, x, y) { // about 15 x 10, its middle at x, y
  g.save(); g.translate(x, y); g.strokeStyle = "#fff"; g.lineWidth = 1.5;
  const path = (...p) => { g.beginPath(); p.forEach(([a, b], i) => (i ? g.lineTo(a, b) : g.moveTo(a, b))); g.stroke(); };
  const wheel = (a, b, r) => { g.beginPath(); g.arc(a, b, r, 0, 7); g.stroke(); };
  if (kind === "scooter") {
    wheel(-4.5, 4.2, 1.5); wheel(5, 4.2, 1.5);
    path([-3, 4.2], [2.2, 4.2], [3.6, -5], [1.2, -5]);
  } else if (kind === "moped") {
    wheel(-4.5, 3, 2.2); wheel(4.8, 3, 2.2);
    path([-5.5, -1], [-0.5, -1], [0.5, 3], [2.6, 3], [3.4, -5], [1.4, -5]);
  } else {
    wheel(-4.3, 2, 2.9); wheel(4.3, 2, 2.9);
    path([-4.3, 2], [-1.8, -2.6], [2.6, -2.6], [0, 2], [-4.3, 2]); path([0, 2], [-2.4, -4], [-3.6, -4]); path([4.3, 2], [2.2, -4.6], [3.8, -4.6]);
  }
  g.restore();
}

// A pill with a vehicle and a number. The number is part of the picture, so that where
// two overlap the upper one covers the lower one whole.
function pill(kind, color, text) {
  const w = 30 + text.length * 7.6;
  return canvas(w, 24, (g) => {
    g.beginPath(); g.roundRect(1, 1, w - 2, 22, 7); g.fillStyle = "#fff"; g.fill();
    g.beginPath(); g.roundRect(2.5, 2.5, w - 5, 19, 5.5); g.fillStyle = color; g.fill();
    glyph(g, kind, 13.5, 12);
    g.fillStyle = "#fff"; g.font = "bold 13px system-ui, Roboto, sans-serif"; g.textAlign = "center"; g.textBaseline = "middle";
    g.fillText(text, (w + 21) / 2 - 0.5, 12.5);
  });
}

function pillImage(kind, color, text) {
  const id = `shared-mobility-${kind}-${color}-${text}`;
  if (!map.hasImage(id)) map.addImage(id, pill(kind, color, text), { pixelRatio: 2 });
  return id;
}

const round = (kind, r) => canvas(r * 2, r * 2, (g) => {
  g.beginPath(); g.arc(r, r, r - 0.5, 0, 7); g.fillStyle = "#fff"; g.fill();
  g.beginPath(); g.arc(r, r, r - 2, 0, 7); g.fillStyle = KINDS[kind][1]; g.fill();
  glyph(g, kind, r, r);
});

const level = (s) => (!s.known || !s.renting ? "off" : s.vehicles === 0 ? "none" : s.vehicles < 3 ? "few" : "some");

function addToMap() {
  for (const k of Object.keys(KINDS)) map.addImage("shared-mobility-" + k, round(k, 12), { pixelRatio: 2 });
  map.addSource("shared-mobility", { type: "geojson", data: features(),
    attribution: "Shared bikes: the operators' GBFS feeds, listed by <a href=\"https://github.com/MobilityData/gbfs\" target=\"_blank\" rel=\"noopener\">MobilityData</a>; located with <a href=\"https://www.geonames.org\" target=\"_blank\" rel=\"noopener\">GeoNames</a> (CC BY)" });
  map.addLayer({ id: "shared-mobility-chosen", type: "circle", source: "shared-mobility", filter: ["==", ["get", "key"], open?.key ?? ""], layout: { visibility: "none" },
    paint: { "circle-radius": 24, "circle-color": "#dc2626", "circle-opacity": 0.25, "circle-stroke-color": "#dc2626", "circle-stroke-width": 2 } }, ctx.before);
  map.addLayer({ id: "shared-mobility-marks", type: "symbol", source: "shared-mobility", layout: { visibility: "none",
    "icon-image": ["get", "image"], "icon-anchor": ["coalesce", ["get", "anchor"], "center"], "icon-allow-overlap": true, "symbol-sort-key": ["get", "n"] } }); // on top: place names make room for the numbers
}

function features() {
  const list = [];
  const point = (p, n, image, more) => list.push({ type: "Feature", geometry: { type: "Point", coordinates: [p.lon, p.lat] }, properties: { n, image, ...more } });
  const scootersOnly = (s) => s.vehicles > 0 && s.kinds.scooter === s.vehicles;
  const available = (s) => pillImage(scootersOnly(s) ? "scooter" : "bike", LEVELS[level(s)], s.known ? String(s.vehicles) : "–");
  for (const v of data?.vehicles || []) point(v, 0, "shared-mobility-" + v.kind, { key: `v|${v.system}|${v.id}`, system: v.system, vehicle: v.id });
  for (const g of data?.groups || []) { // bikes and scooters above each other
    const marks = [["scooter", g.scooters], ["moped", g.others]].filter(([, n]) => n).map(([k, n]) => [n, pillImage(k, KINDS[k][1], String(n))]);
    if (g.bikes || !marks.length) marks.unshift([g.bikes, pillImage("bike", LEVELS[level({ known: true, renting: true, vehicles: g.bikes })], String(g.bikes))]);
    marks.slice(0, 2).forEach(([n, image], i) => point(g, n, image, marks.length > 1 ? { anchor: i ? "top" : "bottom" } : {}));
  }
  for (const s of data?.stations || []) point(s, s.vehicles, available(s), { key: `s|${s.system}|${s.id}`, system: s.system, station: s.id });
  return { type: "FeatureCollection", features: list };
}

// ---------------------------------------------------------------- asking and listening
async function look() {
  if (!on) return;
  if (map.getZoom() < MIN_ZOOM) { stop(); data = null; draw(); return; }
  request?.abort();
  const mine = (request = new AbortController());
  const b = map.getBounds();
  watching = true;
  try {
    const answer = await ctx.post("/shared-mobility/view", { client: ctx.client, bbox: [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()], zoom: map.getZoom() }, mine.signal);
    if (!on) return;
    data = answer;
    draw();
  } catch (e) { if (e.name !== "AbortError") say(e.message); }
}

function stop() {
  request?.abort();
  if (!watching) return;
  watching = false;
  ctx.post("/shared-mobility/view", { client: ctx.client, bbox: null }).catch(() => {}); // it lapses by itself anyway
}

const say = (t) => ctx.legend.replaceChildren(ctx.el("div", { text: t }));

function draw() {
  map.getSource("shared-mobility")?.setData(features());
  if (map.getZoom() < MIN_ZOOM) return say("Zoom in to see shared bikes.");
  if (!data) return say("Looking for operators here…");
  const key = (c, t) => { const i = ctx.el("i"); i.style.background = c; return ctx.el("span", { class: "key" }, i, t); };
  const nodes = [];
  if (data.systems.length) {
    const who = ctx.el("div", { text: "Here: " });
    data.systems.forEach((s, i) => who.append(i ? ", " : "", (s.url && ctx.link(s.url, s.name)) || s.name));
    const any = (kind, sum) => data.groups.some((g) => g[sum]) || data.vehicles.some((v) => v.kind === kind);
    nodes.push(ctx.el("div", { class: "keys" }, ...[key(LEVELS.some, "3 or more"), key(LEVELS.few, "1 or 2"), key(LEVELS.none, "none left"), key(LEVELS.off, "not renting"), any("scooter", "scooters") && key(KINDS.scooter[1], "scooters"), any("moped", "others") && key(KINDS.moped[1], "mopeds")].filter(Boolean)), who);
  }
  if (data.loading) nodes.push(ctx.el("div", { text: "Looking for operators here…" }));
  else if (!data.systems.length) nodes.push(ctx.el("div", { text: "No shared bikes with public data here." }));
  ctx.legend.replaceChildren(...nodes);
}

function news(e) {
  const m = JSON.parse(e.data);
  if (m.changed) look();
  if (!open) return;
  if (m.changed) loadDetails(false);
  else if (m.systems?.[open.system]) { open.at = m.systems[open.system]; showAge(); }
}

// ---------------------------------------------------------------- details
function clicked(e) {
  if (!on || ctx.placesAt(e.point).length) return;
  const hit = map.queryRenderedFeatures([[e.point.x - 3, e.point.y - 3], [e.point.x + 3, e.point.y + 3]], { layers: ["shared-mobility-marks"] })[0];
  if (!hit) return;
  const p = hit.properties;
  if (!p.key) return map.easeTo({ center: hit.geometry.coordinates, zoom: map.getZoom() + 2 });
  open = { key: p.key, system: p.system, station: p.station, vehicle: p.vehicle, root: ctx.el("div") };
  mark();
  loadDetails(true);
}

const mark = () => map.setFilter("shared-mobility-chosen", ["==", ["get", "key"], open?.key ?? ""]);

async function loadDetails(first) {
  const mine = open, wanted = first && ctx.begin();
  const q = new URLSearchParams({ system: mine.system, ...(mine.station ? { station: mine.station } : { vehicle: mine.vehicle }) });
  let nodes;
  try {
    const d = await ctx.get("/shared-mobility/details?" + q);
    mine.at = d.system.updatedAt;
    nodes = render(d);
  } catch (e) { nodes = [ctx.el("p", { text: mine.vehicle && e.status === 404 ? "Someone has taken it." : e.message })]; }
  if (mine !== open) return;
  if (first && !wanted()) { open = null; mark(); return; }
  const wasOpen = mine.root.querySelector("details")?.open;
  mine.root.replaceChildren(...nodes);
  if (wasOpen) { const x = mine.root.querySelector("details"); if (x) x.open = true; }
  if (first) ctx.panel([mine.root], () => { if (open === mine) { open = null; mark(); } });
  showAge();
}

function ago(t) {
  const s = Math.max(0, (Date.now() - new Date(t)) / 1000);
  if (s < 10) return "just now";
  if (s < 90) return Math.round(s / 10) * 10 + " seconds ago";
  if (s < 5400) return Math.round(s / 60) + " minutes ago";
  return s < 129600 ? Math.round(s / 3600) + " hours ago" : Math.round(s / 86400) + " days ago";
}

function showAge() {
  const n = open?.root.querySelector(".age");
  if (n && open.at) n.textContent = "Updated " + ago(open.at);
}

function render({ system, station, vehicle }) {
  const { el, link } = ctx, out = [];
  const number = (n, what) => el("div", {}, el("strong", { text: String(n) }), what);
  const name = (t) => [KINDS[t.kind]?.[0], t.name].filter((x, i, a) => x && a.indexOf(x) === i).join(" · ");
  const button = (u, text, cls = "btn tonal") => { const a = u && link(u, text); if (a) a.className = cls; return a; };
  const rent = (station || vehicle).rent;
  if (station) {
    out.push(el("h2", { text: station.name || "Station" }), el("div", { class: "sub", text: [system.name, station.address].filter(Boolean).join(" · ") }));
    if (!station.known) out.push(el("p", { text: "The operator reports no numbers for this station." }));
    else {
      const kinds = Object.entries(station.kinds).sort((x, y) => y[1] - x[1]).map(([k, n]) => number(n, KINDS[k][0].toLowerCase() + (n === 1 ? "" : "s")));
      out.push(el("div", { class: "numbers" }, ...(kinds.length ? kinds : [number(station.vehicles, "available")]),
        station.docks === null ? null : number(station.docks, station.docks === 1 ? "free dock" : "free docks")));
      if (!station.renting) out.push(el("p", { class: "warn", text: "Not renting right now." }));
      if (!station.returning) out.push(el("p", { class: "warn", text: "You can't return a bike here right now." }));
      if (station.types.length) out.push(el("p", { class: "sub", text: station.types.map((t) => `${t.count} × ${name(t)}`).join(", ") + (station.capacity ? `. ${station.capacity} places in all.` : "") }));
    }
  } else {
    out.push(el("h2", { text: KINDS[vehicle.kind][0] }), el("div", { class: "sub", text: [system.name, vehicle.type].filter(Boolean).join(" · ") }));
    const facts = [vehicle.batteryPercent === null ? null : `Battery ${vehicle.batteryPercent}%`, vehicle.rangeMeters ? `about ${(vehicle.rangeMeters / 1000).toFixed(1)} km left` : null].filter(Boolean);
    if (facts.length) out.push(el("p", { text: facts.join(", ") }));
  }
  out.push(el("p", { class: "sub age" }));
  const actions = el("div", { class: "actions" });
  const ua = navigator.userAgent, app = /android/i.test(ua) ? rent.android : /iphone|ipad/i.test(ua) ? rent.ios : null;
  for (const a of [button(rent.web || app, "Rent", "btn filled"), button(system.androidApp, "Android app"), button(system.iosApp, "iPhone app"), button(system.url, "Website")]) if (a) actions.append(a);
  if (actions.children.length) out.push(actions);
  if (system.plans.length) {
    const box = el("details", {}, el("summary", { text: "Prices" }));
    for (const p of system.plans) box.append(el("p", {}, el("strong", { text: p.name || p.price }), p.name ? " " + p.price : "", p.description && p.description !== p.name ? el("div", { class: "sub", text: p.description }) : null, p.url ? link(p.url, "More") : null));
    if (system.morePlans) box.append(el("p", { class: "sub", text: `and ${system.morePlans} more on the operator's site.` }));
    out.push(el("section", {}, box));
  }
  const credit = el("section", { class: "sub" }, el("div", { text: "Run by " + (system.operator || system.name) }));
  if (system.credit) credit.append(el("div", {}, "Data: ", (system.creditUrl && link(system.creditUrl, system.credit)) || system.credit));
  if (system.licence) credit.append(link(system.licence, "Data licence") || "");
  out.push(credit);
  return out;
}

export default {
  id: "shared-mobility",
  label: "Shared bikes and scooters",
  on: false,

  add(m, c) {
    map = m; ctx = c;
    addToMap();
    if (wired) return;
    wired = true;
    map.on("click", clicked);
    map.on("mousemove", (e) => map.getContainer().classList.toggle("over-shared", on && map.queryRenderedFeatures(e.point, { layers: ["shared-mobility-marks"] }).length > 0));
    map.on("moveend", () => { clearTimeout(timer); timer = setTimeout(look, 300); });
    ctx.on("shared-mobility", news);
    ctx.on("open", look); // also after a lost connection, when news was missed
    setInterval(() => { if (open) showAge(); }, 10000); // only rewrites "x ago"
  },

  show(_, visible) {
    on = visible;
    this.apply();
    if (on) look(); else { stop(); data = null; map.getContainer().classList.remove("over-shared"); }
  },

  apply() {
    ctx.legend.hidden = !on;
    for (const id of layerIds) if (map.getLayer(id)) map.setLayoutProperty(id, "visibility", on ? "visible" : "none");
  },
};
