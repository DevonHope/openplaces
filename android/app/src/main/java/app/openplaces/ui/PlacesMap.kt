package app.openplaces.ui

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.RectF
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
import app.openplaces.data.LatLon
import app.openplaces.data.PlaceSummary
import app.openplaces.data.PlacesGeoJson
import kotlinx.coroutines.flow.Flow
import org.maplibre.android.MapLibre
import org.maplibre.android.camera.CameraPosition
import org.maplibre.android.camera.CameraUpdateFactory
import org.maplibre.android.geometry.LatLng
import org.maplibre.android.location.LocationComponentActivationOptions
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
import org.maplibre.android.style.sources.GeoJsonOptions
import org.maplibre.android.style.sources.GeoJsonSource
import org.maplibre.geojson.Point

private const val SOURCE = "op-places"
private const val CLUSTERS = "op-clusters"
private const val CLUSTER_COUNT = "op-cluster-count"
private const val POINTS = "op-points"
private const val LABELS = "op-labels"

/**
 * A MapLibre MapView that follows the screen's lifecycle (start, resume, pause, stop) and is
 * destroyed when it leaves the composition.
 */
@Composable
fun rememberLifecycleMapView(): MapView {
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val mapView = remember {
        MapLibre.getInstance(context.applicationContext)
        // MapLibre would otherwise read the network state, which needs a permission this app
        // does not ask for. Saying "connected" just means it always tries; failed tiles retry.
        MapLibre.setConnected(true)
        MapView(context).apply { onCreate(null) }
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
            mapView.onDestroy()
        }
    }
    return mapView
}

/** Lets the screen ask the map for things the map owns (here: showing the user's location). */
class MapHandle {
    internal var showLocation: (() -> Boolean)? = null

    /** Turns on the location puck and follows it. Returns false if the map or permission isn't ready. */
    fun showMyLocation(): Boolean = showLocation?.invoke() ?: false
}

/**
 * The MapLibre map inside Compose. Places arrive as a list and are drawn as one clustered
 * GeoJSON source; camera moves are reported once the camera is idle.
 */
@Composable
fun PlacesMap(
    styleUrl: String,
    initialCamera: CameraSpot?,
    places: List<PlaceSummary>,
    cameraCommands: Flow<CameraCommand>,
    handle: MapHandle,
    markerColor: Int,
    onCameraIdle: (Viewport) -> Unit,
    onPlaceClick: (Long) -> Unit,
    modifier: Modifier = Modifier,
) {
    val context = LocalContext.current
    val density = LocalDensity.current
    val idleCallback by rememberUpdatedState(onCameraIdle)
    val clickCallback by rememberUpdatedState(onPlaceClick)
    var map by remember { mutableStateOf<MapLibreMap?>(null) }
    var style by remember { mutableStateOf<Style?>(null) }

    val mapView = rememberLifecycleMapView()
    LaunchedEffect(mapView) {
        mapView.getMapAsync { m ->
            m.uiSettings.isAttributionEnabled = true
            m.uiSettings.isLogoEnabled = true
            m.uiSettings.isRotateGesturesEnabled = true
            m.cameraPosition = initialCamera?.let {
                CameraPosition.Builder().target(LatLng(it.lat, it.lon)).zoom(it.zoom).build()
            } ?: CameraPosition.Builder().target(LatLng(20.0, 0.0)).zoom(1.0).build()
            m.addOnCameraIdleListener {
                val r = m.projection.visibleRegion.latLngBounds
                val target = m.cameraPosition.target ?: return@addOnCameraIdleListener
                idleCallback(
                    Viewport(
                        bbox = Bbox.fromBounds(r.longitudeWest, r.latitudeSouth, r.longitudeEast, r.latitudeNorth),
                        center = LatLon(target.latitude, target.longitude),
                        zoom = m.cameraPosition.zoom,
                    )
                )
            }
            m.addOnMapClickListener { latLng -> handleClick(m, latLng, density.density) { clickCallback(it) } }
            map = m
        }
    }

    // Edge to edge: keep MapLibre's logo, attribution button and compass clear of the system
    // bars (and the compass clear of the search bar and chips).
    val navBottom = WindowInsets.navigationBars.getBottom(density)
    val statusTop = WindowInsets.statusBars.getTop(density)
    LaunchedEffect(map, navBottom, statusTop) {
        val ui = map?.uiSettings ?: return@LaunchedEffect
        val gap = (6 * density.density).toInt()
        ui.setLogoMargins(gap, 0, 0, gap + navBottom)
        ui.setAttributionMargins(ui.attributionMarginLeft, 0, 0, gap + navBottom)
        ui.setCompassMargins(0, statusTop + (128 * density.density).toInt(), (16 * density.density).toInt(), 0)
    }

    LaunchedEffect(map, styleUrl) {
        val m = map ?: return@LaunchedEffect
        style = null
        m.setStyle(Style.Builder().fromUri(styleUrl)) { s ->
            addPlaceLayers(s, markerColor)
            style = s
        }
    }

    LaunchedEffect(style, places) {
        val s = style ?: return@LaunchedEffect
        s.getSourceAs<GeoJsonSource>(SOURCE)?.setGeoJson(PlacesGeoJson.build(places))
    }

    LaunchedEffect(map) {
        val m = map ?: return@LaunchedEffect
        cameraCommands.collect { cmd ->
            when (cmd) {
                is CameraCommand.FlyTo -> m.animateCamera(
                    CameraUpdateFactory.newLatLngZoom(LatLng(cmd.lat, cmd.lon), cmd.zoom ?: m.cameraPosition.zoom), 900,
                )
                is CameraCommand.JumpTo -> m.moveCamera(CameraUpdateFactory.newLatLngZoom(LatLng(cmd.lat, cmd.lon), cmd.zoom))
            }
        }
    }

    SideEffect {
        handle.showLocation = {
            val m = map
            val s = style
            if (m == null || s == null || !hasLocationPermission(context)) {
                false
            } else {
                enableLocation(context, m, s)
                true
            }
        }
    }

    AndroidView(factory = { mapView }, modifier = modifier)
}

