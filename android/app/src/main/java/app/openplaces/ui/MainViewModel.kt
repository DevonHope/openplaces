package app.openplaces.ui

import android.app.Application
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import app.openplaces.BuildConfig
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.AppRelease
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
import app.openplaces.data.ServerSettings
import app.openplaces.data.ServerUrl
import app.openplaces.data.SettingsStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.FlowPreview
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.debounce
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.launch
import java.io.File

/** Used until a server is connected (and when its config names no style). */
const val DEFAULT_STYLE_URL = "https://tiles.openfreemap.org/styles/liberty"

/** What the camera shows once it stops moving. */
data class Viewport(val bbox: Bbox?, val center: LatLon, val zoom: Double)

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
}

data class PlaceSheet(
    val summary: PlaceSummary,
    val place: Place? = null,
    val error: String? = null,
) {
    val loading get() = place == null && error == null
}

sealed interface UpdateState {
    data object None : UpdateState
    data class Available(val release: AppRelease) : UpdateState
    data class Downloading(val release: AppRelease, val progress: Float) : UpdateState
    data class Ready(val release: AppRelease, val apk: File) : UpdateState
    data class Failed(val release: AppRelease, val message: String) : UpdateState
}

sealed interface TestResult {
    data object Running : TestResult
    data class Ok(val me: Me) : TestResult
    data class Error(val message: String) : TestResult
}

/** Places fetch request: the viewport plus the chosen category. */
private data class PlacesRequest(val viewport: Viewport?, val category: String?, val generation: Int, val immediate: Boolean)

@OptIn(FlowPreview::class)
class MainViewModel(app: Application) : AndroidViewModel(app) {
    private val store = SettingsStore(app)
    private var api: ApiClient? = null

    var server by mutableStateOf(store.server()); private set
    var connection by mutableStateOf<Connection>(Connection.NotConfigured); private set
    var styleUrl by mutableStateOf(store.styleUrl ?: DEFAULT_STYLE_URL); private set
    /** Where the map starts: the last position, else the server's default once config arrives. */
    val initialCamera: CameraSpot? = store.camera

    var categories by mutableStateOf<List<Category>>(emptyList()); private set
    var selectedCategory by mutableStateOf<String?>(null); private set
    var places by mutableStateOf<List<PlaceSummary>>(emptyList()); private set
    var truncated by mutableStateOf(false); private set
    var zoomInHint by mutableStateOf(false); private set
    var loadingPlaces by mutableStateOf(false); private set

    var query by mutableStateOf("")
    var searchResults by mutableStateOf<List<PlaceSummary>?>(null); private set
    var searching by mutableStateOf(false); private set

    var sheet by mutableStateOf<PlaceSheet?>(null); private set
    var pendingConnect by mutableStateOf<ServerSettings?>(null); private set
    var update by mutableStateOf<UpdateState>(UpdateState.None); private set
    var updateDismissed by mutableStateOf(false); private set
    var testResult by mutableStateOf<TestResult?>(null); private set

    /** One-off messages for the snackbar. */
    val messages = Channel<String>(Channel.BUFFERED)
    private val cameraChannel = Channel<CameraCommand>(Channel.BUFFERED)
    val cameraCommands = cameraChannel.receiveAsFlow()

    private val placesRequest = MutableStateFlow(PlacesRequest(null, null, 0, false))
    private var lastViewport: Viewport? = null
    private var searchJob: Job? = null
    private var detailJob: Job? = null
    private var updateJob: Job? = null
    private var testJob: Job? = null

    init {
        // Debounced on camera idle (never a timer): a pan fires one request ~400 ms after
        // the map stops; a newer request cancels the one still in flight.
        viewModelScope.launch {
            placesRequest.debounce { if (it.immediate) 0L else 400L }.collectLatest { loadPlaces(it) }
        }
        connect(store.server())
    }

    // ---- server connection

    private fun connect(settings: ServerSettings?) {
        server = settings
        api = settings?.let { ApiClient(it.serverUrl, it.token, userAgent = "OpenPlaces-Android/${BuildConfig.VERSION_NAME}") }
        places = emptyList(); categories = emptyList(); selectedCategory = null
        searchResults = null; sheet = null; update = UpdateState.None
        refreshConfig()
    }

    /** /config once per launch (and after the server changes or the user taps Retry). */
    fun refreshConfig() {
        val client = api ?: run {
            connection = Connection.NotConfigured
            styleUrl = DEFAULT_STYLE_URL
            return
        }
        connection = Connection.Connecting
        viewModelScope.launch {
            try {
                val config = client.config()
                if (client !== api) return@launch
                connection = Connection.Connected(config)
                val style = config.mapStyleUrl?.takeIf { it.isNotBlank() } ?: DEFAULT_STYLE_URL
                store.styleUrl = style
                styleUrl = style
                if (store.camera == null && config.defaultCenter != null) {
                    cameraChannel.send(CameraCommand.JumpTo(config.defaultCenter.lat, config.defaultCenter.lon, config.defaultZoom ?: 12.0))
                }
                val release = config.app
                update = if (release != null && release.versionCode > BuildConfig.VERSION_CODE) UpdateState.Available(release) else UpdateState.None
                loadCategories(client)
                reloadPlaces()
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                if (client === api) connection = connectionFor(e)
            }
        }
    }

