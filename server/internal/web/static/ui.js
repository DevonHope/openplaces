// Small building blocks that every part of the page uses. Text goes in by textContent only.
export const el = (tag, props = {}, ...kids) => {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k === "class") n.className = v; else if (k === "text") n.textContent = v; else n.setAttribute(k, v);
  }
  for (const k of kids) if (k) n.append(k);
  return n;
};
export const safeURL = (u) => { try { const x = new URL(u); return x.protocol === "https:" || x.protocol === "http:" ? x.href : null; } catch { return null; } };
export const link = (u, text) => { const h = safeURL(u); return h ? el("a", { href: h, target: "_blank", rel: "noopener noreferrer", text }) : null; };

const SVG = "http://www.w3.org/2000/svg";
export function icon(name) {
  const s = document.createElementNS(SVG, "svg"), u = document.createElementNS(SVG, "use");
  s.setAttribute("class", "icon"); s.setAttribute("aria-hidden", "true");
  u.setAttribute("href", "/static/icons.svg#" + name);
  s.append(u);
  return s;
}

// A button, or a link that looks like one, with an icon before its text. kind: filled, tonal, outlined or text.
export function button(text, kind, name, act) {
  const b = el(typeof act === "string" ? "a" : "button", { class: "btn " + kind });
  if (typeof act === "string") { b.href = act; if (!act.startsWith("tel:")) { b.target = "_blank"; b.rel = "noopener noreferrer"; } } else { b.type = "button"; b.addEventListener("click", act); }
  if (name) b.append(icon(name));
  b.append(el("span", { text }));
  return b;
}
export function iconButton(name, label, act) {
  const b = el("button", { type: "button", class: "iconbtn", "aria-label": label, title: label }, icon(name));
  b.addEventListener("click", act);
  return b;
}

// A row of a list: a round picture (an icon's name, or an emoji), a name, and lines under it.
export function row(picture, name, lines, open, cls = "") {
  const face = el("span", { class: "avatar", "aria-hidden": "true" }, /^[a-z0-9_-]+$/.test(picture) ? icon(picture) : picture);
  const li = el("li", { class: "row " + cls }, face,
    el("div", { class: "text" }, el("button", { type: "button", class: "name" }, ...[name].flat()), ...lines.filter(Boolean).map((l) => (typeof l === "string" ? el("div", { class: "sub", text: l }) : l))));
  li.addEventListener("click", open); // the button's clicks come here too
  return li;
}

// One of the suggestions under a field.
export function option(name, detail, act) {
  const li = el("li", { tabindex: "0", role: "option" }, el("div", { class: "name", text: name }), detail ? el("div", { class: "sub", text: detail }) : null);
  li.addEventListener("click", act);
  li.addEventListener("keydown", (e) => {
    if (e.key === "Enter" || e.key === " ") { e.preventDefault(); act(); }
    const next = { ArrowDown: li.nextElementSibling, ArrowUp: li.previousElementSibling }[e.key];
    if (next) { e.preventDefault(); next.focus(); }
  });
  return li;
}

// Draws the inside of root again without losing the keyboard's place: the control that
// stands where the focused one stood gets the focus.
export function redraw(root, draw) {
  const all = () => [...root.querySelectorAll("button, a, input, select, textarea, summary, [tabindex]")], i = all().indexOf(document.activeElement);
  draw();
  if (i >= 0 && !root.contains(document.activeElement)) all()[i]?.focus({ preventScroll: true });
}

// Buttons of which one is chosen. choices: [value, label, icon].
export function segments(label, choices, now, choose) {
  const box = el("div", { class: "segments", role: "radiogroup", "aria-label": label });
  const mark = (v) => { for (const b of box.children) { const on = b.dataset.value === v; b.setAttribute("aria-checked", String(on)); b.tabIndex = on ? 0 : -1; } };
  for (const [value, text, name] of choices) {
    const b = el("button", { type: "button", role: "radio" }, icon("check"), name ? icon(name) : null, el("span", { text }));
    b.dataset.value = value;
    b.addEventListener("click", () => { mark(value); choose(value); });
    box.append(b);
  }
  box.addEventListener("keydown", (e) => arrows(box, e));
  mark(now);
  return Object.assign(box, { mark });
}

// Arrow keys move the choice within a radio group, as in every other program.
export function arrows(box, e) {
  const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
  if (!step) return;
  e.preventDefault();
  const all = [...box.querySelectorAll("[role=radio]")].filter((b) => b.offsetParent), next = all[(all.indexOf(document.activeElement) + step + all.length) % all.length];
  next.focus(); next.click();
}
