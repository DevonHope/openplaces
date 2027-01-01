package app.openplaces.ui

import android.app.Application
import android.os.SystemClock
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import app.openplaces.BuildConfig
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.AppRelease
import app.openplaces.data.Area
import app.openplaces.data.AppUpdate
import app.openplaces.data.Bbox
import app.openplaces.data.CameraSpot
import app.openplaces.data.Category
import app.openplaces.data.ConnectLink
import app.openplaces.data.DeviceToken
import app.openplaces.data.LatLon
import app.openplaces.data.Me
import app.openplaces.data.Place
import app.openplaces.data.PlaceSummary
import app.openplaces.data.ServerConfig
import app.openplaces.data.ServerChange
import app.openplaces.data.ServerSettings
import app.openplaces.data.ServerUrl
import app.openplaces.data.SettingsStore
import app.openplaces.data.OfflineDb
import app.openplaces.data.PlacesResponse
import app.openplaces.data.Hit
import app.openplaces.data.SearchHits
import app.openplaces.data.metres
import app.openplaces.data.SearchMerge
import app.openplaces.data.TransitLine
import app.openplaces.data.AddressResult
import app.openplaces.data.AddressSheet
import app.openplaces.data.AddressText
import app.openplaces.data.Contributions
import app.openplaces.data.Media
import app.openplaces.data.Note
import app.openplaces.data.PendingUpload
import app.openplaces.media.MediaPrep
import app.openplaces.media.UploadQueue
import app.openplaces.ui.overlays.BikeLanesOverlay
import app.openplaces.ui.overlays.ClosuresOverlay
import app.openplaces.ui.overlays.DirectionsLayer
import app.openplaces.ui.overlays.TrafficOverlay
import app.openplaces.ui.overlays.TransitOverlay
import app.openplaces.data.Stop
import app.openplaces.ui.overlays.ContributionsOverlay
import app.openplaces.ui.overlays.SharedMobilityOverlay
import app.openplaces.data.TileAuth
import app.openplaces.ui.overlays.MeshtasticOverlay
import app.openplaces.data.AreaMerge
import app.openplaces.data.EventHub
import app.openplaces.data.ServerEvent
import app.openplaces.data.Appearance
import app.openplaces.data.Look
import app.openplaces.data.Looks
import app.openplaces.data.PlaceViews
import app.openplaces.data.PlaceMarkers
import app.openplaces.data.TapSelection
import app.openplaces.data.ListsCache
import app.openplaces.data.SaveTarget
import app.openplaces.data.Saved
import app.openplaces.data.SavedPlaces
import app.openplaces.ui.overlays.ListsOverlay
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.withContext
import kotlinx.coroutines.FlowPreview
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.debounce
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.launch
import coil.imageLoader
import app.openplaces.sync.PlaceSyncWork
import app.openplaces.data.PlaceSync
import app.openplaces.data.SyncProgress
import app.openplaces.data.SyncStatus
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.withTimeout
import java.io.File

/** Used until a server is connected (and when its config names no style). */
const val DEFAULT_STYLE_URL = "https://tiles.openfreemap.org/styles/liberty"

/** What the camera shows once it stops moving: one box, or two across the antimeridian. */
data class Viewport(val boxes: List<Bbox>, val center: LatLon, val zoom: Double)

sealed interface Connection {
    data object NotConfigured : Connection
    data object Connecting : Connection
    data class Connected(val config: ServerConfig) : Connection
    /** 401: the token was revoked or never existed. */
    data object Unauthorized : Connection
    data object Offline : Connection
    data class Failed(val message: String) : Connection
}

sealed interface CameraCommand {
    data class FlyTo(val lat: Double, val lon: Double, val zoom: Double?) : CameraCommand
    data class JumpTo(val lat: Double, val lon: Double, val zoom: Double) : CameraCommand
    /** Show the point in the upper part of the map, above a sheet (after flying to [zoom] if given). */
    data class Reveal(val lat: Double, val lon: Double, val zoom: Double?) : CameraCommand
    /** Show the box [bbox] (minLon, minLat, maxLon, maxLat), with room around it. */
    data class Fit(val bbox: Bbox) : CameraCommand
    /** Show all of [bbox] between the search bar and the small results sheet, no closer than a few streets. */
    data class Overview(val bbox: Bbox) : CameraCommand
}

data class PlaceSheet(
    val summary: PlaceSummary,
    val place: Place? = null,
    val error: String? = null,
    /** From the phone's copy (the server can't be reached): no reviews, photos or description. */
    val fromCopy: Boolean = false,
) {
    val loading get() = place == null && error == null
}

sealed interface UpdateState {
    data object None : UpdateState
    data class Available(val release: AppRelease) : UpdateState
    data class Downloading(val release: AppRelease, val progress: Float) : UpdateState
    data class Ready(val release: AppRelease, val apk: File) : UpdateState
    /** [final]: trying again can't help (another app, or signed by somebody else). */
    data class Failed(val release: AppRelease, val message: String, val final: Boolean = false) : UpdateState
}

sealed interface ContributionsState {
    data object Loading : ContributionsState
    data class Loaded(val contributions: Contributions) : ContributionsState
    /** No connection: notes and photos aren't saved on the phone, so nothing is shown. */
    data object Offline : ContributionsState
    data class Failed(val message: String) : ContributionsState
}

sealed interface TestResult {
    data object Running : TestResult
    data class Ok(val me: Me) : TestResult
    data class Error(val message: String) : TestResult
}

/** Places fetch request: the viewport plus the chosen category; waits [delayMs] for quiet first. */
private data class PlacesRequest(val viewport: Viewport?, val category: String?, val generation: Int, val delayMs: Long)

@OptIn(FlowPreview::class)
class MainViewModel(app: Application) : AndroidViewModel(app) {
    private val store = SettingsStore(app)
    /** The client of the current server; the `/events` connection follows it. */
    private val client = MutableStateFlow<ApiClient?>(null)
    private var api: ApiClient?
        get() = client.value
        set(value) { client.value = value }
    private val offlineDb = OfflineDb.get(app)
    // Opened on first use, which is always off the main thread (opening may migrate it).
    private val copyRef = lazy { offlineDb.copy }
    private val offline by copyRef

    /** The copy of places or saved maps exist on this phone, so the app can work without the server. */
    var hasOfflineData by mutableStateOf(false); private set
    /** The last call fell back to the phone's copy because the server was unreachable. */
    var offlineMode by mutableStateOf(false); private set

    /** Who this app is to the server for shared bikes: new for every start (docs/API.md). */
    private val mobilityClient = java.util.UUID.randomUUID().toString().replace("-", "")

    /** The app's one `/events` connection, shared by the map and the regions screen. */
    val events = EventHub(viewModelScope, client, open = { it.events(client = mobilityClient) })

    val regions = RegionsModel(
        scope = viewModelScope,
        api = { api },
        hub = events,
        storeRef = copyRef,
        tiles = MapTiles(app),
        styleUrl = { chosenStyleUrl },
        unmetered = { !PlaceSyncWork.metered(app) },
        onMessage = { messages.trySend(it) },
        onUnauthorized = { connection = Connection.Unauthorized },
        onSavedChanged = { viewModelScope.launch { refreshOfflineFlag() } },
    )

    var server by mutableStateOf(store.server()); private set

