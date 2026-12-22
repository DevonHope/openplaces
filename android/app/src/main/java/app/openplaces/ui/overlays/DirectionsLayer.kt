package app.openplaces.ui.overlays

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.PointF
import android.graphics.RectF
import android.graphics.Typeface
import app.openplaces.data.LatLon
import app.openplaces.data.RouteGeometry
import app.openplaces.data.metres
import app.openplaces.ui.DirectionsModel
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.ModeResult
import app.openplaces.ui.OverlayContext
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
import org.maplibre.android.style.layers.CircleLayer
import org.maplibre.android.style.layers.Layer
import org.maplibre.android.style.layers.LineLayer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.GeoJsonSource

/**
 * The trip on the map: the chosen route and its alternatives (tap one to choose it), dotted
 * joins from each stop to the road, the closures it avoids or crosses, lettered stops, and the
 * step in view or being followed. Not in the Layers sheet: it shows whenever there is a trip.
 */
class DirectionsLayer(
    private val model: () -> DirectionsModel,
    /** The address pin (a chosen address or a spot), drawn on top. */
    private val pin: () -> Pair<Double, Double>? = { null },
) : MapOverlay {
    override val id = ID
    override val label = "Directions"
    override val defaultOn = true
    override val listed = false

    private var style: Style? = null
    private var density = 1f

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        density = ctx.density
        for (s in listOf(LINES, HERE, STOPS, PIN)) style.addSource(GeoJsonSource(s))
        // Under the base map's names so street names stay readable, and under the places.
        val before = style.layers.firstOrNull { it is SymbolLayer }?.id
        fun put(layer: Layer) = if (before != null) style.addLayerBelow(layer, before) else ctx.addBelow(style, layer)
        fun line(layerId: String, part: String, color: String, factor: Float, dash: Array<Float>? = null, cap: String = Property.LINE_CAP_ROUND) =
            put(LineLayer(layerId, LINES).withFilter(Expression.eq(Expression.get("part"), Expression.literal(part))).withProperties(
                PropertyFactory.lineCap(cap), PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND), PropertyFactory.lineColor(color),
                PropertyFactory.lineWidth(Expression.interpolate(Expression.linear(), Expression.zoom(),
                    Expression.stop(8, 3f * factor), Expression.stop(14, 5.5f * factor), Expression.stop(18, 10f * factor))),
            ).apply { dash?.let { setProperties(PropertyFactory.lineDasharray(it)) } })
        line("$ID-other-edge", "other", "#475569", 1.35f)
        line("$ID-other", "other", "#94A3B8", 0.9f)
        line("$ID-edge", "main", "#FFFFFF", 1.7f)
        line("$ID-main", "main", BLUE, 1f)
        line("$ID-edge-walk", "main-walk", "#FFFFFF", 1.7f, arrayOf(0.1f, 1.7f))
        line("$ID-main-walk", "main-walk", BLUE, 1f, arrayOf(0.1f, 1.7f))
        put(LineLayer("$ID-access", LINES).withFilter(Expression.eq(Expression.get("part"), Expression.literal("access"))).withProperties(
            PropertyFactory.lineCap(Property.LINE_CAP_ROUND), PropertyFactory.lineColor("#334155"), PropertyFactory.lineWidth(3f),
            PropertyFactory.lineDasharray(arrayOf(0.1f, 2f)),
        ))
        line("$ID-closed", "closed", "#DC2626", 1f, arrayOf(1.2f, 1f), Property.LINE_CAP_BUTT)
        // Transit trips: rides in their line's colour, walks and bike rides dotted.
        line("$ID-ride-edge", "ride", "#FFFFFF", 1.7f)
        put(LineLayer("$ID-ride", LINES).withFilter(Expression.eq(Expression.get("part"), Expression.literal("ride"))).withProperties(
            PropertyFactory.lineCap(Property.LINE_CAP_ROUND), PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND),
            PropertyFactory.lineColor(Expression.toColor(Expression.get("color"))),
            PropertyFactory.lineWidth(Expression.interpolate(Expression.linear(), Expression.zoom(),
                Expression.stop(8, 3f), Expression.stop(14, 5.5f), Expression.stop(18, 10f))),
        ))
        line("$ID-foot", "foot", "#334155", 0.7f, arrayOf(0.1f, 1.8f))
        ctx.addBelow(style, CircleLayer("$ID-ride-stops", LINES).withFilter(Expression.eq(Expression.geometryType(), Expression.literal("Point"))).withProperties(
            PropertyFactory.circleRadius(Expression.switchCase(Expression.get("end"), Expression.literal(5.5f), Expression.literal(3.5f))),
            PropertyFactory.circleColor("#FFFFFF"),
            PropertyFactory.circleStrokeColor(Expression.toColor(Expression.get("color"))),
            PropertyFactory.circleStrokeWidth(Expression.switchCase(Expression.get("end"), Expression.literal(3f), Expression.literal(2f))),
        ).apply { minZoom = 10f })
        put(LineLayer("$ID-part", HERE).withFilter(Expression.eq(Expression.geometryType(), Expression.literal("LineString"))).withProperties(
            PropertyFactory.lineCap(Property.LINE_CAP_ROUND), PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND), PropertyFactory.lineColor("#F59E0B"),
            PropertyFactory.lineWidth(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(8, 3f), Expression.stop(14, 5.5f), Expression.stop(18, 10f))),
        ))
        ctx.addOnTop(style, CircleLayer("$ID-here", HERE).withFilter(Expression.eq(Expression.geometryType(), Expression.literal("Point"))).withProperties(
            PropertyFactory.circleRadius(7f), PropertyFactory.circleColor("#FFFFFF"), PropertyFactory.circleStrokeColor("#B45309"), PropertyFactory.circleStrokeWidth(4f),
        ))
        for (i in 0 until 26) style.addImage("$ID-pin-${'A' + i}", pin('A' + i, density))
        ctx.addOnTop(style, SymbolLayer("$ID-stops", STOPS).withProperties(
            PropertyFactory.iconImage(Expression.concat(Expression.literal("$ID-pin-"), Expression.get("letter"))),
            PropertyFactory.iconAllowOverlap(true), PropertyFactory.iconIgnorePlacement(true),
            PropertyFactory.iconAnchor(Property.ICON_ANCHOR_BOTTOM),
        ))
        style.addImage("$ID-pin-address", addressPin(density))
        ctx.addOnTop(style, SymbolLayer("$ID-address", PIN).withProperties(
            PropertyFactory.iconImage("$ID-pin-address"), PropertyFactory.iconAllowOverlap(true), PropertyFactory.iconIgnorePlacement(true),
            PropertyFactory.iconAnchor(Property.ICON_ANCHOR_BOTTOM),
        ))
        draw()
    }

    override fun show(style: Style, visible: Boolean) {
        this.style = style
        draw()
    }

    /** Redraws from the model (called whenever the trip changes). */
    fun draw() {
        val s = style ?: return
        val m = model()
        val features = ArrayList<JsonObject>()
        val result = m.current as? ModeResult.Routes
        val shown = if (m.open || m.following != null) result else null
        val following = m.following
        if (shown != null && m.mode == "transit") {
            shown.geometry.getOrNull(m.chosen)?.let { features += tripFeatures(it) }
        } else if (shown != null) {
            val walk = m.mode == "walk"
            shown.geometry.forEachIndexed { i, g ->
                if (following != null && i != m.chosen) return@forEachIndexed
                val part = if (i == m.chosen) (if (walk) "main-walk" else "main") else "other"
                features += line(g.points, part, i)
            }
            val chosen = following?.geometry ?: shown.geometry.getOrNull(m.chosen)
            if (chosen != null) {
                val stops = m.stops
                val legs = chosen.legStarts
                stops.forEachIndexed { i, stop ->
                    if (stop == null || chosen.points.isEmpty() || following != null) return@forEachIndexed
                    val legIndex = minOf(i, legs.size - 1).coerceAtLeast(0)
                    val start = legs.getOrNull(legIndex) ?: 0
                    val end = legs.getOrNull(legIndex + 1)?.minus(1) ?: (chosen.points.size - 1)
                    val roadEnd = if (i < legs.size) chosen.points[start] else chosen.points[end]
                    val here = LatLon(stop.lat, stop.lon)
                    if (metres(here, roadEnd) > 8) features += line(listOf(here, roadEnd), "access")
                }
                val r = chosen.route
                for (c in r.avoidedClosures + r.crossedClosures) {
                    if (c.line.size > 1) features += line(c.line.map { LatLon(it[1], it[0]) }, "closed")
                }
            }
        }
        s.getSourceAs<GeoJsonSource>(LINES)?.setGeoJson(collection(features))

        // The step in view (from the list) or being followed.
        val here = ArrayList<JsonObject>()
        val g: RouteGeometry? = following?.geometry ?: m.geometry
        val stepIndex = following?.progress?.step ?: m.highlighted
        if (g != null && stepIndex != null && shown != null) {
            g.steps.getOrNull(stepIndex)?.let { st ->
                val from = (g.legStarts.getOrElse(st.leg) { 0 } + st.step.at).coerceIn(0, g.points.size - 1)
                val next = g.steps.getOrNull(stepIndex + 1)
                val to = next?.let { (g.legStarts.getOrElse(it.leg) { 0 } + it.step.at).coerceIn(0, g.points.size - 1) } ?: (g.points.size - 1)
                if (to > from) here += line(g.points.subList(from, to + 1), "part")
                if (following == null) here += point(st.step.lat, st.step.lon)
            }
        }
        s.getSourceAs<GeoJsonSource>(HERE)?.setGeoJson(collection(here))

        val pins = if (m.open || following != null) m.stops.mapIndexedNotNull { i, st ->
            st?.let { point(it.lat, it.lon, ('A' + i.coerceAtMost(25)).toString()) }
        } else emptyList()
        s.getSourceAs<GeoJsonSource>(STOPS)?.setGeoJson(collection(pins))
        s.getSourceAs<GeoJsonSource>(PIN)?.setGeoJson(collection(listOfNotNull(pin()?.let { (lat, lon) -> point(lat, lon) })))
    }

    /** The chosen transit trip: each leg's own stretch, rides in their colour with their stops. */
    private fun tripFeatures(g: RouteGeometry): List<JsonObject> {
        val out = ArrayList<JsonObject>()
        val legs = g.route.legs
        legs.forEachIndexed { i, leg ->
            val from = g.legStarts.getOrElse(i) { 0 }
            val to = (g.legStarts.getOrNull(i + 1) ?: g.points.size) - 1
            if (to <= from) return@forEachIndexed
            val path = g.points.subList(from, to + 1)
            val ride = leg.ride
            if (ride == null) {
                out += line(path, "foot")
            } else {
                val color = app.openplaces.data.TransitText.color(ride.route.color, app.openplaces.data.TransitText.kind(ride.route.kind).color)
                out += buildJsonObject {
                    put("type", "Feature")
                    putJsonObject("properties") { put("part", "ride"); put("color", color) }
                    putJsonObject("geometry") { put("type", "LineString"); put("coordinates", coords(path)) }
                }
                for ((call, end) in ride.between.map { it to false } + listOf(ride.from to true, ride.to to true)) {
                    out += buildJsonObject {
                        put("type", "Feature")
                        putJsonObject("properties") { put("color", color); put("end", end) }
                        putJsonObject("geometry") {
                            put("type", "Point")
                            put("coordinates", JsonArray(listOf(JsonPrimitive(call.stop.lon), JsonPrimitive(call.stop.lat))))
                        }
                    }
                }
            }
        }
        return out
    }

    /** A tap on another route chooses it (places under the finger win before this). */
    override fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean {
        val m = model()
        if (!m.open || m.following != null || m.mode == "transit") return false
        val f = map.queryRenderedFeatures(RectF(at.x - reachPx, at.y - reachPx, at.x + reachPx, at.y + reachPx), "$ID-other").firstOrNull() ?: return false
        val i = f.getNumberProperty("i")?.toInt() ?: return false
        m.choose(i)
        return true
    }

    companion object {
        const val ID = "directions"
        private const val LINES = ID
        private const val HERE = "$ID-here-src"
        private const val STOPS = "$ID-stops-src"
        private const val PIN = "$ID-address-src"

        /** A red map pin, 28 × 38 dp, its point at the bottom. */
        private fun addressPin(density: Float): Bitmap {
            val w = 28f
            val h = 38f
            val bmp = Bitmap.createBitmap((w * density).toInt(), (h * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            val path = android.graphics.Path().apply {
                addCircle(w / 2, 13f, 11.5f, android.graphics.Path.Direction.CW)
                moveTo(w / 2 - 8, 19f); lineTo(w / 2, h - 1); lineTo(w / 2 + 8, 19f); close()
            }
            p.color = android.graphics.Color.WHITE; p.style = Paint.Style.STROKE; p.strokeWidth = 3f
            c.drawPath(path, p)
            p.style = Paint.Style.FILL; p.color = android.graphics.Color.parseColor("#DC2626")
            c.drawPath(path, p)
            p.color = android.graphics.Color.WHITE
            c.drawCircle(w / 2, 13f, 4.5f, p)
            return bmp
        }
        private const val BLUE = "#1D4ED8"

        private fun coords(points: List<LatLon>) = JsonArray(points.map { JsonArray(listOf(JsonPrimitive(it.lon), JsonPrimitive(it.lat))) })

        private fun line(points: List<LatLon>, part: String, i: Int? = null) = buildJsonObject {
            put("type", "Feature")
            putJsonObject("properties") {
                put("part", part)
                i?.let { put("i", it) }
            }
            putJsonObject("geometry") {
                put("type", "LineString")
                put("coordinates", coords(points))
            }
        }

        private fun point(lat: Double, lon: Double, letter: String? = null) = buildJsonObject {
            put("type", "Feature")
            putJsonObject("properties") { letter?.let { put("letter", it) } }
            putJsonObject("geometry") {
                put("type", "Point")
                put("coordinates", JsonArray(listOf(JsonPrimitive(lon), JsonPrimitive(lat))))
            }
        }

        private fun collection(features: List<JsonObject>) = buildJsonObject {
            put("type", "FeatureCollection")
            putJsonArray("features") { features.forEach { add(it) } }
        }.toString()

        /** A lettered pin, 26 × 34 dp, its point at the bottom. */
        private fun pin(letter: Char, density: Float): Bitmap {
            val w = 26f
            val h = 34f
            val bmp = Bitmap.createBitmap((w * density).toInt(), (h * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            val path = android.graphics.Path().apply {
                addCircle(w / 2, 13f, 12f, android.graphics.Path.Direction.CW)
                moveTo(w / 2 - 7, 21f); lineTo(w / 2, h - 1); lineTo(w / 2 + 7, 21f); close()
            }
            p.color = android.graphics.Color.WHITE
            p.style = Paint.Style.STROKE; p.strokeWidth = 3f
            c.drawPath(path, p)
            p.style = Paint.Style.FILL; p.color = android.graphics.Color.parseColor(BLUE)
            c.drawPath(path, p)
            p.color = android.graphics.Color.WHITE
            p.textSize = 13f; p.typeface = Typeface.DEFAULT_BOLD; p.textAlign = Paint.Align.CENTER
            c.drawText(letter.toString(), w / 2, 13f - (p.descent() + p.ascent()) / 2, p)
            return bmp
        }
    }
}
