// Marks what is on the user's own lists with the icon of its list, on a pin.
import { lists } from "/static/lists.js";

let map, wired = false;

function pin(icon) { // drawn at double size for sharp screens
  const c = document.createElement("canvas");
  c.width = 60; c.height = 72;
  const g = c.getContext("2d");
  g.beginPath(); g.moveTo(18, 48); g.lineTo(30, 70); g.lineTo(42, 48); g.closePath();
  g.fillStyle = "#0f766e"; g.fill();
  g.beginPath(); g.arc(30, 29, 27, 0, 7); g.fill();
  g.beginPath(); g.arc(30, 29, 22.5, 0, 7); g.fillStyle = "#fff"; g.fill();
  g.font = "32px system-ui, sans-serif"; g.textAlign = "center"; g.textBaseline = "middle"; g.fillStyle = "#1b1f1e";
  g.fillText(icon, 30, 31);
  return g.getImageData(0, 0, 60, 72);
}

function draw() {
  const source = map?.getSource("lists-items");
  if (!source) return;
  const saved = lists.items();
  for (const i of saved) if (!map.hasImage("lists-" + i.icon)) map.addImage("lists-" + i.icon, pin(i.icon), { pixelRatio: 2 });
  source.setData({ type: "FeatureCollection", features: saved.map((i) => ({
    type: "Feature", geometry: { type: "Point", coordinates: [i.lon, i.lat] }, properties: { id: i.id, icon: "lists-" + i.icon, name: i.placeId ? "" : i.name },
  })) });
}

export default {
  id: "lists", label: "My lists", on: true,
  add(m, ctx) {
    map = m;
    map.addSource("lists-items", { type: "geojson", data: { type: "FeatureCollection", features: [] } });
    // Over the places: these are the user's own. A place has its name already.
    map.addLayer({ id: "lists-items", type: "symbol", source: "lists-items",
      layout: { "icon-image": ["get", "icon"], "icon-anchor": "bottom", "icon-allow-overlap": true, "icon-ignore-placement": true,
        "text-field": ["get", "name"], "text-font": ctx.font, "text-size": 12, "text-anchor": "top", "text-offset": [0, 0.2], "text-optional": true, "text-max-width": 9 },
      paint: { "text-color": "#0f766e", "text-halo-color": "#fff", "text-halo-width": 1.6 } });
    if (!wired) lists.onChange(draw);
    wired = true;
    draw();
  },
  show(m, visible) { m.setLayoutProperty("lists-items", "visibility", visible ? "visible" : "none"); },
  // What a click on this spot opens, if anything.
  hit(m, point) {
    const f = m.getLayer("lists-items") && m.queryRenderedFeatures(point, { layers: ["lists-items"] })[0];
    const i = f && lists.items().find((x) => x.id === f.properties.id);
    return i ? () => lists.open(i) : null;
  },
};
