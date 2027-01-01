package app.openplaces.ui.overlays

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PointF
import android.graphics.RectF
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.Closure
import app.openplaces.data.ClosuresResponse
import app.openplaces.data.ServerEvent
import app.openplaces.ui.DetailSheet
import app.openplaces.ui.MainViewModel
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.OverlayContext
import app.openplaces.ui.Viewport
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.Style
import org.maplibre.android.style.expressions.Expression
import org.maplibre.android.style.layers.LineLayer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.GeoJsonSource
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

/**
 * Roads closed and roads being worked on, from the road authorities the server's owner chose.
 * Loads when the camera stops and when the server says closures changed in view; only while on,
 * only when the server has them, never stored on the phone.
 */
class ClosuresOverlay(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    /** Other details close. */
    private val onOpen: () -> Unit,
    private val offered: () -> Boolean,
) : MapOverlay {
    override val id = ID
    override val label = "Road closures and works"
    override val available get() = offered()
    override var note by mutableStateOf<String?>(null); private set

    private var answer by mutableStateOf<ClosuresResponse?>(null)
    private var picked by mutableStateOf<List<Closure>?>(null)
    private var on = false
    private var style: Style? = null
    private var viewport: Viewport? = null
    private var loading: Job? = null

    override fun detach() { style = null }

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        for (k in listOf("closed", "works")) style.addImage("$ID-$k", sign(k, ctx.density))
        style.addSource(GeoJsonSource(SOURCE))
        val color = Expression.match(Expression.get("kind"), Expression.literal(COLORS.getValue("works")), Expression.stop("closed", COLORS.getValue("closed")))
        val faint = Expression.switchCase(Expression.get("now"), Expression.literal(1f), Expression.literal(0.4f))
        ctx.addBelow(style, LineLayer(LINES, SOURCE).withFilter(Expression.eq(Expression.geometryType(), Expression.literal("LineString"))).withProperties(
            PropertyFactory.lineCap(Property.LINE_CAP_ROUND), PropertyFactory.lineColor(color), PropertyFactory.lineOpacity(faint),
            PropertyFactory.lineWidth(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(12, 3f), Expression.stop(18, 9f))),
        ).apply { minZoom = 12f })
        // From afar only what is closed now; the rest as one comes closer.
        val isPoint = Expression.eq(Expression.geometryType(), Expression.literal("Point"))
        val closedNow = Expression.all(Expression.get("now"), Expression.eq(Expression.get("kind"), Expression.literal("closed")))
        fun signs(layerId: String, filter: Expression, minZoom: Float) = ctx.addOnTop(style, SymbolLayer(layerId, SOURCE).withFilter(Expression.all(isPoint, filter)).withProperties(
            PropertyFactory.iconImage(Expression.concat(Expression.literal("$ID-"), Expression.get("kind"))),
            PropertyFactory.iconSize(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(9, 0.55f), Expression.stop(14, 0.9f))),
            PropertyFactory.iconPadding(0f),
            PropertyFactory.symbolSortKey(Expression.get("i")),
            PropertyFactory.iconOpacity(faint),
        ).apply { this.minZoom = minZoom })
        signs(SIGNS_CLOSED, closedNow, 9f)
        signs(SIGNS_NOW, Expression.all(Expression.get("now"), Expression.not(closedNow)), 13f)
        signs(SIGNS_LATER, Expression.not(Expression.get("now")), 14.5f)
        ctx.setVisible(style, LAYERS, on)
        draw()
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        this.style = style
        LAYERS.forEach { style.getLayer(it)?.setProperties(PropertyFactory.visibility(if (visible) Property.VISIBLE else Property.NONE)) }
        if (visible) load() else {
            loading?.cancel(); answer = null; note = null; picked = null; draw()
        }
    }

    override fun onCameraIdle(viewport: Viewport) {
        this.viewport = viewport
        if (on) load()
    }

    override fun onEvent(event: ServerEvent) {
        if (!on) return
        when (event) {
            ServerEvent.Connected -> load() // news may have been missed
            is ServerEvent.Closures -> if (viewport?.boxes.orEmpty().any { it.intersects(event.bbox) }) load()
            else -> Unit
        }
    }

    private fun load() {
        val client = api() ?: return
        val boxes = viewport?.boxes.orEmpty()
        if (boxes.isEmpty()) return
        loading?.cancel()
        loading = scope.launch {
            try {
                val parts = boxes.map { client.closures(it) }
                answer = ClosuresResponse(
                    parts.flatMap { it.closures }.distinctBy { it.id }, parts.any { it.truncated },
                    parts.flatMap { it.credits }.distinct(), if (parts.all { it.updatedAt != null }) parts.first().updatedAt else null,
                )
                note = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                note = if (e is ApiException.Offline) "Road closures need a connection." else "Couldn't load closures: " + MainViewModel.userMessage(e)
                if (e is ApiException.Offline) answer = null
            }
            draw()
        }
    }

    private fun draw() {
        val list = answer?.closures.orEmpty()
        val features = ArrayList<JsonObject>()
        list.forEachIndexed { i, c ->
            if (c.line.isEmpty()) return@forEachIndexed
            fun props() = buildJsonObject { put("i", i); put("kind", c.kind); put("now", c.inForce) }
            if (c.line.size > 1) features += feature("LineString", JsonArray(c.line.map { coord(it) }), props())
            features += feature("Point", coord(c.line[c.line.size / 2]), props())
        }
        style?.getSourceAs<GeoJsonSource>(SOURCE)?.setGeoJson(buildJsonObject {
            put("type", "FeatureCollection")
            putJsonArray("features") { features.forEach { add(it) } }
        }.toString())
    }

    override fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean {
        if (!on) return false
        val list = answer?.closures ?: return false
        val hits = map.queryRenderedFeatures(RectF(at.x - reachPx, at.y - reachPx, at.x + reachPx, at.y + reachPx), *LAYERS.toTypedArray())
        val found = hits.mapNotNull { it.getNumberProperty("i")?.toInt() }.distinct().mapNotNull { list.getOrNull(it) }
        if (found.isEmpty()) return false
        onOpen()
        picked = found.take(10)
        return true
    }

    override val showing get() = picked != null

    override fun closeSheet() { picked = null }

    @Composable
    override fun Legend() {
        val a = answer
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                Key(COLORS.getValue("closed"), "closed")
                Key(COLORS.getValue("works"), "works")
                Text("faint: not at this hour", style = MaterialTheme.typography.bodySmall)
            }
            when {
                a == null -> Text(note ?: "Loading\u2026", style = MaterialTheme.typography.bodySmall)
                a.updatedAt == null -> Text("Some of the road authorities can't be reached.", style = MaterialTheme.typography.bodySmall)
                else -> {
                    val now = a.closures.count { it.kind == "closed" && it.inForce }
                    Text("$now${if (a.truncated) " or more" else ""} closed here right now. Source: ${a.credits.joinToString(", ")}.", style = MaterialTheme.typography.bodySmall)
                }
            }
        }
    }

    @Composable
    private fun Key(color: String, text: String) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(10.dp).background(Color(android.graphics.Color.parseColor(color)), CircleShape))
            Spacer(Modifier.width(4.dp))
            Text(text, style = MaterialTheme.typography.bodySmall)
        }
    }

    @OptIn(ExperimentalMaterial3Api::class)
    @Composable
    override fun Content() {
        val list = picked ?: return
        val title = list.first().let { c -> c.road ?: NAMES.getValue(c.kind.takeIf { it in NAMES } ?: "closed") }
        DetailSheet(title, key = "closures ${list.map { it.id }}", onClose = ::closeSheet, padded = true) {
            itemsIndexed(list) { i, c ->
                if (i > 0) HorizontalDivider(Modifier.padding(vertical = 8.dp))
                Details(c, named = i > 0) // the first one's name is the sheet's title
            }
            item { Spacer(Modifier.size(32.dp)) }
        }
    }

    @Composable
    private fun Details(c: Closure, named: Boolean) {
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            if (named) Text(c.road ?: NAMES.getValue(c.kind.takeIf { it in NAMES } ?: "closed"), style = MaterialTheme.typography.titleLarge)
            val sub = listOfNotNull(
                NAMES[c.kind],
                when { c.from != null && c.to != null -> "${c.from} to ${c.to}"; c.from != null -> "at ${c.from}"; else -> null },
                if (c.directions == "one") "one direction" else null,
            ).joinToString(" · ")
            Text(sub, style = MaterialTheme.typography.bodySmall)
            Text(
                (if (c.inForce) "In force now" else "Not at this hour") +
                    listOfNotNull(c.hours?.let { ": $it" }, c.start?.let { ", from ${day(it)}" }, c.end?.let { " until ${day(it)}" }).joinToString(""),
                style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold,
            )
            if (c.kind == "closed") {
                ROUTING[c.routing]?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
            }
            c.description?.let { Text(it, style = MaterialTheme.typography.bodyMedium) }
            Text("Source: ${c.source ?: "unknown"}" + (c.updatedAt?.let { ", changed ${day(it)}" } ?: ""), style = MaterialTheme.typography.bodySmall)
        }
    }

    companion object {
        const val ID = "closures"
        private const val SOURCE = ID
        private const val LINES = "$ID-lines"
        private const val SIGNS_CLOSED = "$ID-signs"
        private const val SIGNS_NOW = "$ID-signs-now"
        private const val SIGNS_LATER = "$ID-signs-later"
        private val LAYERS = listOf(LINES, SIGNS_CLOSED, SIGNS_NOW, SIGNS_LATER)
        private val COLORS = mapOf("closed" to "#DC2626", "works" to "#D97706")
        private val NAMES = mapOf("closed" to "Road closed", "works" to "Works on the road")
        private val ROUTING = mapOf(
            "closed" to "Directions for cars lead around it while it is in force.",
            "avoided" to "It has been listed for over a year, so directions avoid it only where there is a good other way.",
            "no" to "Not sure which road this is, or which direction, so directions don't take it into account.",
        )

        private fun day(iso: String) = runCatching {
            DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withZone(ZoneId.systemDefault()).format(Instant.parse(iso))
        }.getOrDefault(iso.take(10))

        private fun coord(p: List<Double>) = JsonArray(listOf(JsonPrimitive(p.getOrElse(0) { 0.0 }), JsonPrimitive(p.getOrElse(1) { 0.0 })))

        private fun feature(type: String, coordinates: kotlinx.serialization.json.JsonElement, props: JsonObject) = buildJsonObject {
            put("type", "Feature")
            put("properties", props)
            putJsonObject("geometry") {
                put("type", type)
                put("coordinates", coordinates)
            }
        }

        /** A no-entry sign (closed) or a warning triangle (works), 22 dp. */
        fun sign(kind: String, density: Float): Bitmap {
            val bmp = Bitmap.createBitmap((22 * density).toInt(), (22 * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            if (kind == "closed") {
                p.color = android.graphics.Color.WHITE; c.drawCircle(11f, 11f, 11f, p)
                p.color = android.graphics.Color.parseColor(COLORS.getValue("closed")); c.drawCircle(11f, 11f, 9.5f, p)
                p.color = android.graphics.Color.WHITE; c.drawRect(5f, 9f, 17f, 13f, p)
            } else {
                for ((d, color) in listOf(0f to android.graphics.Color.WHITE, 2.2f to android.graphics.Color.parseColor(COLORS.getValue("works")))) {
                    p.color = color
                    c.drawPath(Path().apply {
                        moveTo(11f, 0.5f + d * 1.4f); lineTo(21.5f - d * 1.2f, 20.5f - d * 0.7f); lineTo(0.5f + d * 1.2f, 20.5f - d * 0.7f); close()
                    }, p)
                }
                p.color = android.graphics.Color.WHITE
                c.drawRect(10f, 8f, 12f, 14f, p)
                c.drawRect(10f, 15.5f, 12f, 17.5f, p)
            }
            return bmp
        }
    }
}
