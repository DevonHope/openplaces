// The user's own lists of places: where they live and work, want to go, have been, and
// lists of their making. Only they can see them. The server sends word of a change made
// elsewhere; nothing here runs on a timer.
const ICONS = ["⭐", "❤️", "🍽️", "☕", "🍺", "🛍️", "🎁", "🏖️", "🌳", "🥾", "🎬", "🎵", "🏛️", "✈️", "🧳", "👪", "🐶", "🏥", "🔧", "📌"];
const WORDS = { home: ["home", "homes", "house"], work: ["work", "works", "workplace", "workplaces", "work places", "office"] };
const HINTS = {
  home: "Your home, your parents', a cottage: add the addresses you go home to.",
  work: "Your office, a second site, a client: add the addresses you work at.",
  want: "Places to go one day. Add them here, or with “Save” on any place.",
  been: "Places you have been to. Add them here, or with “Save” on any place.",
};

export const lists = (() => {
  let ctx, all = null, trouble = "", view = null; // view draws the open panel again
  const heard = []; // told after every change

  const plain = (s) => s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "").replace(/['’]/g, "").trim();
  const isPoint = (i) => i.placeName === null;
  const same = (i, t) => (t.placeId ? i.placeId === t.placeId : isPoint(i) && Math.abs(i.lat - t.lat) < 1e-5 && Math.abs(i.lon - t.lon) < 1e-5);
  const at = (t) => (all || []).flatMap((l) => l.items.filter((i) => same(i, t)).map((i) => [l, i]));

  async function load() {
    try { all = (await ctx.get("/lists")).lists; trouble = ""; } catch (e) { trouble = "Couldn't load your lists: " + e.message; }
    view?.();
    [...heard].forEach((fn) => fn());
  }

  // Everything once, with the icon of the first list it is on.
  function items() {
    const seen = new Map();
    for (const l of all || []) for (const i of l.items) {
      const key = i.placeId ?? `${i.lat},${i.lon}`;
      if (!seen.has(key)) seen.set(key, { ...i, kind: l.kind, icon: l.icon, list: l.name });
    }
    return [...seen.values()];
  }

  // What is saved under a text: by its own name, or by that of its list. exact says that
  // the text is the user's own word for it, which is nobody else's business.
  function find(q) {
    q = plain(q);
    if (q.length < 2) return { items: [], exact: false };
    const named = new Set((all || []).filter((l) => WORDS[l.kind]?.includes(q) || plain(l.name) === q).flatMap((l) => l.items.map((i) => i.id)));
    const mine = items().filter((i) => !named.has(i.id) && (" " + plain(i.name)).includes(" " + q));
    const ofList = (all || []).flatMap((l) => l.items.filter((i) => named.has(i.id)).map((i) => ({ ...i, kind: l.kind, icon: l.icon, list: l.name })));
    return { items: [...ofList, ...mine].slice(0, 6), exact: ofList.length > 0 || mine.some((i) => isPoint(i) && plain(i.name) === q) };
  }

  const button = (text, cls, fn, more = {}) => { const b = ctx.el("button", { type: "button", class: cls, text, ...more }); b.addEventListener("click", fn); return b; };
  const sub = (i) => [i.address && i.address !== i.name ? i.address : i.category, i.date, i.note].filter(Boolean).join(" · ");

  function row(i, open) {
    const li = ctx.el("li", { class: "saved", tabindex: "0" }, ctx.el("div", { class: "name", text: `${i.icon} ${i.name}` }), sub(i) ? ctx.el("div", { class: "sub", text: sub(i) }) : null);
    li.addEventListener("click", open);
    li.addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target === li) open(); });
    return li;
  }

  function open(i, back) {
    if (i.placeId) return ctx.openPlace(i.placeId, true, back);
    ctx.fly(i);
    const root = ctx.el("div");
    const s = saver({ lat: i.lat, lon: i.lon, address: i.address }, i.name);
    const actions = ctx.el("div", { class: "actions" });
    if (ctx.directions()) actions.append(button("Directions", "btn small primary", () => ctx.directions().open({ name: i.name, lat: i.lat, lon: i.lon })));
    actions.append(s.button);
    root.append(actions, s.section);
    ctx.panel([ctx.el("h2", { text: i.name }), i.address && i.address !== i.name ? ctx.el("div", { class: "sub", text: i.address }) : null, root].filter(Boolean), null, back);
  }

  // Runs a change and shows what went wrong beside it.
  async function attempt(status, act) {
    status.textContent = "";
    try { await act(); await load(); return true; } catch (e) { status.textContent = "That didn't work: " + e.message; return false; }
  }

  const iconChoice = (now) => {
    const s = ctx.el("select", { "aria-label": "Icon" }, ...[...new Set([now, ...ICONS])].map((i) => ctx.el("option", { value: i, text: i })));
    s.value = now;
    return s;
  };

  function listForm(text, name, icon, done) {
    const input = ctx.el("input", { type: "text", maxlength: "60", placeholder: "Name of the list", "aria-label": "Name of the list", required: "" }), pick = iconChoice(icon);
    input.value = name;
    const f = ctx.el("form", { class: "row" }, pick, input, ctx.el("button", { type: "submit", class: "btn small", text }));
    f.addEventListener("submit", (e) => { e.preventDefault(); if (input.value.trim()) done({ name: input.value.trim(), icon: pick.value }, () => { input.value = ""; }); });
    return f;
  }

  function itemForm(l, i, status, close) {
    const { el } = ctx;
    const name = el("input", { type: "text", maxlength: "120", placeholder: i.placeName || "Name", "aria-label": "Name" }), date = el("input", { type: "date", "aria-label": "Date" });
    const note = el("textarea", { rows: "2", maxlength: "1000", placeholder: "Note", "aria-label": "Note" });
    const where = el("select", { "aria-label": "List" }, ...all.map((x) => el("option", { value: x.id, text: `${x.icon} ${x.name}` })));
    name.value = i.name === i.placeName ? "" : i.name; date.value = i.date || ""; note.value = i.note; where.value = l.id;
    const f = el("form", { class: "edit" }, name, note, el("div", { class: "row" }, el("label", {}, "Date ", date), where),
      el("div", { class: "row" }, el("button", { type: "submit", class: "btn small primary", text: "Save" }), button("Cancel", "textbtn", close),
        button("Remove from list", "textbtn danger", () => attempt(status, async () => { await ctx.send("DELETE", "/list-items/" + i.id); close(); }))));
    f.addEventListener("submit", (e) => {
      e.preventDefault();
      attempt(status, async () => { await ctx.send("PATCH", "/list-items/" + i.id, { name: name.value, note: note.value, date: date.value, listId: +where.value }); close(); });
    });
    return f;
  }

  // The "Save" button of a place or an address, and the section it opens. title is the name shown above it.
  function saver(t, title) {
    const { el } = ctx, status = el("p", { class: "sub", role: "status" }), on = el("div"), choose = el("div", { hidden: "" });
    const section = el("section", { class: "lists" }, on, choose, status);
    const press = button("", "btn small", () => { choose.hidden = !choose.hidden; draw(); });
    const add = (l) => ctx.send("POST", `/lists/${l.id}/items`, t.placeId ? { placeId: t.placeId } : { lat: t.lat, lon: t.lon, address: t.address, name: t.name });
    let editing = 0;

    function draw() {
      const mine = at(t);
      press.textContent = mine.length ? "★ Saved" : "☆ Save";
      press.setAttribute("aria-expanded", String(!choose.hidden));
      section.hidden = !mine.length && choose.hidden && !status.textContent;
      on.replaceChildren(...mine.map(([l, i]) => {
        const stop = () => { editing = 0; draw(); };
        if (editing === i.id) return itemForm(l, i, status, stop);
        const own = i.name !== i.placeName && !(isPoint(i) && i.name === t.address) && i.name !== title ? i.name : "";
        return el("div", { class: "on" }, el("strong", { text: `${l.icon} ${l.name}` }), " ", button("Edit", "textbtn", () => { editing = i.id; draw(); }),
          own || i.date || i.note ? el("div", { class: "sub", text: [own, i.date, i.note].filter(Boolean).join(" · ") }) : null);
      }));
      if (choose.hidden) return;
      choose.replaceChildren(...(all || []).map((l) => {
        const box = el("input", { type: "checkbox" }), has = mine.find(([x]) => x.id === l.id);
        box.checked = !!has;
        box.addEventListener("change", async () => {
          box.disabled = true;
          if (!(await attempt(status, () => (has ? ctx.send("DELETE", "/list-items/" + has[1].id) : add(l))))) draw();
        });
        return el("label", {}, box, ` ${l.icon} ${l.name}`);
      }), listForm("New list", "", ICONS[0], async (l, clear) => { if (await attempt(status, async () => add(await ctx.send("POST", "/lists", l)))) { clear(); draw(); } }));
      if (!all) choose.replaceChildren(el("p", { class: "sub", text: trouble || "Loading…" }));
    }
    const changed = () => {
      if (!section.isConnected) { heard.splice(heard.indexOf(changed), 1); return; }
      if (!section.querySelector("form.edit") && !choose.querySelector("input[type=text]")?.value) draw();
    };
    queueMicrotask(() => heard.push(changed));
    draw();
    return { button: press, section };
  }

  // ---------------------------------------------------------------- the lists themselves
  function show(id) {
    const { el } = ctx, root = el("div", { class: "lists" });
    const status = el("p", { class: "sub", role: "status" });
    let current = id, editing = 0, adding = null;
    const go = (to) => { current = to; editing = 0; adding = null; status.textContent = ""; draw(true); };
    const attemptHere = (act) => attempt(status, act);

    function overview() {
      return [el("h2", { text: "My lists" }), el("p", { class: "sub", text: "Only you can see these." }),
        el("ul", { class: "results" }, ...all.map((l) => {
          const li = el("li", { tabindex: "0" }, el("div", { class: "name", text: `${l.icon} ${l.name}` }), el("div", { class: "sub", text: l.items.length === 1 ? "1 place" : l.items.length + " places" }));
          li.addEventListener("click", () => go(l.id));
          li.addEventListener("keydown", (e) => { if (e.key === "Enter") go(l.id); });
          return li;
        })), listForm("New list", "", ICONS[0], (l) => attemptHere(async () => { current = (await ctx.send("POST", "/lists", l)).id; })), status];
    }

    function one(l) {
      adding ??= adder(l, status);
      const head = el("h2", { text: `${l.icon} ${l.name}` });
      const tools = el("div", { class: "row" });
      tools.append(button("Rename", "textbtn", () => tools.replaceWith(listForm("Save", l.name, l.icon, (x) => attemptHere(() => ctx.send("PATCH", "/lists/" + l.id, x))))));
      if (l.kind === "custom") tools.append(button("Delete list", "textbtn danger", () => {
        if (confirm(l.items.length ? `Delete “${l.name}” and the ${l.items.length} saved on it?` : `Delete “${l.name}”?`)) attemptHere(async () => { await ctx.send("DELETE", "/lists/" + l.id); current = undefined; });
      }));
      return [button("← My lists", "back", () => go()), head, tools, !l.items.length && HINTS[l.kind] ? el("p", { class: "sub", text: HINTS[l.kind] }) : null, adding, status,
        el("ul", { class: "results" }, ...l.items.map((i) => {
          if (editing === i.id) return el("li", { class: "editing" }, itemForm(l, i, status, () => { editing = 0; draw(true); }));
          const li = row({ ...i, icon: l.icon }, () => open(i, { text: `← ${l.name}`, go: () => show(l.id) }));
          li.append(button("Edit", "textbtn", (e) => { e.stopPropagation(); editing = i.id; draw(true); }));
          return li;
        }))].filter(Boolean);
    }

    function draw(forced) {
      if (!forced && root.querySelector("form.edit")) return; // don't throw away what is being written
      const l = all?.find((x) => x.id === current);
      root.replaceChildren(...(!all ? [el("h2", { text: "My lists" }), el("p", { class: "sub", text: trouble || "Loading…" })] : l ? one(l) : overview()));
    }
    draw();
    ctx.panel([root], () => { view = null; });
    view = draw;
    if (!all) load();
  }

  // A field on a list that finds addresses and places to put on it.
  function adder(l, status) {
    const { el } = ctx, input = el("input", { type: "text", maxlength: "200", autocomplete: "off", placeholder: l.kind === "home" || l.kind === "work" ? "Add an address" : "Add a place or address", "aria-label": "Add to this list" });
    const tips = el("ul", { class: "tips", hidden: "" }), box = el("div", { class: "adder" }, input, tips);
    let typing = 0, asking = null;
    const put = (body) => { asking?.abort(); tips.hidden = true; input.value = ""; attempt(status, () => ctx.send("POST", `/lists/${l.id}/items`, body)); };
    const tip = (name, detail, body) => {
      const li = el("li", { tabindex: "0" }, el("div", { class: "name", text: name }), detail ? el("div", { class: "sub", text: detail }) : null);
      li.addEventListener("click", () => put(body));
      li.addEventListener("keydown", (e) => { if (e.key === "Enter") put(body); });
      return li;
    };
    async function look() {
      asking?.abort();
      const q = input.value.trim(), mine = (asking = new AbortController());
      if (q.length < 3) { tips.hidden = true; return; }
      const [streets, places] = await Promise.all([ctx.addresses()?.geocode(q, 5, mine.signal).catch(() => null), ctx.search(q, mine.signal).catch(() => [])]);
      if (mine.signal.aborted) return;
      const spots = (streets?.results || []).filter((a) => ["exact", "near", "crossing"].includes(a.match))
        .map((a) => tip(a.name, a.detail + (a.match === "near" ? " · near this number" : ""), { lat: a.lat, lon: a.lon, address: a.label }));
      const found = places.slice(0, 5).map((p) => tip(p.name, [p.category, p.address].filter(Boolean).join(" · "), { placeId: p.id }));
      const rows = streets?.likely ? [...spots, ...found.slice(0, 2)] : [...found, ...spots.slice(0, 2)];
      tips.replaceChildren(...(rows.length ? rows : [el("li", { class: "sub", text: "Nothing found. Try the search above, or click the spot on the map and press “Save”." })]));
      tips.hidden = false;
    }
    input.addEventListener("input", () => { clearTimeout(typing); typing = setTimeout(look, 250); });
    input.addEventListener("keydown", (e) => { if (e.key === "Escape") tips.hidden = true; if (e.key === "ArrowDown") { e.preventDefault(); tips.querySelector("[tabindex]")?.focus(); } });
    return box;
  }

  return {
    // ctx: el, get, send, panel, openPlace, fly, search, addresses(), directions()
    start(c) { ctx = c; },
    load, items, find, open, row, saver, show,
    onChange(fn) { heard.push(fn); },
    // Homes and work places, to go to or from.
    shortcuts: () => (all || []).filter((l) => l.kind === "home" || l.kind === "work").flatMap((l) => l.items.map((i) => ({ ...i, icon: l.icon, list: l.name }))),
  };
})();
