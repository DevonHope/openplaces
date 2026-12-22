package app.openplaces.ui.overlays

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.unit.dp
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.BikeLanes
import app.openplaces.data.BikeLanesInfo
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.OverlayContext
import app.openplaces.ui.OverlayCredit
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import org.maplibre.android.maps.Style
import org.maplibre.android.style.expressions.Expression
import org.maplibre.android.style.layers.LineLayer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.TileSet
import org.maplibre.android.style.sources.VectorSource

/**
 * Bike lanes from OpenStreetMap, as vector tiles from our server (the token goes along through
 * TileAuth, to our server only). Drawn under the base map's names and under the places, in
 * the order path, shared, painted, trail, protected.
 */
class BikeLanesOverlay(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val serverUrl: () -> String?,
) : MapOverlay {
    override val id = ID
    override val label = "Bike lanes"
    override val credit get() = if (on && info?.areas?.isNotEmpty() == true) OverlayCredit(listOf("Bike lanes: " to null, (info?.attribution ?: "\u00a9 OpenStreetMap contributors") to "https://www.openstreetmap.org/copyright")) else null
    override var note by mutableStateOf<String?>(null); private set

    private var info by mutableStateOf<BikeLanesInfo?>(null)
    private var infoFor: ApiClient? = null
    private var on = false
    private var style: Style? = null
    private var loading: Job? = null

    private var ctx: OverlayContext? = null

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        this.ctx = ctx
        info?.let { addLayers(style, it) }
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        this.style = style
        if (visible) {
            if (info == null || infoFor !== api()) fetch() else addLayers(style, info!!)
        }
        setVisible(style, visible)
        if (!visible) note = null
    }

    private fun fetch() {
        val client = api() ?: return
        loading?.cancel()
        loading = scope.launch {
            try {
                val i = client.bikeLanes()
                info = i
                infoFor = client
                note = null
                style?.let { addLayers(it, i); setVisible(it, on) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                note = if (e is ApiException.Offline) "Bike lanes need a connection." else "Couldn't load bike lanes: ${e.message}"
            }
        }
    }

    private fun addLayers(style: Style, i: BikeLanesInfo) {
        if (style.getSource(SOURCE) != null || i.areas.isEmpty()) return
        val url = BikeLanes.tileUrl(serverUrl() ?: return, i.tiles)
        style.addSource(VectorSource(SOURCE, TileSet("2.1.0", url).apply {
            setMinZoom(i.minZoom)
            setMaxZoom(i.maxZoom)
            i.attribution?.let { attribution = it }
        }))
        // Under the base map's names, so streets stay readable, and so never above our places.
        val before = ctx?.underNames(style) ?: style.layers.firstOrNull { it is SymbolLayer }?.id
        fun put(layer: LineLayer) = if (before != null) style.addLayerBelow(layer, before) else style.addLayer(layer)
        put(LineLayer(EDGE, SOURCE).withSourceLayer("lanes").withProperties(
            PropertyFactory.visibility(Property.NONE),
            PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND),
            PropertyFactory.lineColor("#FFFFFF"),
            PropertyFactory.lineOpacity(0.8f),
            PropertyFactory.lineWidth(widths(3f, 5f, 9f, 17f, 11f)),
        ).apply { minZoom = 11f })
        for (k in BikeLanes.KINDS) {
            val roundCap = k.dash == null || k.dash[0] < 1f
            val layer = LineLayer("$ID-${k.id}", SOURCE).withSourceLayer("lanes").withFilter(
                Expression.eq(Expression.get("class"), Expression.literal(k.id)),
            ).withProperties(
                PropertyFactory.visibility(Property.NONE),
                PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND),
                PropertyFactory.lineCap(if (roundCap) Property.LINE_CAP_ROUND else Property.LINE_CAP_BUTT),
                PropertyFactory.lineColor(k.color),
                PropertyFactory.lineWidth(widths(1.2f * k.factor, 2.4f * k.factor, 4.5f * k.factor, 9f * k.factor, 10f)),
            ).apply { minZoom = i.minZoom }
            k.dash?.let { layer.setProperties(PropertyFactory.lineDasharray(it.toTypedArray())) }
            put(layer)
        }
    }

    /** Width by zoom, as the web: exponential 1.4 through zooms (first, 13, 16, 19). */
    private fun widths(a: Float, b: Float, c: Float, d: Float, first: Float) = Expression.interpolate(
        Expression.exponential(1.4f), Expression.zoom(),
        Expression.stop(first, a), Expression.stop(13, b), Expression.stop(16, c), Expression.stop(19, d),
    )

    private fun setVisible(style: Style, visible: Boolean) {
        for (layerId in listOf(EDGE) + BikeLanes.KINDS.map { "$ID-${it.id}" }) {
            style.getLayer(layerId)?.setProperties(PropertyFactory.visibility(if (visible) Property.VISIBLE else Property.NONE))
        }
    }

    @Composable
    override fun Legend() {
        val i = info ?: return
        if (i.areas.isEmpty()) {
            Text(
                "None imported yet. They come with the OpenStreetMap places (\u201copenplaces osm-import\u201d).",
                style = MaterialTheme.typography.bodySmall,
            )
            return
        }
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            for (k in BikeLanes.KINDS.reversed()) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    val color = Color(android.graphics.Color.parseColor(k.color))
                    Canvas(Modifier.size(width = 34.dp, height = 10.dp)) {
                        val w = 3.2.dp.toPx() * k.factor
                        drawLine(
                            color, Offset(3.dp.toPx(), size.height / 2), Offset(31.dp.toPx(), size.height / 2), strokeWidth = w,
                            cap = if (k.dash == null || k.dash[0] < 1f) StrokeCap.Round else StrokeCap.Butt,
                            pathEffect = k.dash?.let { d -> PathEffect.dashPathEffect(d.map { it * w }.toFloatArray()) },
                        )
                    }
                    Spacer(Modifier.width(8.dp))
                    Text(k.label, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
    }

    companion object {
        const val ID = "bike-lanes"
        private const val SOURCE = ID
        private const val EDGE = "$ID-edge"
    }
}
