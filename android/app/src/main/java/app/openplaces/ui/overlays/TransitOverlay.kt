package app.openplaces.ui.overlays

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PointF
import android.graphics.RectF
import android.graphics.Typeface
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import app.openplaces.ui.DetailSheet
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
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.BikeLanes
import app.openplaces.data.Departure
import app.openplaces.data.PlaceLinksText
import app.openplaces.data.RouteDetails
import app.openplaces.data.ServerEvent
import app.openplaces.data.StopDetails
import app.openplaces.data.TransitAlert
import app.openplaces.data.TransitFeed
import app.openplaces.data.TransitInfo
import app.openplaces.data.TransitRoute
import app.openplaces.data.TransitStop
import app.openplaces.data.TransitText
import app.openplaces.data.TransitVehicle
import app.openplaces.data.TransitView
import app.openplaces.data.TripDetails
import app.openplaces.data.Bbox
import app.openplaces.ui.CameraCommand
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
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.MapView
import org.maplibre.android.maps.Style
import org.maplibre.android.style.expressions.Expression
import org.maplibre.android.style.layers.CircleLayer
import org.maplibre.android.style.layers.Layer
import org.maplibre.android.style.layers.LineLayer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.GeoJsonSource
import org.maplibre.android.style.sources.TileSet
import org.maplibre.android.style.sources.VectorSource
import java.time.Instant
import java.time.OffsetDateTime
import java.time.ZoneId

/**
 * Public transit (mirrors layers/transit.js): lines from vector tiles, side by side by `slot`,
 * with route signs; stops on top; live vehicles through `POST /transit/view` and the `transit`
 * event on the app's one `/events` stream (`bbox: null` when off or in the background); sheets
 * for a stop (departures), a route (its course) and a trip. Nothing is stored on the phone.
 */
