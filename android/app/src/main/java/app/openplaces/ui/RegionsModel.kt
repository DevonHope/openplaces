package app.openplaces.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.Bbox
import app.openplaces.data.EventHub
import app.openplaces.data.LiveStatus
import app.openplaces.data.PlaceCopy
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

/**
 * "Regions": the user's regions on the server, live progress over `/events` while the screen is
 * open, and their maps on this phone. The places themselves are in the copy of all places; a
 * region on the phone is its map. A region's map is saved by itself once the region is done,
 * over a connection that isn't metered, unless it is `wide` or would pass the tile limit.
 */
class RegionsModel(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val hub: EventHub,
    /** Opened on first use, off the main thread (opening may migrate the database). */
    storeRef: Lazy<PlaceCopy>,
    private val tiles: MapTiles,
    private val styleUrl: () -> String,
    /** A connection that isn't metered: maps are saved only then. */
    private val unmetered: () -> Boolean,
    private val onMessage: (String) -> Unit,
    private val onUnauthorized: () -> Unit,
    private val onSavedChanged: () -> Unit,
) {
    private val store by storeRef

    var serverRegions by mutableStateOf<List<Region>>(emptyList()); private set
    var saved by mutableStateOf<Map<Long, SavedRegion>>(emptyMap()); private set
    var listError by mutableStateOf<String?>(null); private set
    var loading by mutableStateOf(false); private set
    /** Bytes of the saved maps. */
    var mapBytes by mutableLongStateOf(0L); private set
    /** Maps being saved: how far, 0-1. */
    val saving = mutableStateMapOf<Long, Float>()
    /** Why a map isn't saved (too many tiles, a failed download), in words. */
    val notes = mutableStateMapOf<Long, String>()

    private val jobs = HashMap<Long, Job>()

    suspend fun reloadSaved() {
        val list = withContext(Dispatchers.IO) { store.savedRegions() }
        saved = list.associateBy { it.id }
        mapBytes = list.sumOf { it.mapBytes }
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
            saveDue()
        } catch (e: ApiException) {
            if (e is ApiException.Unauthorized) onUnauthorized()
            listError = if (e is ApiException.Offline) "Offline: showing the maps saved on this phone." else MainViewModel.userMessage(e)
        } finally {
            loading = false
        }
    }

    /** Follows the shared `/events` stream until cancelled (the screen leaves, or the app goes to the background). */
    suspend fun followEvents() {
        var connectedBefore = hub.status.value == LiveStatus.Connected
        hub.events().collect { e ->
            when (e) {
                ServerEvent.Connected -> {
                    // Events sent while we were disconnected are gone: catch up once.
                    if (connectedBefore) refresh()
                    connectedBefore = true
                }
                ServerEvent.Unauthorized -> onUnauthorized()
                is ServerEvent.RegionUpdate -> onRegion(e.region)
                is ServerEvent.Disconnected, is ServerEvent.Places, is ServerEvent.ContributionsChangedOn, is ServerEvent.Mobility, is ServerEvent.Closures, is ServerEvent.Transit, ServerEvent.Lists -> Unit
            }
        }
    }

    private fun onRegion(r: Region) {
        val list = serverRegions
        serverRegions = if (list.any { it.id == r.id }) list.map { if (it.id == r.id) r else it } else listOf(r) + list
        if (r.isDone) saveDue()
    }

    /** Returns an error message, or null once the server accepted the region. */
    suspend fun create(name: String, bbox: Bbox, details: Boolean): String? {
        val client = api() ?: return "Connect a server first."
        return try {
            val r = client.createRegion(name, bbox, details)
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
     * Saves the maps of done regions that have none yet, when the connection isn't metered.
     * Called after the list loads, when a region is done, and when Wi-Fi arrives.
     */
    fun saveDue() {
        if (!unmetered()) return
        for (r in serverRegions) {
            if (!r.isDone || r.wide || r.id in saved || r.id in saving || r.id in notes) continue
            val box = r.box() ?: continue
            val used = saved.values.sumOf { MapTiles.tilesFor(it.bbox) }
            if (used + MapTiles.tilesFor(box) > MapTiles.TILE_LIMIT) {
                notes[r.id] = "Its map isn't saved: the saved maps would pass the phone's limit of ${MapTiles.TILE_LIMIT / 1000}000 map tiles. Remove another region's map to make room."
                continue
            }
            save(r, box)
        }
    }

    private fun save(region: Region, box: Bbox) {
        saving[region.id] = 0f
        jobs[region.id] = scope.launch {
            var newMap: Long? = null
            try {
                val style = styleUrl()
                val map = tiles.download(style, box) { f -> saving[region.id] = f }
                newMap = map.mapRegionId
                withContext(Dispatchers.IO) {
                    store.saveRegion(
                        SavedRegion(
                            id = region.id, name = region.name, bbox = box, savedAt = Instant.now().toString(),
                            mapRegionId = map.mapRegionId, mapBytes = map.bytes, serverFinishedAt = region.finishedAt, styleUrl = style,
                        ),
                    )
                }
                newMap = null
            } catch (e: CancellationException) {
                withContext(NonCancellable) { newMap?.let { tiles.delete(it) } }
                throw e
            } catch (e: Exception) {
                withContext(NonCancellable) { newMap?.let { tiles.delete(it) } }
                notes[region.id] = (e as? MapDownloadException)?.message ?: "Its map couldn't be saved: ${e.message ?: e.javaClass.simpleName}"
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

    /** Deletes the phone's map of a region, and the region on the server too when [alsoServer]. */
    fun remove(regionId: Long, alsoServer: Boolean) {
        val job = jobs[regionId]
        job?.cancel()
        notes -= regionId
        scope.launch {
            // A save under way first finishes cleaning up, so it can't put anything back after the removal.
            job?.join()
            val map = withContext(Dispatchers.IO) { store.removeRegion(regionId) }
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

    /** Sign-out (or a different server): every saved map goes. */
    suspend fun clearAll() {
        jobs.values.forEach { it.cancel() }
        jobs.values.toList().forEach { it.join() }
        withContext(Dispatchers.IO) { store.clearRegions() }
        tiles.deleteAllExcept(emptySet())
        tiles.forgetSeen()
        serverRegions = emptyList()
        notes.clear()
        reloadSaved()
        onSavedChanged()
    }

    /** At start-up: map tiles no saved region points at (a save cut short) go. */
    suspend fun cleanUpInterrupted() {
        val keep = withContext(Dispatchers.IO) { store.mapRegionIds() }
        tiles.deleteAllExcept(keep)
        reloadSaved()
    }
}