    /** The user's own lists (hidden when the server is older than them). */
    val lists: ListsModel = ListsModel(
        scope = viewModelScope,
        api = { api },
        server = { server?.serverUrl },
        hub = events,
        cache = ListsCache(File(app.noBackupFilesDir, "lists.json")),
        onUnauthorized = { connection = Connection.Unauthorized },
        changed = { listsLayer.draw() },
    )
    private val listsLayer = ListsOverlay({ lists }) { openSaved(it.item) }
    var connection by mutableStateOf<Connection>(Connection.NotConfigured); private set
    /** The last /config this server gave; kept offline, so a shown route stays usable. */
    private var lastConfig by mutableStateOf<ServerConfig?>(null)

    val directions: DirectionsModel = DirectionsModel(
        scope = viewModelScope,
        api = { api },
        config = { lastConfig?.directions },
        near = { lastViewport?.center },
        placeById = { id -> places.firstOrNull { it.id == id } ?: searchResults?.firstOrNull { it.id == id } },
        camera = { cameraChannel.trySend(it) },
        milesStore = Pair({ store.directionsMiles }, { v: Boolean -> store.directionsMiles = v }),
        transitStore = Pair({ store.transitWishes }, { v: app.openplaces.data.TransitWishes -> store.transitWishes = v }),
        changed = { directionsLayer.draw() },
        geocode = { q -> api?.takeIf { addressesOn }?.let { c -> runCatching { c.geocode(q, lastViewport?.center, 4) }.getOrNull() } },
        reverse = { lat, lon -> api?.takeIf { addressesOn }?.let { c -> runCatching { c.reverse(lat, lon) }.getOrNull() } },
        shortcuts = {
            SavedPlaces.shortcuts(lists.lists).map { (i, l) ->
                Suggestion("${l.icon} ${i.name}", SavedPlaces.where(i) ?: l.name, Stop(i.lat, i.lon, i.name, i.placeId))
            }
        },
    )
    private val directionsLayer = DirectionsLayer({ directions }, { addressSheet?.let { it.lat to it.lon } })

    /** Start was tapped: the screen asks for location (if needed) and then calls [startFollowing]. */
    var startRequested by mutableStateOf(false); private set

    fun requestStart() { startRequested = true }

    fun startFollowing() {
        startRequested = false
        directions.startFollowing()
    }

    fun cancelStart() { startRequested = false }

    /** "Directions": ours, to [place] (from here when location is already allowed). */
    fun openDirections(place: PlaceSummary?) {
        closeSheet()
        directions.openTo(place)
        val app = getApplication<Application>()
        if (place != null && directions.stops.firstOrNull() == null && hasLocationPermission(app)) {
            viewModelScope.launch {
                PhoneLocation.current(app, 10_000)?.let { loc ->
                    if (directions.stops.firstOrNull() == null) directions.set(0, Stop(loc.latitude, loc.longitude, DirectionsModel.MY_LOCATION))
                }
            }
        }
    }

    /** "My location" for a stop (permission already given). */
    fun locateStop(i: Int) {
        viewModelScope.launch {
            val loc = PhoneLocation.current(getApplication())
            if (loc == null) messages.send("Couldn't find where you are. Is location on?")
            else directions.set(i, Stop(loc.latitude, loc.longitude, DirectionsModel.MY_LOCATION))
        }
    }

    /** Public transit; its stop and run sheets also open from a transit trip in directions. */
    val transitOverlay = TransitOverlay(
        viewModelScope, { api }, { server?.serverUrl }, mobilityClient,
        Pair({ store.transitHidden }, { v: Set<String> -> store.transitHidden = v }), { cameraChannel.trySend(it) },
        onOpen = ::closeDetails,
    )

    /** Optional map layers, in the order the Layers sheet lists them (the route first, unlisted). */
    val overlays: List<MapOverlay> = listOf(
        directionsLayer,
        listsLayer,
        BikeLanesOverlay(viewModelScope, { api }, { server?.serverUrl }),
        ClosuresOverlay(viewModelScope, { api }, ::closeDetails) { lastConfig?.closures != null },
        TrafficOverlay({ lastConfig?.trafficColors }, { server?.serverUrl }, { !offlineMode && connection !is Connection.Offline }),
        ContributionsOverlay(viewModelScope, { api }) { p -> openPlace(PlaceSummary(p.id, p.name, null, p.lat, p.lon), flyTo = false) },
        MeshtasticOverlay(viewModelScope, { api }, ::closeDetails),
        SharedMobilityOverlay(viewModelScope, { api }, mobilityClient, { effectiveOverlays[TransitOverlay.ID] == true }, ::closeDetails),
        transitOverlay,
    )

    /** Files on their way to the server (also after the app was closed and opened again). */
    val uploads = UploadQueue.get(app)

    var contributions by mutableStateOf<ContributionsState?>(null); private set

    /** For loading photos and videos: their URLs and the header they need (this server only). */
    val mediaApi: ApiClient? get() = api
    private var contributionsJob: Job? = null

    // ---- appearance and the look of the map (kept on the phone)

    var appearance by mutableStateOf(store.appearance); private set

    fun changeAppearance(a: Appearance) {
        appearance = a
        store.appearance = a
    }

    /** The phone's own dark mode; the activity keeps it current. */
    var systemDark by mutableStateOf(false)
    val darkTheme get() = appearance.dark(systemDark)

    /** The server's looks (from the last /config, kept for the next start and offline). */
    var looks by mutableStateOf(Looks.offered(store.looks, null, DEFAULT_STYLE_URL)); private set
    /** A look's id, or Automatic. */
    var lookChoice by mutableStateOf(store.look); private set

    fun chooseLook(id: String) {
        lookChoice = id
        store.look = id
    }

    var overlaysOn by mutableStateOf(store.overlays()); private set
    /** Styles the saved regions' maps were saved with, newest first. */
    private var savedStyles by mutableStateOf<List<String?>>(emptyList())
    /** The look the user picked (Automatic resolved by the theme). */
    val chosenLook: Look get() = Looks.resolve(looks, lookChoice, darkTheme)
    val chosenStyleUrl get() = chosenLook.styleUrl
    /**
     * What the map draws: the chosen look, except offline, where it falls back to the style
     * the saved regions were saved with (only that map is on the phone).
     */
    val look: Look get() {
        val offline = hasOfflineData && (offlineMode || connection is Connection.Offline)
        return if (offline) Looks.offline(chosenLook, looks, savedStyles) else chosenLook
    }
    /** True when the map shows the saved regions' style instead of the chosen one (offline). */
    val showingSavedStyle get() = look != chosenLook

    // ---- how Explore shows the places (kept on the phone)

    var placesView by mutableStateOf(store.placesView); private set
    var placesSort by mutableStateOf(store.placesSort); private set
    var fourPlus by mutableStateOf(store.fourPlus); private set

    fun showAs(v: PlaceViews.View) { placesView = v; store.placesView = v }

    fun sortBy(s: PlaceViews.Sort) { placesSort = s; store.placesSort = s }

    fun filterFourPlus(on: Boolean) { fourPlus = on; store.fourPlus = on }

    /** The list's rows: the map's places, filtered and sorted; distance from the middle of the map. */
    val listRows: List<PlaceSummary> get() = PlaceViews.rows(places, fourPlus, placesSort, lastViewport?.center)

    /** The sheet of the one thing that is open, and how far it is drawn up. */
    val detailSheet = SheetState(1)

    /** Something picked on the map (a place, an address, a stop, a bike ...) has its sheet open. */
    val detailOpen get() = sheet != null || addressSheet != null || overlays.any { it.showing }