fun hasLocationPermission(context: Context) =
    ContextCompat.checkSelfPermission(context, Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED ||
        ContextCompat.checkSelfPermission(context, Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED

private fun enableLocation(context: Context, map: MapLibreMap, style: Style) {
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
        lc.cameraMode = CameraMode.TRACKING
        lc.zoomWhileTracking(15.0)
    }
}

private fun handleClick(map: MapLibreMap, latLng: LatLng, density: Float, onPlace: (Long) -> Unit): Boolean {
    val p = map.projection.toScreenLocation(latLng)
    val slop = 14 * density
    val features = map.queryRenderedFeatures(RectF(p.x - slop, p.y - slop, p.x + slop, p.y + slop), CLUSTERS, POINTS, LABELS)
    val f = features.firstOrNull() ?: return false
    if (f.hasProperty("point_count")) {
        val source = map.style?.getSourceAs<GeoJsonSource>(SOURCE) ?: return true
        val point = f.geometry() as? Point ?: return true
        val zoom = source.getClusterExpansionZoom(f).toDouble()
        map.animateCamera(CameraUpdateFactory.newLatLngZoom(LatLng(point.latitude(), point.longitude()), zoom), 500)
        return true
    }
    val id = f.getNumberProperty("id")?.toLong() ?: return false
    onPlace(id)
    return true
}

/** The font the server's style already uses for labels: the glyphs come from its own server. */
private fun styleFont(style: Style): Array<String> {
    for (layer in style.layers) {
        if (layer !is SymbolLayer) continue
        val font = layer.textFont
        if (!font.isExpression) font.value?.takeIf { it.isNotEmpty() }?.let { return it }
    }
    return arrayOf("Noto Sans Regular")
}

private fun addPlaceLayers(style: Style, color: Int) {
    if (style.getSource(SOURCE) != null) return
    val font = styleFont(style)
    style.addSource(
        GeoJsonSource(SOURCE, GeoJsonOptions().withCluster(true).withClusterRadius(48).withClusterMaxZoom(15)),
    )
    val isCluster = Expression.has("point_count")
    style.addLayer(
        CircleLayer(CLUSTERS, SOURCE).withFilter(isCluster).withProperties(
            PropertyFactory.circleColor(color),
            PropertyFactory.circleOpacity(0.85f),
            PropertyFactory.circleRadius(
                Expression.step(Expression.get("point_count"), Expression.literal(15f),
                    Expression.stop(25, 19f), Expression.stop(100, 24f), Expression.stop(500, 30f)),
            ),
            PropertyFactory.circleStrokeColor("#FFFFFF"),
            PropertyFactory.circleStrokeWidth(2f),
        ),
    )
    style.addLayer(
        SymbolLayer(CLUSTER_COUNT, SOURCE).withFilter(isCluster).withProperties(
            PropertyFactory.textField(Expression.toString(Expression.get("point_count_abbreviated"))),
            PropertyFactory.textFont(font),
            PropertyFactory.textSize(12f),
            PropertyFactory.textColor("#FFFFFF"),
            PropertyFactory.textAllowOverlap(true),
            PropertyFactory.textIgnorePlacement(true),
        ),
    )
    style.addLayer(
        CircleLayer(POINTS, SOURCE).withFilter(Expression.not(isCluster)).withProperties(
            PropertyFactory.circleColor(color),
            PropertyFactory.circleRadius(7f),
            PropertyFactory.circleStrokeColor("#FFFFFF"),
            PropertyFactory.circleStrokeWidth(2f),
        ),
    )
    style.addLayer(
        SymbolLayer(LABELS, SOURCE).withFilter(Expression.not(isCluster)).withProperties(
            PropertyFactory.textField(Expression.get("name")),
            PropertyFactory.textFont(font),
            PropertyFactory.textSize(12f),
            PropertyFactory.textOffset(arrayOf(0f, 1.1f)),
            PropertyFactory.textAnchor(Property.TEXT_ANCHOR_TOP),
            PropertyFactory.textColor("#202124"),
            PropertyFactory.textHaloColor("#FFFFFF"),
            PropertyFactory.textHaloWidth(1.5f),
            PropertyFactory.textOptional(true),
            PropertyFactory.textMaxWidth(8f),
        ).apply { minZoom = 14f },
    )
}