    private suspend fun loadCategories(client: ApiClient) {
        try {
            categories = client.categories()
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
        placesRequest.value = placesRequest.value.copy(viewport = viewport, immediate = false)
    }

    fun selectCategory(name: String?) {
        selectedCategory = if (selectedCategory == name) null else name
        placesRequest.value = placesRequest.value.copy(category = selectedCategory, immediate = true)
    }

    private fun reloadPlaces() {
        val r = placesRequest.value
        placesRequest.value = r.copy(viewport = lastViewport ?: r.viewport, generation = r.generation + 1, immediate = true)
    }

    private suspend fun loadPlaces(req: PlacesRequest) {
        val client = api
        val vp = req.viewport
        if (client == null || vp == null || connection is Connection.Unauthorized || connection is Connection.NotConfigured) {
            zoomInHint = false
            return
        }
        val bbox = vp.bbox
        if (bbox == null || !bbox.withinApiLimit()) {
            places = emptyList(); truncated = false
            zoomInHint = bbox != null
            return
        }
        zoomInHint = false
        loadingPlaces = true
        try {
            val result = client.inBbox(bbox, req.category)
            places = result.places
            truncated = result.truncated
            if (connection is Connection.Offline) refreshConfig()
        } catch (e: ApiException) {
            noteError(e)
        } finally {
            loadingPlaces = false
        }
    }

    // ---- search

    fun search() {
        val q = query.trim()
        val client = api
        if (q.isEmpty()) return
        if (client == null) {
            viewModelScope.launch { messages.send("Connect a server first (Settings).") }
            return
        }
        searchJob?.cancel()
        searching = true
        searchJob = viewModelScope.launch {
            try {
                searchResults = client.search(q, near = lastViewport?.center)
            } catch (e: ApiException) {
                searchResults = null
                noteError(e)
            } finally {
                searching = false
            }
        }
    }

    fun clearSearch() {
        searchJob?.cancel()
        searching = false
        searchResults = null
        query = ""
    }

    fun closeResults() {
        searchResults = null
    }

    // ---- place details

    fun openPlace(summary: PlaceSummary, flyTo: Boolean) {
        if (flyTo) {
            val zoom = (lastViewport?.zoom ?: 0.0).coerceAtLeast(16.0)
            cameraChannel.trySend(CameraCommand.FlyTo(summary.lat, summary.lon, zoom))
        }
        searchResults = null
        sheet = PlaceSheet(summary)
        loadDetails(summary)
    }

    /** A tap on a marker: the map only knows the id, the list has the rest. */
    fun openPlaceById(id: Long) {
        val summary = places.firstOrNull { it.id == id } ?: return
        openPlace(summary, flyTo = false)
    }

    fun retryDetails() = sheet?.let { loadDetails(it.summary) }

    private fun loadDetails(summary: PlaceSummary) {
        val client = api ?: return
        detailJob?.cancel()
        detailJob = viewModelScope.launch {
            sheet = PlaceSheet(summary)
            try {
                val place = client.place(summary.id)
                if (sheet?.summary?.id == summary.id) sheet = PlaceSheet(summary, place)
            } catch (e: ApiException) {
                if (e is ApiException.Unauthorized) connection = Connection.Unauthorized
                if (sheet?.summary?.id == summary.id) sheet = PlaceSheet(summary, error = userMessage(e))
            }
        }
    }

    fun closeSheet() {
        detailJob?.cancel()
        sheet = null
    }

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
        store.saveServer(s)
        testResult = null
        connect(s)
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

    fun signOut() {
        store.clearServer()
        store.camera = null
        testResult = null
        connect(null)
    }

    // ---- app update

    fun dismissUpdate() {
        updateDismissed = true
    }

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
                UpdateState.Ready(release, apk)
            } catch (e: ApiException) {
                if (e is ApiException.Unauthorized) connection = Connection.Unauthorized
                UpdateState.Failed(release, userMessage(e))
            }
        }
    }

    companion object {
        fun userMessage(e: ApiException): String = when (e) {
            is ApiException.Unauthorized -> "This phone's token was revoked or is not valid."
            is ApiException.Offline -> "Can't reach the server. Check your connection."
            is ApiException.RateLimited -> e.retryAfterSeconds?.let { "The server is busy. Try again in $it s." } ?: "The server is busy. Try again shortly."
            is ApiException.NotFound -> "Not found on the server."
            is ApiException.BadRequest -> "The server refused the request: ${e.message}"
            is ApiException.Http -> "Server error (${e.code})."
            is ApiException.BadResponse -> "The server sent something this app can't read. Is the app up to date?"
            is ApiException.Integrity -> e.message ?: "The update failed its checks."
        }
    }
}
