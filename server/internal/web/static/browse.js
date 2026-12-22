// The places of the visible map as a list, with a filter and an order.
import { button, el, redraw, row, segments } from "/static/ui.js";

const FACE = { food: "restaurant", shop: "shopping_bag", health: "medical_services", nature: "park", culture: "museum", travel: "train", public: "account_balance", other: "location_on" };
const ORDER = { known: "Best known", rated: "Highest rated", near: "Nearest" };
const PAGE = 50;
const count = new Intl.NumberFormat();

// ctx: kindOf(place), openPlace(id), middle() → {lat, lon, mine}, filtered(), shell
export function createBrowse(ctx) {
  const root = document.getElementById("here");
  let places = [], more = false, shown = PAGE;
  let order = localStorage.getItem("order") in ORDER ? localStorage.getItem("order") : "known", good = localStorage.getItem("good") === "1";

  // "4.7 ★ (1,234) · Pizza restaurant · 200 m away"
  function facts(p, extra) {
    const text = [p.category, extra].filter(Boolean).join(" · ");
    if (!p.rating) return text;
    return el("div", { class: "rating" }, el("strong", { text: p.rating.toFixed(1) }), ` ★ (${count.format(p.reviewCount)})${text ? " · " + text : ""}`);
  }
  const metres = (a, p) => Math.hypot((p.lon - a.lon) * Math.cos((a.lat * Math.PI) / 180), p.lat - a.lat) * 111195;
  const far = (m) => (m < 995 ? `${Math.round(m / 10) * 10} m` : `${(m / 1000).toFixed(m < 9950 ? 1 : 0)} km`);

  const kinds = el("div", { class: "sub", role: "status" }), list = el("ol", { class: "rows" }), rest = button("Show more", "tonal", null, () => { shown += PAGE; draw(); });
  const choices = () => segments("View", [["map", "Map", "map"], ["split", "Split", "view_sidebar"], ["list", "List", "list"]].filter(([v]) => ctx.shell.views().includes(v)), ctx.shell.view(), (v) => ctx.shell.setView(v));
  let views = choices();
  ctx.shell.onView((v) => views.mark(v));
  ctx.shell.onLayout(() => { const next = choices(); views.replaceWith(next); views = next; });
  const pick = el("select", { "aria-label": "Order" }, ...Object.entries(ORDER).map(([value, text]) => el("option", { value, text })));
  pick.value = order;
  pick.addEventListener("change", () => { order = pick.value; localStorage.setItem("order", order); shown = PAGE; draw(); });
  const only = el("button", { type: "button", class: "chip", "aria-pressed": String(good), text: "4+ stars" });
  only.addEventListener("click", () => { good = !good; localStorage.setItem("good", good ? "1" : "0"); only.setAttribute("aria-pressed", String(good)); shown = PAGE; ctx.filtered(); draw(); });
  root.append(el("div", { class: "head" }, el("div", {}, el("h2", { text: "Places here" }), kinds), views), el("div", { class: "tools" }, el("label", { class: "field" }, "Order ", pick), only), list, rest);

  const fits = (p) => !good || p.rating >= 4;

  const draw = () => redraw(root, fill);
  function fill() {
    const all = places.filter(fits), at = ctx.middle();
    if (order === "rated") all.sort((a, b) => score(b) - score(a));
    if (order === "near") all.sort((a, b) => metres(at, a) - metres(at, b));
    kinds.textContent = !all.length ? "None in view" : more && !good ? `Best known ${count.format(all.length)}. Zoom in for more` : count.format(all.length) + (all.length === 1 ? " place in view" : " places in view");
    list.replaceChildren(...(all.length ? all.slice(0, shown).map((p) => item(p, order === "near" ? far(metres(at, p)) + (at.mine ? " away" : " from the middle of the map") : null))
      : [el("li", { class: "empty", text: good ? "Nothing with 4 stars or more here. Turn the filter off, or move the map." : "Move the map or zoom in, or search for something." })]));
    rest.hidden = all.length <= shown;
  }
  // Few ratings say little: pull them towards the usual 4.0.
  const score = (p) => (p.rating ? (p.rating * p.reviewCount + 4 * 30) / (p.reviewCount + 30) : 0);

  // One place as a row, also for search results.
  function item(p, extra) {
    const kind = ctx.kindOf(p);
    return row(FACE[kind], p.name, [facts(p, extra), p.address], () => ctx.openPlace(p.id), "kind-" + kind);
  }

  return {
    item, fits,
    // same: the same view with news in it
    set(ps, truncated, same) { places = ps; more = truncated; if (!same) shown = PAGE; draw(); },
    draw,
  };
}