class TransitOverlay(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val serverUrl: () -> String?,
    private val clientId: String,
    private val hiddenStore: Pair<() -> Set<String>, (Set<String>) -> Unit>,
    private val camera: (CameraCommand) -> Unit,
    /** A stop, line or run opened from scratch: other details close. */
    private val onOpen: () -> Unit,
) : MapOverlay {
    override val id = ID
    override val label = "Public transit"
    override var note by mutableStateOf<String?>(null); private set
    override val credit
        get() = info?.takeIf { on && it.feeds.isNotEmpty() }?.let { i ->
            OverlayCredit(
                listOf("Timetables and live data from the agencies, found through the " to null, "Mobility Database" to "https://mobilitydatabase.org/", ": " to null) +
                    TransitText.agencies(i.feeds).flatMapIndexed { n, a -> listOfNotNull(if (n > 0) ", " to null else null, a) },
            )
        }

    private var info by mutableStateOf<TransitInfo?>(null)
    private var infoFor: ApiClient? = null
    private var view by mutableStateOf<TransitView?>(null)
    private var hidden by mutableStateOf(hiddenStore.first())
    private var trail by mutableStateOf<List<Panel>>(emptyList())

    /** What a sheet shows; [data] fills in once loaded. */
    private sealed interface Panel {
        val feed: String
        data class Stop(override val feed: String, val stop: String, val data: StopDetails? = null, val error: String? = null) : Panel
        data class Route(override val feed: String, val route: String, val data: RouteDetails? = null, val error: String? = null) : Panel
        data class Trip(
            override val feed: String, val trip: String?, val date: String?, val start: String?, val vehicle: TransitVehicle? = null,
            val data: TripDetails? = null, val error: String? = null, val loaded: Boolean = false,
        ) : Panel
    }

    private var on = false
    private var watching = false
    private var style: Style? = null
    private var ctx: OverlayContext? = null
    private var viewport: Viewport? = null
    private var request: Job? = null
    private var panelJob: Job? = null
    private var listening: MapView? = null
    /** The stop list last asked again because it ran out: never twice for the same list. */
    private var askedAgain: StopDetails? = null
    private val layerIds = ArrayList<String>()
    private val bitmaps = HashMap<String, Bitmap>()

    override fun detach() { style = null; ctx = null; listening = null }

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        this.ctx = ctx
        if (listening !== ctx.mapView) {
            listening = ctx.mapView
            // Route signs are painted when the map first needs them: tiles only say what is on them.
            ctx.mapView.addOnStyleImageMissingListener { imageId ->
                if (imageId.startsWith("$ID-sign|")) this.style?.addImage(imageId, bitmaps.getOrPut(imageId) { signFromId(imageId, ctx.density) })
            }
        }
        info?.let { addLayers(style, ctx, it) }
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        this.style = style
        if (visible) {
            if (info == null || infoFor !== api()) fetchInfo() else { ctx?.let { addLayers(style, it, info!!) }; apply(); look() }
        } else {
            apply()
            stop()
            view = null
            note = null
            closeSheet()
            drawVehicles()
        }
    }

    private fun fetchInfo() {
        val client = api() ?: return
        scope.launch {
            try {
                val i = client.transitInfo()
                info = i
                infoFor = client
                note = null
                val s = style
                val c = ctx
                if (s != null && c != null) addLayers(s, c, i)
                apply()
                look()
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                note = if (e is ApiException.Offline) "Public transit needs a connection." else "Couldn't load public transit: " + MainViewModel.userMessage(e)
            }
        }
    }

    // ---- map layers

    private fun addLayers(style: Style, ctx: OverlayContext, i: TransitInfo) {
        if (i.feeds.isEmpty() || style.getSource(ID) != null) return
        val server = serverUrl() ?: return
        layerIds.clear()
        for (k in TransitText.KINDS) {
            style.addImage("$ID-badge-${k.id}", bitmaps.getOrPut("badge-${k.id}") { badge(k.id, ctx.density) })
            style.addImage("$ID-bead-${k.id}", bitmaps.getOrPut("bead-${k.id}") { bead(k.id, ctx.density) })
        }
        style.addImage("$ID-arrow", bitmaps.getOrPut("arrow") { arrow(ctx.density) })
        style.addSource(VectorSource(ID, TileSet("2.1.0", BikeLanes.tileUrl(server, i.tiles)).apply {
            setMinZoom(i.minZoom)
            setMaxZoom(i.maxZoom)
        }))
        style.addSource(GeoJsonSource(COURSE))
        style.addSource(GeoJsonSource(VEHICLES))
        val names = ctx.underNames(style)
        fun under(l: Layer) { layerIds += l.id; l.setProperties(PropertyFactory.visibility(Property.NONE)); style.addLayerBelow(l, names) }
        fun belowPlaces(l: Layer) { layerIds += l.id; l.setProperties(PropertyFactory.visibility(Property.NONE)); ctx.addBelow(style, l) }
        fun top(l: Layer) { layerIds += l.id; l.setProperties(PropertyFactory.visibility(Property.NONE)); ctx.addOnTop(style, l) }

        // Lines lie under the base map's names; slot counts half lines to the side, so the
        // lines of one street lie next to each other.
        for (edge in listOf(true, false)) for (k in TransitText.KINDS.reversed()) {
            val w = TransitText.widths(k.width)
            val width = Expression.interpolate(Expression.exponential(1.3f), Expression.zoom(),
                *w.map { (z, v) -> Expression.stop(z, if (edge) v + 1.6f else v) }.toTypedArray())
            val offset = Expression.interpolate(Expression.exponential(1.3f), Expression.zoom(),
                *w.map { (z, v) -> Expression.stop(z, Expression.product(Expression.get("slot"), Expression.literal(v * 1.12f / 2))) }.toTypedArray())
            under(LineLayer("$ID-${if (edge) "edge" else "line"}-${k.id}", ID).withSourceLayer("lines").withFilter(
                Expression.eq(Expression.get("kind"), Expression.literal(k.id)),
            ).withProperties(
                PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND), PropertyFactory.lineCap(Property.LINE_CAP_ROUND),
                PropertyFactory.lineColor(if (edge) Expression.color(android.graphics.Color.WHITE) else Expression.toColor(Expression.get("color"))),
                PropertyFactory.lineOffset(offset), PropertyFactory.lineWidth(width),
            ).apply { if (edge) setProperties(PropertyFactory.lineOpacity(0.75f)); minZoom = 8f })
        }
        under(LineLayer("$ID-course-edge", COURSE).withFilter(Expression.eq(Expression.geometryType(), Expression.literal("LineString"))).withProperties(
            PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND), PropertyFactory.lineCap(Property.LINE_CAP_ROUND), PropertyFactory.lineColor("#FFFFFF"), PropertyFactory.lineWidth(10f),
        ))
        under(LineLayer("$ID-course", COURSE).withFilter(Expression.eq(Expression.geometryType(), Expression.literal("LineString"))).withProperties(
            PropertyFactory.lineJoin(Property.LINE_JOIN_ROUND), PropertyFactory.lineCap(Property.LINE_CAP_ROUND),
            PropertyFactory.lineColor(Expression.toColor(Expression.get("color"))), PropertyFactory.lineWidth(6f),
        ))
        belowPlaces(CircleLayer("$ID-course-stops", COURSE).withFilter(Expression.all(
            Expression.eq(Expression.geometryType(), Expression.literal("Point")), Expression.not(Expression.has("chosen")),
        )).withProperties(
            PropertyFactory.circleRadius(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(10, 2.2f), Expression.stop(14, 4.5f), Expression.stop(17, 6.5f))),
            PropertyFactory.circleColor("#FFFFFF"), PropertyFactory.circleStrokeColor(Expression.toColor(Expression.get("color"))), PropertyFactory.circleStrokeWidth(2f),
        ).apply { minZoom = 10f })
        belowPlaces(CircleLayer("$ID-chosen", COURSE).withFilter(Expression.has("chosen")).withProperties(
            PropertyFactory.circleRadius(15f), PropertyFactory.circleColor("#DC2626"), PropertyFactory.circleOpacity(0.22f),
            PropertyFactory.circleStrokeColor("#DC2626"), PropertyFactory.circleStrokeWidth(2f),
        ))
        for (k in TransitText.KINDS.reversed()) {
            belowPlaces(SymbolLayer("$ID-signs-${k.id}", ID).withSourceLayer("lines").withFilter(
                Expression.all(Expression.eq(Expression.get("kind"), Expression.literal(k.id)), Expression.has("label")),
            ).withProperties(
                PropertyFactory.symbolPlacement(Property.SYMBOL_PLACEMENT_LINE), PropertyFactory.symbolSpacing(260f),
                PropertyFactory.iconImage(Expression.concat(Expression.literal("$ID-sign|"), Expression.get("color"), Expression.literal("|"), Expression.get("text"), Expression.literal("|"), Expression.get("label"))),
                PropertyFactory.iconRotationAlignment(Property.ICON_ROTATION_ALIGNMENT_VIEWPORT), PropertyFactory.iconPadding(6f),
            ).apply { minZoom = 8f })
            // Stops on top; place names make room for them.
            val big = TransitText.stopZoom(k.id)
            if (big > 14f) top(SymbolLayer("$ID-beads-${k.id}", ID).withSourceLayer("stops").withFilter(Expression.eq(Expression.get("kind"), Expression.literal(k.id))).withProperties(
                PropertyFactory.iconImage("$ID-bead-${k.id}"), PropertyFactory.iconAllowOverlap(true), PropertyFactory.iconPadding(0f),
            ).apply { minZoom = 14f; maxZoom = big })
            top(SymbolLayer("$ID-stops-${k.id}", ID).withSourceLayer("stops").withFilter(Expression.eq(Expression.get("kind"), Expression.literal(k.id))).withProperties(
                PropertyFactory.iconImage("$ID-badge-${k.id}"),
                PropertyFactory.iconSize(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(11, 0.7f), Expression.stop(14, 1f))),
                PropertyFactory.iconAllowOverlap(true), PropertyFactory.iconPadding(1f),
                PropertyFactory.textField(Expression.step(Expression.zoom(), Expression.literal(""), Expression.stop(if (big < 14f) 13 else 17, Expression.get("name")))),
                PropertyFactory.textFont(ctx.font), PropertyFactory.textSize(11.5f), PropertyFactory.textOptional(true),
                PropertyFactory.textAnchor(Property.TEXT_ANCHOR_TOP), PropertyFactory.textOffset(arrayOf(0f, 0.95f)), PropertyFactory.textMaxWidth(9f),
                PropertyFactory.textColor(k.color), PropertyFactory.textHaloColor("#FFFFFF"), PropertyFactory.textHaloWidth(1.6f),
            ).apply { minZoom = big })
        }
        // Zoomed out, vehicles give way to each other instead of piling up (the most prominent kind
        // wins); from zoom 15 every one shows, with its direction arrow.
        top(SymbolLayer("$VEHICLE_SIGNS-far", VEHICLES).withProperties(
            PropertyFactory.iconImage(Expression.get("image")),
            PropertyFactory.iconSize(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(11, 0.6f), Expression.stop(14, 1f))),
            PropertyFactory.iconAllowOverlap(false), PropertyFactory.iconPadding(1f), PropertyFactory.symbolSortKey(Expression.get("rank")),
        ).apply { maxZoom = 15f })
        top(SymbolLayer("$ID-arrows", VEHICLES).withFilter(Expression.has("bearing")).withProperties(
            PropertyFactory.iconImage("$ID-arrow"),
            PropertyFactory.iconSize(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(11, 0.6f), Expression.stop(14, 1f))),
            PropertyFactory.iconRotate(Expression.get("bearing")), PropertyFactory.iconRotationAlignment(Property.ICON_ROTATION_ALIGNMENT_MAP),
            PropertyFactory.iconAllowOverlap(true), PropertyFactory.iconIgnorePlacement(true),
        ).apply { minZoom = 15f })
        top(SymbolLayer(VEHICLE_SIGNS, VEHICLES).withProperties(
            PropertyFactory.iconImage(Expression.get("image")),
            PropertyFactory.iconSize(Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(11, 0.6f), Expression.stop(14, 1f))),
            PropertyFactory.iconAllowOverlap(true), PropertyFactory.iconPadding(0f), PropertyFactory.symbolSortKey(Expression.get("rank")),
        ).apply { minZoom = 15f })
        drawCourse()
        drawVehicles()
    }

    private fun kindOf(layerId: String) = TransitText.KINDS.firstOrNull { layerId.endsWith("-${it.id}") }?.id

    private fun apply() {
        val s = style ?: return
        for (l in layerIds) {
            val visible = on && kindOf(l)?.let { it !in hidden } != false
            s.getLayer(l)?.setProperties(PropertyFactory.visibility(if (visible) Property.VISIBLE else Property.NONE))
        }
    }

    private fun setHidden(kind: String, hide: Boolean) {
        hidden = if (hide) hidden + kind else hidden - kind
        hiddenStore.second(hidden)
        apply()
        drawVehicles()
    }

    private fun drawVehicles() {
        val s = style ?: return
        val density = ctx?.density ?: return
        val list = view?.vehicles.orEmpty().filter { on && it.kind !in hidden }
        val features = list.map { v ->
            val text = TransitText.signText(v.line.ifBlank { v.route ?: v.id })
            val color = TransitText.color(v.color, TransitText.kind(v.kind).color)
            val ink = TransitText.color(v.textColor, "#FFFFFF")
            val imageId = "$ID-vehicle|$color|$ink|$text|${if (v.estimated) "about" else ""}"
            if (s.getImage(imageId) == null) s.addImage(imageId, bitmaps.getOrPut(imageId) { sign(color, ink, text, 12f, density, dashed = v.estimated) })
            buildJsonObject {
                put("type", "Feature")
                putJsonObject("geometry") {
                    put("type", "Point")
                    put("coordinates", JsonArray(listOf(JsonPrimitive(v.lon), JsonPrimitive(v.lat))))
                }
                putJsonObject("properties") {
                    put("image", imageId)
                    put("rank", -TransitText.KINDS.indexOfFirst { it.id == v.kind })
                    put("key", "${v.feed}|${v.id}")
                    v.bearing?.let { put("bearing", it) }
                }
            }
        }
        s.getSourceAs<GeoJsonSource>(VEHICLES)?.setGeoJson(collection(features))
    }

    /** The open route's course or trip's stops, and the chosen stop or vehicle. */
    private fun drawCourse() {
        val s = style ?: return
        val features = ArrayList<JsonObject>()
        val p = trail.lastOrNull()
        val color: String
        val lines: List<List<List<Double>>>
        val stops: List<TransitStop>
        var chosen: Pair<Double, Double>? = null
        when (p) {
            is Panel.Route -> {
                color = p.data?.route?.color ?: "#DC2626"
                lines = p.data?.lines.orEmpty()
                stops = p.data?.directions?.take(2)?.flatMap { it.stops }.orEmpty()
            }
            is Panel.Trip -> {
                color = p.data?.route?.color ?: p.vehicle?.color ?: "#DC2626"
                lines = emptyList()
                stops = p.data?.calls?.map { it.stop }.orEmpty()
                p.vehicle?.let { chosen = it.lat to it.lon }
            }
            is Panel.Stop -> {
                color = "#DC2626"; lines = emptyList(); stops = emptyList()
                p.data?.stop?.let { chosen = it.lat to it.lon }
            }
            null -> { color = "#DC2626"; lines = emptyList(); stops = emptyList() }
        }
        val c = TransitText.color(color, "#DC2626")
        for (l in lines) features += feature("LineString", JsonArray(l.map { JsonArray(listOf(JsonPrimitive(it.getOrElse(0) { 0.0 }), JsonPrimitive(it.getOrElse(1) { 0.0 }))) }), c)
        for (st in stops) features += feature("Point", JsonArray(listOf(JsonPrimitive(st.lon), JsonPrimitive(st.lat))), c)
        chosen?.let { (lat, lon) -> features += feature("Point", JsonArray(listOf(JsonPrimitive(lon), JsonPrimitive(lat))), c, chosen = true) }
        s.getSourceAs<GeoJsonSource>(COURSE)?.setGeoJson(collection(features))
    }

    // ---- asking and listening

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
            ServerEvent.Connected -> look()
            is ServerEvent.Transit -> if (event.changed) {
                look()
                trail.lastOrNull()?.let { if (it.feed in event.feeds) load(it) }
            }
            else -> Unit
        }
    }

    private fun look() {
        val i = info ?: return
        val client = api() ?: return
        if (!on || i.feeds.isEmpty()) return
        val vp = viewport ?: return
        request?.cancel()
        val box = TransitText.viewBox(vp.boxes, vp.zoom)
        if (i.feeds.none { it.realtime } || box == null) {
            stop()
            view = null
            drawVehicles()
            return
        }
        watching = true
        val open = listOfNotNull(trail.lastOrNull()?.feed)
        request = scope.launch {
            try {
                view = client.transitView(clientId, box, vp.zoom, open)
                note = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                note = if (e is ApiException.Offline) "Public transit needs a connection." else "Couldn't load live positions: " + MainViewModel.userMessage(e)
                if (e is ApiException.Offline) view = null
            }
            drawVehicles()
        }
    }

    private fun stop() {
        request?.cancel()
        if (!watching) return
        watching = false
        val client = api() ?: return
        scope.launch { runCatching { client.transitView(clientId, null, 0.0) } }
    }

    // ---- taps and sheets

    override fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean {
        if (!on || info?.feeds.isNullOrEmpty()) return false
        val box = RectF(at.x - reachPx, at.y - reachPx, at.x + reachPx, at.y + reachPx)
        map.queryRenderedFeatures(box, VEHICLE_SIGNS, "$VEHICLE_SIGNS-far").firstOrNull()?.getStringProperty("key")?.let { key ->
            view?.vehicles?.firstOrNull { "${it.feed}|${it.id}" == key }?.let { v ->
                open(Panel.Trip(v.feed, v.trip, v.date, v.start, vehicle = v), first = true)
                return true
            }
        }
        val stopLayers = layerIds.filter { it.startsWith("$ID-stops-") || it.startsWith("$ID-beads-") }
        val f = map.queryRenderedFeatures(box, *stopLayers.toTypedArray()).firstOrNull() ?: return false
        val feed = f.getStringProperty("feed") ?: return false
        val stopId = f.getStringProperty("stop") ?: return false
        open(Panel.Stop(feed, stopId), first = true)
        return true
    }

    /** Whether this server has timetables (asked once; the search asks nothing without them). */
    suspend fun hasFeeds(): Boolean {
        val client = api() ?: return false
        if (info != null && infoFor === client) return info!!.feeds.isNotEmpty()
        return try {
            val i = client.transitInfo()
            info = i
            infoFor = client
            i.feeds.isNotEmpty()
        } catch (e: CancellationException) {
            throw e
        } catch (e: ApiException) {
            false
        }
    }

    /** A route's sheet and course, from the search. */
    fun openRoute(feed: String, route: String) = open(Panel.Route(feed, route), first = true)

    /** A stop's sheet, from elsewhere (e.g. a transit trip in directions). */
    fun openStop(feed: String, stop: String) = open(Panel.Stop(feed, stop), first = true)

    /** A run's sheet, from elsewhere. */
    fun openTrip(feed: String, trip: String?, date: String?, start: String?) = open(Panel.Trip(feed, trip, date, start), first = true)

    private fun open(p: Panel, first: Boolean) {
        val before = trail.lastOrNull()?.feed
        if (first) onOpen()
        trail = if (first) listOf(p) else trail + p
        load(p)
        drawCourse()
        if (before != p.feed) look() // follow this feed's live data even when it is elsewhere
    }

    private fun back() {
        trail = trail.dropLast(1)
        trail.lastOrNull()?.let { load(it) }
        drawCourse()
    }

    /** A stop, line or run is open. */
    override val showing get() = trail.isNotEmpty()

    override fun closeSheet() {
        panelJob?.cancel()
        val had = trail.isNotEmpty()
        trail = emptyList()
        drawCourse()
        if (had) look()
    }

    private fun replaceTop(p: Panel) {
        if (trail.isEmpty()) return
        trail = trail.dropLast(1) + p
        drawCourse()
    }

    private fun load(p: Panel) {
        val client = api() ?: return
        panelJob?.cancel()
        panelJob = scope.launch {
            try {
                when (p) {
                    is Panel.Stop -> replaceTop(p.copy(data = client.transitStop(p.feed, p.stop), error = null))
                    is Panel.Route -> {
                        val fresh = p.data == null
                        val d = client.transitRoute(p.feed, p.route)
                        replaceTop(p.copy(data = d, error = null))
                        if (fresh) fit(d.lines.flatten())
                    }
                    is Panel.Trip -> {
                        val v = p.vehicle?.let { old -> view?.vehicles?.firstOrNull { it.feed == old.feed && it.id == old.id } ?: old }
                        val trip = v?.trip ?: p.trip
                        val d = trip?.let {
                            try {
                                client.transitTrip(p.feed, it, v?.date ?: p.date, v?.start ?: p.start)
                            } catch (e: ApiException.NotFound) {
                                null
                            }
                        }
                        replaceTop(p.copy(vehicle = v, data = d, loaded = true, error = null))
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                val message = when (e) {
                    is ApiException.NotFound -> "The timetable doesn't have this (any more)."
                    is ApiException.Offline -> "Public transit needs a connection."
                    else -> MainViewModel.userMessage(e)
                }
                replaceTop(when (p) {
                    is Panel.Stop -> p.copy(error = message)
                    is Panel.Route -> p.copy(error = message)
                    is Panel.Trip -> p.copy(error = message, loaded = true)
                })
            }
        }
    }

    private fun fit(points: List<List<Double>>) {
        if (points.isEmpty()) return
        val lons = points.map { it.getOrElse(0) { 0.0 } }
        val lats = points.map { it.getOrElse(1) { 0.0 } }
        camera(CameraCommand.Fit(Bbox(lons.min(), lats.min(), lons.max(), lats.max())))
    }

    // ---- the Layers sheet

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    override fun Legend() {
        val i = info
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            when {
                i == null -> Text(note ?: "Loading\u2026", style = MaterialTheme.typography.bodySmall)
                i.feeds.isEmpty() -> Text("No timetables yet. The server's owner adds them with \u201copenplaces transit\u201d.", style = MaterialTheme.typography.bodySmall)
                else -> {
                    FlowRow {
                        for (k in TransitText.KINDS.filter { k -> i.feeds.any { k.id in it.kinds } }) {
                            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.clickable { setHidden(k.id, k.id !in hidden) }) {
                                Checkbox(checked = k.id !in hidden, onCheckedChange = { setHidden(k.id, !it) })
                                Box(Modifier.size(10.dp).background(Color(android.graphics.Color.parseColor(k.color)), CircleShape))
                                Spacer(Modifier.width(4.dp))
                                Text(k.label, style = MaterialTheme.typography.bodySmall)
                                Spacer(Modifier.width(8.dp))
                            }
                        }
                    }
                    val v = view
                    val status = when {
                        v == null -> null
                        v.loading -> "Fetching live positions\u2026"
                        v.feeds.isEmpty() -> "No live positions here."
                        else -> "${v.vehicles.count { it.kind !in hidden }} on the move here" + (if ((viewport?.zoom ?: 20.0) < 13) "; zoom in for buses" else "") +
                            if (v.vehicles.any { it.estimated && it.kind !in hidden }) ". Dashed signs: estimated positions" else ""
                    }
                    status?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                    var expanded by remember { mutableStateOf(false) }
                    TextButton(onClick = { expanded = !expanded }) { Text("${i.feeds.size} timetable${if (i.feeds.size == 1) "" else "s"}") }
                    if (expanded) {
                        for (f in i.feeds) {
                            Text(TransitText.feedLine(f), style = MaterialTheme.typography.bodySmall,
                                color = if (f.over) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface)
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                f.url?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { u -> Link("website", u) }
                                f.licence?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { u -> Spacer(Modifier.width(8.dp)); Link("terms", u) }
                            }
                        }
                    }
                }
            }
        }
    }

    @Composable
    private fun Link(text: String, url: String) {
        val context = LocalContext.current
        Text(text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary,
            textDecoration = TextDecoration.Underline, modifier = Modifier.clickable { Intents.openWeb(context, url) }.minimumInteractiveComponentSize())
    }

    // ---- sheets

    @OptIn(ExperimentalMaterial3Api::class)
    @Composable
    override fun Content() {
        val p = trail.lastOrNull() ?: return
        // The tick only counts the minutes down, while the app is in front. A stop is asked
        // again once when its list runs out; otherwise news comes with the `transit` event.
        var now by remember { mutableStateOf(Instant.now()) }
        val lifecycle = LocalLifecycleOwner.current
        LaunchedEffect(p::class, p.feed, lifecycle) {
            lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
                while (true) {
                    now = Instant.now()
                    val s = trail.lastOrNull() as? Panel.Stop
                    val d = s?.data
                    if (d != null && TransitText.askAgain(d, askedAgain, now)) {
                        askedAgain = d
                        load(s)
                    }
                    delay(20_000)
                }
            }
        }
        val title = when (p) {
            is Panel.Stop -> p.data?.stop?.name
            is Panel.Route -> p.data?.route?.let { listOfNotNull(it.sign, it.long).distinct().joinToString(" ") }
            is Panel.Trip -> listOfNotNull(p.data?.route?.sign ?: p.vehicle?.line, (p.data?.headsign ?: p.vehicle?.headsign)?.let { "to $it" }).joinToString(" ")
        }
        val key = when (p) {
            is Panel.Stop -> "stop ${p.stop}"
            is Panel.Route -> "route ${p.route}"
            is Panel.Trip -> "trip ${p.trip} ${p.date} ${p.start}"
        }
        // Back goes to the stop or line this was opened from; the ✕ closes all.
        DetailSheet(title ?: "Loading\u2026", key = "${p.feed} $key", onClose = ::closeSheet, onBack = { if (trail.size > 1) back() else closeSheet() }, padded = true) {
            if (trail.size > 1) item {
                IconButton(onClick = ::back, modifier = Modifier.padding(start = 4.dp)) {
                    Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back")
                }
            }
            when (p) {
                is Panel.Stop -> stopItems(p, now)
                is Panel.Route -> routeItems(p)
                is Panel.Trip -> tripItems(p, now)
            }
        }
    }

    private fun LazyListScope.loadingOr(error: String?) {
        item { Text(error ?: "Loading\u2026", style = MaterialTheme.typography.bodyMedium, color = if (error != null) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface) }
    }

    private fun LazyListScope.stopItems(p: Panel.Stop, now: Instant) {
        val d = p.data ?: return loadingOr(p.error)
        item {
            Text(d.stop.name, style = MaterialTheme.typography.titleLarge)
            val sub = listOfNotNull(
                d.stop.code?.let { "Stop $it" }, d.stop.platforms?.takeIf { it > 1 }?.let { "$it platforms" },
                when (d.stop.wheelchair) { true -> "step-free"; false -> "not step-free"; null -> null },
            ).joinToString(" · ")
            if (sub.isNotEmpty()) Text(sub, style = MaterialTheme.typography.bodySmall)
        }
        item { Signs(d.routes) { r -> open(Panel.Route(r.feed, r.id), first = false) } }
        alertItems(d.alerts)
        TransitText.zoneNote(d.timezone, now)?.let { z -> item { Text(z, style = MaterialTheme.typography.bodySmall) } }
        val rows = d.departures.mapNotNull { dep -> TransitText.departureLine(dep, now, d.timezone)?.let { dep to it } }
        if (rows.isEmpty()) {
            item { Text(TransitText.noDepartures(d.source), style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(vertical = 8.dp)) }
        } else {
            items(rows) { (dep, line) -> DepartureRow(dep, line) }
        }
        item { Source(d.source, d.liveAt) }
    }

    @Composable
    private fun DepartureRow(dep: Departure, line: TransitText.DepartureLine) {
        Row(
            Modifier.fillMaxWidth().clickable(enabled = dep.trip != null) {
                open(Panel.Trip(dep.route.feed, dep.trip, dep.date, dep.start), first = false)
            }.padding(vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            RouteSign(dep.route.sign, dep.route.color, dep.route.textColor, dep.route.kind)
            Spacer(Modifier.width(8.dp))
            Column(Modifier.weight(1f)) {
                Text(dep.headsign.orEmpty(), style = MaterialTheme.typography.bodyMedium)
                val extra = listOfNotNull(dep.number?.let { "No. $it" }, dep.platform).joinToString(" · ")
                if (extra.isNotEmpty()) Text(extra, style = MaterialTheme.typography.bodySmall)
            }
            Column(horizontalAlignment = Alignment.End) {
                Text(
                    line.main, fontWeight = FontWeight.Bold,
                    color = if (line.live) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                    textDecoration = if (line.gone) TextDecoration.LineThrough else null,
                )
                Text(line.sub, style = MaterialTheme.typography.labelSmall, color = if (line.gone) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        HorizontalDivider()
    }

    private fun LazyListScope.routeItems(p: Panel.Route) {
        val d = p.data ?: return loadingOr(p.error)
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                RouteSign(d.route.sign, d.route.color, d.route.textColor, d.route.kind)
                Spacer(Modifier.width(8.dp))
                Text(if (d.route.short != null) d.route.long.orEmpty() else "", style = MaterialTheme.typography.titleLarge)
            }
            Text(
                listOfNotNull(TransitText.kind(d.route.kind).label, d.agency, d.vehicles?.takeIf { it > 0 }?.let { "$it on the road" }).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall,
            )
        }
        alertItems(d.alerts)
        d.directions.forEachIndexed { i, dir ->
            item(key = "dir-$i") {
                var expanded by remember { mutableStateOf(i == 0) }
                Column {
                    TextButton(onClick = { expanded = !expanded }) { Text("To ${dir.headsign} (${dir.stops.size} stops)") }
                    if (expanded) {
                        if (dir.variants > 0) Text("The usual course; ${dir.variants} other${if (dir.variants == 1) "" else "s"} differ a little.", style = MaterialTheme.typography.bodySmall)
                        dir.stops.forEach { st ->
                            Text(st.name, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.fillMaxWidth()
                                .clickable { open(Panel.Stop(d.route.feed, st.id), first = false) }.padding(vertical = 6.dp, horizontal = 8.dp))
                        }
                    }
                }
            }
        }
        item {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                d.agencyUrl?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { Link("Agency", it) }
                d.url?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { Link("Route page", it) }
            }
            Source(d.source, null, live = false)
        }
    }

    private fun LazyListScope.tripItems(p: Panel.Trip, now: Instant) {
        if (!p.loaded) return loadingOr(p.error)
        val v = p.vehicle
        val d = p.data
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                val r = d?.route
                Box(Modifier.clickable(enabled = r != null || v?.route != null) {
                    open(Panel.Route(p.feed, r?.id ?: v?.route ?: return@clickable), first = false)
                }) {
                    RouteSign(r?.sign ?: v?.line ?: "?", r?.color ?: v?.color ?: "#475569", r?.textColor ?: v?.textColor ?: "#FFFFFF", r?.kind ?: v?.kind ?: "bus")
                }
                (d?.headsign ?: v?.headsign)?.let { Text(" to $it", style = MaterialTheme.typography.titleLarge) }
            }
            val facts = buildList {
                if (v != null) {
                    add(TransitText.kind(v.kind).vehicle + (v.label?.let { " $it" } ?: ""))
                    v.delay?.let { add(TransitText.late(it)) }
                    TransitText.occupancy(v.occupancy)?.let { add(it) }
                    if (v.estimated) add("Estimated from its next stops")
                    else v.at?.let { at -> runCatching { OffsetDateTime.parse(at).atZoneSameInstant(ZoneId.systemDefault()) }.getOrNull()?.let { add("seen %02d:%02d:%02d".format(it.hour, it.minute, it.second)) } }
                } else {
                    d?.number?.let { add("No. $it") }
                }
                if (d?.status == "cancelled") add("cancelled")
            }
            if (facts.isNotEmpty()) Text(facts.joinToString(" · "), style = MaterialTheme.typography.bodySmall)
            if (v?.estimated == true) Text(TransitText.ESTIMATED_NOTE, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (d == null) {
            item { Text(p.error ?: "The timetable here doesn't know this run, so its stops can't be listed.", style = MaterialTheme.typography.bodySmall) }
            return
        }
        alertItems(d.alerts)
        TransitText.zoneNote(d.timezone, now)?.let { z -> item { Text(z, style = MaterialTheme.typography.bodySmall) } }
        val passed = d.calls.count { it.passed }
        val folded = passed > 1 && passed < d.calls.size
        item(key = "calls") {
            var showPassed by remember { mutableStateOf(false) }
            Column {
                if (folded) TextButton(onClick = { showPassed = !showPassed }) { Text("$passed stops passed") }
                d.calls.forEachIndexed { i, c ->
                    if (folded && i < passed && !showPassed) return@forEachIndexed
                    val gone = c.skipped || d.status == "cancelled"
                    Row(Modifier.fillMaxWidth().clickable { open(Panel.Stop(p.feed, c.stop.id), first = false) }.padding(vertical = 5.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            TransitText.clock(c.expected ?: c.planned), modifier = Modifier.width(52.dp),
                            color = when { c.passed -> MaterialTheme.colorScheme.onSurfaceVariant; c.expected != null -> MaterialTheme.colorScheme.primary; else -> MaterialTheme.colorScheme.onSurface },
                            textDecoration = if (gone) TextDecoration.LineThrough else null,
                        )
                        Text(c.stop.name, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f),
                            color = if (c.passed) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface)
                        val extra = when {
                            c.skipped -> "doesn't stop"
                            c.delay != null && kotlin.math.abs(c.delay) >= 45 && !c.passed -> TransitText.late(c.delay)
                            else -> ""
                        }
                        if (extra.isNotEmpty()) Text(extra, style = MaterialTheme.typography.labelSmall)
                    }
                }
            }
        }
        item { Source(d.source, d.liveAt) }
    }

    private fun LazyListScope.alertItems(alerts: List<TransitAlert>) {
        if (alerts.isEmpty()) return
        item(key = "alerts") {
            var expanded by remember { mutableStateOf(false) }
            Column(Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.tertiaryContainer, RoundedCornerShape(12.dp)).padding(8.dp)) {
                Text(
                    "\u26a0 ${alerts.size} notice${if (alerts.size == 1) "" else "s"}: ${alerts.first().title}",
                    style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onTertiaryContainer,
                    modifier = Modifier.clickable { expanded = !expanded },
                )
                if (expanded) alerts.forEach { a ->
                    Text(a.title, fontWeight = FontWeight.SemiBold, color = MaterialTheme.colorScheme.onTertiaryContainer, modifier = Modifier.padding(top = 6.dp))
                    a.text?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onTertiaryContainer) }
                    a.url?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { Link("More", it) }
                }
            }
        }
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun Signs(routes: List<TransitRoute>, onClick: (TransitRoute) -> Unit) {
        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.padding(vertical = 8.dp)) {
            routes.forEach { r -> Box(Modifier.clickable { onClick(r) }) { RouteSign(r.sign, r.color, r.textColor, r.kind) } }
        }
    }

    @Composable
    private fun RouteSign(text: String, color: String, ink: String, kind: String) {
        Text(
            TransitText.signText(text), fontWeight = FontWeight.Bold, style = MaterialTheme.typography.labelLarge,
            color = Color(android.graphics.Color.parseColor(TransitText.color(ink, "#FFFFFF"))),
            modifier = Modifier.background(Color(android.graphics.Color.parseColor(TransitText.color(color, TransitText.kind(kind).color))), RoundedCornerShape(6.dp))
                .padding(horizontal = 7.dp, vertical = 2.dp),
        )
    }

    @Composable
    private fun Source(s: TransitFeed?, liveAt: String?, live: Boolean = true) {
        if (s == null) return
        Column(Modifier.padding(top = 12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("Timetable: ", style = MaterialTheme.typography.bodySmall)
                s.url?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { Link(s.name, it) } ?: Text(s.name, style = MaterialTheme.typography.bodySmall)
                s.licence?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { Text(" · ", style = MaterialTheme.typography.bodySmall); Link("terms", it) }
            }
            if (s.over) Text("This timetable ended on ${s.until}.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            if (live) Text(TransitText.liveNote(s, liveAt), style = MaterialTheme.typography.bodySmall)
        }
    }

    companion object {
        const val ID = "transit"
        private const val COURSE = "$ID-course-src"
        private const val VEHICLES = "$ID-vehicles-src"
        private const val VEHICLE_SIGNS = "$ID-vehicles"

        private fun feature(type: String, coordinates: JsonArray, color: String, chosen: Boolean = false) = buildJsonObject {
            put("type", "Feature")
            putJsonObject("properties") {
                put("color", color)
                if (chosen) put("chosen", true)
            }
            putJsonObject("geometry") {
                put("type", type)
                put("coordinates", coordinates)
            }
        }

        private fun collection(features: List<JsonObject>) = buildJsonObject {
            put("type", "FeatureCollection")
            putJsonArray("features") { features.forEach { add(it) } }
        }.toString()

        private fun parse(hex: String, fallback: String) = android.graphics.Color.parseColor(TransitText.color(hex, fallback))

        /** "transit-sign|#color|#text|label" from the tiles. */
        fun signFromId(id: String, density: Float): Bitmap {
            val parts = id.split("|", limit = 4)
            return sign(parts.getOrElse(1) { "#475569" }, parts.getOrElse(2) { "#FFFFFF" }, parts.getOrElse(3) { "" }, 10.5f, density)
        }

        /** A route's number on its colour, with a white rim; [dashed]: only about there (an estimated place). */
        fun sign(color: String, ink: String, text: String, size: Float, density: Float, dashed: Boolean = false): Bitmap {
            val p = Paint(Paint.ANTI_ALIAS_FLAG).apply { textSize = size; typeface = Typeface.DEFAULT_BOLD; textAlign = Paint.Align.CENTER }
            val w = maxOf(p.measureText(text) + size * 0.9f, size * 1.7f)
            val h = size * 1.55f
            val bmp = Bitmap.createBitmap(((w + 2) * density).toInt().coerceAtLeast(1), ((h + 2) * density).toInt().coerceAtLeast(1), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val fill = Paint(Paint.ANTI_ALIAS_FLAG)
            fill.color = android.graphics.Color.WHITE
            c.drawRoundRect(RectF(0f, 0f, w + 2, h + 2), h / 2.8f, h / 2.8f, fill)
            fill.color = parse(color, "#475569")
            c.drawRoundRect(RectF(1.2f, 1.2f, w + 0.8f, h + 0.8f), h / 3.2f, h / 3.2f, fill)
            if (dashed) {
                val dash = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                    style = Paint.Style.STROKE; strokeWidth = 2f; this.color = android.graphics.Color.WHITE
                    pathEffect = android.graphics.DashPathEffect(floatArrayOf(3f, 3f), 0f)
                }
                c.drawRoundRect(RectF(1.2f, 1.2f, w + 0.8f, h + 0.8f), h / 3.2f, h / 3.2f, dash)
            }
            p.color = parse(ink, "#FFFFFF")
            c.drawText(text, w / 2 + 1, h / 2 + 1 - (p.descent() + p.ascent()) / 2, p)
            return bmp
        }

        private fun glyph(c: Canvas, kind: String, s: Float) {
            val p = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                color = android.graphics.Color.WHITE; style = Paint.Style.STROKE; strokeWidth = 1.3f; strokeCap = Paint.Cap.ROUND; strokeJoin = Paint.Join.ROUND
            }
            c.save()
            c.scale(s / 12f, s / 12f)
            fun line(vararg pts: Pair<Float, Float>) = c.drawPath(Path().apply { pts.forEachIndexed { i, (x, y) -> if (i == 0) moveTo(x, y) else lineTo(x, y) } }, p)
            if (kind == "ferry") {
                line(-5f to 1f, 5f to 1f, 3.4f to 4.6f, -3.4f to 4.6f, -5f to 1f)
                line(-3f to 1f, -3f to -2f, 3f to -2f, 3f to 1f)
                line(0f to -2f, 0f to -5f)
            } else {
                c.drawRoundRect(RectF(-4f, -5f, 4f, 4.5f), 2f, 2f, p)
                line(-4f to 0.3f, 4f to 0.3f)
                val dot = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = android.graphics.Color.WHITE }
                c.drawCircle(-2f, 2.4f, 0.75f, dot); c.drawCircle(2f, 2.4f, 0.75f, dot)
                if (kind == "bus") { line(-2.6f to 4.8f, -2.6f to 5.8f); line(2.6f to 4.8f, 2.6f to 5.8f) } else { line(-2.4f to 4.8f, -3.6f to 6.4f); line(2.4f to 4.8f, 3.6f to 6.4f) }
                if (kind == "tram" || kind == "lift") line(-2f to -6.6f, 0f to -5f, 2f to -6.6f)
            }
            c.restore()
        }

        /** A stop: a rounded square in the kind's colour with its vehicle, 19 dp. */
        fun badge(kind: String, density: Float): Bitmap {
            val size = 19f
            val bmp = Bitmap.createBitmap((size * density).toInt(), (size * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            p.color = android.graphics.Color.WHITE
            c.drawRoundRect(RectF(0f, 0f, size, size), size / 3.4f, size / 3.4f, p)
            p.color = android.graphics.Color.parseColor(TransitText.kind(kind).color)
            c.drawRoundRect(RectF(1.4f, 1.4f, size - 1.4f, size - 1.4f), size / 4, size / 4, p)
            c.translate(size / 2, size / 2)
            glyph(c, kind, size * 0.62f)
            return bmp
        }

        /** A small stop at middle zooms, 10 dp. */
        fun bead(kind: String, density: Float): Bitmap {
            val bmp = Bitmap.createBitmap((10 * density).toInt(), (10 * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            p.color = android.graphics.Color.WHITE
            c.drawCircle(5f, 5f, 4.6f, p)
            p.style = Paint.Style.STROKE; p.strokeWidth = 1.8f; p.color = android.graphics.Color.parseColor(TransitText.kind(kind).color)
            c.drawCircle(5f, 5f, 3f, p)
            return bmp
        }

        /** Points out from the vehicle's middle, turned by its bearing; 52 dp square. */
        fun arrow(density: Float): Bitmap {
            val bmp = Bitmap.createBitmap((52 * density).toInt(), (52 * density).toInt(), Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            c.scale(density, density)
            val path = Path().apply { moveTo(26f, 1.5f); lineTo(32.5f, 12f); lineTo(26f, 9.4f); lineTo(19.5f, 12f); close() }
            val p = Paint(Paint.ANTI_ALIAS_FLAG)
            p.color = android.graphics.Color.WHITE; p.style = Paint.Style.STROKE; p.strokeWidth = 1.6f
            c.drawPath(path, p)
            p.style = Paint.Style.FILL; p.color = android.graphics.Color.parseColor("#111827")
            c.drawPath(path, p)
            return bmp
        }
    }
}
