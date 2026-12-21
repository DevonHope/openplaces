// Meshtastic nodes: who publishes a position on the public mesh network.
// Diamonds are clients, hexagons are routers and repeaters; the colour (and for the
// oldest, a hollow marker) says how long ago a node was heard.
const ID = "meshtastic";
const NODES = ID + "-nodes", LINKS = ID + "-links", AREA = ID + "-area", SPOT = ID + "-spot";
const SOURCE = "https://meshmap.net/";
const CREDIT = `Mesh nodes: <a href="${SOURCE}" target="_blank" rel="noopener">MeshMap.net</a>, <a href="https://meshtastic.org/" target="_blank" rel="noopener">Meshtastic</a> public MQTT`;
const STATES = {
  online: ["#16a34a", "heard in the last 2 hours"],
  recent: ["#f59e0b", "2 to 4 hours ago"],
  stale: ["#94a3b8", "4 to 8 hours ago"],
};
const ALL_ZOOM = 12;  // from here on every spot has a marker
const SPACING = 30;   // pixels between markers below that

let ctx, map, note, on = false, watching = false, loading = null, opening = null;
let spots = [];       // nodes grouped by position: rounded positions often coincide
let selected = null;  // the node in the side panel

const collection = (features = []) => ({ type: "FeatureCollection", features });
const point = (lon, lat, properties = {}) => ({ type: "Feature", geometry: { type: "Point", coordinates: [lon, lat] }, properties });

function shape(kind, state) { // drawn at double size for sharp screens
  const size = 40, c = document.createElement("canvas"), [color] = STATES[state];
  c.width = c.height = size;
  const g = c.getContext("2d"), corners = kind === "router" ? 6 : 4, r = kind === "router" ? 16 : 14;
  g.beginPath();
  for (let i = 0; i < corners; i++) {
    const a = (i / corners) * 2 * Math.PI - Math.PI / 2;
    g.lineTo(size / 2 + r * Math.cos(a), size / 2 + r * Math.sin(a));
  }
  g.closePath();
  g.lineJoin = "round";
  g.lineWidth = 7; g.strokeStyle = "#fff"; g.stroke();
  g.fillStyle = state === "stale" ? "#fff" : color; g.fill();
  g.lineWidth = 3.5; g.strokeStyle = state === "stale" ? "#64748b" : "#1e293b"; g.stroke();
  if (kind === "router") { g.beginPath(); g.arc(size / 2, size / 2, 4.5, 0, 7); g.fillStyle = "#1e293b"; g.fill(); }
  return c;
}

function add(m, c) {
  map = m; ctx = c;
  for (const kind of ["router", "client"]) for (const state of Object.keys(STATES)) {
    map.addImage(`${ID}-${kind}-${state}`, shape(kind, state).getContext("2d").getImageData(0, 0, 40, 40), { pixelRatio: 2 });
  }
  for (const id of [AREA, LINKS, SPOT]) map.addSource(id, { type: "geojson", data: collection() });
  map.addSource(NODES, { type: "geojson", data: collection(), attribution: CREDIT });
  const under = (l) => map.addLayer(l, ctx.before);
  under({ id: AREA, type: "fill", source: AREA, paint: { "fill-color": "#7c3aed", "fill-opacity": 0.12, "fill-outline-color": "#7c3aed" } });
  under({ id: LINKS, type: "line", source: LINKS, paint: { "line-color": "#7c3aed", "line-width": 1.5, "line-opacity": 0.7, "line-dasharray": [3, 2] } });
  under({ id: SPOT, type: "circle", source: SPOT, paint: { "circle-radius": 14, "circle-color": "#7c3aed", "circle-opacity": 0.25, "circle-stroke-width": 2, "circle-stroke-color": "#7c3aed" } });
  under({ id: NODES, type: "symbol", source: NODES,
    layout: { "icon-image": ["concat", ID + "-", ["get", "kind"], "-", ["get", "status"]], "icon-allow-overlap": true, "icon-ignore-placement": true,
      "text-field": ["step", ["zoom"], "", 10, ["get", "short"], 14, ["get", "long"]], "text-font": ctx.font, "text-size": 11, "text-optional": true,
      "text-anchor": "top", "text-offset": [0, 0.9], "text-max-width": 9, "symbol-sort-key": ["-", 0, ["get", "rank"]] },
    paint: { "text-color": "#4c1d95", "text-halo-color": "#fff", "text-halo-width": 1.6 } });
  if (!watching) { // the listeners and the note outlive a change of base style
    watching = true;
    note = ctx.el("p", { class: "hint", role: "status" });
    document.getElementById("layers").after(note);
    map.on("moveend", () => { if (on) load(); });
    map.on("click", NODES, clicked);
    map.on("mouseenter", NODES, () => (map.getCanvasContainer().style.cursor = "pointer"));
    map.on("mouseleave", NODES, () => (map.getCanvasContainer().style.cursor = ""));
  }
  drawSelected();
}

