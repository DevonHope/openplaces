// The transit tab of directions: when to go, what to prefer, and the trips found.
// Times come in the zone of each place and are shown as they are.
import { icon } from "/static/ui.js";

const KEEP = "directions.transit"; // preferences are remembered, the time is not

export function createTrips(ctx, act) {
  const { el, link } = ctx;
  const saved = JSON.parse(localStorage.getItem(KEEP) || "{}");
  let when = "now", time = "", prefer = saved.prefer || "", wheelchair = !!saved.wheelchair, bike = !!saved.bike, zone;

  const clock = (t) => t.slice(11, 16);
  const local = (z) => new Intl.DateTimeFormat("sv-SE", { timeZone: z, dateStyle: "short", timeStyle: "short" }).format(new Date()).replace(" ", "T");
  const button = (text, cls, fn, more = {}) => { const b = el("button", { type: "button", class: cls, text, ...more }); b.addEventListener("click", fn); return b; };

  function changed() {
    localStorage.setItem(KEEP, JSON.stringify({ prefer, wheelchair, bike }));
    act.plan();
  }

  function options(box, select) {
    const at = el("input", { type: "datetime-local", "aria-label": "Date and time" });
    at.value = time; at.hidden = when === "now";
    at.addEventListener("change", () => { if (at.value) { time = at.value; act.plan(); } });
    return [select("Leave", [["now", "now"], ["depart", "at"], ["arrive", "to arrive by"]], when, (v) => { when = v; if (v !== "now" && !time) time = local(zone); act.plan(); }), at,
      select("Prefer", [["", "the fastest"], ["changes", "fewer changes"], ["walking", "less walking"]], prefer, (v) => { prefer = v; changed(); }),
      box("Step-free", wheelchair, (on) => { wheelchair = on; if (on) bike = false; changed(); }),
      box("Bike to the first stop", bike, (on) => { bike = on; if (on) wheelchair = false; changed(); })];
  }

  const wishes = () => ({ ...(when === "now" ? {} : { time, arriveBy: when === "arrive" }), ...(prefer ? { prefer } : {}), ...(wheelchair ? { wheelchair } : {}), ...(bike ? { bikeToStop: bike } : {}) });

  function sign(r) {
    const s = el("span", { class: "sign", text: r.short || r.long });
    s.style.background = r.color; s.style.color = r.textColor;
    return s;
  }

  const late = (sec) => { const m = Math.round(sec / 60); return m === 0 ? "on time" : m > 0 ? `${m} min late` : `${-m} min early`; };
  const chain = (t) => t.legs.filter((l) => l.ride || l.distance > 150).flatMap((l, i) => [i ? el("i", { text: "›" }) : null, l.ride ? sign(l.ride.route) : el("span", { title: act.far(l.distance), "aria-label": l.mode === "bike" ? "Bike" : "Walk", role: "img" }, icon(l.mode === "bike" ? "directions_bike" : "directions_walk"))]).filter(Boolean);
  const day = (t) => new Intl.DateTimeFormat([], { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" }).format(new Date(t.slice(0, 10) + "T12:00:00Z"));

  function call(c, extra) {
    const t = el("span", { class: "when" + (c.expected ? " live" : ""), text: clock(c.expected || c.planned) });
    const sub = [c.platform, extra, c.delay !== null && Math.abs(c.delay) >= 45 ? late(c.delay) : null].filter(Boolean).join(" · ");
    const name = button(c.stop.name, "textbtn", () => act.go([c.stop.lon, c.stop.lat]));
    return el("div", { class: "call" }, t, el("span", {}, name, sub ? el("small", { text: sub }) : null));
  }

  function ride(l, stays) {
    const r = l.ride, box = el("li", { class: "ride" });
    box.style.setProperty("--ride", r.route.color);
    box.append(...(r.stay ? [el("div", { class: "vehicle" }, el("strong", { text: "Stay on board" }), el("small", { text: `it goes on from ${r.from.stop.name} at ${clock(r.from.expected || r.from.planned)} as` }))] : [call(r.from)]), el("div", { class: "vehicle" }, sign(r.route), " " + r.headsign, el("small", { text: [r.agency, act.long(l.duration), r.live ? "live" : "planned times"].join(" · ") })));
    for (const a of r.alerts) box.append(el("details", { class: "alerts" }, el("summary", { text: "⚠ " + a.title }), a.text ? el("p", { text: a.text }) : null, a.url ? link(a.url, "More") : null));
    if (r.between.length) box.append(el("details", {}, el("summary", { class: "sub", text: `${r.between.length} stop${r.between.length === 1 ? "" : "s"} between` }), ...r.between.map((c) => call(c))));
    if (!stays) box.append(call(r.to, "get off"));
    return box;
  }

  function walk(l, last) {
    const text = `${l.mode === "bike" ? "Bike" : "Walk"} ${act.far(l.distance)}, ${act.long(l.duration)}` + (l.mode === "bike" ? ", and leave it at the stop" : last ? " to the destination" : "");
    return el("li", { class: "walk" }, l.steps.length > 1 ? el("details", {}, el("summary", { text }), act.steps({ legs: [l] })) : el("span", { text }));
  }

  function legs(t) {
    const list = t.legs.filter((l) => l.ride || l.distance >= 20 || t.legs.length === 1);
    return el("ol", { class: "legs", "aria-label": "The chosen trip" }, ...list.map((l, i) => (l.ride ? ride(l, list[i + 1]?.ride?.stay) : walk(l, i === list.length - 1))));
  }

  function show(r, chosen) {
    zone = r.timezone;
    const out = [];
    for (const n of r.notes) out.push(el("p", { class: "notice", text: n }));
    const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (local(here) !== local(zone)) out.push(el("p", { class: "sub", text: `Times are local there (${zone.replaceAll("_", " ")}, now ${clock(local(zone))}).` }));
    if (r.earlier) out.push(button("Earlier", "textbtn", () => act.more("earlier")));
    const list = el("div", { class: "choices", role: "radiogroup", "aria-label": "Trips" });
    let shown = local(zone).slice(0, 10);
    r.routes.forEach((x, i) => {
      if (x.departs.slice(0, 10) !== shown) { shown = x.departs.slice(0, 10); list.append(el("p", { class: "sub", text: day(x.departs) })); }
      const b = button("", "choice trip", () => act.choose(i), { role: "radio", "aria-checked": String(i === chosen), tabindex: i === chosen ? "0" : "-1" });
      b.append(el("strong", { text: `${clock(x.departs)} – ${clock(x.arrives)}` }), el("span", { class: "long", text: act.long(x.duration) }), el("span", { class: "chain" }, ...chain(x)),
        el("span", { class: "sub", text: [x.changes ? `${x.changes} change${x.changes > 1 ? "s" : ""}` : x.legs.some((l) => l.ride) ? "no changes" : "all the way on foot", x.legs.some((l) => l.ride) && x.walking >= 50 ? `${act.far(x.walking)} on foot` : null, x.legs.some((l) => l.ride?.live) ? "live" : null].filter(Boolean).join(" · ") }));
      list.append(b, ...(i === chosen ? [legs(x)] : []));
    });
    out.push(list);
    if (r.later) out.push(button("Later", "textbtn", () => act.more("later")));
    out.push(el("p", { class: "sub" }, r.liveAt ? `With live data as of ${new Date(r.liveAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}. ` : "Planned times. ", when === "now" ? button("Look again", "textbtn", () => act.plan()) : null),
      el("p", { class: "sub", text: "Trips: " + r.credits.join(", ") + "." }));
    return out;
  }

  // The chosen trip on the map: rides in their line's colour, the rest dotted.
  function features(t, line) {
    if (!t) return [];
    const point = (c, color, end) => ({ type: "Feature", properties: { color, end }, geometry: { type: "Point", coordinates: [c.stop.lon, c.stop.lat] } });
    return t.legs.flatMap((l) => (l.ride ? [line(l.path, { part: "ride", color: l.ride.route.color }), ...l.ride.between.map((c) => point(c, l.ride.route.color, false)), point(l.ride.from, l.ride.route.color, true), point(l.ride.to, l.ride.route.color, true)] : [line(l.path, { part: "foot" })]));
  }

  return { options, wishes, show, features };
}
