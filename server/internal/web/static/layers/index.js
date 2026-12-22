// Optional map layers. Each one is a module in this folder that exports
//   { id, label, on, add(map, ctx), show(map, visible), needs }
// needs, if given, names the part of the server's /config (ctx.cfg) without which the layer is left out.
// add() creates its sources and map layers; it runs again whenever the base style
// is replaced. show() switches them. Put sources and map layers under the id prefix
// "<id>-". ctx offers get, post, el, link, font, names and before (insert lines
// under the street names, marks under the places), ink(colour) (the paint of a label that can
// be read on this look of the map), openPlace(id), placesAt(point), the ids of the place
// markers there, and panel(nodes, closed) to show details in the side panel (closed() is called once they are
// gone). legend is an element under the layer's switch, hidden until the layer shows it.
// on(event, fn) hears an event of the server's stream, or its "open"; call it once, not at
// every add(). client is the id under which the server knows this page (see docs/API.md).
// hit(map, point), if there, returns what a click on that spot does, or null; it goes before the places.
// The map has one resolver for missing images, which transit.js uses.
// The first in the list is drawn lowest.
// docs/LAYERS.md explains the rules.
import bikeLanes from "./bike-lanes.js";
import closures from "./closures.js";
import contributions from "./contributions.js";
import lists from "./lists.js";
import meshtastic from "./meshtastic.js";
import sharedMobility from "./shared-mobility.js";
import traffic from "./traffic.js";
import transit from "./transit.js";

export const layers = [traffic, transit, bikeLanes, contributions, meshtastic, sharedMobility, closures, lists];
