package app.openplaces.ui

import android.Manifest
import android.content.Context
import android.location.LocationManager
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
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
import androidx.compose.material3.HorizontalDivider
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
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.location.LocationManagerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import app.openplaces.data.PlaceSummary
import app.openplaces.data.PlaceLinksText
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import coil.compose.AsyncImage
import kotlinx.coroutines.launch

@Composable
fun MainScreen(vm: MainViewModel, onOpenSettings: () -> Unit) {
    val context = LocalContext.current
    val focus = LocalFocusManager.current
    val snackbar = remember { SnackbarHostState() }
    val scope = rememberCoroutineScope()
    val mapHandle = remember { MapHandle() }
    var showLayers by rememberSaveable { mutableStateOf(false) }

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

    BackHandler(enabled = vm.searchResults != null) { vm.closeResults() }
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

    Box(Modifier.fillMaxSize()) {
        PlacesMap(
            styleUrl = vm.styleUrl,
            initialCamera = vm.initialCamera,
            places = vm.shownPlaces,
            found = vm.foundIds,
            selectedId = vm.sheet?.summary?.id,
            overlays = vm.overlays,
            overlaysOn = shownLayers,
            cameraCommands = vm.cameraCommands,
            handle = mapHandle,
            onCameraIdle = vm::onCameraIdle,
            onTap = vm::onMapTap,
            onPick = { lat, lon, placeId -> d.pick(lat, lon, placeId) },
            modifier = Modifier.fillMaxSize(),
        )

        if (d.following != null) {
            FollowView(vm)
        } else Column(
            Modifier
                .fillMaxWidth()
                .statusBarsPadding()
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (!directionsShown) SearchField(
                query = vm.query,
                onQueryChange = vm::onQueryChange,
                onSearch = {
                    focus.clearFocus()
                    vm.search()
                },
                onClear = vm::clearSearch,
                onOpenSettings = onOpenSettings,
            )
            if (directionsShown) {
                if (d.picking) MapHint("Tap the map to choose ${if (d.active == 0) "the start" else if (d.active == d.stops.size - 1) "the destination" else "stop ${'A' + d.active}"}")
            } else if (vm.searching || vm.searchResults != null) {
                SearchResults(
                    results = vm.searchResults,
                    searching = vm.searching,
                    liveSearching = vm.liveSearching,
                    liveNote = vm.liveNote,
                    onPick = {
                        focus.clearFocus()
                        vm.openPlace(it, flyTo = true)
                    },
                )
            } else if (vm.categories.isNotEmpty()) {
                CategoryChips(vm)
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

        Column(
            Modifier
                .align(Alignment.BottomCenter)
                .navigationBarsPadding()
                .padding(bottom = 36.dp, start = 80.dp, end = 80.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            // Quiet: the best-known places are already on the map.
            if (vm.truncated) MapHint("Zoom in to see more places")
            if (vm.loadingPlaces) {
                Spacer(Modifier.size(6.dp))
                CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp)
            }
        }

        // Credits: the places' source, and every layer while it shows.
        Column(
            Modifier
                .align(Alignment.BottomStart)
                .navigationBarsPadding()
                .padding(start = 8.dp, bottom = 30.dp, end = 88.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            vm.overlays.filter { shownLayers[it.id] == true }.mapNotNull { it.credit }.forEach { CreditLine(it) }
            // Route credits while a route shows.
            (d.current as? ModeResult.Routes)?.takeIf { directionsShown }?.answer?.credits?.takeIf { it.isNotEmpty() }?.let {
                CreditLine(OverlayCredit(listOf("Routes: ${it.joinToString(", ")}" to null)))
            }
            (vm.connection as? Connection.Connected)?.config?.attribution?.takeIf { it.isNotBlank() }?.let { text ->
                CreditLine(OverlayCredit(listOf("Places: $text" to null)))
            }
        }

        // Only when there is a choice to make: no empty Layers sheet.
        if (!directionsShown && (vm.baseMapOptions.size > 1 || vm.overlays.any { it.listed && it.available })) {
            SmallFloatingActionButton(
                onClick = { showLayers = true },
                containerColor = MaterialTheme.colorScheme.surface,
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .navigationBarsPadding()
                    .padding(end = 20.dp, bottom = 100.dp),
            ) {
                Icon(Icons.Filled.Layers, contentDescription = "Layers")
            }
        }

        if (!directionsShown && d.available) {
            SmallFloatingActionButton(
                onClick = { vm.openDirections(null) },
                containerColor = MaterialTheme.colorScheme.surface,
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .navigationBarsPadding()
                    .padding(end = 20.dp, bottom = 152.dp),
            ) {
                Icon(Icons.Filled.Directions, contentDescription = "Directions")
            }
        }

        if (!directionsShown) FloatingActionButton(
            onClick = {
                if (hasLocationPermission(context)) {
                    showLocation()
                } else {
                    permissionLauncher.launch(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION))
                }
            },
            modifier = Modifier
                .align(Alignment.BottomEnd)
                .navigationBarsPadding()
                .padding(end = 16.dp, bottom = 32.dp),
        ) {
            Icon(Icons.Filled.MyLocation, contentDescription = "Show my location")
        }

        if (d.following != null) {
            FollowBar(vm, Modifier.align(Alignment.BottomCenter))
        } else if (d.open) {
            DirectionsPanel(vm, onLocate = { i -> locateIndex = i; askToLocate() }, modifier = Modifier.align(Alignment.BottomCenter))
        }

        SnackbarHost(
            snackbar,
            Modifier
                .align(Alignment.BottomCenter)
                .navigationBarsPadding()
                .padding(bottom = 96.dp),
        )
    }

    vm.sheet?.let { sheet ->
        PlaceDetailsSheet(
            sheet = sheet, onDismiss = vm::closeSheet, onRetry = { vm.retryDetails() },
            onDirections = if (d.available) ({ p -> vm.openDirections(p) }) else null,
        ) {
            contributionItems(vm, sheet)
        }
    }

    vm.overlays.forEach { it.Content() }

    vm.chooser?.let { list -> PlaceChooser(list, onPick = { vm.openPlace(it, flyTo = false) }, onDismiss = vm::closeChooser) }

    if (showLayers) LayersSheet(vm, onDismiss = { showLayers = false })
}

/** One credit line on the map; linked parts open in the browser. */
@Composable
private fun CreditLine(credit: OverlayCredit) {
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
    Text(
        text,
        style = MaterialTheme.typography.labelSmall,
        color = Color(0xFF333333),
        modifier = Modifier
            .background(Color.White.copy(alpha = 0.75f), RoundedCornerShape(4.dp))
            .padding(horizontal = 4.dp),
    )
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
                ResultRow(p, onClick = { onPick(p) })
                HorizontalDivider()
            }
        }
    }
}

