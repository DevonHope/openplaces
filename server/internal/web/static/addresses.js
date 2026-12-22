// Street addresses: in the search results, as a pin with a small panel, and for any spot on
// the map. They come from the server's own address lists; nothing looked up is kept.
import * as maplibregl from "/static/vendor/maplibre-gl.mjs";

const KIND = { exact: "Address", near: "Address", street: "Street", crossing: "Crossing", postcode: "Postcode", area: "Area" };
const ZOOM = { exact: 17, near: 17, crossing: 17 };

export function createAddresses(ctx, config) {
  const { el, link, get } = ctx;
  let map, found = [], likely = false, pin = null, asking = null;

  const near = () => { const c = map.getCenter().wrap(); return `lat=${c.lat.toFixed(4)}&lon=${c.lng.toFixed(4)}`; };
  const geocode = (q, limit, signal) => get(`/geocode?q=${encodeURIComponent(q)}&${near()}&limit=${limit}`, signal);
  const reverse = async (lat, lon, signal) => (await get(`/reverse?lat=${lat}&lon=${lon}`, signal)).result;

  // What is not certain is said, not hidden.
  function doubt(a) {
    if (a.accuracy === "between") return `${a.number} isn't in the address lists. The pin is between ${a.closest.join(" and ")}.`;
    if (a.match === "near" && a.closest) return `${a.number} isn't in the address lists. The pin is at ${a.closest[0]}.`;
    if (a.accuracy === "block") return "The pin shows the block, not the building.";
    return "";
  }

  // Asks for a text and remembers the answer for items(). Resolves to whether an address
  // is probably what was meant.
  async function search(q, signal) {
    let r;
    try { r = await geocode(q, 5, signal); } catch (e) { if (e.name === "AbortError") throw e; r = { results: [], likely: false }; }
    likely = r.likely;
    found = r.results;
    return likely;
  }

  // What to list next to so many places. Somebody looking for pizza doesn't want Piazza Street.
  function items(places = 0) {
    const some = likely ? found : found.filter((a) => a.match === "area" || places < 5).slice(0, 2);
    if (!some.length) return [];
    const out = some.map((a) => {
      const li = el("li", { class: "address", tabindex: "0" }, el("div", { class: "name", text: a.name }),
        el("div", { class: "sub", text: [KIND[a.match], a.detail].filter(Boolean).join(" · ") }), doubt(a) ? el("div", { class: "sub", text: doubt(a) }) : null);
      li.addEventListener("click", () => open(a));
      li.addEventListener("keydown", (e) => { if (e.key === "Enter") open(a); });
      return li;
    });
    out.push(el("li", { class: "credit sub" }, "Addresses: ", ...credits(true)));
    return out;
  }

  const credits = (brief) => config.credits.flatMap((c, i) => [i ? (brief ? ", " : " · ") : "", (c.url && link(c.url, brief ? c.name : c.credit)) || (brief ? c.name : c.credit)]);

  // Moves the map to a result.
  function go(a) {
    if (a.bbox && !ZOOM[a.match]) map.fitBounds([[a.bbox[0], a.bbox[1]], [a.bbox[2], a.bbox[3]]], { padding: 60, maxZoom: 16 });
    else map.flyTo({ center: [a.lon, a.lat], zoom: Math.max(map.getZoom(), ZOOM[a.match] || 13) });
  }

  function drop(lat, lon) {
    pin?.remove();
    pin = new maplibregl.Marker({ color: "#dc2626" }).setLngLat([lon, lat]).addTo(map);
  }
  const lift = () => { asking?.abort(); pin?.remove(); pin = null; };

  function open(a) {
    go(a);
    show({ title: a.name, detail: a.detail, note: doubt(a), lat: a.lat, lon: a.lon, label: a.label, spot: ["exact", "near", "crossing"].includes(a.match) });
  }

  // The address of a spot: one that was clicked or shared, or where the user is (me).
  async function at(lat, lon, me) {
    asking?.abort();
    const mine = (asking = new AbortController());
    drop(lat, lon);
    let a = null;
    try { a = await reverse(lat, lon, mine.signal); } catch (e) { if (e.name === "AbortError") return; }
    if (mine.signal.aborted) return;
    const point = `${lat.toFixed(5)}, ${lon.toFixed(5)}`;
    if (!a) return show({ title: point, detail: "No address near this spot.", note: me && "You are here.", lat, lon, label: point, spot: true, me });
    const beside = a.match === "exact" ? "" : `The nearest known address, ${a.distance < 1000 ? a.distance + " m" : (a.distance / 1000).toFixed(1) + " km"} away.`;
    show({ title: (beside ? "Near " : "") + a.name, detail: a.detail, note: [me && "You are here.", beside].filter(Boolean).join(" "), lat, lon, label: a.label, spot: true, me });
  }

  function show(s) {
    const button = (text, cls, fn) => { const b = el("button", { type: "button", class: "btn small " + cls, text }); b.addEventListener("click", fn); return b; };
    const copy = (text) => async (e) => {
      const b = e.currentTarget, was = b.textContent;
      try { await navigator.clipboard.writeText(text); b.textContent = "Copied"; } catch { b.textContent = "Couldn't copy"; }
      setTimeout(() => (b.textContent = was), 1500);
    };
    const place = `${s.lat.toFixed(6)},${s.lon.toFixed(6)}`;
    const actions = el("div", { class: "actions" });
    if (ctx.directions()) actions.append(button(s.me ? "Directions from here" : "Directions", "primary", () => ctx.directions().open({ name: s.title, lat: s.lat, lon: s.lon }, s.me)));
    const save = ctx.saver({ lat: s.lat, lon: s.lon, address: s.label });
    actions.append(save.button);
    actions.append(button("Copy address", "", copy(s.label)), button("Copy link", "", copy(`${location.origin}/map?at=${place}#17/${s.lat.toFixed(5)}/${s.lon.toFixed(5)}`)));
    const here = el("section", { hidden: "" });
    ctx.panel([el("h2", { text: s.title }), el("div", { class: "sub", text: s.detail }), s.note ? el("p", { class: "sub", text: s.note }) : null, actions, save.section, here,
      el("section", { class: "sub" }, el("div", { text: place.replace(",", ", ") }), el("div", { class: "credit" }, ...credits(false)))].filter(Boolean), lift);
    drop(s.lat, s.lon); // panel() has just taken the previous one away
    if (s.spot) placesHere(s, here);
  }

  async function placesHere(s, section) {
    const y = 40 / 111195, x = y / Math.cos((s.lat * Math.PI) / 180), mine = (asking = new AbortController());
    let places;
    try { ({ places } = await get(`/places/in-bbox?bbox=${[s.lon - x, s.lat - y, s.lon + x, s.lat + y].map((v) => v.toFixed(6)).join(",")}&limit=8`, mine.signal)); } catch { return; }
    if (!places.length) return;
    section.append(el("h3", { text: "Places here" }), el("ul", { class: "results" }, ...places.map((p) => {
      const li = el("li", { tabindex: "0" }, el("div", { class: "name", text: p.name }), el("div", { class: "sub", text: p.category || "" }));
      li.addEventListener("click", () => ctx.openPlace(p.id));
      li.addEventListener("keydown", (e) => { if (e.key === "Enter") ctx.openPlace(p.id); });
      return li;
    })));
    section.hidden = false;
  }

  return {
    search, items, geocode, reverse, at, go,
    get likely() { return likely; },
    get first() { return found[0]; },
    clear() { found = []; likely = false; },
    // Called once the map is there; opens the spot of a shared link.
    start(m) {
      map = m;
      const q = new URLSearchParams(location.search).get("at")?.match(/^(-?\d{1,2}(?:\.\d+)?),(-?\d{1,3}(?:\.\d+)?)$/);
      if (!q || Math.abs(q[1]) > 90 || Math.abs(q[2]) > 180) return;
      map.jumpTo({ center: [+q[2], +q[1]], zoom: 17 });
      at(+q[1], +q[2]);
    },
  };
}
