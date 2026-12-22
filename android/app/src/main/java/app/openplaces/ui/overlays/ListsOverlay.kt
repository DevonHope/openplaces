package app.openplaces.ui.overlays

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.PointF
import android.graphics.RectF
import app.openplaces.data.Saved
import app.openplaces.data.SavedPlaces
import app.openplaces.ui.ListsModel
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.OverlayContext
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.Style
import org.maplibre.android.style.expressions.Expression
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.GeoJsonSource
import kotlin.math.roundToInt

/**
 * What is on the user's own lists, marked with its first list's icon on a small white badge,
 * above the ordinary places (whose marker for a saved place is left out, so its name shows
 * here instead). Redrawn whenever the lists change; nothing is fetched by this layer.
 */
class ListsOverlay(
    private val model: () -> ListsModel,
    private val onOpen: (Saved) -> Unit,
) : MapOverlay {
    override val id = ID
    override val label = "My lists"
    override val defaultOn = true
    override val available get() = model().supported
    override val tapsFirst = true

    private var style: Style? = null
    private var density = 1f
    private var on = true

    override fun detach() { style = null }

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        density = ctx.density
        style.addSource(GeoJsonSource(SOURCE))
        ctx.addOnTop(style, SymbolLayer(LAYER, SOURCE).withProperties(
            PropertyFactory.iconImage(Expression.get("icon")),
            PropertyFactory.iconAllowOverlap(true),
            PropertyFactory.textField(Expression.get("name")),
            PropertyFactory.textFont(ctx.font),
            PropertyFactory.textSize(12f),
            PropertyFactory.textAnchor(Property.TEXT_ANCHOR_TOP),
            PropertyFactory.textOffset(arrayOf(0f, 1.1f)),
            PropertyFactory.textOptional(true),
            PropertyFactory.textMaxWidth(9f),
            PropertyFactory.textColor(if (ctx.dark) "#5EEAD4" else "#0F766E"),
            PropertyFactory.textHaloColor(if (ctx.dark) "#0F172A" else "#FFFFFF"),
            PropertyFactory.textHaloWidth(1.6f),
        ))
        ctx.setVisible(style, listOf(LAYER), on)
        draw()
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        style.getLayer(LAYER)?.setProperties(PropertyFactory.visibility(if (visible) Property.VISIBLE else Property.NONE))
    }

    fun draw() {
        val s = style ?: return
        val saved = model().saved
        for (icon in saved.mapTo(HashSet()) { it.list.icon }) {
            val name = SavedPlaces.imageName(icon)
            if (s.getImage(name) == null) s.addImage(name, badge(icon, density))
        }
        s.getSourceAs<GeoJsonSource>(SOURCE)?.setGeoJson(SavedPlaces.geoJson(saved))
    }

    override fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean {
        if (!on) return false
        val f = map.queryRenderedFeatures(RectF(at.x - reachPx, at.y - reachPx, at.x + reachPx, at.y + reachPx), LAYER).firstOrNull() ?: return false
        val key = f.getStringProperty("key") ?: return false
        val hit = model().saved.firstOrNull { SavedPlaces.key(it.item) == key } ?: return false
        onOpen(hit)
        return true
    }

    companion object {
        const val ID = "lists"
        private const val SOURCE = "$ID-items"
        private const val LAYER = "$ID-items"

        /** The emoji on a white round badge with a teal ring, 28 dp. */
        private fun badge(icon: String, density: Float): Bitmap {
            val size = (28 * density).roundToInt().coerceAtLeast(12)
            val bmp = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(bmp)
            val paint = Paint(Paint.ANTI_ALIAS_FLAG)
            val c = size / 2f
            paint.color = android.graphics.Color.parseColor("#0F766E")
            canvas.drawCircle(c, c, c, paint)
            paint.color = android.graphics.Color.WHITE
            canvas.drawCircle(c, c, c - 2 * density, paint)
            val text = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                textSize = 15 * density
                textAlign = Paint.Align.CENTER
            }
            val m = text.fontMetrics
            canvas.drawText(icon, c, c - (m.ascent + m.descent) / 2, text)
            return bmp
        }
    }
}