/** Layers: base map (Plain, Detailed, Dark) and, once any exist, overlays on top. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun LayersSheet(vm: MainViewModel, onDismiss: () -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(Modifier.padding(start = 16.dp, end = 16.dp, bottom = 32.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            val options = vm.baseMapOptions
            if (options.size > 1) {
                Text("Base map", style = MaterialTheme.typography.titleMedium)
                options.forEach { o ->
                    Row(
                        Modifier.fillMaxWidth().clickable { vm.chooseBaseMap(o.id) }.padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        RadioButton(selected = vm.baseMap == o.id, onClick = { vm.chooseBaseMap(o.id) })
                        Text(o.id.label, style = MaterialTheme.typography.bodyLarge)
                    }
                }
                if (vm.hasOfflineData) {
                    Text(
                        if (vm.showingSavedStyle) {
                            "Offline: showing the map your regions were saved with. Your choice comes back once the server is reachable."
                        } else {
                            "Saved regions keep the map they were saved with. Offline, the app shows that one; tap Update on a region to save it with this base map."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            if (vm.overlays.any { it.listed && it.available }) {
                Text("On top", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 12.dp))
                vm.overlays.filter { it.listed && it.available }.forEach { layer ->
                    val on = vm.overlaysOn[layer.id] ?: layer.defaultOn
                    Row(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(layer.label, Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
                        Switch(checked = on, onCheckedChange = { vm.setOverlay(layer.id, it) })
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

@Composable
private fun SearchField(
    query: String,
    onQueryChange: (String) -> Unit,
    onSearch: () -> Unit,
    onClear: () -> Unit,
    onOpenSettings: () -> Unit,
) {
    Surface(shape = RoundedCornerShape(28.dp), shadowElevation = 4.dp, tonalElevation = 2.dp) {
        TextField(
            value = query,
            onValueChange = onQueryChange,
            modifier = Modifier.fillMaxWidth(),
            placeholder = { Text("Search places") },
            singleLine = true,
            leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
            trailingIcon = {
                Row {
                    if (query.isNotEmpty()) {
                        IconButton(onClick = onClear) { Icon(Icons.Filled.Close, contentDescription = "Clear search") }
                    }
                    IconButton(onClick = onOpenSettings) { Icon(Icons.Filled.Settings, contentDescription = "Settings") }
                }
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
private fun CategoryChips(vm: MainViewModel) {
    LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp), contentPadding = PaddingValues(horizontal = 2.dp)) {
        items(vm.categories, key = { it.name }) { c ->
            FilterChip(
                selected = vm.selectedCategory == c.name,
                onClick = { vm.selectCategory(c.name) },
                label = { Text(c.name) },
                colors = FilterChipDefaults.filterChipColors(containerColor = MaterialTheme.colorScheme.surface),
                elevation = FilterChipDefaults.filterChipElevation(elevation = 2.dp),
            )
        }
    }
}

@Composable
private fun SearchResults(
    results: List<PlaceSummary>?,
    searching: Boolean,
    liveSearching: Boolean,
    liveNote: String?,
    onPick: (PlaceSummary) -> Unit,
) {
    Surface(shape = RoundedCornerShape(16.dp), shadowElevation = 4.dp, modifier = Modifier.fillMaxWidth()) {
        Column {
            // Live search still asking the source: a thin bar over the stored results.
            if (liveSearching) LinearProgressIndicator(Modifier.fillMaxWidth().height(2.dp))
            when {
                searching && results == null -> Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(Modifier.size(28.dp))
                }
                results.isNullOrEmpty() -> Text(
                    if (liveSearching) "Searching more widely…" else "No places match.",
                    Modifier.padding(20.dp),
                )
                else -> LazyColumn(Modifier.heightIn(max = 380.dp)) {
                    items(results, key = { it.id }) { p ->
                        ResultRow(p, onClick = { onPick(p) })
                        HorizontalDivider()
                    }
                }
            }
            liveNote?.let {
                Text(
                    it,
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                )
            }
        }
    }
}

@Composable
private fun OfflineBanner(onRetry: () -> Unit) {
    Surface(shape = RoundedCornerShape(20.dp), shadowElevation = 2.dp, color = MaterialTheme.colorScheme.tertiaryContainer) {
        Row(Modifier.padding(start = 14.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            Text("Offline: saved regions only", style = MaterialTheme.typography.labelLarge)
            TextButton(onClick = onRetry) { Text("Retry") }
        }
    }
}

@Composable
private fun ResultRow(p: PlaceSummary, onClick: () -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (p.thumbnail != null) {
            AsyncImage(
                model = p.thumbnail,
                contentDescription = null,
                contentScale = ContentScale.Crop,
                modifier = Modifier.size(48.dp).clip(RoundedCornerShape(8.dp)),
            )
            Spacer(Modifier.width(12.dp))
        }
        Column(Modifier.weight(1f)) {
            Text(p.name, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val meta = listOfNotNull(ratingText(p.rating, p.reviewCount), p.category, p.priceRange).joinToString(" · ")
            if (meta.isNotEmpty()) Text(meta, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            p.address?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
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
private fun UpdateBanner(vm: MainViewModel) {
    val context = LocalContext.current
    val state = vm.update
    if (state is UpdateState.None || vm.updateDismissed && state is UpdateState.Available) return

    LaunchedEffect(state) {
        if (state is UpdateState.Ready) Intents.installApk(context, state.apk)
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
            Text("OpenPlaces ${release.versionName} is available", style = MaterialTheme.typography.titleSmall)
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
                if (state is UpdateState.Available) TextButton(onClick = vm::dismissUpdate) { Text("Later") }
                when (state) {
                    is UpdateState.Available, is UpdateState.Failed -> TextButton(onClick = {
                        if (Intents.canInstallPackages(context)) {
                            vm.downloadUpdate()
                        } else {
                            Intents.openInstallPermissionSettings(context)
                        }
                    }) { Text(if (state is UpdateState.Failed) "Try again" else "Download") }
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
            "No server connected",
            "OpenPlaces shows places from a server you or a friend run. Open that server's web portal, " +
                "choose \u201cConnect a phone\u201d, and open the link (or scan its QR code) on this phone. " +
                "You can also type the address and token in Settings.",
            "Settings" to onOpenSettings,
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
