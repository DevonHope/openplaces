package app.openplaces.ui

import android.Manifest
import android.content.Context
import android.location.LocationManager
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.MyLocation
import androidx.compose.material.icons.outlined.Info
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.filled.Directions
import androidx.compose.material.icons.filled.Layers
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.RadioButton
import androidx.compose.material3.SmallFloatingActionButton
import androidx.compose.material3.Switch
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.FloatingActionButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.core.location.LocationManagerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import app.openplaces.data.Hit
import app.openplaces.data.PlaceSummary
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.ui.graphics.Brush
import app.openplaces.data.Saved
import app.openplaces.data.SavedPlaces
import androidx.compose.material.icons.filled.Bookmarks
import app.openplaces.data.Looks
import app.openplaces.data.PlaceViews
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Layers
import androidx.compose.material.icons.rounded.MyLocation
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material3.VerticalDivider
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import app.openplaces.data.PlaceLinksText
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import coil.compose.AsyncImage
import kotlinx.coroutines.launch

/**
 * Explore (and Directions, which is the same map with the directions panel): the map, or the
 * places as a list, or ([wide], from 840 dp) both with the list beside the map. Details open over it; Back closes them.
 */
@Composable
fun MainScreen(vm: MainViewModel, wide: Boolean, onOpenSettings: () -> Unit, onDetailClosed: () -> Unit) {
    val context = LocalContext.current
    val focus = LocalFocusManager.current
    val snackbar = remember { SnackbarHostState() }
    val scope = rememberCoroutineScope()
    val mapHandle = remember { MapHandle() }
    var showLayers by rememberSaveable { mutableStateOf(false) }
    var showCredits by rememberSaveable { mutableStateOf(false) }

    LaunchedEffect(vm) {
        for (msg in vm.messages) snackbar.showSnackbar(msg)
    }

    fun say(msg: String) {
        scope.launch { snackbar.showSnackbar(msg) }
    }

    fun showLocation() {
        if (!locationEnabled(context)) say("Location is turned off on this phone.")
        if (!mapHandle.showMyLocation()) say("The map is still loading.")
    }

    // Asked only when the user taps the button, never at start-up.
    val permissionLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { granted ->
        if (granted.values.any { it }) showLocation() else say("Location permission was not granted.")
    }

    // Back: the results sheet small again, then the search away; while typing, the suggestions.
    BackHandler(enabled = vm.resultsShown || vm.savedResults.isNotEmpty()) {
        if (!vm.resultsShown) vm.closeResults() else if (vm.resultsStop > 0) vm.resultsStop = 0 else vm.clearSearch()
    }
    BackHandler(enabled = vm.directions.open && vm.directions.following == null) { vm.directions.close() }

    val d = vm.directions
    val directionsShown = d.open || d.following != null
    var locateIndex by rememberSaveable { mutableIntStateOf(0) }
    val askToLocate = rememberLocationAsker(onDenied = { say("Location permission was not granted.") }) { vm.locateStop(locateIndex) }
    // Start: location is asked for only now; then the map follows the position.
    val askToStart = rememberLocationAsker(onDenied = { vm.cancelStart(); say("Following needs your location.") }) {
        vm.startFollowing()
        if (!locationEnabled(context)) say("Location is turned off on this phone.")
        mapHandle.showMyLocation()
    }
    LaunchedEffect(vm.startRequested) { if (vm.startRequested) askToStart() }
    val shownLayers = vm.effectiveOverlays

    // While the map is visible and the app in front: reload on return, then follow /events.
    val lifecycleOwner = LocalLifecycleOwner.current
    LaunchedEffect(lifecycleOwner) {
        lifecycleOwner.repeatOnLifecycle(Lifecycle.State.STARTED) { vm.followMapEvents() }
    }

    val detailOpen = vm.sheet != null || vm.addressSheet != null || vm.transitOverlay.showing
    // What a search found is looked at on the map, also by those who like the list otherwise.
    val results = vm.resultsShown && !directionsShown
    val chosenView = PlaceViews.shown(vm.placesView, wide)
    val view = if (directionsShown || (results && chosenView == PlaceViews.View.LIST)) PlaceViews.View.MAP else chosenView
    val resultsSheet = results && view == PlaceViews.View.MAP && !detailOpen
    var resultsPeek by remember { mutableIntStateOf(0) }
    val onPickHit: (Hit) -> Unit = { h ->
        when (h) {
            is Hit.OfPlace -> vm.openPlace(h.place, flyTo = true)
            is Hit.OfSaved -> vm.openSaved(h.saved.item)
        }
    }
    val askToSort = rememberLocationAsker(onDenied = { say("Location permission was not granted.") }) {
        if (!locationEnabled(context)) say("Location is turned off on this phone.")
        vm.findMe()
    }
    val darkMap = vm.look.dark

    // The search bar with what belongs under it: results, or the chips, and the banners.
    val chrome: @Composable () -> Unit = {
        Column(
            Modifier.fillMaxWidth().statusBarsPadding().padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (!directionsShown) SearchField(
                query = vm.query,
                placeholder = if (vm.addressesOn) "Search places and addresses" else "Search places",
                onQueryChange = vm::onQueryChange,
                onSearch = {
                    focus.clearFocus()
                    // With an address likely, Enter means the first one.
                    val first = vm.addressResults.firstOrNull()
                    if (vm.addressLikely && first != null && !vm.resultsShown) vm.openAddress(first) else vm.search()
                },
                onClear = vm::clearSearch,
            )
            if (directionsShown) {
                if (d.picking) MapHint("Tap the map to choose ${if (d.active == 0) "the start" else if (d.active == d.stops.size - 1) "the destination" else "stop ${'A' + d.active}"}")
            } else if (!results && ((vm.addressLikely && vm.addressResults.isNotEmpty()) || vm.lineLikely || vm.savedResults.isNotEmpty())) {
                Suggestions(
                    vm,
                    onPickSaved = { focus.clearFocus(); vm.openSaved(it.item) },
                    onPickLine = { focus.clearFocus(); vm.openLine(it) },
                    onPickAddress = { focus.clearFocus(); vm.openAddress(it) },
                )
            } else if (!results && (vm.connection is Connection.Connected || vm.hasOfflineData)) {
                FilterRow(vm, showSort = view != PlaceViews.View.MAP)
            }
            UpdateBanner(vm)
            vm.overlays.filter { shownLayers[it.id] == true }.mapNotNull { it.note }.forEach { MapHint(it) }
            val offlineWithData = vm.hasOfflineData && (vm.offlineMode || vm.connection is Connection.Offline)
            if (offlineWithData) {
                OfflineBanner(onRetry = vm::refreshConfig)
            } else {
                ConnectionCard(vm.connection, vm.server?.host, onOpenSettings = onOpenSettings, onRetry = vm::refreshConfig)
            }
        }
    }

    val mapArea: @Composable () -> Unit = { Box(Modifier.fillMaxSize()) {
        PlacesMap(
            look = vm.look,
            initialCamera = { vm.initialCamera },
            places = vm.shownPlaces,
            found = vm.foundIds,
            selectedId = vm.sheet?.summary?.id,
            overlays = vm.overlays,
            overlaysOn = shownLayers,
            cameraCommands = vm.cameraCommands,
            handle = mapHandle,
            onCameraIdle = vm::onCameraIdle,
            onGesture = vm::onMapMoved,
            onTap = vm::onMapTap,
            onPick = { lat, lon, placeId -> d.pick(lat, lon, placeId) },
            onLongPress = { lat, lon -> if (vm.addressesOn && d.following == null) vm.addressAt(lat, lon) },
            onEmptyTap = vm::onEmptyTap,
            onBaseCredits = { vm.baseCredits = it },
            modifier = Modifier.fillMaxSize(),
        )

        // A soft scrim in the map's tone, so status bar icons stay readable over map labels.
        val tone = if (darkMap) Color.Black else Color.White
        Box(
            Modifier
                .fillMaxWidth()
                .height(WindowInsets.statusBars.asPaddingValues().calculateTopPadding() + 14.dp)
                .background(Brush.verticalGradient(listOf(tone.copy(alpha = 0.82f), tone.copy(alpha = 0.55f), tone.copy(alpha = 0f)))),
        )
        if (d.following != null) {
            FollowView(vm)
        } else if (view == PlaceViews.View.LIST && !detailOpen) {
            // The list of what the map shows; the map stays underneath, so it keeps its place.
            Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.surface) {
                Column {
                    chrome()
                    PlacesList(vm, Modifier.weight(1f)) { focus.clearFocus(); vm.openPlace(it, flyTo = true) }
                }
            }
        } else {
            MapChromeTheme(darkMap) { chrome() }
        }

        if (d.following == null && !(view == PlaceViews.View.LIST && !detailOpen)) MapButtons(
            vm, darkMap, showLayersButton = !directionsShown && (vm.looks.size > 1 || vm.overlays.any { it.listed && it.available }),
            showViews = !directionsShown && !results, wide = wide,
            above = if (resultsSheet) with(LocalDensity.current) { resultsPeek.toDp() } else 0.dp,
            onLayers = { showLayers = true }, onCredits = { showCredits = true },
            onLocate = {
                if (hasLocationPermission(context)) showLocation()
                else permissionLauncher.launch(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION))
            },
        )
        if (view == PlaceViews.View.LIST && !detailOpen && d.following == null) {
            Box(Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 16.dp)) { ViewSwitch(vm, wide) }
        }

        if (d.following != null) {
            FollowBar(vm, Modifier.align(Alignment.BottomCenter))
        } else if (d.open) {
            DirectionsPanel(vm, onLocate = { i -> locateIndex = i; askToLocate() }, modifier = Modifier.align(Alignment.BottomCenter))
        }

        if (resultsSheet) ResultsSheet(
            vm, onPeek = { resultsPeek = it }, onPick = onPickHit, onPickLine = vm::openLine, onPickAddress = vm::openAddress, onUseLocation = askToSort,
        )

        // Details over the map, which stays usable above them.
        vm.sheet?.let { sheet ->
            PlaceDetailsSheet(
                sheet = sheet, onDismiss = { vm.closeSheet(); onDetailClosed() }, onRetry = { vm.retryDetails() },
                onDirections = if (d.available) ({ p -> vm.openDirections(p) }) else null,
                saved = if (vm.lists.supported && vm.server != null) SavedPlaces.at(vm.lists.lists, vm.saveTarget(sheet.summary)).isNotEmpty() else null,
                onSave = { vm.lists.startSave(vm.saveTarget(sheet.summary)) },
            ) {
                contributionItems(vm, sheet)
            }
        }
        AddressSheetView(vm, onDismiss = { vm.closeAddress(); onDetailClosed() })
        vm.overlays.forEach { it.Content() }

        SnackbarHost(
            snackbar,
            Modifier
                .align(Alignment.BottomCenter)
                .navigationBarsPadding()
                .padding(bottom = 96.dp),
        )
    } }

    // The map keeps one place in the layout, so it is not rebuilt when the list comes or goes.
    Row(Modifier.fillMaxSize()) {
        if (wide && view == PlaceViews.View.SPLIT && d.following == null) {
            Surface(Modifier.width(380.dp).fillMaxHeight(), color = MaterialTheme.colorScheme.surface) {
                if (results) ResultsPanel(
                    vm, Modifier.statusBarsPadding(), onPick = onPickHit, onPickLine = vm::openLine, onPickAddress = vm::openAddress, onUseLocation = askToSort,
                ) else Column(Modifier.statusBarsPadding()) {
                    Text("In view", style = MaterialTheme.typography.titleLarge, modifier = Modifier.padding(start = 24.dp, top = 16.dp, bottom = 4.dp).semantics { heading() })
                    PlacesList(vm, Modifier.weight(1f)) { focus.clearFocus(); vm.openPlace(it, flyTo = true) }
                }
            }
            VerticalDivider()
        }
        Box(Modifier.weight(1f).fillMaxHeight()) { mapArea() }
    }

    SaveSheet(vm.lists)

    vm.chooser?.let { list -> PlaceChooser(list, onPick = { vm.openPlace(it, flyTo = false) }, onDismiss = vm::closeChooser) }

    if (showLayers) LayersSheet(vm, onDismiss = { showLayers = false })
    if (showCredits) CreditsSheet(vm, shownLayers, directionsShown, onDismiss = { showCredits = false })
}

