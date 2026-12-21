// The part of a place's details that comes from OpenStreetMap.
const FIELDS = {
  name: "Name", address: "Address", phone: "Phone", website: "Website", hours: "Hours", description: "Description", emails: "E-mail",
  "about.accessibility": "Accessibility", "about.cuisine": "Cuisine", "about.service_options": "Service options", "about.dietary": "Dietary options", "about.amenities": "Amenities",
};
const label = (f) => FIELDS[f] || f;

function size(m2) {
  return m2 >= 1e6 ? `${(m2 / 1e6).toFixed(1)} km²` : m2 >= 1e4 ? `${(m2 / 1e4).toFixed(1)} ha` : `${m2} m²`;
}

// osmSection returns the panel section for place p, or null when OSM has nothing on it.
export function osmSection(p, { el, link }) {
  const o = p.osm;
  if (!o) return null;
  const confirmed = p.sources.includes("google");
  const s = el("section", { class: "osm" }, el("h3", { text: confirmed ? "✓ Confirmed by OpenStreetMap" : "From OpenStreetMap" }));
  if (!confirmed) s.append(el("p", { class: "sub", text: "Found only in OpenStreetMap so far, so there are no ratings or reviews." }));
  if (o.filled.length) s.append(el("p", { text: "Added from there: " + o.filled.map((f) => label(f).toLowerCase()).join(", ") + "." }));
  if (o.differs.length) {
    s.append(el("p", { text: "OpenStreetMap says something else:" }));
    const t = el("table");
    for (const d of o.differs) t.append(el("tr", {}, el("td", { text: label(d.field) }), el("td", {}, (d.field === "website" && link(d.value, d.value)) || d.value)));
    s.append(t);
  }
  if (o.otherNames.length) s.append(el("p", { text: "Also called " + o.otherNames.join(", ") }));
  if (o.area >= 1000) s.append(el("p", { text: "Area " + size(o.area) }));
  if (o.openingHours && !p.hours?.length) s.append(el("p", { text: "Opening hours as noted there: " + o.openingHours }));
  s.append(el("p", { class: "sub" }, link(o.url, "View on OpenStreetMap"), ` · last edited ${o.updatedAt.slice(0, 10)}`, o.checkedAt ? ` · checked on site ${o.checkedAt}` : ""));
  s.append(el("p", { class: "sub" }, link("https://www.openstreetmap.org/copyright", "© OpenStreetMap contributors"), ", available under the Open Database License"));
  return s;
}
