// The looks of the base map: which one is on, and what it adds to its style.
import { arrows, el, icon } from "/static/ui.js";

export function createLooks(list) {
  let map = null, now = null, ready = false, last = null; // ready: the style is there; last: the one that was before
  const chosen = () => { const c = localStorage.getItem("look"); return list.some((l) => l.id === c) ? c : "auto"; };
  const automatic = () => (globalThis.appearance.get().mode === "dark" && list.find((l) => l.id === "dark")) || list[0];
  const wanted = () => list.find((l) => l.id === chosen()) || automatic();
  now = wanted();
  function change() {
    const next = wanted();
    if (next === now) return;
    now = next; ready = false; trouble.textContent = "";
    map?.setStyle(now.styleUrl, { diff: false }); // style.load follows, where everything of ours is added again
  }
  addEventListener("appearance", change);
  const trouble = el("p", { class: "sub", role: "status" });
  let mark = () => {};
  const credit = (text) => el("i", { text }).innerHTML;

  return {
    get now() { return now; },
    get ready() { return ready; },
    use(m) { map = m; },
    // Goes back to the look that worked, if there was one.
    undo() {
      if (!last || last === now) return false;
      const failed = now.name;
      localStorage.setItem("look", last.id);
      mark(); change();
      trouble.textContent = `Couldn't load “${failed}”.`;
      return true;
    },

    // Lays relief or imagery into a freshly loaded style. names: its lowest layer of names.
    dress(names) {
      ready = true; last = now;
      const layers = map.getStyle().layers;
      if (now.relief) {
        const r = now.relief;
        map.addSource("look-relief", { type: "raster-dem", tiles: [r.tiles], tileSize: r.tileSize, maxzoom: r.maxZoom, encoding: "terrarium", attribution: credit(r.credit) });
        map.addLayer({ id: "look-relief", type: "hillshade", source: "look-relief", paint: { "hillshade-exaggeration": 0.45, "hillshade-shadow-color": "#3f4a3c", "hillshade-highlight-color": "#ffffff" } }, layers.find((l) => l.type === "line")?.id);
      }
      // Buildings in 3D take half the time of a frame, and photos show their own. The style's flat ones go on in their place.
      for (const l of layers) {
        if (l.type !== "fill-extrusion") continue;
        const flat = layers.find((f) => f.type === "fill" && f["source-layer"] === l["source-layer"]);
        if (!flat && !now.imagery) continue;
        map.setLayoutProperty(l.id, "visibility", "none");
        if (flat && !now.imagery) map.setLayerZoomRange(flat.id, flat.minzoom ?? 0, 24);
      }
      if (now.imagery) {
        now.imagery.forEach((t, i) => {
          map.addSource("look-imagery-" + i, { type: "raster", tiles: [t.tiles], tileSize: t.tileSize, maxzoom: t.maxZoom, ...(t.bounds ? { bounds: t.bounds } : {}), attribution: credit(t.credit) });
          map.addLayer({ id: "look-imagery-" + i, type: "raster", source: "look-imagery-" + i }, names);
        });
      }
    },

    // How to write on this look in a colour.
    ink: (colour) => (now.dark ? { "text-color": "#f1f5f4", "text-halo-color": "#0b0f0e", "text-halo-width": 1.6 } : { "text-color": colour, "text-halo-color": "#fff", "text-halo-width": 1.6 }),

    // The pictures to choose from.
    picker() {
      const box = el("div", { class: "looks", role: "radiogroup", "aria-label": "Look of the map" });
      mark = () => { for (const b of box.children) { const on = b.dataset.look === chosen(); b.setAttribute("aria-checked", String(on)); b.tabIndex = on ? 0 : -1; } };
      for (const l of [{ id: "auto", name: "Automatic" }, ...list]) {
        const b = el("button", { type: "button", role: "radio" }, el("span", { class: "swatch look-" + l.id }, icon("check")), el("span", { text: l.name }));
        b.dataset.look = l.id;
        b.addEventListener("click", () => { localStorage.setItem("look", l.id); mark(); change(); });
        box.append(b);
      }
      box.addEventListener("keydown", (e) => arrows(box, e));
      mark();
      return el("div", {}, box, trouble);
    },
  };
}
