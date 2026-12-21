// Traffic colours: pictures from HERE that the server passes on with its owner's key. Each
// picture counts against a monthly allowance, so they are only renewed when the camera
// stops, and at most every few minutes.
const RENEW = 3 * 60 * 1000;
let map, ctx, on = false, wired = false, since = 0;

const tiles = () => { since = Date.now(); return [location.origin + ctx.cfg.trafficColors.tiles + "?at=" + since]; };

function legend(problem) {
  const { el, link, cfg } = ctx, key = (color, text) => { const i = el("i"); i.style.background = color; return el("span", { class: "key" }, i, text); };
  ctx.legend.replaceChildren(problem ? el("div", { text: problem }) : el("div", { class: "keys" }, key("#6fdc90", "flowing"), key("#f2e36b", "heavy"), key("#ff6b82", "queuing"), key("repeating-linear-gradient(90deg, #ff6b82 0 3px, #fff 3px 5px)", "blocked")),
    el("div", {}, "Only a picture: directions don't know this traffic. ", link(cfg.trafficColors.terms, "HERE's notices")));
}

export default {
  id: "traffic", label: "Traffic", on: false, needs: "trafficColors",

  add(m, c) {
    map = m; ctx = c;
    const t = ctx.cfg.trafficColors;
    map.addSource("traffic", { type: "raster", tiles: tiles(), tileSize: t.tileSize, minzoom: t.minZoom, maxzoom: t.maxZoom, attribution: t.attribution });
    map.addLayer({ id: "traffic-colors", type: "raster", source: "traffic", minzoom: t.minZoom, layout: { visibility: on ? "visible" : "none" }, paint: { "raster-fade-duration": 0 } },
      map.getStyle().layers.find((l) => l.type === "symbol")?.id || ctx.before);
    if (wired) return;
    wired = true;
    legend();
    map.on("moveend", () => { if (on && Date.now() - since > RENEW) map.getSource("traffic").setTiles(tiles()); });
    map.on("error", (e) => { if (e.sourceId === "traffic") legend("Traffic can't be loaded right now, or this month's pictures are used up."); });
    map.on("sourcedata", (e) => { if (e.sourceId === "traffic" && e.tile?.state === "loaded") legend(); });
  },

  show(_, visible) {
    on = visible;
    ctx.legend.hidden = !on;
    if (on && Date.now() - since > RENEW) map.getSource("traffic").setTiles(tiles());
    map.setLayoutProperty("traffic-colors", "visibility", on ? "visible" : "none");
  },
};
