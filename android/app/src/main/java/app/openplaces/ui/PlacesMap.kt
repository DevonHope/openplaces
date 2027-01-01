package app.openplaces.ui

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.view.KeyEvent
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.statusBars
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import app.openplaces.data.Bbox
import app.openplaces.data.CameraSpot
import app.openplaces.data.Look
import app.openplaces.data.LookTiles
import org.maplibre.android.style.layers.FillExtrusionLayer
import org.maplibre.android.style.layers.FillLayer
import org.maplibre.android.style.layers.HillshadeLayer
import org.maplibre.android.style.layers.LineLayer
import org.maplibre.android.style.layers.RasterLayer
import org.maplibre.android.style.sources.RasterDemSource
import org.maplibre.android.style.sources.RasterSource
import org.maplibre.android.style.sources.TileSet
import app.openplaces.data.LatLon
import app.openplaces.data.PlaceSummary
import app.openplaces.data.PlaceMarkers
import app.openplaces.data.TapSelection
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.withContext
import kotlin.math.roundToInt
import org.maplibre.android.MapLibre
import org.maplibre.android.module.http.HttpRequestUtil
import app.openplaces.data.Http
import app.openplaces.data.TileAuth
import org.maplibre.android.camera.CameraPosition
import org.maplibre.android.camera.CameraUpdateFactory
import org.maplibre.android.geometry.LatLng
import org.maplibre.android.location.LocationComponentActivationOptions
import org.maplibre.android.location.OnLocationCameraTransitionListener
import org.maplibre.android.location.modes.CameraMode
import org.maplibre.android.location.modes.RenderMode
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.MapView
import org.maplibre.android.maps.Style
import org.maplibre.android.style.expressions.Expression
import org.maplibre.android.style.layers.CircleLayer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.GeoJsonSource
import org.maplibre.geojson.Point

private const val SOURCE = "op-places-src"
private const val PLACES_ALL = "op-places-all"
private const val FOUND = "op-places-found"
private const val PLACES = "op-places"
private const val SELECTED = "op-places-selected"
private val mapHttp by lazy { Http.client.newBuilder().addInterceptor(TileAuth.interceptor).build() }

/** A finger's reach around a tap. */
private const val TAP_REACH_DP = 24f

/**
 * A MapLibre MapView that follows the screen's lifecycle (start, resume, pause, stop) and is
 * destroyed when it leaves the composition.
 */
@Composable
fun rememberLifecycleMapView(beforeDestroy: () -> Unit = {}): MapView {
    val context = LocalContext.current
    val destroying by rememberUpdatedState(beforeDestroy)
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val mapView = remember {
        MapLibre.getInstance(context.applicationContext)
        // MapLibre's own requests through our client: TileAuth adds the token for our server only.
        HttpRequestUtil.setOkHttpClient(mapHttp)
        MapView(context).apply {
            onCreate(null)
            // Enter zooms the map in. One that was pressed elsewhere, such as in the search bar, and only
            // ends here would do so too, and stop the map on its way to what was found.
            var pressed = false
            setOnKeyListener { _, key, event ->
                val enter = key == KeyEvent.KEYCODE_ENTER || key == KeyEvent.KEYCODE_NUMPAD_ENTER
                val stray = enter && event.action == KeyEvent.ACTION_UP && !pressed
                if (enter) pressed = event.action == KeyEvent.ACTION_DOWN
                stray
            }
        }
    }
    DisposableEffect(lifecycle) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_START -> mapView.onStart()
                Lifecycle.Event.ON_RESUME -> mapView.onResume()
                Lifecycle.Event.ON_PAUSE -> mapView.onPause()
                Lifecycle.Event.ON_STOP -> mapView.onStop()
                else -> Unit
            }
        }
        lifecycle.addObserver(observer)
        onDispose {
            lifecycle.removeObserver(observer)
            // Leaving the composition while started: run the remaining lifecycle calls in order.
            if (lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) mapView.onPause()
            if (lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) mapView.onStop()
            destroying()
            mapView.onDestroy()
        }
    }
    return mapView
}

/** Lets the screen ask the map for things the map owns (here: showing the user's location). */
class MapHandle {
    internal var showLocation: ((Double) -> Boolean)? = null

