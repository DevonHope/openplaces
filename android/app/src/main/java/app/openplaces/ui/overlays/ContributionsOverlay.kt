package app.openplaces.ui.overlays

import android.graphics.PointF
import android.graphics.RectF
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.ContributionPlace
import app.openplaces.data.ServerEvent
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.OverlayContext
import app.openplaces.ui.Viewport
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.Style
import org.maplibre.android.style.layers.CircleLayer
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.sources.GeoJsonSource

/**
 * Rings places in view that have notes, photos or videos from people on this server. Loads when
 * the camera stops and when the server says something changed, only while on. Offline it shows
 * nothing, rather than an old picture.
 */
class ContributionsOverlay(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val onOpen: (ContributionPlace) -> Unit,
) : MapOverlay {
    override val id = ID
    override val label = "Notes and photos"

    private var on = false
    private var style: Style? = null
    private var viewport: Viewport? = null
    private var places: List<ContributionPlace> = emptyList()
    private var loading: Job? = null

    override fun detach() { style = null }

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        style.addSource(GeoJsonSource(SOURCE))
        ctx.addBelow(style, CircleLayer(RING, SOURCE).withProperties(
            PropertyFactory.circleRadius(13f),
            PropertyFactory.circleColor("#F59E0B"),
            PropertyFactory.circleOpacity(0.35f),
            PropertyFactory.circleStrokeWidth(2.5f),
            PropertyFactory.circleStrokeColor("#D97706"),
        ))
        ctx.setVisible(style, listOf(RING), on)
        draw()
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        style.getLayer(RING)?.setProperties(PropertyFactory.visibility(if (visible) "visible" else "none"))
        if (visible) load() else {
            loading?.cancel()
            places = emptyList()
            draw()
        }
    }

    override fun onCameraIdle(viewport: Viewport) {
        this.viewport = viewport
        if (on) load()
    }

    override fun onEvent(event: ServerEvent) {
        if (on && event is ServerEvent.ContributionsChangedOn) load()
    }

    private fun load() {
        val client = api() ?: return
        // The API answers boxes up to 2° × 2°; zoomed out further there is nothing to ring.
        val box = viewport?.boxes?.singleOrNull()?.takeIf { it.width <= 2.0 && it.height <= 2.0 }
        loading?.cancel()
        if (box == null) {
            places = emptyList(); draw(); return
        }
        loading = scope.launch {
            places = try {
                client.contributionsInBbox(box)
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                emptyList()
            }
            draw()
        }
    }

    private fun draw() {
        val json = buildJsonObject {
            put("type", "FeatureCollection")
            putJsonArray("features") {
                for (p in places) add(buildJsonObject {
                    put("type", "Feature")
                    putJsonObject("geometry") {
                        put("type", "Point")
                        put("coordinates", JsonArray(listOf(JsonPrimitive(p.lon), JsonPrimitive(p.lat))))
                    }
                    putJsonObject("properties") { put("id", p.id) }
                })
            }
        }.toString()
        style?.getSourceAs<GeoJsonSource>(SOURCE)?.setGeoJson(json)
    }

    override fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean {
        if (!on) return false
        val f = map.queryRenderedFeatures(RectF(at.x - reachPx, at.y - reachPx, at.x + reachPx, at.y + reachPx), RING).firstOrNull() ?: return false
        val id = f.getNumberProperty("id")?.toLong() ?: return false
        places.firstOrNull { it.id == id }?.let(onOpen) ?: return false
        return true
    }

    companion object {
        const val ID = "contributions"
        private const val SOURCE = "$ID-places"
        private const val RING = "$ID-ring"
    }
}
