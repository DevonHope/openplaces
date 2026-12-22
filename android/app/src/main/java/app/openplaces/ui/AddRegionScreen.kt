package app.openplaces.ui

import android.graphics.PointF
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import app.openplaces.data.Bbox
import app.openplaces.data.RegionMath
import kotlinx.coroutines.launch
import org.maplibre.android.camera.CameraPosition
import org.maplibre.android.geometry.LatLng
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.Style

private val FRAME_INSET = 28.dp

/** Frames a rectangle on a map (pan and zoom under a fixed frame), names it, and asks the server to collect it. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AddRegionScreen(vm: MainViewModel, onDone: () -> Unit) {
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    var frame by remember { mutableStateOf<Bbox?>(null) }
    var name by rememberSaveable { mutableStateOf("") }
    var details by rememberSaveable { mutableStateOf(true) }
    var submitting by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    BackHandler(onBack = onDone)

    val mapView = rememberLifecycleMapView()
    LaunchedEffect(mapView) {
        val insetPx = with(density) { FRAME_INSET.toPx() }
        mapView.getMapAsync { m ->
            m.uiSettings.isRotateGesturesEnabled = false
            m.uiSettings.isTiltGesturesEnabled = false
            val vp = vm.lastViewport
            m.cameraPosition = CameraPosition.Builder()
                .target(vp?.let { LatLng(it.center.lat, it.center.lon) } ?: LatLng(20.0, 0.0))
                .zoom(vp?.zoom?.coerceAtLeast(10.0) ?: 2.0)
                .build()
            m.setStyle(Style.Builder().fromUri(vm.look.styleUrl))
            val update = { frame = frameBbox(m, mapView.width, mapView.height, insetPx) }
            m.addOnCameraMoveListener { update() }
            m.addOnCameraIdleListener { update() }
        }
    }

    val size = frame?.let { RegionMath.size(it) }
    val fits = size?.fitsLimit == true
    val nameOk = name.trim().length in 1..60

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text("Add region") },
                navigationIcon = { IconButton(onClick = onDone) { Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back") } },
            )
        },
    ) { padding ->
        Column(Modifier.fillMaxSize().padding(padding)) {
            Box(Modifier.weight(1f).fillMaxWidth()) {
                AndroidView(factory = { mapView }, modifier = Modifier.fillMaxSize())
                Box(
                    Modifier
                        .fillMaxSize()
                        .padding(FRAME_INSET)
                        .border(3.dp, if (fits || size == null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.error, RoundedCornerShape(4.dp)),
                )
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = MaterialTheme.colorScheme.inverseSurface,
                    modifier = Modifier.align(Alignment.TopCenter).padding(top = 36.dp),
                ) {
                    val label = when {
                        size == null -> "Pan and zoom to frame the area"
                        fits -> "${RegionMath.format(size.widthKm)} × ${RegionMath.format(size.heightKm)}"
                        else -> "${RegionMath.format(size.widthKm)} × ${RegionMath.format(size.heightKm)}: zoom in (max 50 km per side)"
                    }
                    Text(label, color = MaterialTheme.colorScheme.inverseOnSurface, style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp))
                }
            }
            Column(
                Modifier.fillMaxWidth().navigationBarsPadding().imePadding().padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                OutlinedTextField(
                    value = name,
                    onValueChange = { name = it.take(60); error = null },
                    label = { Text("Name") },
                    placeholder = { Text("e.g. Old Town") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text("Include reviews (slower)", style = MaterialTheme.typography.bodyLarge)
                        Text("Opens every place for its reviews, photos and hours.", style = MaterialTheme.typography.bodySmall)
                    }
                    Switch(checked = details, onCheckedChange = { details = it })
                }
                error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium) }
                Button(
                    onClick = {
                        val box = frame ?: return@Button
                        submitting = true
                        scope.launch {
                            error = vm.regions.create(name, box, details)
                            submitting = false
                            if (error == null) onDone()
                        }
                    },
                    enabled = fits && nameOk && !submitting && vm.server != null,
                    modifier = Modifier.fillMaxWidth(),
                ) { Text(if (submitting) "Adding…" else "Add region") }
            }
        }
    }
}

/** The frame's corners on the map, as a box (the map can't rotate here). */
private fun frameBbox(map: MapLibreMap, width: Int, height: Int, inset: Float): Bbox? {
    if (width <= 0 || height <= 0) return null
    val nw = map.projection.fromScreenLocation(PointF(inset, inset))
    val se = map.projection.fromScreenLocation(PointF(width - inset, height - inset))
    // A frame across the antimeridian would be two boxes: not offered as a region.
    return Bbox.covering(nw.longitude, se.latitude, se.longitude, nw.latitude).singleOrNull()
}
