package app.openplaces.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.Bbox
import app.openplaces.data.OfflineStore
import app.openplaces.data.Region
import app.openplaces.data.SavedRegion
import app.openplaces.data.ServerEvent
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Instant

sealed interface SaveProgress {
    data class Places(val count: Int) : SaveProgress
    data class Map(val fraction: Float) : SaveProgress
}

sealed interface LiveStatus {
    data object Off : LiveStatus
    data object Connecting : LiveStatus
    data object Connected : LiveStatus
    data class Reconnecting(val seconds: Long) : LiveStatus
}

/**
 * "Download regions": the user's regions on the server, their copies on this phone, saving
 * and removing them, and live progress over `/events` while the screen is open.
 */
class RegionsModel(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val store: OfflineStore,
    private val tiles: MapTiles,
    private val styleUrl: () -> String,
    private val databaseBytes: () -> Long,
    private val onMessage: (String) -> Unit,
    private val onUnauthorized: () -> Unit,
    private val onSavedChanged: () -> Unit,
) {
    var serverRegions by mutableStateOf<List<Region>>(emptyList()); private set
    var saved by mutableStateOf<Map<Long, SavedRegion>>(emptyMap()); private set
    var listError by mutableStateOf<String?>(null); private set
    var loading by mutableStateOf(false); private set
    var live by mutableStateOf<LiveStatus>(LiveStatus.Off); private set
    var bytesUsed by mutableLongStateOf(0L); private set
    val saving = mutableStateMapOf<Long, SaveProgress>()
    val saveErrors = mutableStateMapOf<Long, String>()

    /** Regions the user added in this session: saved automatically once they are done. */
    private val autoSave = HashSet<Long>()
    private val jobs = HashMap<Long, Job>()

    suspend fun reloadSaved() {
        val list = withContext(Dispatchers.IO) { store.savedRegions() }
        saved = list.associateBy { it.id }
        bytesUsed = withContext(Dispatchers.IO) { databaseBytes() } + list.sumOf { it.mapBytes }
    }

    /** Fetches the list again (on opening the screen, and after the event stream reconnects). */
    suspend fun refresh() {
        reloadSaved()
        val client = api() ?: run {
            serverRegions = emptyList(); listError = null; return
        }
        loading = true
        try {
            serverRegions = client.regions()
            listError = null
            serverRegions.filter { it.isDone && it.id in autoSave }.forEach { save(it) }
        } catch (e: ApiException) {
            if (e is ApiException.Unauthorized) onUnauthorized()
            listError = if (e is ApiException.Offline) "Offline: showing the regions saved on this phone." else MainViewModel.userMessage(e)
        } finally {
            loading = false
        }
    }

    /** Collects `/events` until cancelled (the screen leaves, or the app goes to the background). */
    suspend fun followEvents() {
        val client = api() ?: return
        live = LiveStatus.Connecting
        var connectedBefore = false
        try {
            client.events().collect { e ->
                when (e) {
                    ServerEvent.Connected -> {
                        live = LiveStatus.Connected
                        // Events sent while we were disconnected are gone: catch up once.
                        if (connectedBefore) refresh()
                        connectedBefore = true
                    }
                    is ServerEvent.Disconnected -> live = LiveStatus.Reconnecting((e.retryInMs + 999) / 1000)
                    ServerEvent.Unauthorized -> {
                        live = LiveStatus.Off
                        onUnauthorized()
                    }
                    is ServerEvent.RegionUpdate -> onRegion(e.region)
                    is ServerEvent.Places -> Unit // the map is not on screen here
                }
            }
        } finally {
            live = LiveStatus.Off
        }
    }

    private fun onRegion(r: Region) {
        val list = serverRegions
        serverRegions = if (list.any { it.id == r.id }) list.map { if (it.id == r.id) r else it } else listOf(r) + list
        if (r.isDone && r.id in autoSave) save(r)
    }

    /** Returns an error message, or null once the server accepted the region. */
    suspend fun create(name: String, bbox: Bbox, details: Boolean): String? {
        val client = api() ?: return "Connect a server first."
        return try {
            val r = client.createRegion(name, bbox, details)
            autoSave += r.id
            serverRegions = listOf(r) + serverRegions.filter { it.id != r.id }
            null
        } catch (e: ApiException) {
            when (e) {
                is ApiException.Unauthorized -> { onUnauthorized(); MainViewModel.userMessage(e) }
                is ApiException.BadRequest -> e.message
                is ApiException.Conflict -> "You already have 10 unfinished regions. Wait for one to finish or remove one."
                is ApiException.Unavailable -> "This server can't collect regions right now."
                else -> MainViewModel.userMessage(e)
            }
        }
    }

    /**
     * Saves (or updates) [region] on the phone: its places into the offline database and its
     * map tiles into MapLibre's offline store. The old copy stays in use until both are in.
     */
    fun save(region: Region) {
        val client = api() ?: return
        val box = region.box() ?: return
        if (region.id in saving) return
        autoSave -= region.id
        saveErrors -= region.id
        saving[region.id] = SaveProgress.Places(0)
        jobs[region.id] = scope.launch {
            var newMap: Long? = null
            try {
                client.regionPlaces(region.id) { lines ->
                    store.stage(region.id, lines) { n -> saving[region.id] = SaveProgress.Places(n) }
                }
                saving[region.id] = SaveProgress.Map(0f)
                val style = styleUrl()
                val map = tiles.download(style, box) { f -> saving[region.id] = SaveProgress.Map(f) }
                newMap = map.mapRegionId
                val old = withContext(Dispatchers.IO) {
                    store.commit(
                        SavedRegion(
                            id = region.id, name = region.name, bbox = box, placeCount = 0,
                            savedAt = Instant.now().toString(), mapRegionId = map.mapRegionId,
                            mapBytes = map.bytes, serverFinishedAt = region.finishedAt, styleUrl = style,
                        ),
                    )
                }
                newMap = null
                old?.let { tiles.delete(it) }
                onMessage("\u201c${region.name}\u201d is saved on this phone.")
            } catch (e: CancellationException) {
                cleanUp(region.id, newMap)
                throw e
            } catch (e: Exception) {
                cleanUp(region.id, newMap)
                saveErrors[region.id] = when (e) {
                    is ApiException -> {
                        if (e is ApiException.Unauthorized) onUnauthorized()
                        "Saving failed: " + MainViewModel.userMessage(e)
                    }
                    is MapDownloadException -> e.message ?: "The map download failed."
                    else -> "Saving failed: ${e.message ?: e.javaClass.simpleName}"
                }
            } finally {
                saving -= region.id
                jobs -= region.id
                withContext(NonCancellable) {
                    reloadSaved()
                    onSavedChanged()
                }
            }
        }
    }

    private suspend fun cleanUp(regionId: Long, newMap: Long?) = withContext(NonCancellable) {
        withContext(Dispatchers.IO) { store.discardStaging(regionId) }
        newMap?.let { tiles.delete(it) }
    }

    /** Deletes the phone's copy, and the server region too when [alsoServer]. */
    fun remove(regionId: Long, alsoServer: Boolean) {
        jobs[regionId]?.cancel()
        autoSave -= regionId
        scope.launch {
            val map = withContext(Dispatchers.IO) { store.remove(regionId) }
            map?.let { tiles.delete(it) }
            reloadSaved()
            onSavedChanged()
            if (alsoServer) {
                val client = api() ?: return@launch
                try {
                    client.deleteRegion(regionId)
                    serverRegions = serverRegions.filter { it.id != regionId }
                } catch (e: ApiException) {
                    if (e is ApiException.NotFound) {
                        serverRegions = serverRegions.filter { it.id != regionId }
                    } else {
                        onMessage("Could not delete the region on the server: " + MainViewModel.userMessage(e))
                    }
                }
            }
        }
    }

    /** Sign-out (or a different server): every saved region and its map go. */
    suspend fun clearAll() {
        jobs.values.forEach { it.cancel() }
        jobs.values.toList().forEach { it.join() }
        autoSave.clear()
        withContext(Dispatchers.IO) { store.clear() }
        tiles.deleteAllExcept(emptySet())
        serverRegions = emptyList()
        saveErrors.clear()
        reloadSaved()
        onSavedChanged()
    }

    /** At start-up: drop what an interrupted save left behind (staged rows, orphan map tiles). */
    suspend fun cleanUpInterrupted() {
        val keep = withContext(Dispatchers.IO) {
            store.discardUnfinishedSaves()
            store.mapRegionIds()
        }
        tiles.deleteAllExcept(keep)
        reloadSaved()
    }
}
