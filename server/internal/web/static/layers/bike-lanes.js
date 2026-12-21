// Bike lanes from OpenStreetMap, told apart by how separated from cars they are.
const API = "/web/api/v1";
const KINDS = [ // lowest first
  ["path", "Park path also open to bikes", "#65a30d", [2, 1.6], 0.6],
  ["shared", "Shared with cars (signed route, sharrows)", "#b45309", [0.2, 2], 1],
  ["painted", "Painted lane", "#0284c7", [3, 1.2], 0.9],
  ["trail", "Trail shared with people walking", "#15803d", null, 1],
  ["protected", "Protected from cars", "#1e40af", null, 1.5],
];
const ids = KINDS.map(([k]) => "bike-lanes-" + k);

const width = (f) => ["interpolate", ["exponential", 1.4], ["zoom"], 10, 1.2 * f, 13, 2.4 * f, 16, 4.5 * f, 19, 9 * f];

let info = null, legend = null, wanted = false;

function drawLegend(el) {
  const svg = (color, dash, f) => {
    const ns = "http://www.w3.org/2000/svg", s = document.createElementNS(ns, "svg"), l = document.createElementNS(ns, "line");
    const w = 3.2 * f;
    for (const [k, v] of Object.entries({ width: 34, height: 10, "aria-hidden": "true" })) s.setAttribute(k, v);
    for (const [k, v] of Object.entries({ x1: 3, x2: 31, y1: 5, y2: 5, stroke: color, "stroke-width": w, "stroke-linecap": dash?.[0] < 1 ? "round" : "butt" })) l.setAttribute(k, v);
    if (dash) l.setAttribute("stroke-dasharray", dash.map((d) => d * w).join(" "));
    s.append(l);
    return s;
  };
  legend.replaceChildren(...[...KINDS].reverse().map(([, label, color, dash, f]) => el("div", { class: "key" }, svg(color, dash, f), label)));
  if (!info?.areas.length) legend.replaceChildren(el("div", { text: "None imported yet. They come with the OpenStreetMap places (“openplaces osm-import”)." }));
}

export default {
  id: "bike-lanes",
  label: "Bike lanes",
  on: false,

  async add(map, ctx) {
    legend = ctx.legend;
    if (!info) {
      try { info = await ctx.get("/bike-lanes"); } catch { return; }
    }
    drawLegend(ctx.el);
    if (map.getSource("bike-lanes")) return;
    map.addSource("bike-lanes", { type: "vector", tiles: [location.origin + info.tiles], minzoom: info.minZoom, maxzoom: info.maxZoom, attribution: info.attribution });
    // Under the base map's names, so streets stay readable, and never above our places.
    const before = map.getStyle().layers.find((l) => l.type === "symbol")?.id || ctx.before;
    const line = (id, kind, paint, dash) => map.addLayer({ id, type: "line", source: "bike-lanes", "source-layer": "lanes", minzoom: info.minZoom,
      filter: ["==", ["get", "class"], kind], layout: { visibility: "none", "line-join": "round", "line-cap": !dash || dash[0] < 1 ? "round" : "butt" },
      paint: dash ? { ...paint, "line-dasharray": dash } : paint }, before);
    // A white edge under everything lifts the lines off coloured roads and parks.
    map.addLayer({ id: "bike-lanes-edge", type: "line", source: "bike-lanes", "source-layer": "lanes", minzoom: 11, layout: { visibility: "none", "line-join": "round" },
      paint: { "line-color": "#fff", "line-opacity": 0.8, "line-width": ["interpolate", ["exponential", 1.4], ["zoom"], 11, 3, 13, 5, 16, 9, 19, 17] } }, before);
    for (const [k, , color, dash, f] of KINDS) line("bike-lanes-" + k, k, { "line-color": color, "line-width": width(f) }, dash);
    this.show(map, wanted);
  },

  show(map, visible) {
    wanted = visible;
    if (legend) legend.hidden = !visible;
    for (const id of ["bike-lanes-edge", ...ids]) if (map.getLayer(id)) map.setLayoutProperty(id, "visibility", visible ? "visible" : "none");
  },
};
