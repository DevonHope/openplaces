// Directions: from, to and stops between, routes on the map, steps, and the bike's climbs.
// Everything comes from the server's /directions. Nothing here runs on a timer.
import * as maplibregl from "/static/vendor/maplibre-gl.mjs";
import { createTrips } from "/static/trips.js";
import { arrows, button as uiButton, icon, iconButton, option, redraw } from "/static/ui.js";

const MODES = { car: ["Car", "driving", "directions_car"], bike: ["Bike", "bicycling", "directions_bike"], walk: ["Walk", "walking", "directions_walk"], transit: ["Transit", "transit", "directions_bus"] };
const AVOID = { tolls: "Tolls", highways: "Highways", ferries: "Ferries" };
const ARROWS = { start: "●", arrive: "⚑", "arrive-right": "⚑", "arrive-left": "⚑", "slight-right": "↗", right: "→", "sharp-right": "↘", "u-turn-right": "↷", "u-turn-left": "↶",
  "sharp-left": "↙", left: "←", "slight-left": "↖", "ramp-right": "↗", "ramp-left": "↖", "exit-right": "↗", "exit-left": "↖", "keep-right": "↗", "keep-left": "↖",
  roundabout: "↻", "roundabout-exit": "↗", ferry: "⛴", "merge-right": "↗", "merge-left": "↖" }; // anything else goes straight on
const BLUE = "#1d4ed8";
const none = () => ({ type: "FeatureCollection", features: [] });
const line = (coordinates, properties = {}) => ({ type: "Feature", properties, geometry: { type: "LineString", coordinates } });

// Reads an encoded polyline with 6 decimals into [lon, lat] pairs.
function decode(s) {
  const out = [], v = [0, 0];
  for (let i = 0; i < s.length;) {
    for (const k of [0, 1]) {
      let n = 0, shift = 0, c;
      do { c = s.charCodeAt(i++) - 63; n |= (c & 31) << shift; shift += 5; } while (c >= 32);
      v[k] += n & 1 ? ~(n >> 1) : n >> 1;
    }
    out.push([v[1] / 1e6, v[0] / 1e6]);
  }
  return out;
}

const metres = (a, b) => Math.hypot((a[0] - b[0]) * Math.cos((a[1] * Math.PI) / 180), a[1] - b[1]) * 111195;