    fun closeDetails() {
        closeSheet()
        closeAddress()
        overlays.forEach { it.closeSheet() }
    }

    /** Explore's start: the map with nothing open over it. */
    fun exploreStart() {
        closeDetails()
        chooser = null
        clearSearch()
    }

    fun setOverlay(id: String, on: Boolean) {
        store.setOverlay(id, on)
        overlaysOn = store.overlays()
    }

    /** The base style's own credits, from the map. */
    var baseCredits by mutableStateOf<List<Pair<String, String?>>>(emptyList())

    /** Each layer: shown on the map now (switched on, and offered by this server). */
    val effectiveOverlays: Map<String, Boolean>
        get() = overlays.associate { it.id to (it.available && (overlaysOn[it.id] ?: it.defaultOn)) }

    /** Several places under the finger (a mall, a market hall): the user picks one. */
    var chooser by mutableStateOf<List<PlaceSummary>?>(null); private set

    fun onMapTap(result: TapSelection.Result) {
        when (result) {
            TapSelection.Result.Nothing -> Unit
            is TapSelection.Result.Open -> openPlaceById(result.id)
            is TapSelection.Result.Choose -> {
                val byId = (places + foundPlaces + listOfNotNull(sheet?.summary)).associateBy { it.id }
                chooser = result.ids.mapNotNull { byId[it] }.takeIf { it.isNotEmpty() }
            }
        }
    }

    fun closeChooser() {
        chooser = null
    }

    /**
     * What the map draws: the loaded places plus the open one, if it came from elsewhere. After a
     * search only what it found, all of it.
     */
    val shownPlaces: List<PlaceSummary> by derivedStateOf {
        val layers = effectiveOverlays
        val found = foundPlaces
        var all = PlaceMarkers.shown(if (found.isEmpty()) PlaceViews.filter(places, fourPlus) else emptyList(), sheet?.summary, found)
        if (found.isEmpty() && layers[TransitOverlay.ID] == true) all = PlaceMarkers.withoutTransitStops(all, keep = sheet?.summary?.id)
        // A saved place has its list's badge and name on top: no second marker under it.
        if (layers[ListsOverlay.ID] == true) {
            val saved = SavedPlaces.placeIds(lists.lists)
            if (saved.isNotEmpty()) all = all.filter { it.id !in saved }
        }
        all
    }

    /** Search results get their own (red) marker while they show. */
    val foundIds: Set<Long> get() = foundPlaces.mapTo(HashSet()) { it.id }

    /**
     * Where a new map starts (at launch, and again after Saved or Settings): where the last one
     * stopped, else the stored position, else the server's default once config arrives.
     */
    val initialCamera: CameraSpot?
        get() = lastViewport?.let { CameraSpot(it.center.lat, it.center.lon, it.zoom) } ?: store.camera

    var categories by mutableStateOf<List<Category>>(emptyList()); private set
    var selectedCategory by mutableStateOf<String?>(null); private set
    var places by mutableStateOf<List<PlaceSummary>>(emptyList()); private set
    var truncated by mutableStateOf(false); private set
    var loadingPlaces by mutableStateOf(false); private set

    var query by mutableStateOf(""); private set
    var searchResults by mutableStateOf<List<PlaceSummary>?>(null); private set
    /** A search was sent off: its results are on the map and in the sheet under it, until it is cleared or the text changes. */
    var resultsShown by mutableStateOf(false); private set
    val resultsSheet = SheetState(0)
    /** Where the phone is, for the nearest first; null when it isn't known or not allowed. */
    var me by mutableStateOf<LatLon?>(null); private set
    /** The middle of the map when the search was sent off; the order must not change while the map moves. */
    private var searchedAt by mutableStateOf<LatLon?>(null)
    /** Distances are from the phone while the map is around it, else from the middle of the map. */
    val hitsFrom: LatLon? get() = me?.takeIf { m -> searchedAt?.let { metres(m, it) <= SearchHits.REACH } ?: true } ?: searchedAt
    private val allFar: Boolean get() = hits.isNotEmpty() && searchedAt?.let { !SearchHits.anyNear(hits, it) } == true
    /** Everything found is elsewhere, and the map stayed where it was. */
    val hitsElsewhere: Boolean get() = allFar && SearchHits.single(hits, query).isEmpty()
    /** Everything is elsewhere, and the map went to the one that was meant: it is the first. */
    val hitMeant: Boolean get() = allFar && SearchHits.single(hits, query).isNotEmpty()
    /** Everything found that has a spot on the map, the nearest first. */
    val hits: List<Hit> by derivedStateOf {
        if (resultsShown) SearchHits.order(searchResults.orEmpty(), savedResults, hitsFrom, query, searchedAt) else emptyList()
    }
    private val foundPlaces: List<PlaceSummary> by derivedStateOf {
        if (directions.open || directions.following != null) emptyList() else hits.mapNotNull { h ->
            when (h) {
                is Hit.OfPlace -> h.place
                is Hit.OfSaved -> h.saved.item.let { i -> i.placeId?.let { PlaceSummary(it, i.placeName ?: i.name, i.category, i.lat, i.lon, i.address) } }
            }
        }
    }
    /** The user moved the map since the search: it is not moved for them any more. */
    private var mapMoved = false
    private var meJob: Job? = null
    var searching by mutableStateOf(false); private set
    /** `/places/search/live` is still working; the stored results are already shown. */
    var liveSearching by mutableStateOf(false); private set
    /** A quiet line under the results when live search could not run. */
    var liveNote by mutableStateOf<String?>(null); private set

    var sheet by mutableStateOf<PlaceSheet?>(null); private set
    var pendingConnect by mutableStateOf<ServerSettings?>(null); private set
    var update by mutableStateOf<UpdateState>(UpdateState.None); private set
    var updateDismissed by mutableStateOf(false); private set
    /** What came of "Check for updates" in Settings. */
    var updateCheck by mutableStateOf<String?>(null); private set
    private var lastUpdateCheck = 0L
    var testResult by mutableStateOf<TestResult?>(null); private set

    /** One-off messages for the snackbar. */
    val messages = Channel<String>(Channel.BUFFERED)
    private val cameraChannel = Channel<CameraCommand>(Channel.BUFFERED)
    val cameraCommands = cameraChannel.receiveAsFlow()

    private val placesRequest = MutableStateFlow(PlacesRequest(null, null, 0, 0L))
    var lastViewport by mutableStateOf<Viewport?>(null); private set
    private var searchJob: Job? = null
    private var detailJob: Job? = null
    private var updateJob: Job? = null
    private var testJob: Job? = null

    init {
        // Debounced (never a timer): a pan fires one request ~400 ms after the map stops, a
        // burst of `places` events one ~300 ms after the last; a newer request cancels the one
        // still in flight.
        viewModelScope.launch {
            placesRequest.debounce { it.delayMs }.collectLatest { loadPlaces(it) }
        }
        // A sync that ended (done or stopped) changes what the phone can answer offline.
        viewModelScope.launch {
            var wasRunning = false
            SyncProgress.status.collect { st ->
                if (wasRunning && !st.running) { refreshOfflineFlag(); refreshPlacesOnPhone() }
                wasRunning = st.running
            }
        }
        connect(store.server())
        viewModelScope.launch {
            // Signed out (or never connected): nothing saved may stay, even after a sign-out that was cut short.
            if (store.server() == null) {
                uploads.clear()
                regions.clearAll()
                withContext(Dispatchers.IO) { offline.clearCopy() }
            } else {
                withContext(Dispatchers.IO) { uploads.removeLeftovers() }
                regions.cleanUpInterrupted()
            }
            refreshOfflineFlag()
        }
    }

