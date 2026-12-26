// Regions: a city, a town or a larger area, found by its name, that the server collects in
// full. The server sends word of their progress; nothing here runs on a timer.
import { button, el, icon, iconButton, option, redraw } from "/static/ui.js";

const nf = new Intl.NumberFormat();
const KINDS = { city: "City", town: "Town", village: "Village", suburb: "Part of a city", region: "Region", province: "Province" };
const STATUS = { queued: "Waiting to start", collecting: "Collecting places", details: "Collecting reviews", done: "Collected" };
const km = (a) => `${nf.format(Math.max(1, Math.round(a[0])))} × ${nf.format(Math.max(1, Math.round(a[1])))} km`;

// ctx: { get, post, send, panel, map(), middle(), credit }
export function createRegions(ctx) {
  let mine = null, trouble = "", list = null, chosen = null; // chosen: the area picked and not added yet

  async function load() {
    try { mine = (await ctx.get("/regions")).regions; trouble = ""; } catch (e) { trouble = "Couldn't load your regions: " + e.message; }
    drawList();
  }

  function changed(r) {
    if (!mine) return;
    mine = mine.some((x) => x.id === r.id) ? mine.map((x) => (x.id === r.id ? r : x)) : [r, ...mine];
    drawList();
  }

  function open(back) {
    const input = el("input", { type: "search", placeholder: "City, town or region", "aria-label": "City, town or region", autocomplete: "off", role: "combobox", "aria-expanded": "false" });
    const tips = el("ul", { class: "tips", role: "listbox", "aria-label": "Suggestions", hidden: "" }), status = el("p", { class: "sub", role: "status" }), pick = el("div");
    const reviews = el("input", { type: "checkbox", class: "switch", role: "switch" });
    list = el("ul", { class: "rows regions" });
    chosen = null;

    let typing = 0, asking = null;
    const close = () => { tips.hidden = true; input.setAttribute("aria-expanded", "false"); };
    async function suggest() {
      asking?.abort();
      const q = input.value.trim(), mineNow = (asking = new AbortController());
      if (q.length < 2) { close(); status.textContent = ""; return; }
      const m = ctx.middle();
      try {
        const { areas } = await ctx.get(`/areas?q=${encodeURIComponent(q)}&lat=${m.lat.toFixed(1)}&lon=${m.lng.toFixed(1)}`, mineNow.signal);
        status.textContent = areas.length ? "" : `No city, town or region is called “${q}”.`;
        tips.replaceChildren(...areas.map((a) => option(a.name, [KINDS[a.kind], a.in, km(a.km)].filter(Boolean).join(" · "), () => choose(a))),
          areas.length ? el("li", { class: "sub", role: "presentation", text: ctx.credit }) : "");
        tips.hidden = !areas.length;
        input.setAttribute("aria-expanded", String(!!areas.length));
      } catch (e) {
        if (e.name === "AbortError") return;
        close(); status.textContent = "The search didn't work: " + e.message;
      }
    }
    input.addEventListener("input", () => { clearTimeout(typing); typing = setTimeout(suggest, 300); });
    input.addEventListener("keydown", (e) => {
      if (e.key === "ArrowDown" && !tips.hidden) { e.preventDefault(); tips.firstElementChild.focus(); }
      if (e.key === "Enter") { e.preventDefault(); if (!tips.hidden) tips.firstElementChild.click(); }
    });

    function choose(a) {
      close(); status.textContent = ""; input.value = a.name; chosen = a;
      outline(a.bbox); ctx.fit(a.bbox);
      const add = button("Add region", "filled", "add", async () => {
        add.disabled = true;
        try {
          changed(await ctx.post("/regions", { name: a.name.slice(0, 60), bbox: a.bbox, details: reviews.checked }));
          chosen = null; input.value = ""; pick.replaceChildren(); outline(null);
          status.textContent = `${a.name} was added. Your server collects it in the background.`;
          input.focus();
        } catch (e) { add.disabled = false; status.textContent = "That didn't work: " + e.message; }
      });
      pick.replaceChildren(el("div", { class: "picked" }, el("h3", { text: a.name }), el("p", { class: "sub", text: [KINDS[a.kind], a.in, km(a.km)].filter(Boolean).join(" · ") }),
        ...(a.tooLarge ? [el("p", { text: "This is too large to collect as one region. Add its cities and towns one by one." })]
          : [el("label", { class: "switchrow" }, el("span", {}, el("span", { class: "name", text: "Include reviews" }), el("span", { class: "sub", text: "Opens every place for its reviews and photos. Much slower." })), reviews),
            el("div", { class: "actions" }, add, button("Cancel", "text", null, () => { chosen = null; outline(null); pick.replaceChildren(); input.focus(); }))])));
    }

    ctx.panel([el("h2", { text: "Regions" }), el("p", { class: "sub", text: "Your server collects every place in a region you add. They then turn up on the map and in the search." }),
      el("div", { class: "adder" }, el("div", { class: "searchbar" }, icon("search"), input), tips), status, pick, el("h3", { text: "Your regions" }), list], () => { outline(null); list = null; }, back);
    drawList();
    load();
  }

  function drawList() {
    if (list?.isConnected) redraw(list, fill); else if (list) fill();
  }
  function fill() {
    if (!mine) { list.replaceChildren(el("li", { class: "sub", text: trouble || "Loading…" })); return; }
    list.replaceChildren(...(trouble ? [el("li", { class: "sub", text: trouble })] : []), ...(mine.length ? mine.map(row) : [el("li", { class: "sub", text: "None yet. Look for a city, a town or a region above." })]));
  }
  function row(r) {
    const li = el("li", { class: "region" });
    const total = r.status === "details" ? r.detailsTotal : r.searchesTotal, done = r.status === "details" ? r.detailsDone : r.searchesDone;
    const normal = () => {
      const bar = el("progress", { max: String(total || 1), value: String(done), "aria-label": "Progress" });
      li.replaceChildren(el("div", { class: "text" }, el("button", { type: "button", class: "name", text: r.name }),
        el("div", { class: "sub", text: [STATUS[r.status] || r.status, `${nf.format(r.placeCount)} places known`].join(" · ") }),
        r.status === "collecting" || r.status === "details" ? el("div", {}, bar, el("div", { class: "sub", text: `${nf.format(done)} of ${nf.format(total)} ${r.status === "details" ? "places opened" : "searches so far"}` })) : null),
      iconButton("close", `Remove ${r.name}`, ask));
      li.querySelector(".name").addEventListener("click", () => { outline(r.bbox); ctx.fit(r.bbox); });
    };
    const ask = () => {
      li.replaceChildren(el("div", { class: "text" }, el("p", { text: `Stop collecting “${r.name}”? The places found so far stay.` }),
        el("div", { class: "actions" }, button("Remove", "filled", null, async () => {
          try { await ctx.send("DELETE", "/regions/" + r.id); mine = mine.filter((x) => x.id !== r.id); drawList(); } catch (e) { trouble = "That didn't work: " + e.message; drawList(); }
        }), button("Cancel", "text", null, () => { normal(); li.querySelector(".iconbtn").focus(); }))));
      li.querySelector("button").focus();
    };
    normal();
    return li;
  }

  // The box of a region on the map; a change of look takes it away, so it is drawn again by add().
  let box = null;
  function outline(b) {
    box = b;
    const map = ctx.map();
    if (map?.isStyleLoaded() || map?.getSource("region")) add(map);
  }
  function add(map) {
    const data = { type: "FeatureCollection", features: box ? [{ type: "Feature", properties: {}, geometry: { type: "Polygon", coordinates: [[[box[0], box[1]], [box[2], box[1]], [box[2], box[3]], [box[0], box[3]], [box[0], box[1]]]] } }] : [] };
    if (map.getSource("region")) { map.getSource("region").setData(data); return; }
    if (!box) return;
    map.addSource("region", { type: "geojson", data });
    map.addLayer({ id: "region-line", type: "line", source: "region", paint: { "line-color": "#0f766e", "line-width": 3, "line-dasharray": [2, 1] } });
  }

  return { open, changed, load, add };
}