function show(m, visible) {
  on = visible;
  for (const id of [AREA, LINKS, SPOT, NODES]) map.setLayoutProperty(id, "visibility", on ? "visible" : "none");
  if (on) { draw(); load(); return; }
  loading?.abort(); opening?.abort();
  spots = []; selected = null; note.textContent = "";
  draw(); drawSelected();
}

// Runs when the camera stops. The server asks the source at most every few minutes.
async function load() {
  loading?.abort();
  const mine = (loading = new AbortController());
  const b = map.getBounds(), limit = (x, most) => Math.max(-most, Math.min(most, x)).toFixed(5);
  const bbox = [limit(b.getWest(), 180), limit(b.getSouth(), 90), limit(b.getEast(), 180), limit(b.getNorth(), 90)].join(",");
  try {
    const { nodes } = await ctx.get(`/meshtastic/nodes?bbox=${bbox}&limit=1000`, mine.signal);
    if (mine.signal.aborted) return;
    const bySpot = new Map();
    for (const n of nodes) {
      const key = n.lat + "," + n.lon;
      if (!bySpot.has(key)) bySpot.set(key, []);
      bySpot.get(key).push(n);
    }
    spots = [...bySpot.values()];
    note.textContent = "";
    draw();
  } catch (e) {
    // Keep what is on the map; the next move tries again.
    if (e.name !== "AbortError") note.textContent = "Couldn't load mesh nodes: " + e.message;
  }
}

// Map labels are drawn from the tile host's fonts, which have no emoji.
const label = (text, n) => text.replace(/[\p{Extended_Pictographic}\p{Regional_Indicator}\u200d\ufe0f]/gu, "").trim() || n.id.slice(4);

// The server sends the most useful nodes first, so those win where space is short.
function draw() {
  const kept = [], features = [], crowded = map.getZoom() < ALL_ZOOM;
  spots.forEach((nodes, i) => {
    const [n] = nodes;
    if (crowded) {
      const p = map.project([n.lon, n.lat]);
      if (kept.some((k) => Math.abs(k.x - p.x) < SPACING && Math.abs(k.y - p.y) < SPACING)) return;
      kept.push(p);
    }
    const more = nodes.length > 1 ? ` +${nodes.length - 1}` : "";
    features.push(point(n.lon, n.lat, { spot: i, kind: n.kind, status: n.status, short: label(n.shortName, n) + more, long: label(n.name, n) + more, rank: i }));
  });
  map.getSource(NODES).setData(collection(features));
}

function clicked(e) {
  // Places lie on top of the nodes, so a click on one is meant for the place.
  const places = ["places-selected", "places", "places-all"].filter((l) => map.getLayer(l));
  if (map.queryRenderedFeatures(e.point, { layers: places }).length) return;
  const nodes = spots[e.features[0].properties.spot];
  if (!nodes) return;
  if (nodes.length === 1) open(nodes[0].id); else choose(nodes);
}

const ago = (t) => {
  const min = Math.max(0, Math.round((Date.now() - new Date(t)) / 60000));
  return min < 1 ? "just now" : min < 60 ? `${min} min ago` : `${Math.floor(min / 60)} h ${min % 60} min ago`;
};
const duration = (s) => (s >= 86400 ? `${Math.floor(s / 86400)} d ${Math.floor((s % 86400) / 3600)} h` : `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`);
const words = (s) => s.toLowerCase().replaceAll("_", " ").replace(/^./, (c) => c.toUpperCase());
const metres = (m) => (m >= 1000 ? (m / 1000).toFixed(1) + " km" : m + " m");

// Rows that open a node when chosen.
function list(nodes, sub) {
  const { el } = ctx, ol = el("ol", { class: "results" });
  for (const n of nodes) {
    const li = el("li", { tabindex: "0" }, el("div", { class: "name", text: n.name }), el("div", { class: "sub", text: sub(n) }));
    li.addEventListener("click", () => open(n.id));
    li.addEventListener("keydown", (e) => { if (e.key === "Enter") open(n.id); });
    ol.append(li);
  }
  return ol;
}