    private suspend fun refreshOfflineFlag() {
        val maps = withContext(Dispatchers.IO) { offline.savedRegions() }
        hasOfflineData = maps.isNotEmpty() || withContext(Dispatchers.IO) { offline.count() } > 0
        savedStyles = maps.map { it.styleUrl }
        if (!hasOfflineData) offlineMode = false
    }

    /**
     * Runs [remote]; when the server can't be reached (not an HTTP error), or takes longer than
     * [patienceMs], and the phone has a copy, [local] answers instead.
     */
    private suspend fun <T> remoteOrSaved(remote: suspend () -> T, local: () -> T, patienceMs: Long? = null): T {
        return try {
            (if (patienceMs != null && hasOfflineData) withTimeout(patienceMs) { remote() } else remote()).also { offlineMode = false }
        } catch (e: TimeoutCancellationException) {
            // Slow, not gone: the copy answers this time, without the offline banner.
            withContext(Dispatchers.IO) { local() }
        } catch (e: ApiException.Offline) {
            if (!hasOfflineData) throw e
            withContext(Dispatchers.IO) { local() }.also { offlineMode = true }
        }
    }

    // ---- server connection

    private fun connect(settings: ServerSettings?) {
        if (settings?.serverUrl != server?.serverUrl) {
            lastConfig = null
            directions.close()
        }
        server = settings
        api = settings?.let { ApiClient(it.serverUrl, it.token, userAgent = "OpenPlaces-Android/${BuildConfig.VERSION_NAME}") }
        // Map tiles from our own server (bike lanes) carry the token; no other host gets it.
        TileAuth.use(settings?.serverUrl, settings?.token)
        places = emptyList(); categories = emptyList(); selectedCategory = null
        resultsShown = false; searchResults = null; me = null; sheet = null; update = UpdateState.None
        lists.restore()
        refreshConfig()
    }

    /** /config once per launch (and after the server changes or the user taps Retry). */
    fun refreshConfig() {
        val client = api ?: run {
            connection = Connection.NotConfigured
            looks = Looks.offered(emptyList(), null, DEFAULT_STYLE_URL)
            return
        }
        connection = Connection.Connecting
        viewModelScope.launch {
            try {
                val config = client.config()
                if (client !== api) return@launch
                connection = Connection.Connected(config)
                lastConfig = config
                val offered = Looks.offered(config.looks, config.mapStyleUrl, DEFAULT_STYLE_URL)
                store.looks = offered
                looks = offered
                if (store.camera == null && config.defaultCenter != null) {
                    cameraChannel.send(CameraCommand.JumpTo(config.defaultCenter.lat, config.defaultCenter.lon, config.defaultZoom ?: 12.0))
                }
                offerUpdate(config.app)
                // Opened and connected: the copy of all places catches up, if the connection allows.
                if (config.sync != null) PlaceSyncWork.startIfUnmetered(getApplication())
                lists.load()
                loadCategories(client)
                reloadPlaces()
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                if (client !== api) return@launch
                connection = connectionFor(e)
                // At start this can come before the copy was counted: count it now.
                if (e is ApiException.Offline) refreshOfflineFlag()
                if (e is ApiException.Offline && hasOfflineData) {
                    offlineMode = true
                    categories = withContext(Dispatchers.IO) { offline.categories() }
                    reloadPlaces()
                }
            }
        }
    }

    private suspend fun loadCategories(client: ApiClient) {
        try {
            categories = remoteOrSaved({ client.categories() }, { offline.categories() })
        } catch (e: ApiException) {
            noteError(e)
        }
    }

    private fun connectionFor(e: ApiException): Connection = when (e) {
        is ApiException.Unauthorized -> Connection.Unauthorized
        is ApiException.Offline -> Connection.Offline
        else -> Connection.Failed(userMessage(e))
    }

    /** A failed call outside start-up: 401 and offline become the screen's state, the rest a snackbar. */
    private suspend fun noteError(e: ApiException) {
        when (e) {
            is ApiException.Unauthorized -> connection = Connection.Unauthorized
            is ApiException.Offline -> if (connection is Connection.Connected) connection = Connection.Offline
            else -> messages.send(userMessage(e))
        }
    }

    // ---- map places

    fun onCameraIdle(viewport: Viewport) {
        lastViewport = viewport
        if (connection is Connection.Connected) store.camera = CameraSpot(viewport.center.lat, viewport.center.lon, viewport.zoom)
        placesRequest.value = placesRequest.value.copy(viewport = viewport, delayMs = CAMERA_DEBOUNCE_MS)
        overlays.forEach { it.onCameraIdle(viewport) }
    }

    fun selectCategory(name: String?) {
        selectedCategory = if (selectedCategory == name) null else name
        placesRequest.value = placesRequest.value.copy(category = selectedCategory, delayMs = 0L)
    }

    private fun reloadPlaces(delayMs: Long = 0L) {
        val r = placesRequest.value
        placesRequest.value = r.copy(viewport = lastViewport ?: r.viewport, generation = r.generation + 1, delayMs = delayMs)
    }

    /**
     * While the map is visible and the app in front: reload now (back from the background), then
     * follow the shared `/events` stream and reload when new places land in view, or after a
     * reconnect (events may have been missed). Returns when cancelled.
     */
    suspend fun followMapEvents() {
        reloadPlaces()
        checkForUpdate()
        overlays.forEach { it.onForeground() }
        try {
            followEvents()
        } finally {
            overlays.forEach { it.onBackground() }
        }
    }

    private suspend fun followEvents() {
        events.events().collect { e ->
            overlays.forEach { it.onEvent(e) }
            lists.onEvent(e)
            when (e) {
                ServerEvent.Connected -> {
                    reloadPlaces(EVENT_DEBOUNCE_MS)
                    sheet?.let { loadContributions(it.summary.id) }
                }
                is ServerEvent.Places -> if (lastViewport?.boxes.orEmpty().any { it.intersects(e.bbox) }) reloadPlaces(EVENT_DEBOUNCE_MS)
                is ServerEvent.ContributionsChangedOn -> if (sheet?.summary?.id == e.placeId) loadContributions(e.placeId)
                is ServerEvent.Closures -> directions.closuresChanged(e.bbox)
                ServerEvent.Unauthorized -> connection = Connection.Unauthorized
                is ServerEvent.Disconnected, is ServerEvent.RegionUpdate, is ServerEvent.Mobility, is ServerEvent.Transit, ServerEvent.Lists -> Unit
            }
        }
    }

    private suspend fun loadPlaces(req: PlacesRequest) {
        val client = api
        val vp = req.viewport
        if (client == null || vp == null || connection is Connection.Unauthorized || connection is Connection.NotConfigured) return
        val boxes = vp.boxes
        if (boxes.isEmpty()) {
            places = emptyList(); truncated = false
            return
        }
        loadingPlaces = true
        try {
            // Any size works; the server answers with the best-known 1000.
            val result: PlacesResponse = remoteOrSaved(
                { AreaMerge.merge(boxes.map { client.inBbox(it, req.category) }) },
                { AreaMerge.merge(boxes.map { offline.inBbox(it, req.category) }) },
                patienceMs = PLACES_PATIENCE_MS,
            )
            places = PlaceMarkers.dropReplaced(result.places)
            truncated = result.truncated
            if (connection is Connection.Offline && !offlineMode) refreshConfig()
        } catch (e: ApiException) {
            noteError(e)
        } finally {
            loadingPlaces = false
        }
    }

