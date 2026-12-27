// The frame around the map: where the user is, the sheet on small screens, the views, and
// what "back" means. docs/DESIGN.md has the rules.
const PAGES = ["here", "results", "detail", "directions", "settings"];

// at: { explore, directions, saved, settings } go there; again() is called for the entry the user is at already.
export function createShell({ at, again, moved }) {
  const $ = (id) => document.getElementById(id);
  const shell = $("shell"), sheet = $("sheet"), grip = $("grip"), panel = $("panel"), nav = [...document.querySelectorAll(".nav [data-to]")];
  const small = matchMedia("(max-width: 839px)");
  let page = "here", place = "explore", back = null, start = "peek"; // start: how far the places around were drawn up

  // ---------------------------------------------------------------- pages
  // size is how much of a small screen it takes: peek, half, full, or page, which can't be drawn down.
  function show(name, to = "explore", size = "half") {
    if (name !== page) turn++;
    page = name; place = to;
    for (const p of PAGES) $(p).hidden = p !== name;
    shell.dataset.page = name; shell.dataset.at = to;
    for (const b of nav) {
      const on = b.dataset.to === to;
      if (on) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
      b.querySelector("use").setAttribute("href", "/static/icons.svg#" + b.dataset.icon + (on ? "-fill" : ""));
    }
    snap(name !== "here" ? size : view() === "list" ? "full" : start);
    panel.scrollTop = 0;
    remember();
    // The control that was used is gone with its page; go on from the new one's heading.
    if (inPanel) requestAnimationFrame(() => {
      const h = $(name).querySelector("h2") || $(name).querySelector("button");
      if (document.activeElement !== document.body || !h) return;
      if (h.tagName === "H2") h.tabIndex = -1;
      h.focus({ preventScroll: true });
    });
  }
  let inPanel = false;
  addEventListener("focusin", (e) => { inPanel = panel.contains(e.target); });

  // For what is opened once an answer has arrived: tells whether the user is still waiting
  // for it, or has opened something else since.
  let turn = 0;
  const begin = () => { const mine = ++turn; return () => mine === turn; };

  for (const b of nav) b.addEventListener("click", () => (b.dataset.to === place ? again(place) : at[b.dataset.to]()));

  // ---------------------------------------------------------------- back
  // Anything but the start of Explore is one step into the browser's history; its Back
  // button does what the arrow on the page does.
  let deep = false, leaving = !!history.state?.deep; // left over from before a reload
  if (leaving) history.back();
  function remember() {
    if (page !== "here" && !deep) { deep = true; history.pushState({ deep: true }, ""); }
    else if (page === "here" && deep) { deep = false; leaving = true; history.back(); }
  }
  addEventListener("popstate", () => {
    if (leaving) { leaving = false; moved(); return; }
    if (!deep) return;
    deep = false;
    (back || at.explore)();
    if (page !== "here" && !deep) remember();
    moved();
  });

  // ---------------------------------------------------------------- views
  const views = () => (small.matches ? ["map", "list"] : ["map", "split", "list"]);
  const view = () => { const v = localStorage.getItem("view"); return views().includes(v) ? v : small.matches ? "map" : "split"; };
  let viewMark = () => {}, layoutChanged = () => {};
  function setView(v) {
    localStorage.setItem("view", v);
    shell.dataset.view = v;
    viewMark(v);
    if (page === "here") snap(v === "list" ? "full" : "peek");
    moved();
  }
  small.addEventListener("change", () => {
    shell.dataset.view = view();
    layoutChanged();
    snap(page !== "here" ? "half" : view() === "list" ? "full" : "peek");
  });
  shell.dataset.view = view();

  // ---------------------------------------------------------------- the sheet
  const PEEK = 68; // as in site.css
  const tall = (s) => ({ peek: PEEK, half: $("map").clientHeight / 2 })[s] ?? $("map").clientHeight - $("finder").offsetHeight;
  function snap(s) {
    sheet.dataset.snap = s;
    shell.dataset.snap = s; // the buttons on the map stand above the sheet
    sheet.style.removeProperty("height");
    grip.setAttribute("aria-expanded", String(s !== "peek"));
    grip.setAttribute("aria-label", s === "full" ? "Show the map" : "Show more");
    moved();
  }
  let drag = null;
  grip.addEventListener("pointerdown", (e) => { drag = { y: e.clientY, h: sheet.offsetHeight, moved: false }; grip.setPointerCapture(e.pointerId); sheet.style.transition = "none"; });
  grip.addEventListener("pointermove", (e) => {
    if (!drag) return;
    const by = drag.y - e.clientY;
    if (Math.abs(by) > 6) drag.moved = true;
    if (drag.moved) sheet.style.height = Math.max(PEEK, Math.min(tall("full"), drag.h + by)) + "px";
  });
  const settle = (s) => { if (page === "here") start = s === "half" ? s : "peek"; if (page === "here" && (s === "full") !== (view() === "list")) setView(s === "full" ? "list" : "map"); snap(s); };
  grip.addEventListener("pointerup", (e) => {
    if (!drag) return;
    const d = drag, h = sheet.offsetHeight; drag = null; sheet.style.removeProperty("transition");
    if (!d.moved) return;
    grip.dataset.dragged = "1"; // the click that follows is part of the drag
    const flung = d.y - e.clientY, order = ["peek", "half", "full"];
    settle(order.reduce((a, b) => (Math.abs(tall(b) - h - Math.sign(flung) * 40) < Math.abs(tall(a) - h - Math.sign(flung) * 40) ? b : a)));
  });
  grip.addEventListener("pointercancel", () => { drag = null; sheet.style.removeProperty("height"); sheet.style.removeProperty("transition"); });
  grip.addEventListener("click", () => {
    if (grip.dataset.dragged) { delete grip.dataset.dragged; return; }
    settle({ peek: "half", half: "full", full: page === "here" ? "peek" : "half" }[sheet.dataset.snap]);
  });

  // The sheet's first line opens it as well.
  $("here").addEventListener("click", (e) => { if (small.matches && sheet.dataset.snap === "peek" && !e.target.closest("button, select, a")) settle("half"); });

  return {
    show, begin, setView, view, views, small: () => small.matches,
    get page() { return page; },
    get place() { return place; },
    set back(f) { back = f; },
    onView(f) { viewMark = f; },
    onLayout(f) { layoutChanged = f; }, // the window became wide or narrow
    // How much of the map lies under something, in pixels.
    covered: () => ({ top: small.matches ? $("finder").offsetHeight : 0, bottom: small.matches ? Math.min(tall(sheet.dataset.snap), tall("half")) : 0, left: !small.matches && view() === "map" ? 416 : 0 }),
  };
}