function choose(nodes) {
  const { el, panel } = ctx;
  opening?.abort();
  panel([el("h2", { text: `${nodes.length} mesh nodes` }), el("p", { class: "sub", text: "They publish the same rounded position." }),
    list(nodes, (n) => `${n.kind === "router" ? "Router" : "Client"} · ${n.status} · ${ago(n.lastHeard)}`)]);
}

async function open(id) {
  opening?.abort();
  const mine = (opening = new AbortController());
  const { el, link, panel, get } = ctx;
  let n;
  try { n = await get("/meshtastic/nodes/" + id, mine.signal); } catch (e) {
    if (e.name !== "AbortError") panel([el("h2", { text: "Mesh node" }), el("p", { class: "sub", text: e.message })]);
    return;
  }
  if (!on || mine.signal.aborted) return;

  const table = el("table");
  const row = (name, value) => { if (value) table.append(el("tr", {}, el("td", { class: "sub", text: name }), el("td", { text: value }))); };
  const volts = n.voltage ? `${n.voltage.toFixed(2)} V` : null;
  row("Last heard", ago(n.lastHeard));
  row("Role", words(n.role));
  row("Hardware", n.hardware && n.hardware.replaceAll("_", " "));
  row("Power", [n.externalPower ? "Plugged in" : n.batteryLevel ? `${n.batteryLevel}%` : null, volts].filter(Boolean).join(" · "));
  row("Altitude", n.altitude && `${n.altitude} m`);
  row("Region", n.region && n.region.replaceAll("_", " "));
  row("Modem preset", n.modemPreset && words(n.modemPreset));
  row("Channel", n.channels.join(", "));
  row("Firmware", n.firmware);
  row("Running for", n.uptimeSeconds && duration(n.uptimeSeconds));
  row("Nodes nearby", n.onlineLocalNodes && String(n.onlineLocalNodes));
  row("Node id", "!" + n.id);
  const out = [el("h2", { text: n.name }), el("div", { class: "sub", text: `${n.shortName} · Meshtastic ${n.kind === "router" ? "router" : "node"} · ${n.status} (${STATES[n.status][1]})` }),
    el("section", {}, table),
    el("section", {}, el("h3", { text: "Position" }), el("p", { class: "sub", text: `Rounded on purpose: the node is somewhere in or near the shaded circle, within about ${metres(n.precisionMeters)} of the marker.` }))];
  for (const [direction, title] of [["via", "Reached the internet through"], ["from", "Passed on"]]) {
    const some = n.links.filter((l) => l.direction === direction);
    if (some.length) out.push(el("section", {}, el("h3", { text: `${title} (${some.length})` }), list(some, (l) => ago(l.lastHeard))));
  }
  if (n.links.length) out.push(el("p", { class: "sub", text: "Dashed lines join nodes that reached each other, possibly over several hops." }));
  const legend = el("div", { class: "sub" });
  for (const [kind, state, text] of [["router", "online", "router or repeater"], ["client", "online", "client, " + STATES.online[1]], ["client", "recent", STATES.recent[1]], ["client", "stale", STATES.stale[1]]]) {
    legend.append(el("div", {}, el("img", { src: shape(kind, state).toDataURL(), width: "20", height: "20", alt: "" }), " " + text));
  }
  out.push(el("section", {}, el("h3", { text: "Key" }), legend), el("section", { class: "sub" }, "From ", link(SOURCE, "MeshMap.net")));
  panel(out, () => { selected = null; drawSelected(); });
  selected = n;
  drawSelected();
}

function drawSelected() {
  const n = selected;
  map.getSource(AREA).setData(collection(n ? [circle(n)] : []));
  map.getSource(SPOT).setData(collection(n ? [point(n.lon, n.lat)] : []));
  map.getSource(LINKS).setData(collection(n ? n.links.map((l) => ({ type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: [[n.lon, n.lat], [l.lon, l.lat]] } })) : []));
}

function circle({ lat, lon, precisionMeters }) {
  const dLat = precisionMeters / 111320, dLon = dLat / Math.max(0.01, Math.cos((lat * Math.PI) / 180)), ring = [];
  for (let i = 0; i <= 64; i++) { const a = (i / 64) * 2 * Math.PI; ring.push([lon + dLon * Math.cos(a), lat + dLat * Math.sin(a)]); }
  return { type: "Feature", properties: {}, geometry: { type: "Polygon", coordinates: [ring] } };
}

export default { id: ID, label: "Meshtastic nodes", on: false, add, show };