    // ---- search

    /**
     * Stored results from `/places/search` at once; meanwhile `/places/search/live` asks the
     * source and, when it answers, its places join them. All go on the map, which moves to show them.
     */
    fun search() {
        val q = query.trim()
        val client = api
        if (q.isEmpty()) return
        if (client == null) {
            viewModelScope.launch { messages.send("Connect a server first (Settings).") }
            return
        }
        cancelSearch()
        searching = true
        searchResults = null
        liveNote = null
        val near = lastViewport?.center
        searchedAt = near
        resultsSheet.stop = 0
        resultsShown = true
        mapMoved = false
        closeDetails()
        findMe()
        searchJob = viewModelScope.launch {
            // What the text looks like decides which comes first; an address is never sent to
            // the source (somebody's address is nobody else's business).
            val streetAsked = if (addressesOn) async { lookUpAddresses(client, q, near) } else null
            val linesAsked = async { lookUpLines(client, q, near) }
            val street = streetAsked?.await() == true
            val line = linesAsked.await()
            if (street && !line) AddressText.view(addressResults.first()).let(::showView)
            // Neither an address, a line nor the user's own word for something saved is sent to the source.
            val likely = street || line || savedExact
            val live = near?.takeIf { !likely }?.let { center ->
                liveSearching = true
                async { liveSearch(client, q, center) }
            }
            if (live != null) launch {
                kotlinx.coroutines.delay(4_000)
                if (liveSearching && liveNote == null) liveNote = "Still searching. A place nobody here has looked for before can take 20 seconds."
            }
            var stored: List<PlaceSummary> = emptyList()
            try {
                stored = remoteOrSaved({ client.search(q, near = near, limit = SearchHits.LIMIT) }, { offline.search(q, near, limit = SearchHits.LIMIT) })
                searchResults = stored
                if (!street && !line) showFound()
            } catch (e: ApiException) {
                noteError(e)
            } finally {
                searching = false
            }
            if (live != null) {
                val found = live.await()
                liveSearching = false
                if (found != null) {
                    searchResults = PlaceMarkers.dropReplaced(SearchMerge.merge(found, stored))
                    liveNote = null
                    showFound()
                }
                else if (searchResults == null) searchResults = stored
            }
        }
    }

    /** Moves the map to what was found near it, unless the user has moved it or opened something since. */
    private fun showFound() {
        if (mapMoved || detailOpen || directions.open) return
        val v = lastViewport ?: return
        SearchHits.frame(hits, query, v.boxes, searchedAt ?: v.center, v.zoom)?.let { cameraChannel.trySend(CameraCommand.Overview(it)) }
    }

    /** The user drags or zooms the map: the results make room for it. */
    fun onMapMoved() {
        mapMoved = true
        if (sheet == null) resultsSheet.stop = 0
        if (directions.route != null) directions.sheet.stop = 0
    }

    /** Where the phone is: what it knows already, then a fresh fix. Never asks for permission. */
    fun findMe() {
        val app = getApplication<Application>()
        me = PhoneLocation.recent(app)
        meJob?.cancel()
        meJob = viewModelScope.launch { PhoneLocation.current(app)?.let { me = LatLon(it.latitude, it.longitude) } }
    }

    /** Null when live search could not run; the stored results then stand. */
    private suspend fun liveSearch(client: ApiClient, q: String, near: LatLon): List<PlaceSummary>? = try {
        client.searchLive(q, near)
    } catch (e: CancellationException) {
        throw e
    } catch (e: ApiException) {
        when (e) {
            is ApiException.Unauthorized -> connection = Connection.Unauthorized
            is ApiException.Offline -> if (!offlineMode) liveNote = "Live search didn't answer in time: showing stored results."
            is ApiException.Unavailable -> liveNote = "Live search is not available: showing stored results."
            else -> liveNote = "Live search failed: showing stored results."
        }
        null
    }

    /** Typing a new query cancels the search still running for the old one. */
    fun onQueryChange(text: String) {
        query = text
        cancelSearch()
        resultsShown = false
        searchResults = null
        liveNote = null
        // What is saved under this text: from the phone, at once.
        val found = if (lists.supported) SavedPlaces.find(lists.lists, text) else SavedPlaces.Found(emptyList(), false)
        savedResults = found.items
        savedExact = found.exact
        // Addresses (from 3 characters) and transit lines (from the first) as you type: after a
        // 200 ms pause, the older requests cancelled.
        typingJob?.cancel()
        val client = api
        if (!AddressText.worthAsking(text)) { addressResults = emptyList(); addressLikely = false }
        if (text.isBlank()) { lineResults = emptyList(); lineLikely = false }
        if (client == null || text.isBlank()) return
        val near = lastViewport?.center
        typingJob = viewModelScope.launch {
            kotlinx.coroutines.delay(200)
            val a = if (addressesOn && AddressText.worthAsking(text)) async { lookUpAddresses(client, text, near) } else null
            val l = async { lookUpLines(client, text, near) }
            a?.await(); l.await()
        }
    }

    // ---- saved places in the search (first, with their list's icon)

    var savedResults by mutableStateOf<List<Saved>>(emptyList()); private set
    private var savedExact = false

    /** Something saved chosen (in the search, on the map, in the lists): a place opens its sheet, a point its address page. */
    fun openSaved(i: app.openplaces.data.ListItem) {
        if (!resultsShown) closeResults()
        val placeId = i.placeId
        if (placeId != null) {
            closeAddress()
            openPlace(PlaceSummary(placeId, i.placeName ?: i.name, i.category, i.lat, i.lon, i.address), flyTo = true)
            return
        }
        closeSheet()
        overlays.forEach { it.closeSheet() }
        reverseJob?.cancel()
        cameraChannel.trySend(CameraCommand.Reveal(i.lat, i.lon, (lastViewport?.zoom ?: 0.0).coerceAtLeast(16.0)))
        addressSheet = AddressSheet(
            title = i.name, detail = i.address?.takeIf { it != i.name } ?: "", note = i.note.ifBlank { null },
            lat = i.lat, lon = i.lon, label = i.address ?: i.name, spot = true, address = i.address,
        )
        directionsLayer.draw()
    }

    /** What the Save button of a place or an address page is about. */
    fun saveTarget(p: PlaceSummary) = SaveTarget(p.id, p.lat, p.lon, p.name, p.address)

    fun saveTarget(a: AddressSheet) = SaveTarget(null, a.lat, a.lon, a.title, a.address)

    /** Houses for a typed address (the lists screen's "Add an address"); nothing without addresses. */
    suspend fun findHouses(q: String): List<AddressResult> = api?.takeIf { addressesOn }?.let { c ->
        try {
            c.geocode(q, lastViewport?.center, 5).results.filter { it.match in setOf("exact", "near", "crossing") }
        } catch (e: ApiException) {
            emptyList()
        }
    }.orEmpty()

