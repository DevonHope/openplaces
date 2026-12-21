// Optional map layers. Each one is a module in this folder that exports
//   { id, label, on, add(map, ctx), show(map, visible) }
// add() creates its sources and map layers; it runs again whenever the base style
// is replaced. show() switches them. Put sources and map layers under the id prefix
// "<id>-". ctx offers get, post, el, link, font, before (insert map layers under the
// places) and panel(nodes, closed) to show details in the side panel; closed() is
// called once they are gone.
// docs/LAYERS.md explains the rules.
import meshtastic from "./meshtastic.js";

export const layers = [meshtastic];