    /** Turns on the location puck and follows it. Returns false if the map or permission isn't ready. */
    fun showMyLocation(zoom: Double = 15.0): Boolean = showLocation?.invoke(zoom) ?: false
}

/**
 * The MapLibre map inside Compose. Every place is its own dot and name (see [PlaceMarkers]);
 * camera moves are reported once the camera is idle; taps come back as a [TapSelection.Result].
 */
@Composable
fun PlacesMap(
    /** The look to draw: its style, then its relief or imagery under the names. */
    look: Look,
    /** Read once, when the map is made. */
    initialCamera: () -> CameraSpot?,
    places: List<PlaceSummary>,
    /** Search results on the map: drawn with their own marker. */
    found: Set<Long>,
    selectedId: Long?,
    overlays: List<MapOverlay>,
    overlaysOn: Map<String, Boolean>,
    cameraCommands: Flow<CameraCommand>,
    handle: MapHandle,
    onCameraIdle: (Viewport) -> Unit,
    /** The user started to drag, zoom or turn the map (not a move of ours). */
    onGesture: () -> Unit,
    onTap: (TapSelection.Result) -> Unit,
    /** A tap that picks a directions stop takes precedence: (lat, lon, the place there). */
    onPick: (Double, Double, Long?) -> Boolean,
    /** A long press: the address of the spot. */
    onLongPress: (Double, Double) -> Unit,
    /** A tap on nothing at all (no place, no layer). True when it was used. */
    onEmptyTap: (Double, Double) -> Boolean,
    /** The base style's own credits (title, link), for the app's one credits sheet. */
    onBaseCredits: (List<Pair<String, String?>>) -> Unit,
    modifier: Modifier = Modifier,
) {
    val context = LocalContext.current
    val density = LocalDensity.current
    val idleCallback by rememberUpdatedState(onCameraIdle)
    val gestureCallback by rememberUpdatedState(onGesture)
    val tapCallback by rememberUpdatedState(onTap)
    val pickCallback by rememberUpdatedState(onPick)
    val longPressCallback by rememberUpdatedState(onLongPress)
    val emptyTapCallback by rememberUpdatedState(onEmptyTap)
    val baseCreditsCallback by rememberUpdatedState(onBaseCredits)
    val currentOverlays by rememberUpdatedState(overlays)
    var map by remember { mutableStateOf<MapLibreMap?>(null) }
    var style by remember { mutableStateOf<Style?>(null) }

    // The layers drop the style before it dies: MapLibre throws on every call to a dead one.
    val mapView = rememberLifecycleMapView(beforeDestroy = { style = null; currentOverlays.forEach { it.detach() } })
    LaunchedEffect(mapView) {
        mapView.getMapAsync { m ->
            // One credits button for everything (the screen's ⓘ): MapLibre's own ⓘ and logo are off,
            // and the base style's credits are listed in the app's sheet.
            m.uiSettings.isAttributionEnabled = false
            m.uiSettings.isLogoEnabled = false
            m.uiSettings.isRotateGesturesEnabled = true
            m.cameraPosition = initialCamera()?.let {
                CameraPosition.Builder().target(LatLng(it.lat, it.lon)).zoom(it.zoom).build()
            } ?: CameraPosition.Builder().target(LatLng(20.0, 0.0)).zoom(1.0).build()
            m.addOnCameraMoveStartedListener { why ->
                if (why == MapLibreMap.OnCameraMoveStartedListener.REASON_API_GESTURE) gestureCallback()
            }
            m.addOnCameraIdleListener {
                val r = m.projection.visibleRegion.latLngBounds
                val target = m.cameraPosition.target ?: return@addOnCameraIdleListener
                idleCallback(
                    Viewport(
                        boxes = Bbox.covering(r.longitudeWest, r.latitudeSouth, r.longitudeEast, r.latitudeNorth),
                        center = LatLon(target.latitude, target.longitude),
                        zoom = m.cameraPosition.zoom,
                    )
                )
            }
            m.addOnMapClickListener { latLng ->
                val result = placesAt(m, latLng, density.density)
                val at = m.projection.toScreenLocation(latLng)
                val reach = TAP_REACH_DP * density.density
                if (pickCallback(latLng.latitude, latLng.longitude, (result as? TapSelection.Result.Open)?.id)) {
                    true
                } else if (currentOverlays.any { it.tapsFirst && it.onTap(m, at, reach) }) {
                    true
                } else if (result !is TapSelection.Result.Nothing) {
                    tapCallback(result)
                    true
                } else {
                    // Places lie on top; a tap on nothing of theirs may be meant for a layer.
                    currentOverlays.any { !it.tapsFirst && it.onTap(m, at, reach) } ||
                        emptyTapCallback(latLng.latitude, latLng.longitude)
                }
            }
            m.addOnMapLongClickListener { latLng ->
                longPressCallback(latLng.latitude, latLng.longitude)
                true
            }
            map = m
        }
    }

    // Edge to edge: keep MapLibre's logo, attribution button and compass clear of the system
    // bars (and the compass clear of the search bar and chips).
    val navBottom = WindowInsets.navigationBars.getBottom(density)
    val statusTop = WindowInsets.statusBars.getTop(density)
    LaunchedEffect(map, navBottom, statusTop) {
        val ui = map?.uiSettings ?: return@LaunchedEffect
        ui.setCompassMargins(0, statusTop + (128 * density.density).toInt(), (16 * density.density).toInt(), 0)
    }

    LaunchedEffect(map, look) {
        val m = map ?: return@LaunchedEffect
        style = null
        for (overlay in currentOverlays) overlay.detach()
        m.setStyle(Style.Builder().fromUri(look.styleUrl)) { s ->
            // The base style's own sources, before ours are added.
            val data = s.sources.mapNotNull { it.attribution?.takeIf { a -> a.isNotBlank() } }.toTypedArray()
            val credits = if (data.isEmpty()) emptyList() else runCatching {
                org.maplibre.android.attribution.AttributionParser.Options(context).withAttributionData(*data)
                    .withImproveMap(false).withCopyrightSign(true).withMapboxAttribution(false).build()
                    .attributions.map { it.title to it.url.takeIf { u -> app.openplaces.data.PlaceLinksText.isWebUrl(u) } }
            }.getOrDefault(emptyList())
            baseCreditsCallback((credits + look.credits.map { it to null }).distinct())
            addLook(s, look)
            val lines = linesAnchor(s.layers.map { it.id to (it is SymbolLayer) })
            val font = decorate(s, density.density, look.dark)
            val ctx = OverlayContext(context, m, mapView, font, PLACES_ALL, lines ?: PLACES_ALL, density.density, look.dark)
            for (overlay in currentOverlays) overlay.add(s, ctx)
            style = s
        }
    }

    LaunchedEffect(style, places, found) {
        val s = style ?: return@LaunchedEffect
        val json = withContext(Dispatchers.Default) { PlaceMarkers.geoJson(places, found) }
        s.getSourceAs<GeoJsonSource>(SOURCE)?.setGeoJson(json)
    }

    LaunchedEffect(style, selectedId) {
        (style?.getLayer(SELECTED) as? CircleLayer)?.setFilter(Expression.eq(Expression.get("key"), Expression.literal(selectedId?.toString().orEmpty())))
    }

    LaunchedEffect(style, overlaysOn) {
        val s = style ?: return@LaunchedEffect
        for (overlay in overlays) overlay.show(s, overlaysOn[overlay.id] ?: false)
    }

    LaunchedEffect(map) {
        val m = map ?: return@LaunchedEffect
        cameraCommands.collect { cmd ->
            when (cmd) {
                is CameraCommand.FlyTo -> m.animateCamera(
                    CameraUpdateFactory.newLatLngZoom(LatLng(cmd.lat, cmd.lon), cmd.zoom ?: m.cameraPosition.zoom), 900,
                )
                is CameraCommand.JumpTo -> m.moveCamera(CameraUpdateFactory.newLatLngZoom(LatLng(cmd.lat, cmd.lon), cmd.zoom))
                is CameraCommand.Reveal -> {
                    val target = LatLng(cmd.lat, cmd.lon)
                    // The point at about 28% of the height: above a sheet covering the lower half.
                    fun lift() {
                        val w = mapView.width.toFloat()
                        val h = mapView.height.toFloat()
                        if (w <= 0f || h <= 0f) return
                        val p = m.projection.toScreenLocation(target)
                        if (cmd.zoom == null && p.y in (h * 0.12f)..(h * 0.42f) && p.x in (w * 0.1f)..(w * 0.9f)) return
                        val center = m.projection.fromScreenLocation(android.graphics.PointF(p.x, p.y + h * 0.22f))
                        m.animateCamera(CameraUpdateFactory.newLatLng(center), 450)
                    }
                    val zoom = cmd.zoom
                    if (zoom != null) {
                        m.animateCamera(CameraUpdateFactory.newLatLngZoom(target, zoom), 700, object : MapLibreMap.CancelableCallback {
                            override fun onCancel() = Unit
                            override fun onFinish() = lift()
                        })
                    } else {
                        lift()
                    }
                }
                is CameraCommand.Overview -> {
                    val b = cmd.bbox
                    val d = density.density
                    // One place, or several in one spot, are no box: then a few streets around it.
                    val up = maxOf(0.0, 0.004 - b.height) / 2
                    val aside = maxOf(0.0, 0.004 - b.width) / 2
                    val bounds = org.maplibre.android.geometry.LatLngBounds.from(b.maxLat + up, b.maxLon + aside, b.minLat - up, b.minLon - aside)
                    m.animateCamera(CameraUpdateFactory.newLatLngBounds(bounds, (40 * d).toInt(), (128 * d).toInt(), (40 * d).toInt(), (120 * d).toInt()), 700)
                }
                is CameraCommand.Fit -> {
                    val b = cmd.bbox
                    val pad = (56 * density.density).toInt()
                    val bounds = org.maplibre.android.geometry.LatLngBounds.from(b.maxLat, b.maxLon, b.minLat, b.minLon)
                    // Room at the bottom for the directions panel.
                    m.animateCamera(CameraUpdateFactory.newLatLngBounds(bounds, pad, pad * 3, pad, mapView.height / 2 + pad), 700)
                }
            }
        }
    }

    SideEffect {
        handle.showLocation = { zoom ->
            val m = map
            val s = style
            if (m == null || s == null || !hasLocationPermission(context)) {
                false
            } else {
                enableLocation(context, m, s, zoom)
                true
            }
        }
    }

    AndroidView(factory = { mapView }, modifier = modifier)
}

