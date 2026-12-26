package app.openplaces.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import app.openplaces.data.Area
import app.openplaces.data.Bbox
import app.openplaces.data.RegionMath
import kotlinx.coroutines.launch
import org.maplibre.android.camera.CameraUpdateFactory
import org.maplibre.android.geometry.LatLngBounds
import org.maplibre.android.maps.Style
import org.maplibre.android.style.layers.FillLayer
import org.maplibre.android.style.layers.LineLayer
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.sources.GeoJsonSource

/**
 * Add region: a search field that finds only cities, towns and regions (`/areas`). Choosing one
 * shows its box on a small map; "Add region" sends its name and box to the server as they came.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AddRegionScreen(vm: MainViewModel, onDone: () -> Unit) {
    val scope = rememberCoroutineScope()
    val search = remember { AreaSearch(scope, fetch = vm::findAreas, near = { vm.lastViewport?.center }) }
    var text by rememberSaveable { mutableStateOf("") }
    var chosen by remember { mutableStateOf<Area?>(null) }
    var details by rememberSaveable { mutableStateOf(true) }
    var submitting by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    BackHandler { if (chosen != null) chosen = null else onDone() }
    LaunchedEffect(Unit) { search.type(text) }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text("Add region") },
                navigationIcon = {
                    IconButton(onClick = { if (chosen != null) chosen = null else onDone() }) {
                        Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back")
                    }
                },
            )
        },
    ) { padding ->
        Column(Modifier.fillMaxSize().padding(padding).imePadding()) {
            val area = chosen
            when {
                vm.server == null -> Words("Connect a server in Settings first: regions are collected by the server.")
                !vm.areasOffered -> Words(
                    if (vm.connectionOffline) "No connection: adding a region needs the server."
                    else "This server can't find places by name yet. Ask its owner to update it.",
                )
                area != null -> Chosen(area, vm.look.styleUrl, details, { details = it }, submitting, error) {
                    val box = area.bbox.takeIf { it.size == 4 }?.let { Bbox(it[0], it[1], it[2], it[3]) } ?: return@Chosen
                    submitting = true
                    scope.launch {
                        error = vm.regions.create(area.name, box, details)
                        submitting = false
                        if (error == null) onDone()
                    }
                }
                else -> {
                    OutlinedTextField(
                        value = text,
                        onValueChange = { text = it.take(100); search.type(it) },
                        label = { Text("City, town or region") },
                        leadingIcon = { Icon(Icons.Rounded.Search, contentDescription = null) },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                        modifier = Modifier.fillMaxWidth().padding(16.dp),
                    )
                    when (val st = search.state) {
                        AreaState.Typing -> Words("Type the name of a city, town or region (at least 2 letters). Its places are collected on the server and come to your phone.")
                        AreaState.Loading -> LinearProgressIndicator(Modifier.fillMaxWidth().padding(horizontal = 16.dp))
                        is AreaState.Problem -> Words(st.message)
                        is AreaState.Found -> LazyColumn(Modifier.fillMaxWidth().weight(1f)) {
                            items(st.areas, key = { it.id }) { a ->
                                AreaRow(a) { chosen = a; error = null }
                                HorizontalDivider()
                            }
                            vm.areasCredit?.let { c ->
                                item(key = "credit") {
                                    Text(c, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(16.dp))
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun Words(text: String) {
    Text(text, style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(16.dp))
}

/** City, town, region… for a kind from `/areas`. */
internal fun areaKind(kind: String): String = when (kind) {
    "city" -> "City"
    "town" -> "Town"
    "village" -> "Village"
    "suburb" -> "Part of a city"
    "province" -> "Province or state"
    else -> "Region"
}

/** Width × height, as `/areas` measured it. */
internal fun areaSize(a: Area): String? =
    a.km.takeIf { it.size == 2 }?.let { "${RegionMath.format(it[0])} × ${RegionMath.format(it[1])}" }

@Composable
private fun AreaRow(a: Area, onClick: () -> Unit) {
    Column(Modifier.fillMaxWidth().heightIn(min = 56.dp).clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp)) {
        Text(a.name, style = MaterialTheme.typography.titleMedium)
        Text(
            listOfNotNull(areaKind(a.kind), a.inside?.let { "in $it" }, areaSize(a)).joinToString(" · "),
            style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (a.tooLarge) Text("Too large to add: add its towns one by one.", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
    }
}

/** The chosen area on a small map, the reviews switch and the one filled button. */
@Composable
private fun Chosen(a: Area, styleUrl: String, details: Boolean, onDetails: (Boolean) -> Unit, submitting: Boolean, error: String?, onAdd: () -> Unit) {
    Column(Modifier.fillMaxSize().navigationBarsPadding().padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(a.name, style = MaterialTheme.typography.headlineSmall, modifier = Modifier.semantics { heading() })
        Text(listOfNotNull(areaKind(a.kind), a.inside?.let { "in $it" }, areaSize(a)).joinToString(" · "), style = MaterialTheme.typography.bodyMedium)
        Box(Modifier.fillMaxWidth().height(220.dp).clip(RoundedCornerShape(12.dp))) { AreaMap(a, styleUrl) }
        if (a.tooLarge) {
            Text(
                "${a.name} is more than 150 km wide or high, too large for one region. Add its towns one by one instead.",
                style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.error,
            )
            return@Column
        }
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.heightIn(min = 48.dp)) {
            Column(Modifier.weight(1f)) {
                Text("Include reviews (slower)", style = MaterialTheme.typography.bodyLarge)
                Text("Opens every place for its reviews, photos and hours.", style = MaterialTheme.typography.bodySmall)
            }
            Switch(checked = details, onCheckedChange = onDetails)
        }
        error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium) }
        Button(onClick = onAdd, enabled = !submitting, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)) {
            Text(if (submitting) "Adding\u2026" else "Add region")
        }
    }
}

/** The area's box on a map of the current look. */
@Composable
private fun AreaMap(a: Area, style: String) {
    val mapView = rememberLifecycleMapView()
    val box = a.bbox.takeIf { it.size == 4 } ?: return
    val color = String.format("#%06X", 0xFFFFFF and MaterialTheme.colorScheme.primary.toArgb())
    LaunchedEffect(mapView, a.id) {
        mapView.getMapAsync { m ->
            m.uiSettings.isRotateGesturesEnabled = false
            m.uiSettings.isTiltGesturesEnabled = false
            m.uiSettings.isAttributionEnabled = false
            m.uiSettings.isLogoEnabled = false
            val ring = "[[${box[0]},${box[1]}],[${box[2]},${box[1]}],[${box[2]},${box[3]}],[${box[0]},${box[3]}],[${box[0]},${box[1]}]]"
            m.setStyle(Style.Builder().fromUri(style)) { s ->
                s.addSource(GeoJsonSource("area", """{"type":"Feature","properties":{},"geometry":{"type":"Polygon","coordinates":[$ring]}}"""))
                s.addLayer(FillLayer("area-fill", "area").withProperties(PropertyFactory.fillColor(color), PropertyFactory.fillOpacity(0.12f)))
                s.addLayer(LineLayer("area-line", "area").withProperties(PropertyFactory.lineColor(color), PropertyFactory.lineWidth(2.5f)))
                // The view has its size once the style is in.
                m.moveCamera(CameraUpdateFactory.newLatLngBounds(LatLngBounds.from(box[3], box[2], box[1], box[0]), 48))
            }
        }
    }
    AndroidView(factory = { mapView }, modifier = Modifier.fillMaxSize())
}