    /** The address at the phone's position, for "Use my location"; null without one. */
    suspend fun addressAtPhone(): Pair<LatLon, AddressResult?>? {
        val loc = PhoneLocation.current(getApplication()) ?: return null
        val a = api?.takeIf { addressesOn }?.let { c -> try { c.reverse(loc.latitude, loc.longitude) } catch (e: ApiException) { null } }
        return LatLon(loc.latitude, loc.longitude) to a
    }

    // ---- transit lines in the search (only when the server has timetables)

    var lineResults by mutableStateOf<List<TransitLine>>(emptyList()); private set
    var lineLikely by mutableStateOf(false); private set

    /** Asks /transit/search; true when a line is probably meant. Nothing is asked without feeds. */
    private suspend fun lookUpLines(client: ApiClient, q: String, near: LatLon?): Boolean {
        if (!transitOverlay.hasFeeds()) {
            lineResults = emptyList(); lineLikely = false
            return false
        }
        return try {
            val r = client.transitSearch(q, near)
            lineResults = r.results
            lineLikely = r.likely && r.results.isNotEmpty()
            lineLikely
        } catch (e: CancellationException) {
            throw e
        } catch (e: ApiException) {
            lineResults = emptyList(); lineLikely = false
            false
        }
    }

    /** A line chosen: the transit layer comes on and its route sheet opens; closing it returns to the results. */
    fun openLine(l: TransitLine) {
        if (overlaysOn[TransitOverlay.ID] != true) setOverlay(TransitOverlay.ID, true)
        transitOverlay.openRoute(l.feed, l.id)
    }

    // ---- addresses (only when config.addresses; nothing looked up is kept)

    val addressesOn get() = lastConfig?.addresses != null
    val addressCredits get() = lastConfig?.addresses?.credits.orEmpty()
    var addressResults by mutableStateOf<List<AddressResult>>(emptyList()); private set
    var addressLikely by mutableStateOf(false); private set
    var addressNote by mutableStateOf<String?>(null); private set
    var addressSheet by mutableStateOf<AddressSheet?>(null); private set
    private var typingJob: Job? = null
    private var reverseJob: Job? = null

    /** Asks /geocode; true when the text reads like an address. */
    private suspend fun lookUpAddresses(client: ApiClient, q: String, near: LatLon?): Boolean = try {
        val r = client.geocode(q, near, 5)
        addressResults = r.results
        addressLikely = r.likely && r.results.isNotEmpty()
        addressNote = null
        addressLikely
    } catch (e: CancellationException) {
        throw e
    } catch (e: ApiException) {
        addressResults = emptyList()
        addressLikely = false
        addressNote = if (e is ApiException.Offline) "Addresses need a connection." else null
        false
    }

    private fun showView(v: AddressText.View) {
        when (v) {
            is AddressText.View.Box -> cameraChannel.trySend(CameraCommand.Fit(v.bbox))
            is AddressText.View.At -> cameraChannel.trySend(CameraCommand.Reveal(v.lat, v.lon, maxOf(v.zoom, lastViewport?.zoom ?: 0.0)))
        }
    }

    /** A search result chosen: the map goes there, a pin drops, the address sheet opens. */
    fun openAddress(a: AddressResult) {
        if (!resultsShown) closeResults()
        closeSheet()
        overlays.forEach { it.closeSheet() }
        showView(AddressText.view(a))
        addressSheet = AddressText.sheet(a)
        directionsLayer.draw()
    }

    /** The address of a spot (a long press, a tap on an empty spot, or "my location"). */
    fun addressAt(lat: Double, lon: Double, me: Boolean = false) {
        val client = api ?: return
        if (!addressesOn) return
        reverseJob?.cancel()
        closeSheet()
        overlays.forEach { it.closeSheet() }
        cameraChannel.trySend(CameraCommand.Reveal(lat, lon, null)) // the pin stays visible above the sheet
        addressSheet = AddressText.spotSheet(lat, lon, null, me).copy(title = String.format(java.util.Locale.ROOT, "%.5f, %.5f", lat, lon), detail = "Looking up the address\u2026", loading = true)
        directionsLayer.draw()
        reverseJob = viewModelScope.launch {
            addressSheet = try {
                AddressText.spotSheet(lat, lon, client.reverse(lat, lon), me, directions.miles)
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                AddressText.spotSheet(lat, lon, null, me).copy(
                    detail = if (e is ApiException.Offline) "Addresses need a connection." else "Couldn't look up the address: " + userMessage(e),
                )
            }
        }
    }

    fun closeAddress() {
        reverseJob?.cancel()
        addressSheet = null
        directionsLayer.draw()
    }

    /** A tap on nothing: lowers what lies over the map, or shows the address of the spot. */
    fun onEmptyTap(lat: Double, lon: Double): Boolean {
        if (!resultsShown && (addressLikely || lineLikely || savedResults.isNotEmpty())) {
            closeResults()
            return true
        }
        // The map stays usable under an open detail: a tap beside it makes room for the map.
        if (detailOpen) {
            detailSheet.stop = 0
            return true
        }
        if (resultsShown && !directions.open) {
            resultsSheet.stop = 0
            return true
        }
        if (!addressesOn || directions.open || directions.following != null) return false
        addressAt(lat, lon)
        return true
    }

    /** Directions to (or from) the address in the sheet: sent as a point, shown by its name. */
    fun directionsToAddress(s: AddressSheet) {
        closeAddress()
        directions.openToPoint(Stop(s.lat, s.lon, s.title))
    }

    private fun cancelSearch() {
        searchJob?.cancel()
        searching = false
        liveSearching = false
    }

    fun clearSearch() {
        closeResults()
        query = ""
        addressNote = null
    }

    fun closeResults() {
        cancelSearch()
        typingJob?.cancel()
        resultsShown = false
        searchResults = null
        liveNote = null
        addressLikely = false
        addressResults = emptyList()
        lineLikely = false
        lineResults = emptyList()
        savedResults = emptyList()
        savedExact = false
    }

    // ---- place details

    fun openPlace(summary: PlaceSummary, flyTo: Boolean) {
        // The place stays visible above its sheet.
        val zoom = if (flyTo) (lastViewport?.zoom ?: 0.0).coerceAtLeast(16.0) else null
        cameraChannel.trySend(CameraCommand.Reveal(summary.lat, summary.lon, zoom))
        overlays.forEach { it.closeSheet() }
        closeAddress()
        detailSheet.shown = null // also when it was open already, at the bottom
        sheet = PlaceSheet(summary)
        loadDetails(summary)
        loadContributions(summary.id)
    }

    /** A tap on a marker: the map only knows the id, the list has the rest. */
    fun openPlaceById(id: Long) {
        chooser = null
        val summary = (foundPlaces + places).firstOrNull { it.id == id } ?: sheet?.summary?.takeIf { it.id == id } ?: return
        openPlace(summary, flyTo = false)
    }

    fun retryDetails() = sheet?.let { loadDetails(it.summary) }

