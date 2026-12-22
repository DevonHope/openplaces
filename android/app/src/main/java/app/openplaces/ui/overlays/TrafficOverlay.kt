package app.openplaces.ui.overlays

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import app.openplaces.data.BikeLanes
import app.openplaces.data.PlaceLinksText
import app.openplaces.data.TrafficColorsConfig
import app.openplaces.ui.Intents
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.OverlayContext
import app.openplaces.ui.OverlayCredit
import app.openplaces.ui.Viewport
import org.maplibre.android.maps.Style
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.RasterLayer
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.RasterSource
import org.maplibre.android.style.sources.TileSet

/**
 * Traffic colours: pictures from the server (with the token, through TileAuth). Each picture
 * costs the server's owner part of a monthly allowance, so they load only while the layer is on,
 * and are renewed (a new `?at=`) only when the camera stops and they are over 3 minutes old.
 * Never on a timer, never offline: MapLibre keeps them no longer than Cache-Control says.
 */
class TrafficOverlay(
    private val config: () -> TrafficColorsConfig?,
    private val serverUrl: () -> String?,
    private val online: () -> Boolean,
) : MapOverlay {
    override val id = ID
    override val label = "Traffic"
    override val available get() = config() != null
    override val credit get() = config()?.takeIf { on }?.attribution?.let { OverlayCredit(listOf(it to config()?.terms)) }
    override val note get() = if (on && !online()) "Traffic needs a connection." else null

    private var on = false
    private var style: Style? = null
    private var since = 0L
    private var before: String? = null

    override fun detach() { style = null }

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        before = ctx.underNames(style)
        since = 0L
        if (on) put(style)
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        this.style = style
        if (visible) {
            if (style.getSource(SOURCE) == null || System.currentTimeMillis() - since > RENEW_MS) put(style)
            style.getLayer(LAYER)?.setProperties(PropertyFactory.visibility(Property.VISIBLE))
        } else {
            style.getLayer(LAYER)?.setProperties(PropertyFactory.visibility(Property.NONE))
        }
    }

    override fun onCameraIdle(viewport: Viewport) {
        val s = style ?: return
        if (on && online() && System.currentTimeMillis() - since > RENEW_MS) put(s)
    }

    /** (Re)adds the source under a new `?at=`, so the server answers with fresh pictures. */
    private fun put(style: Style) {
        val c = config() ?: return
        val server = serverUrl() ?: return
        style.getLayer(LAYER)?.let { style.removeLayer(it) }
        style.getSource(SOURCE)?.let { style.removeSource(it) }
        since = System.currentTimeMillis()
        val base = BikeLanes.tileUrl(server, c.tiles)
        val url = base + (if (base.contains('?')) "&" else "?") + "at=$since"
        style.addSource(RasterSource(SOURCE, TileSet("2.1.0", url).apply {
            setMinZoom(c.minZoom)
            setMaxZoom(c.maxZoom)
            c.attribution?.let { attribution = it }
        }, c.tileSize))
        val layer = RasterLayer(LAYER, SOURCE).withProperties(PropertyFactory.rasterFadeDuration(0f)).apply { minZoom = c.minZoom }
        before?.let { style.addLayerBelow(layer, it) }
    }

    @Composable
    override fun Legend() {
        val context = LocalContext.current
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                Key(Color(0xFF6FDC90), "flowing")
                Key(Color(0xFFF2E36B), "heavy")
                Key(Color(0xFFFF6B82), "queuing")
                Key(Color(0xFFFF6B82), "blocked (dashes)")
            }
            Text("Only a picture: directions don't know this traffic.", style = MaterialTheme.typography.bodySmall)
            config()?.terms?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { terms ->
                Text("Notices", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary,
                    modifier = Modifier.clickable { Intents.openWeb(context, terms) })
            }
        }
    }

    @Composable
    private fun Key(color: Color, text: String) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(width = 14.dp, height = 6.dp).background(color, RoundedCornerShape(2.dp)))
            Spacer(Modifier.width(4.dp))
            Text(text, style = MaterialTheme.typography.bodySmall)
        }
    }

    companion object {
        const val ID = "traffic"
        private const val SOURCE = ID
        private const val LAYER = "$ID-colors"
        private const val RENEW_MS = 3 * 60 * 1000L
    }
}