fun hasLocationPermission(context: Context) =
    ContextCompat.checkSelfPermission(context, Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED ||
        ContextCompat.checkSelfPermission(context, Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED

/** The map goes to where the phone is, at least as close as [zoom], and goes along with it. */
private fun enableLocation(context: Context, map: MapLibreMap, style: Style, zoom: Double) {
    val lc = map.locationComponent
    // Checked again right here so the guarded calls are visibly guarded.
    if (ContextCompat.checkSelfPermission(context, Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED ||
        ContextCompat.checkSelfPermission(context, Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED
    ) {
        if (!lc.isLocationComponentActivated) {
            lc.activateLocationComponent(LocationComponentActivationOptions.builder(context, style).build())
        }
        lc.isLocationComponentEnabled = true
        lc.renderMode = RenderMode.COMPASS
        val close = maxOf(zoom, map.cameraPosition.zoom)
        lc.setCameraMode(CameraMode.TRACKING, object : OnLocationCameraTransitionListener {
            // Asked for on the way there, the zoom would be dropped.
            override fun onLocationCameraTransitionFinished(cameraMode: Int) = lc.zoomWhileTracking(close)
            override fun onLocationCameraTransitionCanceled(cameraMode: Int) = Unit
        })
    }
}

/** Finger-sized: places whose dot is within 24 dp of the touch count; within 8 dp of the nearest is "the same spot". */
private fun placesAt(map: MapLibreMap, latLng: LatLng, density: Float): TapSelection.Result {
    val p = map.projection.toScreenLocation(latLng)
    val reach = TAP_REACH_DP * density
    val features = map.queryRenderedFeatures(RectF(p.x - reach, p.y - reach, p.x + reach, p.y + reach), SELECTED, PLACES, FOUND, PLACES_ALL)
    val hits = features.mapNotNull { f ->
        val id = f.getNumberProperty("id")?.toLong() ?: return@mapNotNull null
        val point = f.geometry() as? Point ?: return@mapNotNull null
        val s = map.projection.toScreenLocation(LatLng(point.latitude(), point.longitude()))
        TapSelection.Hit(id, TapSelection.distance(s.x, s.y, p.x, p.y))
    }
    return TapSelection.choose(hits, samePlacePx = 8 * density)
}

/** A white-ringed dot with a white centre, 18 dp, drawn at the screen's density. */
private fun dot(color: Int, density: Float): Bitmap {
    val size = (18 * density).roundToInt().coerceAtLeast(8)
    val bmp = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
    val canvas = Canvas(bmp)
    val paint = Paint(Paint.ANTI_ALIAS_FLAG)
    val unit = size / 36f
    for ((radius, fill) in listOf(16f to android.graphics.Color.WHITE, 12.5f to color, 4.5f to android.graphics.Color.WHITE)) {
        paint.color = fill
        canvas.drawCircle(size / 2f, size / 2f, radius * unit, paint)
    }
    return bmp
}

internal fun tileSet(t: LookTiles) = TileSet("2.2.0", t.tiles).apply {
    maxZoom = t.maxZoom.toFloat()
    // As an array: in MapLibre 11 the variant with four numbers calls itself until the app dies.
    t.bounds?.takeIf { it.size == 4 }?.let { b -> setBounds(b.map { it.toFloat() }.toTypedArray()) }
}

/**
 * A look's own pictures on its style: photos from above (later ones on top) below the first
 * layer with names, heights shaded below the first line layer. Each keeps to its bounds and
 * highest zoom.
 */
private fun addLook(style: Style, look: Look) {
    val firstName = style.layers.firstOrNull { it is SymbolLayer }?.id
    // Buildings in 3D take half the time of a frame, and photos show their own. The style's flat ones go on in their place.
    for (l in style.layers.filterIsInstance<FillExtrusionLayer>()) {
        val flat = style.layers.firstOrNull { it is FillLayer && it.sourceLayer == l.sourceLayer }
        if (flat == null && look.imagery.isEmpty()) continue
        l.setProperties(PropertyFactory.visibility(Property.NONE))
        if (look.imagery.isEmpty()) flat?.maxZoom = 24f
    }
    look.imagery.forEachIndexed { i, t ->
        if (style.getSource("look-imagery-$i") != null) return@forEachIndexed
        style.addSource(RasterSource("look-imagery-$i", tileSet(t), t.tileSize))
        val layer = RasterLayer("look-imagery-$i", "look-imagery-$i")
        if (firstName != null) style.addLayerBelow(layer, firstName) else style.addLayer(layer)
    }
    look.relief?.let { t ->
        if (style.getSource("look-relief") != null) return
        style.addSource(RasterDemSource("look-relief", tileSet(t).apply { encoding = "terrarium" }, t.tileSize))
        val layer = HillshadeLayer("look-relief", "look-relief").withProperties(
            PropertyFactory.hillshadeShadowColor(arrayOf("#473B24")),
            PropertyFactory.hillshadeExaggeration(0.4f),
        )
        val firstLine = style.layers.firstOrNull { it is LineLayer }?.id ?: firstName
        if (firstLine != null) style.addLayerBelow(layer, firstLine) else style.addLayer(layer)
    }
}

/**
 * Adds our places to a freshly loaded base style, like `decorate()` in the web map: the style's
 * own POI symbols hidden (transit kept), one dot image per kind, the places source and three
 * layers. Returns the label font, for overlays.
 */
private fun decorate(style: Style, density: Float, dark: Boolean): Array<String> {
    val fonts = style.layers.filterIsInstance<SymbolLayer>().mapNotNull { l ->
        val f = l.textFont
        if (f.isExpression) null else f.value?.toList()
    }
    val font = PlaceMarkers.pickFont(fonts).toTypedArray()
    for (layer in style.layers) {
        val sourceLayer = when (layer) {
            is SymbolLayer -> layer.sourceLayer
            is CircleLayer -> layer.sourceLayer
            else -> null
        }
        if (PlaceMarkers.hidesBaseLayer(sourceLayer, layer.id)) layer.setProperties(PropertyFactory.visibility(Property.NONE))
    }
    if (style.getSource(SOURCE) != null) return font
    for (kind in PlaceMarkers.KINDS) style.addImage("op-dot-${kind.id}", dot(android.graphics.Color.parseColor(kind.color), density))
    style.addSource(GeoJsonSource(SOURCE))

    val image = Expression.concat(Expression.literal("op-dot-"), Expression.get("kind"))
    val others = PlaceMarkers.KINDS.dropLast(1).map { Expression.stop(it.id, Expression.color(android.graphics.Color.parseColor(it.color))) }
    val textColor = Expression.match(
        Expression.get("kind"), Expression.color(android.graphics.Color.parseColor(PlaceMarkers.KINDS.last().color)), *others.toTypedArray(),
    )
    // From ALL_ZOOM every place has its dot, overlapping or not; names still give way.
    style.addLayer(
        SymbolLayer(PLACES_ALL, SOURCE).withProperties(
            PropertyFactory.iconImage(image),
            PropertyFactory.iconAllowOverlap(true),
            PropertyFactory.iconIgnorePlacement(true),
            PropertyFactory.symbolSortKey(Expression.subtract(Expression.literal(0), Expression.get("rank"))),
        ).apply { minZoom = PlaceMarkers.ALL_ZOOM },
    )
    // What a search found has its dot at every zoom, however crowded; names still give way.
    style.addLayer(
        SymbolLayer(FOUND, SOURCE).withFilter(Expression.eq(Expression.get("kind"), Expression.literal("found"))).withProperties(
            PropertyFactory.iconImage(image),
            PropertyFactory.iconAllowOverlap(true),
            PropertyFactory.iconIgnorePlacement(true),
            PropertyFactory.symbolSortKey(Expression.subtract(Expression.literal(0), Expression.get("rank"))),
        ),
    )
    // Dot and name; where they would collide the lower rank (better known) wins.
    style.addLayer(
        SymbolLayer(PLACES, SOURCE).withFilter(Expression.lt(Expression.get("rank"), Expression.literal(PlaceMarkers.NAMED))).withProperties(
            PropertyFactory.iconImage(image),
            PropertyFactory.textField(Expression.get("name")),
            PropertyFactory.textFont(font),
            PropertyFactory.textSize(
                Expression.interpolate(Expression.linear(), Expression.zoom(), Expression.stop(12, 11f), Expression.stop(17, 13f)),
            ),
            PropertyFactory.textVariableAnchor(arrayOf(Property.TEXT_ANCHOR_LEFT, Property.TEXT_ANCHOR_RIGHT, Property.TEXT_ANCHOR_TOP, Property.TEXT_ANCHOR_BOTTOM)),
            PropertyFactory.textRadialOffset(0.85f),
            PropertyFactory.textJustify(Property.TEXT_JUSTIFY_AUTO),
            PropertyFactory.textMaxWidth(9f),
            PropertyFactory.iconPadding(1f),
            PropertyFactory.textPadding(2f),
            PropertyFactory.symbolSortKey(Expression.get("rank")),
            // Over a dark look our names need light text (docs/API.md, looks).
            PropertyFactory.textColor(if (dark) Expression.color(android.graphics.Color.parseColor("#F1F5F9")) else textColor),
            PropertyFactory.textHaloColor(if (dark) "#0F172A" else "#FFFFFF"),
            PropertyFactory.textHaloWidth(1.6f),
        ),
    )
    style.addLayer(
        CircleLayer(SELECTED, SOURCE).withFilter(Expression.eq(Expression.get("key"), Expression.literal(""))).withProperties(
            PropertyFactory.circleColor("#DC2626"),
            PropertyFactory.circleRadius(9f),
            PropertyFactory.circleStrokeWidth(3f),
            PropertyFactory.circleStrokeColor("#FFFFFF"),
        ),
    )
    return font
}