/** The buttons on the map: credits (left), the view switch (middle), layers and my location (right). */
@Composable
private fun BoxScope.MapButtons(
    vm: MainViewModel,
    darkMap: Boolean,
    showLayersButton: Boolean,
    showViews: Boolean,
    wide: Boolean,
    /** What lies along the bottom of the map; the buttons go above it. */
    above: Dp,
    onLayers: () -> Unit,
    onCredits: () -> Unit,
    onLocate: () -> Unit,
) {
    MapChromeTheme(darkMap) {
        // Every credit (base map, places, layers, routes) behind one small ⓘ.
        Surface(
            shape = CircleShape,
            color = MaterialTheme.colorScheme.surfaceContainer.copy(alpha = 0.9f),
            shadowElevation = 2.dp,
            modifier = Modifier.align(Alignment.BottomStart).navigationBarsPadding().padding(start = 12.dp, bottom = 20.dp + above).size(48.dp),
        ) {
            IconButton(onClick = onCredits) {
                Icon(Icons.Outlined.Info, contentDescription = "Map data and credits", tint = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        Column(
            Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 20.dp + above, start = 72.dp, end = 88.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            // Quiet: the best-known places are already on the map.
            if (showViews && vm.truncated) MapHint("Zoom in to see more places")
            if (showViews && vm.loadingPlaces) CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp)
            if (showViews && (vm.connection is Connection.Connected || vm.hasOfflineData)) ViewSwitch(vm, wide)
        }
        Column(
            Modifier.align(Alignment.BottomEnd).navigationBarsPadding().padding(end = 16.dp, bottom = 16.dp + above),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (showLayersButton) {
                FloatingActionButton(
                    onClick = onLayers, shape = RoundedCornerShape(16.dp), modifier = Modifier.size(48.dp),
                    containerColor = MaterialTheme.colorScheme.surfaceContainerHigh, contentColor = MaterialTheme.colorScheme.onSurface,
                ) { Icon(Icons.Rounded.Layers, contentDescription = "Layers and look of the map") }
            }
            if (!vm.directions.open) FloatingActionButton(onClick = onLocate) {
                Icon(Icons.Rounded.MyLocation, contentDescription = "Show my location")
            }
        }
    }
}

/** Every credit and link of what the map shows, grouped, in one sheet (the ⓘ button). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun CreditsSheet(vm: MainViewModel, shownLayers: Map<String, Boolean>, directionsShown: Boolean, onDismiss: () -> Unit) {
    val groups = buildList {
        val base = vm.baseCredits.flatMapIndexed { i, c -> listOfNotNull(if (i > 0) ", " to null else null, c) }
        add("Base map" to OverlayCredit(base + listOf((if (base.isEmpty()) "" else ". ") + "Drawn with " to null, "MapLibre" to "https://maplibre.org/")))
        (vm.connection as? Connection.Connected)?.config?.attribution?.takeIf { it.isNotBlank() }?.let { add("Places" to OverlayCredit(listOf(it to null))) }
        vm.overlays.filter { shownLayers[it.id] == true }.forEach { o -> o.credit?.let { add(o.label to it) } }
        (vm.directions.current as? ModeResult.Routes)?.takeIf { directionsShown }?.answer?.credits?.takeIf { it.isNotEmpty() }?.let {
            add("Routes" to OverlayCredit(listOf(it.joinToString(", ") to null)))
        }
        if (vm.addressesOn && vm.addressCredits.isNotEmpty()) {
            add("Addresses" to OverlayCredit(vm.addressCredits.flatMapIndexed { i, c ->
                listOfNotNull(if (i > 0) ", " to null else null, (c.credit ?: c.name) to c.url)
            }))
        }
    }
    ModalBottomSheet(onDismissRequest = onDismiss) {
        LazyColumn(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            item { Text("Map data and credits", style = MaterialTheme.typography.titleMedium) }
            items(groups) { (title, credit) ->
                Column {
                    Text(title, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
                    CreditText(credit)
                }
            }
            item { Spacer(Modifier.size(32.dp)) }
        }
    }
}

/** Credit parts as text; linked parts open in the browser. */
@Composable
private fun CreditText(credit: OverlayCredit) {
    val link = MaterialTheme.colorScheme.primary
    val text = buildAnnotatedString {
        for ((part, url) in credit.parts) {
            if (url != null && PlaceLinksText.isWebUrl(url)) {
                withLink(LinkAnnotation.Url(url, TextLinkStyles(SpanStyle(color = link, textDecoration = TextDecoration.Underline)))) { append(part) }
            } else {
                append(part)
            }
        }
    }
    Text(text, style = MaterialTheme.typography.bodyMedium)
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PlaceChooser(places: List<PlaceSummary>, onPick: (PlaceSummary) -> Unit, onDismiss: () -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Text(
            "${places.size} places here",
            style = MaterialTheme.typography.titleMedium,
            modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 8.dp),
        )
        LazyColumn(Modifier.padding(bottom = 24.dp)) {
            items(places, key = { it.id }) { p ->
                PlaceRow(p, null, onClick = { onPick(p) })
            }
        }
    }
}

/** Layers: base map (Plain, Detailed, Dark) and, once any exist, overlays on top. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun LayersSheet(vm: MainViewModel, onDismiss: () -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            Modifier.verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, bottom = 32.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            // The look of the map first, as pictures with names (docs/DESIGN.md).
            Text("Look of the map", style = MaterialTheme.typography.titleMedium, modifier = Modifier.semantics { heading() })
            LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.selectableGroup()) {
                item(key = Looks.AUTO) {
                    LookSwatch(Looks.AUTO, "Automatic", vm.lookChoice == Looks.AUTO || vm.looks.none { it.id == vm.lookChoice }) { vm.chooseLook(Looks.AUTO) }
                }
                items(vm.looks, key = { it.id }) { l -> LookSwatch(l.id, l.name, vm.lookChoice == l.id) { vm.chooseLook(l.id) } }
            }
            Text(
                when {
                    vm.showingSavedStyle -> "Offline: showing the map your regions were saved with. Your choice comes back once the server is reachable."
                    vm.hasOfflineData -> "Saved maps keep the look they were saved with; remove a region's map and it is saved again with this one over Wi-Fi."
                    else -> "Automatic is ${vm.looks.firstOrNull { it.id == Looks.STANDARD }?.name ?: "Standard"} by day" +
                        (if (vm.looks.any { it.id == Looks.DARK }) " and Dark in the dark theme." else ".")
                },
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (vm.overlays.any { it.listed && it.available }) {
                Text("On top", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 16.dp).semantics { heading() })
                vm.overlays.filter { it.listed && it.available }.forEach { layer ->
                    val on = vm.overlaysOn[layer.id] ?: layer.defaultOn
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 56.dp).toggleable(value = on, role = Role.Switch) { vm.setOverlay(layer.id, it) },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(layer.label, Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
                        Switch(checked = on, onCheckedChange = null)
                    }
                    if (on) Box(Modifier.padding(start = 8.dp, bottom = 6.dp)) { layer.Legend() }
                }
            }
        }
    }
}

/** Confirms an `openplaces://connect` link, showing which server it points at, before saving it. */
@Composable
fun ConnectDialog(vm: MainViewModel) {
    vm.pendingConnect?.let { pending ->
        AlertDialog(
            onDismissRequest = vm::cancelConnect,
            title = { Text("Connect to this server?") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(pending.host, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                    Text(pending.serverUrl, style = MaterialTheme.typography.bodySmall)
                    Text(
                        "OpenPlaces will load places from this server using the token in the link. " +
                            "Only continue if you made this link on your own server's web portal." +
                            if (vm.server != null) " This replaces the server you use now." else "",
                    )
                }
            },
            confirmButton = { TextButton(onClick = vm::confirmConnect) { Text("Connect") } },
            dismissButton = { TextButton(onClick = vm::cancelConnect) { Text("Cancel") } },
        )
    }
}

private fun locationEnabled(context: Context): Boolean {
    val lm = context.getSystemService(Context.LOCATION_SERVICE) as? LocationManager ?: return true
    return LocationManagerCompat.isLocationEnabled(lm)
}

/** The search bar: 56 dp, full corners; suggestions come while typing, Enter searches. */
@Composable
private fun SearchField(
    query: String,
    placeholder: String,
    onQueryChange: (String) -> Unit,
    onSearch: () -> Unit,
    onClear: () -> Unit,
) {
    Surface(shape = CircleShape, shadowElevation = 4.dp, color = MaterialTheme.colorScheme.surfaceContainerHigh) {
        TextField(
            value = query,
            onValueChange = onQueryChange,
            modifier = Modifier.fillMaxWidth().heightIn(min = 56.dp),
            placeholder = { Text(placeholder, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            singleLine = true,
            leadingIcon = { Icon(Icons.Rounded.Search, contentDescription = null) },
            trailingIcon = {
                if (query.isNotEmpty()) IconButton(onClick = onClear) { Icon(Icons.Rounded.Close, contentDescription = "Clear search") }
            },
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            keyboardActions = KeyboardActions(onSearch = { onSearch() }),
            colors = TextFieldDefaults.colors(
                focusedContainerColor = Color.Transparent,
                unfocusedContainerColor = Color.Transparent,
                focusedIndicatorColor = Color.Transparent,
                unfocusedIndicatorColor = Color.Transparent,
            ),
        )
    }
}

@Composable
private fun OfflineBanner(onRetry: () -> Unit) {
    Surface(shape = RoundedCornerShape(20.dp), shadowElevation = 2.dp, color = MaterialTheme.colorScheme.tertiaryContainer) {
        Row(Modifier.padding(start = 14.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            Text("Offline: places from this phone", style = MaterialTheme.typography.labelLarge)
            TextButton(onClick = onRetry) { Text("Retry") }
        }
    }
}

@Composable
private fun MapHint(text: String) {
    Surface(shape = RoundedCornerShape(20.dp), shadowElevation = 3.dp, color = MaterialTheme.colorScheme.inverseSurface) {
        Text(
            text,
            color = MaterialTheme.colorScheme.inverseOnSurface,
            style = MaterialTheme.typography.labelMedium,
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
        )
    }
}

@Composable
internal fun UpdateBanner(vm: MainViewModel) {
    val context = LocalContext.current
    val state = vm.update
    if (state is UpdateState.None || vm.updateDismissed && state !is UpdateState.Downloading) return

    // Right after the download only: not every time the banner shows again.
    LaunchedEffect(state) {
        if (state is UpdateState.Ready) vm.takeAutoInstall()?.let { Intents.installApk(context, it) }
    }

    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.secondaryContainer), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(start = 16.dp, end = 8.dp, top = 12.dp, bottom = 4.dp)) {
            val release = when (state) {
                is UpdateState.Available -> state.release
                is UpdateState.Downloading -> state.release
                is UpdateState.Ready -> state.release
                is UpdateState.Failed -> state.release
                UpdateState.None -> return@Column
            }
            Text(if (state is UpdateState.Failed && state.final) "OpenPlaces ${release.versionName} can't be installed" else "OpenPlaces ${release.versionName} is available", style = MaterialTheme.typography.titleSmall)
            when (state) {
                is UpdateState.Downloading -> {
                    Spacer(Modifier.size(8.dp))
                    LinearProgressIndicator(progress = { state.progress }, modifier = Modifier.fillMaxWidth().padding(end = 8.dp))
                    Spacer(Modifier.size(12.dp))
                }
                is UpdateState.Failed -> Text(state.message, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                else -> Unit
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                if (state !is UpdateState.Downloading) TextButton(onClick = vm::dismissUpdate) { Text(if (state is UpdateState.Failed && state.final) "OK" else "Later") }
                when (state) {
                    is UpdateState.Failed -> if (!state.final) TextButton(onClick = {
                        if (Intents.canInstallPackages(context)) vm.downloadUpdate() else Intents.openInstallPermissionSettings(context)
                    }) { Text("Try again") }
                    is UpdateState.Available -> TextButton(onClick = {
                        if (Intents.canInstallPackages(context)) {
                            vm.downloadUpdate()
                        } else {
                            Intents.openInstallPermissionSettings(context)
                        }
                    }) { Text("Download") }
                    is UpdateState.Ready -> TextButton(onClick = { Intents.installApk(context, state.apk) }) { Text("Install") }
                    else -> Unit
                }
            }
        }
    }
}

@Composable
private fun ConnectionCard(connection: Connection, host: String?, onOpenSettings: () -> Unit, onRetry: () -> Unit) {
    val (title, body, action) = when (connection) {
        is Connection.Connected -> return
        Connection.Connecting -> {
            Surface(shape = RoundedCornerShape(20.dp), shadowElevation = 2.dp) {
                Row(Modifier.padding(horizontal = 14.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
                    Spacer(Modifier.width(10.dp))
                    Text("Connecting to ${host ?: "server"}…", style = MaterialTheme.typography.labelLarge)
                }
            }
            return
        }
        Connection.NotConfigured -> Triple(
            "Welcome to OpenPlaces",
            "It shows places from a server you or a friend run.\n" +
                "1. On that server's web portal, choose \u201cConnect a phone\u201d and open the link (or scan its QR code) on this phone. " +
                "Or type its address and token in Settings.\n" +
                "2. If you like, tap the location button to see where you are.\n" +
                "3. Search, or tap a place on the map.",
            "Open Settings" to onOpenSettings,
        )
        Connection.Unauthorized -> Triple(
            "Token not accepted",
            "${host ?: "The server"} no longer accepts this phone's token; it may have been revoked. " +
                "Get a new link from the server's web portal, or enter a new token in Settings.",
            "Open settings" to onOpenSettings,
        )
        Connection.Offline -> Triple(
            "Offline",
            "Can't reach ${host ?: "the server"}. Check your connection, then try again.",
            "Retry" to onRetry,
        )
        is Connection.Failed -> Triple("Server problem", connection.message, "Retry" to onRetry)
    }
    Card(modifier = Modifier.fillMaxWidth(), elevation = CardDefaults.cardElevation(defaultElevation = 3.dp)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(title, style = MaterialTheme.typography.titleMedium)
            Text(body, style = MaterialTheme.typography.bodyMedium)
            FilledTonalButton(onClick = action.second, modifier = Modifier.align(Alignment.End)) { Text(action.first) }
        }
    }
}