export function createDirections(ctx, config) {
  const { el, get, post, root } = ctx;
  let map, stops = [null, null], active = -1, mode = config.modes[0], chosen = 0, results = {}, asking = null, typing = 0, looking = null, markers = [];
  let miles = localStorage.getItem("directions.units") ? localStorage.getItem("directions.units") === "mi" : /^en-(US|GB)$/i.test(navigator.language);
  const wishes = { avoid: new Set(), hills: "" };
  const trips = createTrips(ctx, { plan: () => plan(), more: (which) => more(which), choose: (i) => choose(i), far: (m) => far(m), long: (s) => long(s), steps: (t) => steps(t), go: (at) => map.flyTo({ center: at, zoom: Math.max(map.getZoom(), 16) }) });

  // ---------------------------------------------------------------- the form
  const list = el("ol", { class: "stops" }), tips = el("ul", { class: "tips", role: "listbox", "aria-label": "Suggestions", hidden: "" }), tabs = el("div", { class: "tabs", role: "radiogroup", "aria-label": "Travel by" });
  root.addEventListener("keydown", (e) => { const box = e.target.closest("[role=radiogroup]"); if (box) arrows(box, e); });
  const note = el("p", { class: "hint", role: "status" }), answer = el("div", { class: "answer" }), options = el("details", { class: "wishes" });
  const button = (text, cls, fn, more = {}) => { const b = el("button", { type: "button", class: cls, text, ...more }); b.addEventListener("click", fn); return b; };
  const add = uiButton("Add stop", "text", "add", () => { stops.splice(-1, 0, null); active = stops.length - 2; drawStops(true); });
  root.append(el("div", { class: "head" }, el("h2", { text: "Directions" }), iconButton("close", "End directions", () => api.close())), list, tips,
    el("div", { class: "line" }, add, uiButton("Swap start and end", "text", "swap_vert", () => { stops.reverse(); changed(); })), tabs, options, note, answer);

  function drawStops(focus) {
    add.hidden = stops.length >= config.maxStops;
    list.replaceChildren(...stops.map((s, i) => {
      const what = i === 0 ? "From" : i === stops.length - 1 ? "To" : "Stop " + i;
      const input = el("input", { type: "text", placeholder: what, "aria-label": what, autocomplete: "off", maxlength: "200" });
      input.value = s?.name || "";
      input.addEventListener("focus", () => { active = i; mark(); input.select(); suggest(input, i); });
      input.addEventListener("input", () => { active = i; clearTimeout(typing); typing = setTimeout(() => suggest(input, i), 250); });
      input.addEventListener("keydown", (e) => {
        if (e.key === "Escape") { tips.hidden = true; input.blur(); }
        if (e.key === "ArrowDown") { e.preventDefault(); tips.querySelector("[tabindex]")?.focus(); }
        if (e.key === "Enter") { e.preventDefault(); clearTimeout(typing); enter(input, i); }
      });
      const li = el("li", {}, el("i", { class: "badge", text: letter(i) }), input);
      if (stops.length > 2) li.append(iconButton("close", "Remove " + what, () => { stops.splice(i, 1); changed(); }));
      return li;
    }));
    mark();
    if (focus) list.children[active]?.querySelector("input").focus();
  }

  const letter = (i) => String.fromCharCode(65 + i);
  const mark = () => [...list.children].forEach((li, i) => li.classList.toggle("active", i === active));

  function set(i, stop) {
    stops[i] = stop;
    tips.hidden = true;
    active = stops.findIndex((s) => !s);
    changed();
  }

  function changed() {
    ctx.planned(stops.every(Boolean));
    drawStops();
    drawMarkers();
    plan();
  }

  // ---------------------------------------------------------------- finding places
  const pointOf = (text) => {
    const m = text.match(/^\s*(-?\d{1,2}(?:\.\d+)?)\s*[,; ]\s*(-?\d{1,3}(?:\.\d+)?)\s*$/);
    return m && Math.abs(m[1]) <= 90 && Math.abs(m[2]) <= 180 ? { lat: +m[1], lon: +m[2], name: `${+m[1]}, ${+m[2]}` } : null;
  };
  const near = () => { const c = map.getCenter(); return { lat: +c.lat.toFixed(4), lon: +c.lng.toFixed(4) }; };
  const search = (q, signal) => { const c = near(); return get(`/places/search?q=${encodeURIComponent(q)}&lat=${c.lat}&lon=${c.lon}&limit=6`, signal); };
  const asStop = (p) => ({ placeId: p.id, lat: p.lat, lon: p.lon, name: p.name });
  // A point on the map is called by its address once that is known.
  async function call(stop, name) {
    if (!ctx.addresses) return;
    let a = null;
    try { a = await ctx.addresses.reverse(stop.lat, stop.lon); } catch { return; }
    const i = stops.indexOf(stop);
    if (!a || i < 0) return;
    stop.name = name((a.match === "exact" ? "" : "Near ") + a.name);
    const input = list.children[i]?.querySelector("input");
    if (input && input !== document.activeElement) input.value = stop.name;
  }
  const spot = (lngLat) => { const p = lngLat.wrap(), s = { lat: +p.lat.toFixed(6), lon: +p.lng.toFixed(6), name: `${p.lat.toFixed(5)}, ${p.lng.toFixed(5)}` }; call(s, (a) => a); return s; };


  async function suggest(input, i) {
    looking?.abort();
    const mine = (looking = new AbortController()), q = input.value.trim(), here = q === (stops[i]?.name || "");
    const fixed = [option("◎ My location", null, () => locate(i))];
    if (!q || here) fixed.push(el("li", { class: "sub", text: "or type a place or address, or click the map" }));
    const own = ctx.saved(here ? "" : q).map((s) => option(`${s.icon} ${s.name}`, s.address === s.name ? null : s.address, () => set(i, { ...(s.placeId ? { placeId: s.placeId } : {}), lat: s.lat, lon: s.lon, name: s.name })));
    tips.replaceChildren(...own, ...fixed);
    tips.hidden = false;
    if (!q || here) return;
    const at = pointOf(q);
    if (at) { tips.replaceChildren(option(at.name, "Point on the map", () => set(i, at))); return; }
    let found = [], street = { results: [], likely: false };
    try { [found, street] = await Promise.all([search(q, mine.signal).then((r) => r.places), ctx.addresses?.geocode(q, 4, mine.signal).catch(() => street) ?? street]); } catch { return; }
    if (mine.signal.aborted) return;
    const streets = street.results.slice(0, street.likely ? 4 : 1).map((a) => option(a.name, a.detail, () => set(i, asStop(a))));
    tips.replaceChildren(...own, ...(street.likely ? streets : []), ...found.map((p) => option(p.name, [p.category, p.address].filter(Boolean).join(" · "), () => set(i, asStop(p)))), ...(street.likely ? [] : streets),
      option(`Search live for “${q}”`, null, () => live(q, i)), ...fixed);
  }

  async function live(q, i) {
    tips.replaceChildren(el("li", { class: "sub", text: "Searching live…" }));
    try {
      const { places } = await post("/places/search/live", { q, ...near() });
      if (active !== i) return;
      tips.replaceChildren(...(places.length ? places.slice(0, 8).map((p) => option(p.name, [p.category, p.address].filter(Boolean).join(" · "), () => set(i, asStop(p)))) : [el("li", { class: "sub", text: "Nothing found." })]));
    } catch (e) { tips.replaceChildren(el("li", { class: "sub", text: e.message })); }
  }

  // Enter takes the best match.
  async function enter(input, i) {
    const q = input.value.trim(), at = pointOf(q);
    if (at) return set(i, at);
    if (!q) return;
    looking?.abort();
    try {
      const street = await ctx.addresses?.geocode(q, 1).catch(() => null);
      if (street?.likely) return set(i, asStop(street.results[0]));
      const { places } = await search(q);
      if (places.length) set(i, asStop(places[0])); else live(q, i);
    } catch (e) { note.textContent = e.message; }
  }

  function locate(i) {
    tips.hidden = true;
    note.textContent = "Finding where you are…";
    navigator.geolocation.getCurrentPosition((p) => { note.textContent = ""; const s = { lat: +p.coords.latitude.toFixed(6), lon: +p.coords.longitude.toFixed(6), name: "My location" }; set(i, s); call(s, (a) => "My location, " + a); },
      () => { note.textContent = "Your browser didn't share your location."; }, { enableHighAccuracy: true, timeout: 15000, maximumAge: 60000 });
  }

  // ---------------------------------------------------------------- wishes
  function drawOptions() {
    const box = (label, on, fn) => { const b = el("input", { type: "checkbox" }); b.checked = on; b.addEventListener("change", () => fn(b.checked)); return el("label", {}, b, " " + label); };
    const select = (label, values, now, fn) => {
      const s = el("select", {}, ...values.map(([v, t]) => el("option", { value: v, text: t })));
      s.value = now;
      s.addEventListener("change", () => fn(s.value));
      return el("label", {}, label + " ", s);
    };
    const avoidable = mode === "car" ? Object.keys(AVOID) : mode === "transit" ? [] : ["ferries"];
    options.replaceChildren(el("summary", { text: "Options" }), el("div", { class: "keys" },
      ...avoidable.map((k) => box("Avoid " + AVOID[k].toLowerCase(), wishes.avoid.has(k), (on) => { wishes.avoid[on ? "add" : "delete"](k); plan(); })),
      mode === "bike" ? select("Hills", [["", "as they come"], ["avoid", "avoid"], ["welcome", "welcome"]], wishes.hills, (v) => { wishes.hills = v; plan(); }) : null,
      ...(mode === "transit" ? trips.options(box, select) : []),
      select("Distances in", [["km", "km"], ["mi", "miles"]], miles ? "mi" : "km", (v) => { miles = v === "mi"; localStorage.setItem("directions.units", v); plan(); })));
  }

  // ---------------------------------------------------------------- asking
  async function plan() {
    asking?.abort();
    results = {}; chosen = 0;
    drawOptions();
    draw();
    if (stops.some((s) => !s)) { note.textContent = ""; return; }
    const mine = (asking = new AbortController());
    note.textContent = "Finding routes…";
    // The mode in view first; the others for the times on their tabs.
    await Promise.all([mode, ...config.modes.filter((m) => m !== mode)].map(async (m) => {
      const body = { points: stops.map((s) => (s.placeId ? { placeId: s.placeId } : { lat: s.lat, lon: s.lon })), mode: m, units: miles ? "mi" : "km", language: navigator.language.slice(0, 20),
        avoid: [...wishes.avoid], ...(m === "bike" && wishes.hills ? { hills: wishes.hills } : {}), ...(m === "transit" ? trips.wishes() : {}) };
      let r;
      try { r = await post("/directions", body, mine.signal); } catch (e) { r = { error: e.message }; }
      if (mine.signal.aborted) return;
      unpack(r);
      results[m] = r;
      if (m === mode) chosen = r.best || 0;
      draw();
      if (m === mode && r.routes) fit();
    }));
  }

  const unpack = (r) => { for (const t of r.routes || []) t.path = t.legs.flatMap((l) => (l.path = decode(l.line))); };

  // Earlier or later trips, added to those in view.
  async function more(which) {
    const now = results.transit, mine = asking;
    note.textContent = "Finding more…";
    let r;
    try { r = await post("/directions", { points: stops.map((s) => (s.placeId ? { placeId: s.placeId } : { lat: s.lat, lon: s.lon })), mode: "transit", ...trips.wishes(), page: now[which] }, mine.signal); } catch (e) { if (e.name !== "AbortError") note.textContent = e.message; return; }
    if (results.transit !== now) return;
    unpack(r);
    const key = (t) => t.departs + t.arrives + t.legs.map((l) => l.ride?.trip || l.mode).join(), had = new Set(now.routes.map(key)), fresh = r.routes.filter((t) => !had.has(key(t)));
    now[which] = r[which];
    now.credits = [...new Set([...now.credits, ...r.credits])];
    if (which === "earlier") { now.routes.unshift(...fresh); chosen += fresh.length; now.best += fresh.length; } else now.routes.push(...fresh);
    draw();
    if (!fresh.length) note.textContent = "None found.";
  }

  const routes = () => results[mode]?.routes || [];
  const far = (m) => {
    if (miles) return m < 160 ? `${Math.round(m / 0.3048 / 10) * 10} ft` : `${(m / 1609.344).toFixed(m < 16000 ? 1 : 0)} mi`;
    return m < 995 ? `${Math.round(m / 10) * 10} m` : `${(m / 1000).toFixed(m < 99500 ? 1 : 0)} km`;
  };
  const tall = (m) => (miles ? Math.round(m / 0.3048) + " ft" : Math.round(m) + " m");
  const long = (s) => { const m = Math.max(1, Math.round(s / 60)); return m < 60 ? `${m} min` : m < 1440 ? `${Math.floor(m / 60)} h ${m % 60} min` : `${Math.floor(m / 1440)} d ${Math.round((m % 1440) / 60)} h`; };

  // The longest streets tell routes apart.
  function via(r) {
    const sum = new Map();
    for (const s of r.legs.flatMap((l) => l.steps)) if (s.streets[0]) sum.set(s.streets[0], (sum.get(s.streets[0]) || 0) + s.distance);
    return [...sum].sort((a, b) => b[1] - a[1]).slice(0, 2).map(([n]) => n).join(" and ");
  }

  // ---------------------------------------------------------------- the answer
  const draw = () => redraw(root, fill);
  function fill() {
    drawLines();
    tabs.replaceChildren(...config.modes.map((m) => {
      const r = results[m], b = button("", "tab", () => { mode = m; chosen = results[m]?.best || 0; drawOptions(); draw(); fit(); }, { role: "radio", "aria-checked": String(m === mode), tabindex: m === mode ? "0" : "-1", title: MODES[m][0] });
      b.append(icon(MODES[m][2]), el("span", { text: r?.routes?.length ? long(r.routes[r.best || 0].duration) : r ? "–" : stops.every(Boolean) ? "…" : MODES[m][0] }));
      return b;
    }));
    const r = results[mode];
    if (r) note.textContent = r.error || "";
    answer.replaceChildren(...(r?.routes ? show(r) : []));
    if (stops.every(Boolean)) answer.append(google());
  }

  function show(r) {
    if (mode === "transit") return trips.show(r, chosen);
    const t = r.routes[chosen], out = [];
    if (mode === "car" && t.traffic === "none") out.push(el("p", { class: "notice", text: "Times are without traffic. In busy hours it takes longer." }));
    if (r.routes.length > 1) {
      out.push(el("div", { class: "choices", role: "radiogroup", "aria-label": "Routes" }, ...r.routes.map((x, i) => {
        const b = button("", "choice", () => choose(i), { role: "radio", "aria-checked": String(i === chosen), tabindex: i === chosen ? "0" : "-1" });
        b.append(el("strong", { text: long(x.duration) }), ` · ${far(x.distance)}`, el("span", { class: "sub", text: via(x) && "via " + via(x) }));
        return b;
      })));
    } else out.push(el("p", {}, el("strong", { text: long(t.duration) }), ` · ${far(t.distance)}`, el("span", { class: "sub", text: via(t) && " · via " + via(t) })));
    const has = [t.has.tolls && "toll roads", t.has.ferries && "a ferry"].filter(Boolean);
    if (has.length) out.push(el("p", { class: "sub", text: "Uses " + has.join(" and ") + "." }));
    const named = (c) => c.road + (c.from && c.to ? ` (${c.from} to ${c.to})` : c.from ? ` at ${c.from}` : "");
    for (const c of t.avoidedClosures) out.push(el("p", { class: "notice good", text: `Avoids the closure on ${named(c)}.` }));
    for (const c of t.crossedClosures) out.push(el("p", { class: "notice bad", text: mode === "car" ? `Runs into the closure on ${named(c)}.` : `${named(c)} is closed to cars; you may not get through either.` }));
    if (t.elevation) out.push(profile(t));
    out.push(steps(t), el("p", { class: "sub", text: "Routes: " + r.credits.join(", ") + ". Follow the signs on the road, not only this page." }));
    return out;
  }

  function choose(i) { if (i !== chosen) { chosen = i; draw(); } }

  function steps(t) {
    const ol = el("ol", { class: "steps" });
    t.legs.forEach((l, n) => {
      for (const s of l.steps) {
        const b = button("", "step", () => map.flyTo({ center: [s.lon, s.lat], zoom: Math.max(map.getZoom(), 16.5) }));
        const there = l.steps[l.steps.indexOf(s) + 1];
        const show = () => point([s.lon, s.lat], l.path.slice(s.at, there ? there.at + 1 : undefined));
        for (const e of ["mouseenter", "focus"]) b.addEventListener(e, show);
        for (const e of ["mouseleave", "blur"]) b.addEventListener(e, () => point(null));
        b.append(el("i", { "aria-hidden": "true", text: ARROWS[s.kind] || "↑" }), el("span", { text: s.text }), el("span", { class: "sub", text: s.distance ? far(s.distance) : "" }));
        ol.append(el("li", {}, b));
      }
      if (n < t.legs.length - 1) ol.append(el("li", { class: "sub", text: `Stop ${letter(n + 1)}: ${stops[n + 1]?.name || ""}` }));
    });
    return ol;
  }

  // ---------------------------------------------------------------- climbs
  function profile(t) {
    const { heights, interval, climb, descent } = t.elevation, W = 340, H = 70;
    const low = Math.min(...heights), high = Math.max(low + 20, ...heights);
    const x = (i) => (i / (heights.length - 1)) * W, y = (h) => H - 4 - ((h - low) / (high - low)) * (H - 10);
    const ns = "http://www.w3.org/2000/svg", make = (tag, a) => { const n = document.createElementNS(ns, tag); for (const [k, v] of Object.entries(a)) n.setAttribute(k, v); return n; };
    const svg = make("svg", { viewBox: `0 0 ${W} ${H}`, class: "profile", preserveAspectRatio: "none", role: "img", "aria-label": `Climbs ${tall(climb)}, descends ${tall(descent)}` });
    const top = heights.map((h, i) => `${x(i).toFixed(1)},${y(h).toFixed(1)}`).join(" ");
    const cursor = make("line", { y1: 0, y2: H, class: "cursor", visibility: "hidden" });
    svg.append(make("polygon", { points: `0,${H} ${top} ${W},${H}` }), make("polyline", { points: top }), cursor);
    const rest = `↑ ${tall(climb)}  ↓ ${tall(descent)}  ·  ${tall(low)} to ${tall(Math.max(...heights))} above the sea`;
    const text = el("p", { class: "sub", text: rest });
    // How far along the route each of its points is.
    const along = [0];
    for (let i = 1; i < t.path.length; i++) along.push(along[i - 1] + metres(t.path[i - 1], t.path[i]));
    svg.addEventListener("pointermove", (e) => {
      const b = svg.getBoundingClientRect(), f = Math.max(0, Math.min(1, (e.clientX - b.left) / b.width)), i = Math.round(f * (heights.length - 1));
      cursor.setAttribute("x1", x(i)); cursor.setAttribute("x2", x(i)); cursor.setAttribute("visibility", "visible");
      const d = f * along.at(-1), k = Math.max(1, along.findIndex((a) => a >= d)), part = (d - along[k - 1]) / (along[k] - along[k - 1] || 1);
      const [p, q] = [t.path[k - 1], t.path[k]];
      point([p[0] + (q[0] - p[0]) * part, p[1] + (q[1] - p[1]) * part]);
      text.textContent = `${tall(heights[i])} above the sea, after ${far(Math.min(i * interval, t.distance))}`;
    });
    svg.addEventListener("pointerleave", () => { cursor.setAttribute("visibility", "hidden"); point(null); text.textContent = rest; });
    return el("div", { class: "climbs" }, svg, text);
  }

  // Google learns of the trip only when this link is followed.
  // https://developers.google.com/maps/documentation/urls/get-started#directions-action
  function google() {
    const at = (s) => `${s.lat},${s.lon}`;
    const q = new URLSearchParams({ api: "1", origin: at(stops[0]), destination: at(stops.at(-1)), travelmode: MODES[mode][1] });
    if (stops.length > 2) q.set("waypoints", stops.slice(1, -1).map(at).join("|"));
    const a = ctx.link("https://www.google.com/maps/dir/?" + q, "Open in Google Maps");
    a.className = "btn tonal";
    return el("p", { class: "google" }, a, el("span", { class: "sub", text: " Knows live traffic. Google sees this trip once you click." }));
  }

  // ---------------------------------------------------------------- on the map
  function drawMarkers() {
    for (const m of markers) m.remove();
    markers = root.hidden && !stops.every(Boolean) ? [] : stops.flatMap((s, i) => {
      if (!s) return [];
      const m = new maplibregl.Marker({ draggable: true, element: el("div", { class: "pin", text: letter(i), title: s.name }) }).setLngLat([s.lon, s.lat]).addTo(map);
      m.on("dragend", () => set(i, spot(m.getLngLat())));
      return [m];
    });
  }

  function drawLines() {
    if (!map?.getSource("directions")) return;
    const rs = routes(), t = rs[chosen], features = mode === "transit" ? trips.features(t, line) : rs.map((r, i) => line(r.path, { i, part: i !== chosen ? "other" : mode === "walk" ? "foot" : "main" }));
    if (t) { // from each stop to the road, and what is closed
      stops.forEach((s, i) => {
        // By transit there are more legs than stretches between stops.
        const last = i === stops.length - 1, l = (last ? t.legs.at(-1) : t.legs[i]).path, end = last ? l.at(-1) : l[0];
        if (s && metres([s.lon, s.lat], end) > 8) features.push(line([[s.lon, s.lat], end], { part: "access" }));
      });
      for (const c of [...t.avoidedClosures, ...t.crossedClosures]) if (c.line.length > 1) features.push(line(c.line, { part: "closed" }));
    }
    map.getSource("directions").setData({ type: "FeatureCollection", features });
    veil();
    point(null);
  }

  // Dims the rest of the map while a trip is planned. Elsewhere in the app the map is for other things again.
  function veil() { map?.getLayer("directions-veil") && map.setLayoutProperty("directions-veil", "visibility", !root.hidden && routes().length ? "visible" : "none"); }

  function point(at, part) {
    const f = at ? [{ type: "Feature", properties: {}, geometry: { type: "Point", coordinates: at } }] : [];
    if (part?.length > 1) f.push(line(part));
    map.getSource("directions-here")?.setData({ type: "FeatureCollection", features: f });
  }

  function fit() {
    const t = routes()[chosen];
    if (!t) return;
    const b = new maplibregl.LngLatBounds([t.bbox[0], t.bbox[1]], [t.bbox[2], t.bbox[3]]);
    for (const s of stops) b.extend([s.lon, s.lat]);
    map.fitBounds(b, { padding: 50, maxZoom: 17 });
  }

  const api = {
    // Adds the map layers, above all others; again whenever the base style is replaced. While the trip is planned
    // a veil lies between them and the rest of the map (docs/DESIGN.md, A route on the map).
    add(m, dark) {
      map = m;
      map.addSource("directions", { type: "geojson", data: none() });
      map.addSource("directions-here", { type: "geojson", data: none() });
      map.addLayer({ id: "directions-veil", type: "background", layout: { visibility: "none" }, paint: { "background-color": dark ? "#000" : "#fff", "background-opacity": dark ? 0.65 : 0.75 } });
      const edge = dark ? "#fff" : "#0f172a", wide = (f) => ["interpolate", ["linear"], ["zoom"], 8, 4 * f, 14, 6.5 * f, 18, 11 * f];
      const lines = (id, source, filter, color, width, more = {}, layout = {}) => map.addLayer({ id: "directions-" + id, type: "line", source, filter, layout: { "line-cap": "round", "line-join": "round", ...layout }, paint: { "line-color": color, "line-width": width, ...more } });
      const put = (id, part, ...rest) => lines(id, "directions", ["==", ["get", "part"], part], ...rest);
      put("other-edge", "other", "#475569", wide(1));
      put("other", "other", "#94a3b8", wide(0.7));
      put("access", "access", dark ? "#cbd5e1" : "#334155", 3, { "line-dasharray": [0.1, 2] });
      put("edge", "main", edge, wide(1.4));
      put("main", "main", BLUE, wide(1));
      put("foot-edge", "foot", edge, wide(1));
      put("foot", "foot", "#fff", wide(0.6), { "line-dasharray": [0.1, 1.7] });
      put("ride-edge", "ride", edge, wide(1.4));
      put("ride", "ride", ["get", "color"], wide(1));
      const call = (end, between) => ["step", ["zoom"], ["case", ["get", "end"], end, 0], 12.5, ["case", ["get", "end"], end, between]]; // from afar the stops between would hide the line
      map.addLayer({ id: "directions-calls", type: "circle", source: "directions", filter: ["==", ["geometry-type"], "Point"], minzoom: 10, paint: { "circle-radius": call(6, 3), "circle-color": "#fff", "circle-stroke-color": "#0f172a", "circle-stroke-width": call(3, 1.5) } });
      put("closed", "closed", "#dc2626", wide(1), { "line-dasharray": [1.2, 1] }, { "line-cap": "butt" });
      lines("part", "directions-here", ["==", ["geometry-type"], "LineString"], "#f59e0b", wide(1));
      map.addLayer({ id: "directions-here", type: "circle", source: "directions-here", filter: ["==", ["geometry-type"], "Point"], paint: { "circle-radius": 7, "circle-color": "#fff", "circle-stroke-color": "#b45309", "circle-stroke-width": 4 } });
      drawLines();
    },

    // Opens the panel, to a place if one is given, or from it.
    open(place, from) {
      if (place && from) stops = [asStop(place), stops.at(-1)];
      else if (place) {
        stops = [place.id && stops.at(0)?.placeId === place.id ? null : stops[0], asStop(place)];
        if (!stops[0]) navigator.permissions?.query({ name: "geolocation" }).then((p) => { if (p.state === "granted" && !stops[0] && !root.hidden) locate(0); }).catch(() => {});
      }
      root.hidden = false;
      active = stops.findIndex((s) => !s);
      ctx.opened();
      if (place || !results[mode]) changed(); else { drawMarkers(); veil(); }
      if (active >= 0) list.children[active].querySelector("input").focus({ preventScroll: true });
    },

    // Puts the panel away but keeps the trip on the map.
    hide() { root.hidden = true; active = -1; tips.hidden = true; drawMarkers(); veil(); },

    close() {
      asking?.abort(); looking?.abort();
      stops = [null, null]; results = {}; note.textContent = "";
      ctx.planned(false);
      api.hide();
      draw();
      ctx.closed();
    },

    // Whether the next click on the map is an answer to "from where, to where?"
    picking: () => !root.hidden && active >= 0,

    // Takes a click on the map if it means something here. place is what lies there, if anything.
    click(e, place) {
      if (api.picking()) {
        set(active, place ? asStop(place) : spot(e.lngLat));
        return true;
      }
      if (place || routes().length < 2) return false;
      const hit = map.queryRenderedFeatures([[e.point.x - 5, e.point.y - 5], [e.point.x + 5, e.point.y + 5]], { layers: ["directions-other"] })[0];
      if (!hit) return false;
      if (root.hidden) api.open();
      choose(hit.properties.i);
      return true;
    },

    // The server says that closures in an area changed: a car's route there may be another one now.
    closuresChanged([w, s, e, n]) {
      const b = results.car?.routes?.[0]?.bbox;
      if (b && w <= b[2] && e >= b[0] && s <= b[3] && n >= b[1]) plan();
    },
  };
  drawStops(); drawOptions();
  return api;
}
