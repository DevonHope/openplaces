// Optional map layers. Each one is a module in this folder that exports
//   { id, label, on, add(map, ctx), show(map, visible) }
// add() creates its sources and map layers; it runs again whenever the base style
// is replaced. show() switches them. Put sources and map layers under the id prefix
// "<id>-". ctx offers get, post, el, link, font, before (insert map layers under the
// places), openPlace(id), placesAt(point), the ids of the place markers there, and
// panel(nodes, closed) to show details in the side panel (closed() is called once they are
// gone). legend is an element under the layer's switch, hidden until the layer shows it.
// on(event, fn) hears an event of the server's stream, or its "open"; call it once, not at
// every add(). client is the id under which the server knows this page (see docs/API.md).
// The first in the list is drawn lowest.
// docs/LAYERS.md explains the rules.
import bikeLanes from "./bike-lanes.js";
import contributions from "./contributions.js";
import meshtastic from "./meshtastic.js";
import sharedMobility from "./shared-mobility.js";

export const layers = [bikeLanes, contributions, meshtastic, sharedMobility];