    private fun loadDetails(summary: PlaceSummary) {
        val client = api ?: return
        detailJob?.cancel()
        detailJob = viewModelScope.launch {
            sheet = PlaceSheet(summary)
            try {
                val place = remoteOrSaved({ client.place(summary.id) }, { offline.place(summary.id) })
                if (sheet?.summary?.id != summary.id) return@launch
                if (place == null) {
                    sheet = PlaceSheet(summary, error = "This place isn't in the copy on this phone yet.")
                } else if (place.id != summary.id) {
                    // An OpenStreetMap-only place turned out to be a listed one: keep the new id.
                    val renamed = place.summary()
                    places = PlaceMarkers.dropReplaced(places.map { if (it.id == summary.id) renamed else it })
                    sheet = PlaceSheet(renamed, place)
                    loadContributions(renamed.id)
                } else {
                    sheet = PlaceSheet(summary, place, fromCopy = offlineMode)
                }
            } catch (e: ApiException) {
                if (e is ApiException.Unauthorized) connection = Connection.Unauthorized
                if (sheet?.summary?.id != summary.id) return@launch
                if (e is ApiException.NotFound) {
                    places = places.filter { it.id != summary.id }
                    sheet = PlaceSheet(summary, error = "This place is gone (for example, deleted in OpenStreetMap).")
                } else {
                    sheet = PlaceSheet(summary, error = userMessage(e))
                }
            }
        }
    }

    fun closeSheet() {
        detailJob?.cancel()
        contributionsJob?.cancel()
        sheet = null
        contributions = null
    }

    // ---- notes, photos and videos (fetched per place, never stored offline)

    fun loadContributions(placeId: Long) {
        val client = api ?: run { contributions = null; return }
        contributionsJob?.cancel()
        if (contributions !is ContributionsState.Loaded) contributions = ContributionsState.Loading
        contributionsJob = viewModelScope.launch {
            contributions = try {
                ContributionsState.Loaded(client.placeContributions(placeId))
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                when (e) {
                    is ApiException.Offline -> ContributionsState.Offline
                    is ApiException.NotFound -> ContributionsState.Loaded(Contributions())
                    else -> ContributionsState.Failed(userMessage(e))
                }
            }
        }
    }

    /** Runs a change to notes or media, then reloads the open place's list. */
    private fun change(action: suspend (ApiClient) -> Unit) {
        val client = api ?: return
        val placeId = sheet?.summary?.id ?: return
        viewModelScope.launch {
            try {
                action(client)
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                messages.send(
                    when (e) {
                        is ApiException.Conflict -> e.message ?: "Limit reached."
                        is ApiException.Offline -> "Can't reach the server: nothing was changed."
                        else -> userMessage(e)
                    },
                )
            }
            if (sheet?.summary?.id == placeId) loadContributions(placeId)
        }
    }

    fun addNote(text: String, visibility: String) {
        val placeId = sheet?.summary?.id ?: return
        change { it.createNote(placeId, text.trim(), visibility) }
    }

    fun editNote(note: Note, text: String, visibility: String) = change {
        it.updateNote(note.id, text.trim().takeIf { t -> t != note.text }, visibility.takeIf { v -> v != note.visibility })
    }

    fun deleteNote(note: Note) = change { it.deleteNote(note.id) }

    fun deleteMedia(media: Media) = change { it.deleteMedia(media.id) }

    /** Prepares picked or captured files (photos scaled, EXIF dropped) and queues them for upload. */
    fun addMedia(uris: List<android.net.Uri>, visibility: String, noteId: Long?, deleteAfter: Boolean = false) {
        val s = sheet ?: return
        val app = getApplication<Application>()
        viewModelScope.launch {
            var failed = 0
            for (uri in uris) {
                try {
                    val prepared = withContext(Dispatchers.IO) { MediaPrep.prepare(app, uri) }
                    uploads.enqueue(s.summary.id, s.summary.name, prepared, visibility, noteId)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: app.openplaces.media.NoSpaceForFile) {
                    messages.send("Not enough space on the phone for that video.")
                } catch (e: Exception) {
                    failed++
                } finally {
                    if (deleteAfter) uri.path?.let { java.io.File(app.cacheDir, "captures/" + java.io.File(it).name).delete() }
                }
            }
            if (failed > 0) messages.send(if (failed == 1) "One file couldn't be read." else "$failed files couldn't be read.")
        }
    }

    /** Cancels a queued upload: the job, the server's partial upload and the file. */
    fun cancelUpload(item: PendingUpload) {
        val client = api
        uploads.forget(item.localId)
        val id = item.uploadId ?: return
        if (client != null) viewModelScope.launch { runCatching { client.cancelUpload(id) } }
    }

    fun dismissUpload(item: PendingUpload) = uploads.forget(item.localId)

    fun retryUpload(item: PendingUpload) = uploads.retry(item.localId)

    // ---- settings and the connect link

    /** `openplaces://connect?...`: parsed here, saved only after the user confirms the host. */
    fun onConnectLink(link: String) {
        ConnectLink.parse(link)
            .onSuccess { pendingConnect = it }
            .onFailure { e -> viewModelScope.launch { messages.send(e.message ?: "Invalid link.") } }
    }

    fun confirmConnect() {
        val s = pendingConnect ?: return
        pendingConnect = null
        saveServer(s)
    }

    fun cancelConnect() {
        pendingConnect = null
    }

    /** Checks the settings form; returns an error message, or null when saved. */
    fun saveServer(url: String, token: String): String? {
        val normalized = ServerUrl.normalize(url).getOrElse { return it.message }
        val t = token.trim()
        if (!DeviceToken.isValid(t)) return "The token should look like op_ followed by 43 letters, digits, - or _."
        saveServer(ServerSettings(normalized, t))
        return null
    }

    private fun saveServer(s: ServerSettings) {
        val previous = server
        store.saveServer(s)
        testResult = null
        val change = ServerChange.of(previous, s)
        if (change.forgetsPersonal) {
            uploads.clear()
            lists.forget()
        }
        clearSearch()
        connect(s)
        if (change.forgetsRegions) {
            viewModelScope.launch { regions.clearAll() }
            dropCopy()
        }
    }

    /** Settings → Test connection: calls /me with what is in the form, saved or not. */
    fun testConnection(url: String, token: String) {
        val normalized = ServerUrl.normalize(url).getOrElse {
            testResult = TestResult.Error(it.message ?: "Invalid address."); return
        }
        val t = token.trim()
        if (!DeviceToken.isValid(t)) {
            testResult = TestResult.Error("The token should look like op_ followed by 43 letters, digits, - or _."); return
        }
        testJob?.cancel()
        testResult = TestResult.Running
        testJob = viewModelScope.launch {
            testResult = try {
                TestResult.Ok(ApiClient(normalized, t).me())
            } catch (e: ApiException) {
                TestResult.Error(userMessage(e))
            }
        }
    }

    fun clearTestResult() {
        testJob?.cancel()
        testResult = null
    }

    /** Forgets the server and token and deletes every region saved on the phone. */
    fun signOut() {
        // The private data first, then the server and token. Regions are deleted in the
        // background; if the app dies before that ends, the next start finishes it.
        uploads.clear()
        lists.forget()
        // Photos seen (some private) go from the image caches too.
        getApplication<Application>().imageLoader.let { it.memoryCache?.clear(); it.diskCache?.clear() }
        viewModelScope.launch { regions.clearAll() }
        store.clearServer()
        // After the settings: a sync still writing sees it is no longer wanted.
        dropCopy()
        store.camera = null
        testResult = null
        clearSearch()
        connect(null)
    }

    // ---- regions by name

    /** The server finds cities, towns and regions by name (`areas` in /config). */
    val areasOffered: Boolean get() = lastConfig?.areas != null
    val areasCredit: String? get() = lastConfig?.areas?.credit
    val connectionOffline: Boolean get() = connection is Connection.Offline

    suspend fun findAreas(q: String, near: LatLon?): List<Area> =
        (api ?: throw ApiException.Offline(java.io.IOException("no server"))).areas(q, near)

