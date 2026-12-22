// Puts the chosen appearance on the page before anything is drawn, so it never flashes in
// the wrong colours. Kept in this browser; see docs/DESIGN.md.
(() => {
  const dark = matchMedia("(prefers-color-scheme: dark)"), more = matchMedia("(prefers-contrast: more)");
  let chosen = { theme: "auto", colour: "teal", contrast: null }; // contrast null: as the device asks
  try { chosen = { ...chosen, ...JSON.parse(localStorage.getItem("appearance")) }; } catch { /* as it comes */ }
  function apply() {
    const root = document.documentElement.dataset;
    root.mode = chosen.theme === "auto" ? (dark.matches ? "dark" : "light") : chosen.theme;
    root.colour = chosen.colour;
    root.contrast = chosen.contrast ?? more.matches ? "high" : "normal";
    dispatchEvent(new CustomEvent("appearance"));
  }
  dark.addEventListener("change", apply);
  more.addEventListener("change", apply);
  addEventListener("storage", (e) => { if (e.key === "appearance" && e.newValue) { chosen = JSON.parse(e.newValue); apply(); } });
  globalThis.appearance = {
    get: () => ({ ...chosen, mode: document.documentElement.dataset.mode, high: document.documentElement.dataset.contrast === "high" }),
    set(change) { chosen = { ...chosen, ...change }; localStorage.setItem("appearance", JSON.stringify(chosen)); apply(); },
  };
  apply();
})();
