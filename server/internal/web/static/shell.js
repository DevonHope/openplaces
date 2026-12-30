// The frame around the map: where the user is, the sheet on small screens, the views, and
// what "back" means. docs/DESIGN.md has the rules.
const PAGES = ["here", "results", "detail", "directions", "settings"];

// at: { explore, directions, saved, settings } go there; again() is called for the entry the user is at already.
export function createShell({ at, again, moved }) {
  const $ = (id) => document.getElementById(id);
  const shell = $("shell"), sheet = $("sheet"), grip = $("grip"), panel = $("panel"), nav = [...document.querySelectorAll(".nav [data-to]")];
  const small = matchMedia("(max-width: 839px)");
  let page = "here", place = "explore", back = null, over = false, start = "peek"; // start: how far the places around were drawn up

  // ---------------------------------------------------------------- pages
  // size is how much of a small screen it takes: peek, half, full, or page, which can't be drawn down;
  // or same, for more of what is shown already. What opens at half height lies over the map until
  // its ✕ is pressed: drawing it down leaves its first line at the bottom.
  function show(name, to = "explore", size = "half") {
    const same = size === "same" && name === page;
    if (size === "same") size = same ? sheet.dataset.snap : "half";
    if (name !== page) turn++;
    if (!same) { over = size === "half" && (name === "detail" || name === "results"); $("away").hidden = !over; sheet.classList.toggle("over", over); }
    page = name; place = to;
    for (const p of PAGES) $(p).hidden = p !== name;
    shell.dataset.page = name; shell.dataset.at = to;
    for (const b of nav) {
      const on = b.dataset.to === to;
      if (on) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
      b.querySelector("use").setAttribute("href", "/static/icons.svg#" + b.dataset.icon + (on ? "-fill" : ""));
    }
    snap(name !== "here" ? size : view() === "list" ? "full" : start);
    if (!same) panel.scrollTop = 0;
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
    if (s === "peek") panel.scrollTop = 0;
    sheet.dataset.snap = s;
    shell.dataset.snap = s; // the buttons on the map stand above the sheet
    sheet.style.removeProperty("height");
    grip.setAttribute("aria-expanded", String(s !== "peek"));
    grip.setAttribute("aria-label", s === "full" ? "Show the map" : "Show more");
    moved();
  }
  const settle = (s) => { if (page === "here") start = s === "half" ? s : "peek"; if (page === "here" && (s === "full") !== (view() === "list")) setView(s === "full" ? "list" : "map"); snap(s); };

  // Dragged by the grip or the first line, with a finger also by what is in it, once that is at its top.
  let drag = null, dragged = false;
  const grab = (e) => { drag = { y: e.clientY, last: e.clientY, at: e.timeStamp, speed: 0, h: sheet.offsetHeight, moved: false }; };
  function pull(e, time) {
    const by = drag.y - e.clientY, passed = time - drag.at;
    if (Math.abs(by) > 6 && !drag.moved) { drag.moved = true; sheet.style.transition = "none"; }
    if (passed > 0) { drag.speed = (drag.last - e.clientY) / passed; drag.last = e.clientY; drag.at = time; }
    if (drag.moved) sheet.style.height = Math.max(PEEK, Math.min(tall("full"), drag.h + by)) + "px";
  }
  function drop(time) {
    const d = drag, h = sheet.offsetHeight;
    drag = null;
    sheet.style.removeProperty("transition");
    if (!d?.moved) return;
    dragged = true; setTimeout(() => { dragged = false; }); // the click that follows is part of the drag
    const order = ["peek", "half", "full"], near = order.reduce((a, b) => (Math.abs(tall(b) - h) < Math.abs(tall(a) - h) ? b : a));
    // A flick goes on to the next stop, else the nearest one.
    if (Math.abs(d.speed) < 0.4 || time - d.at > 80) settle(near);
    else settle(d.speed > 0 ? order.find((s) => tall(s) > h) || "full" : order.findLast((s) => tall(s) < h) || "peek");
  }
  const held = () => small.matches && sheet.dataset.snap !== "page";
  sheet.addEventListener("pointerdown", (e) => {
    if (!held() || e.button || !(e.target === grip || (e.target.closest(".head, h2") && !e.target.closest("button, a, select, input")))) return;
    grab(e);
  });
  sheet.addEventListener("pointermove", (e) => {
    if (!drag || drag.touch) return;
    pull(e, e.timeStamp);
    if (drag.moved && !sheet.hasPointerCapture(e.pointerId)) sheet.setPointerCapture(e.pointerId);
  });
  sheet.addEventListener("pointerup", (e) => { if (drag && !drag.touch) drop(e.timeStamp); });
  sheet.addEventListener("pointercancel", () => { if (drag && !drag.touch) { drag = null; sheet.style.removeProperty("height"); sheet.style.removeProperty("transition"); } });
  let finger = null;
  panel.addEventListener("touchstart", (e) => { finger = held() && !drag && e.touches.length === 1 && !e.target.closest("input, textarea, select") ? { x: e.touches[0].clientX, y: e.touches[0].clientY } : null; }, { passive: true });
  panel.addEventListener("touchmove", (e) => {
    const t = e.touches[0];
    if (!finger || (drag && !drag.touch)) return;
    if (!drag) {
      const down = t.clientY - finger.y;
      if (panel.scrollTop > 0 || down <= Math.abs(t.clientX - finger.x) || !e.cancelable) { finger = null; return; } // it scrolls
      grab({ clientY: finger.y, timeStamp: e.timeStamp });
      drag.touch = true;
    }
    e.preventDefault();
    pull(t, e.timeStamp);
  }, { passive: false });
  for (const over of ["touchend", "touchcancel"]) panel.addEventListener(over, (e) => { finger = null; if (drag?.touch) drop(e.timeStamp); });
  sheet.addEventListener("click", (e) => { if (dragged) { e.preventDefault(); e.stopPropagation(); } }, true);
  grip.addEventListener("click", () => settle({ peek: "half", half: "full", full: page === "here" ? "peek" : "half" }[sheet.dataset.snap]));
  $("away").addEventListener("click", () => {
    const low = sheet.dataset.snap === "peek";
    if (page === "results") back(); else at[place]();
    if (low && over) snap("peek"); // what was under it stays as low
  });

  // The sheet's first line opens it as well.
  panel.addEventListener("click", (e) => { if (small.matches && sheet.dataset.snap === "peek" && !e.target.closest("button, select, a")) settle("half"); });

  return {
    show, begin, setView, view, views, small: () => small.matches,
    get page() { return page; },
    get place() { return place; },
    set back(f) { back = f; },
    // A tap on the map beside what is open: makes room for the map. Tells whether something was.
    lower() { if (!small.matches || !over) return false; snap("peek"); return true; },
    onView(f) { viewMark = f; },
    onLayout(f) { layoutChanged = f; }, // the window became wide or narrow
    // How much of the map lies under something, in pixels.
    covered: () => ({ top: small.matches ? $("finder").offsetHeight : 0, bottom: small.matches ? Math.min(tall(sheet.dataset.snap), tall("half")) : 0, left: !small.matches && view() === "map" ? 416 : 0 }),
  };
}