    // ---- the copy of all places

    data class PlacesOnPhone(val count: Long, val bytes: Long, val syncedAt: String?)

    /** For Settings: what the copy holds (null until read). */
    var placesOnPhone by mutableStateOf<PlacesOnPhone?>(null); private set
    var keepCopy by mutableStateOf(store.keepCopy); private set
    val syncStatus = SyncProgress.status

    /** The server offers a copy of its places (`sync` in /config). */
    val copyOffered: Boolean get() = lastConfig?.sync != null
    val serverPlaces: Long? get() = lastConfig?.sync?.places

    fun refreshPlacesOnPhone() {
        viewModelScope.launch {
            placesOnPhone = withContext(Dispatchers.IO) { PlacesOnPhone(offline.count(), offlineDb.sizeBytes(), offline.syncedAt()) }
        }
    }

    fun changeKeepCopy(on: Boolean) {
        store.keepCopy = on
        keepCopy = on
        val app = getApplication<Application>()
        if (on) PlaceSyncWork.startIfUnmetered(app) else PlaceSyncWork.cancel(app)
    }

    fun copyOnMeteredConnection(): Boolean = PlaceSyncWork.metered(getApplication())

    /** Roughly what an update brings over the network: what isn't on the phone yet, at least 1 %. */
    fun copyEstimateBytes(): Long {
        val all = serverPlaces ?: 0
        val have = placesOnPhone?.count ?: 0
        return maxOf(all - have, all / 100) * PlaceSync.BYTES_PER_PLACE
    }

    fun updateCopyNow() = PlaceSyncWork.startNow(getApplication())

    /** "Delete from this phone": the copy goes, and isn't kept again until the switch is on. */
    fun deleteCopy() {
        changeKeepCopy(false)
        dropCopy()
    }

    private fun dropCopy() {
        PlaceSyncWork.cancel(getApplication())
        SyncProgress.set(SyncStatus())
        viewModelScope.launch {
            withContext(Dispatchers.IO) { offline.clearCopy() }
            refreshOfflineFlag()
            refreshPlacesOnPhone()
        }
    }

    /**
     * While the app is in front: the copy starts when the connection isn't metered, now or when
     * Wi-Fi arrives (Android announces it; nothing is asked on a timer), and done regions save
     * their maps.
     */
    suspend fun whileInFront() {
        val app = getApplication<Application>()
        PlaceSyncWork.unmeteredChanges(app).collect { unmetered ->
            if (!unmetered) return@collect
            if (copyOffered) PlaceSyncWork.startIfUnmetered(app)
            regions.saveDue()
        }
    }

    // ---- app update

    private fun offerUpdate(release: AppRelease?) {
        lastUpdateCheck = SystemClock.elapsedRealtime()
        val u = update
        // A download goes on; a downloaded update stays until the server offers a newer one.
        if (u is UpdateState.Downloading) return
        if (u is UpdateState.Ready && release?.versionCode == u.release.versionCode) return
        // One this phone can never install (signed by somebody else) is not offered again.
        val newer = release?.takeIf { it.versionCode > BuildConfig.VERSION_CODE && it.versionCode != store.refusedUpdate }
        // "Later" holds for the version it was said about.
        val shown = when (u) {
            is UpdateState.Available -> u.release
            is UpdateState.Ready -> u.release
            is UpdateState.Failed -> u.release
            else -> null
        }
        if (newer?.versionCode != shown?.versionCode) updateDismissed = false
        // A failure stays on screen until it is dismissed or a newer version comes.
        if (u is UpdateState.Failed && newer?.versionCode == u.release.versionCode) return
        update = if (newer != null) UpdateState.Available(newer) else UpdateState.None
    }

    /**
     * Reads /config again when the app comes back to the front, at most every 15 minutes, or
     * when the user asks: Android can keep the app in memory for days without a fresh start.
     */
    fun checkForUpdate(asked: Boolean = false) {
        val client = api ?: return
        if (!asked && (connection !is Connection.Connected || SystemClock.elapsedRealtime() - lastUpdateCheck < UPDATE_CHECK_MS)) return
        if (asked) updateCheck = "Checking\u2026"
        viewModelScope.launch {
            try {
                val config = client.config()
                if (client !== api) return@launch
                connection = Connection.Connected(config)
                lastConfig = config
                offerUpdate(config.app)
                if (asked) {
                    updateDismissed = false
                    updateCheck = if (update is UpdateState.None) "This is the latest version." else null
                }
            } catch (e: ApiException) {
                if (asked) updateCheck = userMessage(e)
            }
        }
    }

    fun dismissUpdate() {
        updateDismissed = true
    }

    private var autoInstall: File? = null

    /** The installer opens by itself once, right after the download; later only by "Install". */
    fun takeAutoInstall(): File? = autoInstall.also { autoInstall = null }

    /** Fetches the APK into the app cache and checks its sha256 against /config. */
    fun downloadUpdate() {
        val client = api ?: return
        val release = when (val u = update) {
            is UpdateState.Available -> u.release
            is UpdateState.Failed -> u.release
            else -> return
        }
        updateJob?.cancel()
        update = UpdateState.Downloading(release, 0f)
        updateJob = viewModelScope.launch {
            val dir = File(getApplication<Application>().cacheDir, "updates").apply { mkdirs() }
            dir.listFiles()?.forEach { it.delete() }
            val apk = File(dir, "OpenPlaces-${release.versionName}.apk")
            update = try {
                client.downloadApk(release, apk) { p -> update = UpdateState.Downloading(release, p) }
                val app = getApplication<Application>()
                val verdict = withContext(Dispatchers.IO) { AppUpdate.verdict(AppUpdate.of(app, apk), AppUpdate.ours(app)) }
                if (verdict == AppUpdate.Verdict.OK) {
                    autoInstall = apk
                    UpdateState.Ready(release, apk)
                } else {
                    apk.delete()
                    if (AppUpdate.final(verdict)) store.refusedUpdate = release.versionCode
                    UpdateState.Failed(release, AppUpdate.message(verdict)!!, final = AppUpdate.final(verdict))
                }
            } catch (e: ApiException) {
                if (e is ApiException.Unauthorized) connection = Connection.Unauthorized
                UpdateState.Failed(release, userMessage(e))
            }
        }
    }

    companion object {
        const val CAMERA_DEBOUNCE_MS = 400L
        const val EVENT_DEBOUNCE_MS = 300L
        const val UPDATE_CHECK_MS = 15 * 60_000L
        /** The map waits this long for the server before the phone's copy answers. */
        const val PLACES_PATIENCE_MS = 4_000L

        fun userMessage(e: ApiException): String = when (e) {
            is ApiException.Unauthorized -> "This phone's token was revoked or is not valid."
            is ApiException.Offline -> "Can't reach the server. Check your connection."
            is ApiException.RateLimited -> e.retryAfterSeconds?.let { "The server is busy. Try again in $it s." } ?: "The server is busy. Try again shortly."
            is ApiException.NotFound -> "Not found on the server."
            is ApiException.BadRequest -> "The server refused the request: ${e.message}"
            is ApiException.Conflict -> e.message ?: "Conflict."
            is ApiException.Unavailable -> "The server can't do that right now."
            is ApiException.Http -> "Server error (${e.code})."
            is ApiException.BadResponse -> "The server sent something this app can't read. Is the app up to date?"
            is ApiException.Integrity -> e.message ?: "The update failed its checks."
        }
    }
}
