// Marks places in view that have notes, photos or videos from people on this server: a
// ring around the place's marker. Loads when the camera stops and when the server says
// that something changed, and only while the layer is on.
let on = false, ctx, wired = false, loading = null;

async function load(map) {
  if (!on) return;
  loading?.abort();
  const mine = (loading = new AbortController());
  const b = map.getBounds();
  let places = [];
  if (b.getEast() - b.getWest() <= 2 && b.getNorth() - b.getSouth() <= 2) {
    const bbox = [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()].map((x) => x.toFixed(5)).join(",");
    try { places = (await ctx.get("/contributions/in-bbox?bbox=" + bbox, mine.signal)).places; } catch { return; }
  }
  map.getSource("contributions-places")?.setData({ type: "FeatureCollection", features: places.map((p) => ({
    type: "Feature", geometry: { type: "Point", coordinates: [p.lon, p.lat] }, properties: { id: p.id },
  })) });
}

export default {
  id: "contributions", label: "Notes and photos", on: false,
  add(map, c) {
    ctx = c;
    map.addSource("contributions-places", { type: "geojson", data: { type: "FeatureCollection", features: [] } });
    map.addLayer({ id: "contributions-ring", type: "circle", source: "contributions-places",
      paint: { "circle-radius": 13, "circle-color": "#f59e0b", "circle-opacity": 0.35, "circle-stroke-width": 2.5, "circle-stroke-color": "#d97706" } }, ctx.before);
    if (wired) return;
    wired = true;
    map.on("moveend", () => load(map));
    map.on("click", "contributions-ring", (e) => { if (!ctx.placesAt(e.point).length) ctx.openPlace(e.features[0].properties.id); });
    addEventListener("contributions", () => load(map));
  },
  show(map, visible) {
    on = visible;
    map.setLayoutProperty("contributions-ring", "visibility", visible ? "visible" : "none");
    load(map);
  },
};
