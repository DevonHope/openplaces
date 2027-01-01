package app.openplaces.ui

import android.content.Context
import android.graphics.PointF
import androidx.compose.runtime.Composable
import app.openplaces.data.ServerEvent
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.Style
import org.maplibre.android.style.layers.Layer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory

/** A credit line on the map while a layer shows: text parts, some linked. */
data class OverlayCredit(val parts: List<Pair<String, String?>>)

/**
 * An optional layer drawn over the base map (notes and photos, Meshtastic nodes; next: shared
 * bikes, cycling, transit). The Android counterpart of server/internal/web/static/layers/index.js;
 * docs/LAYERS.md has the rules:
 * - sources and map layers are named "<id>-..."; lines, areas and rings go under the places
 *   ([OverlayContext.addBelow]), markers of a layer that is on go on top ([OverlayContext.addOnTop])
 *   without ignoring placement, so place names make room for them;
 * - [add] runs again every time the base style is replaced, so it must add everything it needs;
 * - [detach] runs before the style is replaced and before the map is destroyed: from then on
 *   the old style throws on every call, so the layer must drop it (and the context) until [add];
 * - data loads for the visible area when the camera stops ([onCameraIdle]) and only while on;
 *   no timers; data comes from our server, map tiles excepted;
 * - [credit] shows on the map while the layer is on.
 */
interface MapOverlay {
    val id: String
    val label: String
    val defaultOn: Boolean get() = false
    /** Listed in the Layers sheet (false for what the app shows by itself, like a route). */
    val listed: Boolean get() = true
    /** Whether this server offers it (e.g. closures only with `config.closures`); hidden if not. */
    val available: Boolean get() = true
    val credit: OverlayCredit? get() = null
    /** A short status line under the search bar (e.g. why nothing loaded), or null. */
    val note: String? get() = null

    fun add(style: Style, ctx: OverlayContext)

    /** The style is about to be replaced or the map destroyed: forget both until the next [add]. */
    fun detach()

    /** Switches the layer; on → load for the last viewport, off → drop what was loaded. */
    fun show(style: Style, visible: Boolean)

    /** The camera stopped (called whether the layer is on or not; load only when on). */
    fun onCameraIdle(viewport: Viewport) {}

    /** Its markers lie over the places, so taps go to it before them (the user's own lists). */
    val tapsFirst: Boolean get() = false

    /** A tap no place claimed (places lie on top), or any tap when [tapsFirst]. True when this layer handled it. */
    fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean = false

    /** Something the server pushed on `/events`. */
    fun onEvent(event: ServerEvent) {}

    /** The map screen is visible and the app in front again. */
    fun onForeground() {}

    /** The map screen was left or the app went to the background. */
    fun onBackground() {}

    /** A key and status under the layer's switch in the Layers sheet, shown while it is on. */
    @Composable
    fun Legend() {}

    /** The sheet of something picked in this layer is open. One sheet at a time: whoever opens one closes the others. */
    val showing: Boolean get() = false

    fun closeSheet() {}

    /** Sheets and dialogs for what the user picked in this layer. */
    @Composable
    fun Content() {}
}

/** The layer that dims the map while a route shows; everything above it belongs to the route. */
const val VEIL = "directions-veil"

class OverlayContext(
    val context: Context,
    val map: MapLibreMap,
    /** For hooks only the view offers (e.g. painting a missing image on demand). */
    val mapView: org.maplibre.android.maps.MapView,
    /** A font the base style serves, for labels. */
    val font: Array<String>,
    /** Map layers go below this one so places stay on top. */
    val below: String,
    /** Lines of ours go below this one: above every road and building of the base map. */
    val lines: String,
    val density: Float,
    /** The look is dark: names of ours need light text. */
    val dark: Boolean,
) {
    fun addBelow(style: Style, layer: Layer) = style.addLayerBelow(layer, below)

    /** Above the places, but under a route and its veil (docs/DESIGN.md, A route on the map). */
    fun addOnTop(style: Style, layer: Layer) = if (style.getLayer(VEIL) != null) style.addLayerBelow(layer, VEIL) else style.addLayer(layer)

    fun setVisible(style: Style, layerIds: List<String>, visible: Boolean) {
        for (id in layerIds) style.getLayer(id)?.setProperties(PropertyFactory.visibility(if (visible) Property.VISIBLE else Property.NONE))
    }
}

/**
 * Where our lines go in a base style with these layers (id, has names or icons): below the
 * first names after the last road, building or area, so they lie above all of those. Taking
 * the first names layer instead would hide routes in styles that draw some names between
 * roads. Null when no names come after the last such layer: then on top.
 */
fun linesAnchor(layers: List<Pair<String, Boolean>>): String? {
    val last = layers.indexOfLast { !it.second }
    return layers.drop(last + 1).firstOrNull { it.second }?.first
}
