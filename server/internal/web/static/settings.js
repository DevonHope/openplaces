// Settings: how it looks, and the way to the other pages.
import { arrows, button, el, icon, row, segments } from "/static/ui.js";

const COLOURS = { teal: "Teal", blue: "Blue", violet: "Violet", sunset: "Sunset", graphite: "Graphite" };

export function drawSettings(root, { user, admin, layers, regions }) {
  const now = globalThis.appearance.get();
  const colours = el("div", { class: "colours", role: "radiogroup", "aria-label": "Colour" });
  const mark = (c) => { for (const b of colours.children) { const on = b.dataset.colour === c; b.setAttribute("aria-checked", String(on)); b.tabIndex = on ? 0 : -1; } };
  for (const [id, name] of Object.entries(COLOURS)) {
    const b = el("button", { type: "button", role: "radio" }, el("span", { class: "swatch" }, icon("check")), el("span", { text: name }));
    b.dataset.colour = id;
    b.addEventListener("click", () => { globalThis.appearance.set({ colour: id }); mark(id); });
    colours.append(b);
  }
  colours.addEventListener("keydown", (e) => arrows(colours, e));
  mark(now.colour);
  const high = el("input", { type: "checkbox", class: "switch", role: "switch" });
  high.checked = now.high;
  high.addEventListener("change", () => globalThis.appearance.set({ contrast: high.checked }));
  const go = (url) => () => { location.href = url; };

  root.replaceChildren(el("div", { class: "head" }, el("h2", { text: "Settings" })),
    el("section", {}, el("h3", { text: "Theme" }), segments("Theme", [["auto", "Automatic", "brightness_auto"], ["light", "Light", "light_mode"], ["dark", "Dark", "dark_mode"]], now.theme, (theme) => globalThis.appearance.set({ theme })),
      el("p", { class: "sub", text: "Automatic follows your device." })),
    el("section", {}, el("h3", { text: "Colour" }), colours),
    el("section", {}, el("label", { class: "switchrow" }, el("span", {}, el("span", { class: "name", text: "High contrast" }), el("span", { class: "sub", text: "Stronger text and edges" })), high)),
    el("section", {}, el("h3", { text: "Map" }), button("Looks and layers", "tonal", "layers", layers)),
    el("section", {}, el("h3", { text: "More" }), el("ul", { class: "rows" },
      regions ? row("map", "Regions", ["Have a city, a town or a region collected"], regions) : "",
      row("mobile_2", "Android app and phones", ["Download the app, connect or remove a phone"], go("/")),
      admin ? row("admin_panel_settings", "Admin", ["Keys and refreshing data"], go("/admin")) : "")),
    el("p", { class: "sub", text: `Signed in as ${user}. These settings are kept in this browser.` }));
}
