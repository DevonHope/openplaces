package app.openplaces.ui

import android.content.Context
import org.maplibre.android.maps.Style
import org.maplibre.android.style.layers.Layer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory

/**
 * An optional layer drawn over the base map (transit, cycling, shared bikes, Meshtastic nodes,
 * photos and notes...). The Android counterpart of server/internal/web/static/layers/index.js;
 * docs/LAYERS.md has the rules:
 * - sources and map layers are named "<id>-...", and map layers go under the places ([OverlayContext.below]);
 * - [add] runs again every time the base style is replaced, so it must add everything it needs;
 * - data loads for the visible area when the camera stops ([onCameraIdle]) and only while on;
 *   no timers; data comes from our server, map tiles excepted;
 * - each source is credited on the map while its layer shows.
 */
interface MapOverlay {
    val id: String
    val label: String
    val defaultOn: Boolean get() = false

    fun add(style: Style, ctx: OverlayContext)

    fun show(style: Style, visible: Boolean) {
        for (layer in style.layers) {
            if (layer.id.startsWith("$id-")) layer.setProperties(PropertyFactory.visibility(if (visible) Property.VISIBLE else Property.NONE))
        }
    }

    /** The camera stopped over [viewport] while this layer is on. */
    fun onCameraIdle(viewport: Viewport) {}
}

class OverlayContext(
    val context: Context,
    /** A font the base style serves, for labels. */
    val font: Array<String>,
    /** Add map layers below this id so places stay on top. */
    val below: String,
) {
    fun addBelow(style: Style, layer: Layer) = style.addLayerBelow(layer, below)
}

/** The overlays the Layers sheet offers. Empty until the first one (transit) exists: no empty entries. */
object MapOverlays {
    val all: List<MapOverlay> = emptyList()
}
