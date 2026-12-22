package app.openplaces.ui.overlays

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PointF
import android.graphics.RectF
import android.graphics.Typeface
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.MobilityDetails
import app.openplaces.data.MobilityMarks
import app.openplaces.data.MobilityView
import app.openplaces.data.PlaceLinksText
import app.openplaces.data.ServerEvent
import app.openplaces.ui.Intents
import app.openplaces.ui.MainViewModel
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.OverlayContext
import app.openplaces.ui.OverlayCredit
import app.openplaces.ui.Viewport
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import org.maplibre.android.camera.CameraUpdateFactory
import org.maplibre.android.geometry.LatLng
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.Style
import org.maplibre.android.style.expressions.Expression
import org.maplibre.android.style.layers.CircleLayer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.GeoJsonSource
import java.time.Duration
import java.time.Instant

/**
 * Shared bikes and scooters. The server follows the operators' GBFS feeds for the view this
 * client sends, and says over `/events?client=` when numbers in it change; the app sends its view
 * when the camera stops, when the stream (re)opens and on such news, and `bbox: null` when the
 * layer goes off or the app goes to the background. Nothing is stored on the phone.
 */
class SharedMobilityOverlay(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val clientId: String,
    /** Transit shows too: then bike pills thin out below zoom 14 so the map stays readable. */
    private val crowded: () -> Boolean = { false },
) : MapOverlay {
    override val id = ID
    override val label = "Shared bikes and scooters"
    override val credit = OverlayCredit(
        listOf(
            "Shared bikes: the operators' GBFS feeds, listed by " to null, "MobilityData" to "https://github.com/MobilityData/gbfs",
            "; located with " to null, "GeoNames" to "https://www.geonames.org", " (CC BY)" to null,
        ),
    )
    override var note by mutableStateOf<String?>(null); private set

    private var view by mutableStateOf<MobilityView?>(null)
    private var tooFar by mutableStateOf(false)
    private var details by mutableStateOf<MobilityDetails?>(null)
    private var detailsError by mutableStateOf<String?>(null)
    private var open by mutableStateOf<Target?>(null)
    private var updatedAt by mutableStateOf<String?>(null)

    private data class Target(val key: String, val system: String, val station: String?, val vehicle: String?)

    private var on = false
    private var watching = false
    private var style: Style? = null
    private var ctx: OverlayContext? = null
    private var viewport: Viewport? = null
    private var request: Job? = null
    private var detailJob: Job? = null
    private val bitmaps = HashMap<String, Bitmap>()

    override fun detach() { style = null; ctx = null }

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        this.ctx = ctx
        style.addSource(GeoJsonSource(SOURCE))
        ctx.addBelow(style, CircleLayer(CHOSEN, SOURCE).withFilter(chosenFilter()).withProperties(
            PropertyFactory.circleRadius(24f), PropertyFactory.circleColor("#DC2626"), PropertyFactory.circleOpacity(0.25f),
            PropertyFactory.circleStrokeColor("#DC2626"), PropertyFactory.circleStrokeWidth(2f),
        ))
        // On top, without ignoring placement: place names make room for the numbers.
        ctx.addOnTop(style, SymbolLayer(MARKS, SOURCE).withProperties(
            PropertyFactory.iconImage(Expression.get("image")),
            PropertyFactory.iconAnchor(Expression.coalesce(Expression.get("anchor"), Expression.literal(Property.ICON_ANCHOR_CENTER))),
            PropertyFactory.iconAllowOverlap(true),
            PropertyFactory.symbolSortKey(Expression.get("n")),
        ))
        ctx.setVisible(style, LAYERS, on)
        draw()
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        ctx?.setVisible(style, LAYERS, visible)
        if (visible) look() else {
            stop()
            view = null; note = null; close()
            draw()
        }
    }

    override fun onCameraIdle(viewport: Viewport) {
        this.viewport = viewport
        if (on) look()
    }

    override fun onForeground() {
        if (on) look()
    }

    override fun onBackground() = stop()

    override fun onEvent(event: ServerEvent) {
        if (!on) return
        when (event) {
            ServerEvent.Connected -> look() // the stream (re)opened: news may have been missed
            is ServerEvent.Mobility -> {
                if (event.changed) {
                    look()
                    if (open != null) loadDetails()
                } else {
                    open?.let { t -> event.systems[t.system]?.let { updatedAt = it } }
                }
            }
            else -> Unit
        }
    }

    private fun look() {
        val client = api() ?: return
        val vp = viewport ?: return
        val box = MobilityMarks.viewBox(vp.boxes, vp.zoom)
        request?.cancel()
        if (box == null) {
            stop()
            tooFar = true
            view = null
            draw()
            return
        }
        tooFar = false
        watching = true
        request = scope.launch {
            try {
                view = client.mobilityView(clientId, box, vp.zoom)
                note = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                note = when (e) {
                    is ApiException.Offline -> "Shared bikes need a connection."
                    is ApiException.Unavailable -> e.message
                    else -> "Couldn't load shared bikes: " + MainViewModel.userMessage(e)
                }
                if (e is ApiException.Offline) view = null
            }
            draw()
        }
    }

    /** Tells the server this client no longer looks (it would lapse after 45 s anyway). */
    private fun stop() {
        request?.cancel()
        if (!watching) return
        watching = false
        val client = api() ?: return
        scope.launch { runCatching { client.mobilityView(clientId, null, 0.0) } }
    }

    private fun draw() {
        val s = style ?: return
        val density = ctx?.density ?: return
        val all = if (on) MobilityMarks.marks(view) else emptyList()
        val map = ctx?.map
        val marks = if (map != null && crowded() && map.cameraPosition.zoom < CROWDED_ZOOM) {
            MobilityMarks.thinned(all, { m ->
                val p = map.projection.toScreenLocation(LatLng(m.lat, m.lon))
                p.x to p.y
            }, 64 * density)
        } else all
        for (m in marks) {
            if (s.getImage(m.look.imageId) == null) s.addImage(m.look.imageId, bitmaps.getOrPut(m.look.imageId) { bitmap(m.look, density) })
        }
        val json = buildJsonObject {
            put("type", "FeatureCollection")
            putJsonArray("features") {
                for (m in marks) add(buildJsonObject {
                    put("type", "Feature")
                    putJsonObject("geometry") {
                        put("type", "Point")
                        put("coordinates", JsonArray(listOf(JsonPrimitive(m.lon), JsonPrimitive(m.lat))))
                    }
                    putJsonObject("properties") {
                        put("n", m.n)
                        put("image", m.look.imageId)
                        m.anchor?.let { put("anchor", it) }
                        m.key?.let { put("key", it) }
                    }
                })
            }
        }.toString()
        s.getSourceAs<GeoJsonSource>(SOURCE)?.setGeoJson(json)
    }

    private fun chosenFilter() = Expression.eq(Expression.get("key"), Expression.literal(open?.key ?: ""))

    private fun mark() {
        (style?.getLayer(CHOSEN) as? CircleLayer)?.setFilter(chosenFilter())
    }

    override fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean {
        if (!on) return false
        val f = map.queryRenderedFeatures(RectF(at.x - reachPx, at.y - reachPx, at.x + reachPx, at.y + reachPx), MARKS).firstOrNull() ?: return false
        val key = f.getStringProperty("key")
        val point = f.geometry() as? org.maplibre.geojson.Point
        if (key == null) {
            // A group: zoom in on it.
            point?.let { map.animateCamera(CameraUpdateFactory.newLatLngZoom(LatLng(it.latitude(), it.longitude()), map.cameraPosition.zoom + 2), 500) }
            return true
        }
        val m = MobilityMarks.marks(view).firstOrNull { it.key == key } ?: return false
        open = Target(key, m.system ?: return false, m.station, m.vehicle)
        details = null
        detailsError = null
        mark()
        loadDetails()
        return true
    }

    private fun loadDetails() {
        val t = open ?: return
        val client = api() ?: return
        detailJob?.cancel()
        detailJob = scope.launch {
            try {
                val d = client.mobilityDetails(t.system, t.station, t.vehicle)
                if (open != t) return@launch
                details = d
                updatedAt = d.system.updatedAt
                detailsError = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                if (open != t) return@launch
                detailsError = when {
                    e is ApiException.NotFound && t.vehicle != null -> "Someone has taken it."
                    e is ApiException.NotFound -> "It's gone from the operator's list."
                    e is ApiException.Offline -> "Shared bikes need a connection."
                    else -> MainViewModel.userMessage(e)
                }
            }
        }
    }

    private fun close() {
        detailJob?.cancel()
        open = null
        details = null
        detailsError = null
        mark()
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    override fun Legend() {
        val context = LocalContext.current
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            val v = view
            when {
                tooFar -> Text("Zoom in to see shared bikes.", style = MaterialTheme.typography.bodySmall)
                v == null -> Text(note ?: "Looking for operators here\u2026", style = MaterialTheme.typography.bodySmall)
                else -> {
                    if (v.systems.isNotEmpty()) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            Key(MobilityMarks.LEVELS.getValue("some"), "3 or more")
                            Key(MobilityMarks.LEVELS.getValue("few"), "1 or 2")
                            Key(MobilityMarks.LEVELS.getValue("none"), "none left")
                            Key(MobilityMarks.LEVELS.getValue("off"), "not renting")
                            if (v.groups.any { it.scooters > 0 } || v.vehicles.any { it.kind == "scooter" }) Key(MobilityMarks.kindColor("scooter"), "scooters")
                            if (v.groups.any { it.others > 0 } || v.vehicles.any { it.kind == "moped" }) Key(MobilityMarks.kindColor("moped"), "mopeds")
                        }
                        FlowRow {
                            Text("Here: ", style = MaterialTheme.typography.bodySmall)
                            v.systems.forEachIndexed { i, s ->
                                val link = s.url?.takeIf { PlaceLinksText.isWebUrl(it) }
                                Text(
                                    s.name + if (i < v.systems.size - 1) ", " else "",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = if (link != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                                    modifier = if (link != null) Modifier.clickable { Intents.openWeb(context, link) } else Modifier,
                                )
                            }
                        }
                    }
                    if (v.loading) Text("Looking for operators here\u2026", style = MaterialTheme.typography.bodySmall)
                    else if (v.systems.isEmpty()) Text("No shared bikes with public data here.", style = MaterialTheme.typography.bodySmall)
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

    @OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
    @Composable
    override fun Content() {
        val t = open ?: return
        val context = LocalContext.current
        // Only rewrites "updated x ago"; fetches nothing.
        var now by remember { mutableStateOf(Instant.now()) }
        LaunchedEffect(t) {
            while (true) {
                now = Instant.now()
                delay(10_000)
            }
        }
        ModalBottomSheet(onDismissRequest = ::close) {
            LazyColumn(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                val d = details
                if (d == null) {
                    item { Text(detailsError ?: "Loading\u2026", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(bottom = 32.dp)) }
                    return@LazyColumn
                }
                val station = d.station
                val vehicle = d.vehicle
                item {
                    if (station != null) {
                        Text(station.name.ifBlank { "Station" }, style = MaterialTheme.typography.headlineSmall)
                        Text(listOfNotNull(d.system.name, station.address).joinToString(" · "), style = MaterialTheme.typography.bodySmall)
                    } else if (vehicle != null) {
                        Text(MobilityMarks.kindLabel(vehicle.kind), style = MaterialTheme.typography.headlineSmall)
                        Text(listOfNotNull(d.system.name, vehicle.type).joinToString(" · "), style = MaterialTheme.typography.bodySmall)
                    }
                }
                if (station != null) {
                    item {
                        if (!station.known) {
                            Text("The operator reports no numbers for this station.", style = MaterialTheme.typography.bodyMedium)
                        } else {
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                                val kinds = station.kinds.entries.sortedByDescending { it.value }
                                if (kinds.isEmpty()) Number(station.vehicles, "available")
                                kinds.forEach { (k, n) -> Number(n, MobilityMarks.kindLabel(k).lowercase() + if (n == 1) "" else "s") }
                                station.docks?.let { Number(it, if (it == 1) "free dock" else "free docks") }
                            }
                            if (!station.renting) Text("Not renting right now.", color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
                            if (!station.returning) Text("You can't return a bike here right now.", color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
                            if (station.types.isNotEmpty()) {
                                Text(
                                    station.types.joinToString(", ") { ty -> "${ty.count} × " + listOfNotNull(MobilityMarks.kindLabel(ty.kind), ty.name).distinct().joinToString(" · ") } +
                                        (station.capacity?.let { ". $it places in all." } ?: ""),
                                    style = MaterialTheme.typography.bodySmall,
                                )
                            }
                        }
                    }
                }
                if (vehicle != null) {
                    val facts = listOfNotNull(
                        vehicle.batteryPercent?.let { "Battery $it%" },
                        vehicle.rangeMeters?.takeIf { it > 0 }?.let { String.format(java.util.Locale.getDefault(), "about %.1f km left", it / 1000) },
                    )
                    if (facts.isNotEmpty()) item { Text(facts.joinToString(", "), style = MaterialTheme.typography.bodyMedium) }
                }
                updatedAt?.let { at ->
                    val seconds = runCatching { Duration.between(Instant.parse(at), now).seconds.coerceAtLeast(0) }.getOrNull()
                    if (seconds != null) item { Text("Updated " + MobilityMarks.ago(seconds), style = MaterialTheme.typography.bodySmall) }
                }
                item {
                    // The operator's app first, then the web.
                    val rent = MobilityMarks.rentLinks((station?.rent ?: vehicle?.rent) ?: app.openplaces.data.RentLinks())
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        rent.firstOrNull()?.let { u -> Button(onClick = { Intents.openWeb(context, u) }) { Text("Rent") } }
                        d.system.androidApp?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { u -> OutlinedButton(onClick = { Intents.openWeb(context, u) }) { Text("Android app") } }
                        d.system.url?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { u -> OutlinedButton(onClick = { Intents.openWeb(context, u) }) { Text("Website") } }
                    }
                }
                if (d.system.plans.isNotEmpty()) {
                    item {
                        var expanded by remember { mutableStateOf(false) }
                        Column {
                            TextButton(onClick = { expanded = !expanded }) { Text(if (expanded) "Hide prices" else "Prices") }
                            if (expanded) {
                                d.system.plans.forEach { p ->
                                    Column(Modifier.padding(vertical = 4.dp)) {
                                        Text(listOfNotNull(p.name, p.price).joinToString(" "), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold)
                                        p.description?.takeIf { it != p.name }?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                                        p.url?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { u ->
                                            Text("More", color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.bodySmall,
                                                modifier = Modifier.clickable { Intents.openWeb(context, u) })
                                        }
                                    }
                                }
                                if (d.system.morePlans > 0) Text("and ${d.system.morePlans} more on the operator's site.", style = MaterialTheme.typography.bodySmall)
                            }
                        }
                    }
                }
                item {
                    Column(Modifier.padding(top = 8.dp, bottom = 32.dp)) {
                        Text("Run by " + (d.system.operator ?: d.system.name), style = MaterialTheme.typography.bodySmall)
                        d.system.credit?.let { c ->
                            val u = d.system.creditUrl?.takeIf { PlaceLinksText.isWebUrl(it) }
                            Text("Data: $c", style = MaterialTheme.typography.bodySmall,
                                color = if (u != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                                modifier = if (u != null) Modifier.clickable { Intents.openWeb(context, u) } else Modifier)
                        }
                        d.system.licence?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { u ->
                            Text("Data licence", color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.bodySmall,
                                modifier = Modifier.clickable { Intents.openWeb(context, u) })
                        }
                    }
                }
            }
        }
    }

    @Composable
    private fun Number(n: Int, what: String) {
        Row(verticalAlignment = Alignment.Bottom) {
            Text(n.toString(), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
            Spacer(Modifier.width(4.dp))
            Text(what, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(bottom = 2.dp))
        }
    }

    companion object {
        const val ID = "shared-mobility"
        private const val SOURCE = ID
        private const val CHOSEN = "$ID-chosen"
        private const val MARKS = "$ID-marks"
        private val LAYERS = listOf(CHOSEN, MARKS)
        private const val CROWDED_ZOOM = 14.0

        private fun color(hex: String) = android.graphics.Color.parseColor(hex)

        fun bitmap(look: MobilityMarks.Look, density: Float): Bitmap = when (look) {
            is MobilityMarks.Look.Pill -> pill(look.glyph, color(look.color), look.text, density)
            is MobilityMarks.Look.Round -> round(look.kind, density)
        }

        /** About 15 × 10 dp, its middle at x, y (in dp units of a canvas scaled by density). */
        private fun glyph(c: Canvas, kind: String, x: Float, y: Float) {
            val p = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                style = Paint.Style.STROKE; strokeWidth = 1.5f; color = android.graphics.Color.WHITE
                strokeCap = Paint.Cap.ROUND; strokeJoin = Paint.Join.ROUND
            }
            c.save()
            c.translate(x, y)
            fun path(vararg pts: Pair<Float, Float>) {
                val path = Path()
                pts.forEachIndexed { i, (a, b) -> if (i == 0) path.moveTo(a, b) else path.lineTo(a, b) }
                c.drawPath(path, p)
            }
            fun wheel(a: Float, b: Float, r: Float) = c.drawCircle(a, b, r, p)
            when (kind) {
                "scooter" -> {
                    wheel(-4.5f, 4.2f, 1.5f); wheel(5f, 4.2f, 1.5f)
                    path(-3f to 4.2f, 2.2f to 4.2f, 3.6f to -5f, 1.2f to -5f)
                }
                "moped", "other" -> {
                    wheel(-4.5f, 3f, 2.2f); wheel(4.8f, 3f, 2.2f)
                    path(-5.5f to -1f, -0.5f to -1f, 0.5f to 3f, 2.6f to 3f, 3.4f to -5f, 1.4f to -5f)
                }
                else -> {
                    wheel(-4.3f, 2f, 2.9f); wheel(4.3f, 2f, 2.9f)
                    path(-4.3f to 2f, -1.8f to -2.6f, 2.6f to -2.6f, 0f to 2f, -4.3f to 2f)
                    path(0f to 2f, -2.4f to -4f, -3.6f to -4f)
                    path(4.3f to 2f, 2.2f to -4.6f, 3.8f to -4.6f)
                }
            }
            c.restore()
        }

        /** A pill with a vehicle and a number; the number is part of the picture, so the upper of two covers the lower whole. */
        private fun pill(kind: String, fill: Int, text: String, density: Float): Bitmap {
            val w = 30f + text.length * 7.6f
            val bmp = Bitmap.createBitmap((w * density).toInt().coerceAtLeast(1), (24 * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            p.color = android.graphics.Color.WHITE
            c.drawRoundRect(RectF(1f, 1f, w - 1f, 23f), 7f, 7f, p)
            p.color = fill
            c.drawRoundRect(RectF(2.5f, 2.5f, w - 2.5f, 21.5f), 5.5f, 5.5f, p)
            glyph(c, kind, 13.5f, 12f)
            p.color = android.graphics.Color.WHITE
            p.textSize = 13f
            p.typeface = Typeface.DEFAULT_BOLD
            p.textAlign = Paint.Align.CENTER
            val baseline = 12.5f - (p.descent() + p.ascent()) / 2
            c.drawText(text, (w + 21f) / 2 - 0.5f, baseline, p)
            return bmp
        }

        /** A single vehicle: a round marker in its kind's colour. */
        private fun round(kind: String, density: Float): Bitmap {
            val r = 12f
            val bmp = Bitmap.createBitmap((2 * r * density).toInt(), (2 * r * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            p.color = android.graphics.Color.WHITE
            c.drawCircle(r, r, r - 0.5f, p)
            p.color = color(MobilityMarks.kindColor(kind))
            c.drawCircle(r, r, r - 2f, p)
            glyph(c, kind, r, r)
            return bmp
        }
    }
}
