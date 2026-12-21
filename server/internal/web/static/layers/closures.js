// Roads closed and roads being worked on, from road authorities the server's owner chose.
// Loads when the camera stops and when the server says that something changed.
const COLORS = { closed: "#dc2626", works: "#d97706" };
const NAMES = { closed: "Road closed", works: "Works on the road" };
let map, ctx, on = false, wired = false, loading = null, list = [];

function sign(kind) { // drawn at double size for sharp screens
  const c = document.createElement("canvas");
  c.width = c.height = 44;
  const g = c.getContext("2d");
  g.scale(2, 2);
  if (kind === "closed") {
    for (const [r, f] of [[11, "#fff"], [9.5, COLORS.closed]]) { g.beginPath(); g.arc(11, 11, r, 0, 7); g.fillStyle = f; g.fill(); }
    g.fillStyle = "#fff"; g.fillRect(5, 9, 12, 4);
  } else {
    for (const [d, f] of [[0, "#fff"], [2.2, COLORS.works]]) { g.beginPath(); g.moveTo(11, 0.5 + d * 1.4); g.lineTo(21.5 - d * 1.2, 20.5 - d * 0.7); g.lineTo(0.5 + d * 1.2, 20.5 - d * 0.7); g.closePath(); g.fillStyle = f; g.fill(); }
    g.fillStyle = "#fff"; g.fillRect(10, 8, 2, 6); g.fillRect(10, 15.5, 2, 2);
  }
  return g.getImageData(0, 0, 44, 44);
}

function features() {
  const out = [];
  list.forEach((c, i) => {
    const properties = { i, kind: c.kind, now: c.inForce };
    if (c.line.length > 1) out.push({ type: "Feature", properties, geometry: { type: "LineString", coordinates: c.line } });
    out.push({ type: "Feature", properties, geometry: { type: "Point", coordinates: c.line[Math.floor(c.line.length / 2)] } });
  });
  return { type: "FeatureCollection", features: out };
}

async function load() {
  if (!on) return;
  loading?.abort();
  const mine = (loading = new AbortController()), b = map.getBounds(), within = (x, most) => Math.max(-most, Math.min(most, x)).toFixed(5);
  try {
    const r = await ctx.get("/closures?bbox=" + [within(b.getWest(), 180), within(b.getSouth(), 90), within(b.getEast(), 180), within(b.getNorth(), 90)].join(","), mine.signal);
    if (!on) return;
    list = r.closures;
    map.getSource("closures")?.setData(features());
    legend(r);
  } catch (e) { if (e.name !== "AbortError") ctx.legend.replaceChildren(ctx.el("div", { text: "Couldn't load closures: " + e.message })); }
}

function legend(r) {
  const { el } = ctx, key = (kind, text) => { const i = el("i"); i.style.background = COLORS[kind]; return el("span", { class: "key" }, i, text); };
  const now = r.closures.filter((c) => c.kind === "closed" && c.inForce).length;
  ctx.legend.replaceChildren(el("div", { class: "keys" }, key("closed", "closed"), key("works", "works"), el("span", { text: "faint: not at this hour" })),
    el("div", { text: !r.updatedAt ? "Some of the road authorities can't be reached." : `${now}${r.truncated ? " or more" : ""} closed here right now. Source: ${r.credits.join(", ")}.` }));
}

const day = (t) => new Date(t).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });

function details(c) {
  const { el } = ctx, out = [el("h2", { text: c.road || NAMES[c.kind] })];
  out.push(el("div", { class: "sub", text: [NAMES[c.kind], c.from && c.to ? `${c.from} to ${c.to}` : c.from ? "at " + c.from : null, c.directions === "one" ? "one direction" : null].filter(Boolean).join(" · ") }));
  out.push(el("p", {}, el("strong", { text: c.inForce ? "In force now" : "Not at this hour" }), `: ${c.hours}, from ${day(c.start)}${c.end ? " until " + day(c.end) : ""}`));
  if (c.kind === "closed") out.push(el("p", { class: "sub", text: { closed: "Directions for cars lead around it while it is in force.", avoided: "It has been listed for over a year, so directions avoid it only where there is a good other way.", no: "Not sure which road this is, or which direction, so directions don't take it into account." }[c.routing] }));
  if (c.description) out.push(el("section", {}, el("p", { text: c.description })));
  out.push(el("section", { class: "sub" }, `Source: ${c.source}${c.updatedAt ? ", changed " + day(c.updatedAt) : ""}`));
  return out;
}

function clicked(e) {
  if (!on || ctx.placesAt(e.point).length) return;
  const hit = map.queryRenderedFeatures([[e.point.x - 4, e.point.y - 4], [e.point.x + 4, e.point.y + 4]], { layers: ["closures-signs", "closures-lines"] });
  const found = [...new Set(hit.map((f) => f.properties.i))].map((i) => list[i]).filter(Boolean);
  if (found.length) ctx.panel(found.slice(0, 10).flatMap((c, i) => (i ? [ctx.el("hr"), ...details(c)] : details(c))));
}

export default {
  id: "closures", label: "Road closures and works", on: false, needs: "closures",

  add(m, c) {
    map = m; ctx = c;
    for (const k of Object.keys(COLORS)) map.addImage("closures-" + k, sign(k), { pixelRatio: 2 });
    map.addSource("closures", { type: "geojson", data: features() });
    const color = ["match", ["get", "kind"], "closed", COLORS.closed, COLORS.works], faint = ["case", ["get", "now"], 1, 0.4];
    // From afar only what is closed now; the rest as one comes closer.
    const seen = ["any", ["all", ["get", "now"], ["==", ["get", "kind"], "closed"]], [">=", ["zoom"], ["case", ["get", "now"], 13, 14.5]]];
    map.addLayer({ id: "closures-lines", type: "line", source: "closures", minzoom: 12, filter: ["==", ["geometry-type"], "LineString"], layout: { "line-cap": "round" },
      paint: { "line-color": color, "line-opacity": faint, "line-width": ["interpolate", ["linear"], ["zoom"], 12, 3, 18, 9] } }, ctx.before);
    map.addLayer({ id: "closures-signs", type: "symbol", source: "closures", minzoom: 9, filter: ["all", ["==", ["geometry-type"], "Point"], seen],
      layout: { "icon-image": ["concat", "closures-", ["get", "kind"]], "icon-size": ["interpolate", ["linear"], ["zoom"], 9, 0.55, 14, 0.9], "icon-padding": 0, "symbol-sort-key": ["get", "i"] }, paint: { "icon-opacity": faint } });
    this.apply();
    if (wired) return;
    wired = true;
    map.on("click", clicked);
    map.on("moveend", load);
    ctx.on("closures", (e) => {
      const [w, s, ea, n] = JSON.parse(e.data).bbox, b = map.getBounds();
      if (w <= b.getEast() && ea >= b.getWest() && s <= b.getNorth() && n >= b.getSouth()) load();
    });
    ctx.on("open", load); // also after a lost connection, when news was missed
  },

  show(_, visible) {
    on = visible;
    this.apply();
    if (on && !list.length) ctx.legend.replaceChildren(ctx.el("div", { text: "Loading…" }));
    load();
  },

  apply() {
    ctx.legend.hidden = !on;
    for (const id of ["closures-lines", "closures-signs"]) map.setLayoutProperty(id, "visibility", on ? "visible" : "none");
  },
};
