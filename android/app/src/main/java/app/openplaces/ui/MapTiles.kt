package app.openplaces.ui

import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.ln
import kotlin.math.tan
import android.content.Context
import app.openplaces.data.Bbox
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import org.maplibre.android.MapLibre
import org.maplibre.android.geometry.LatLngBounds
import org.maplibre.android.offline.OfflineManager
import org.maplibre.android.offline.OfflineRegion
import org.maplibre.android.offline.OfflineRegionError
import org.maplibre.android.offline.OfflineRegionStatus
import org.maplibre.android.offline.OfflineTilePyramidRegionDefinition
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

class MapDownloadException(message: String) : Exception(message)

/** Map tiles of regions saved on the phone, kept by MapLibre's OfflineManager. */
class MapTiles(context: Context) {
    private val app = context.applicationContext
    private val manager: OfflineManager by lazy {
        MapLibre.getInstance(app)
        OfflineManager.getInstance(app).apply { setOfflineMapboxTileCountLimit(TILE_LIMIT) }
    }

    data class Result(val mapRegionId: Long, val bytes: Long)

    /**
     * Downloads the [styleUrl] map for [bbox] up to zoom 14 (the default tiles' highest).
     * On failure or cancellation the partial download is deleted.
     */
    suspend fun download(styleUrl: String, bbox: Bbox, onProgress: (Float) -> Unit): Result = withContext(Dispatchers.Main) {
        val definition = OfflineTilePyramidRegionDefinition(
            styleUrl,
            LatLngBounds.from(bbox.maxLat, bbox.maxLon, bbox.minLat, bbox.minLon),
            0.0, MAX_ZOOM, app.resources.displayMetrics.density,
        )
        val region = suspendCancellableCoroutine { cont ->
            manager.createOfflineRegion(definition, ByteArray(0), object : OfflineManager.CreateOfflineRegionCallback {
                override fun onCreate(offlineRegion: OfflineRegion) = cont.resume(offlineRegion)
                override fun onError(error: String) = cont.resumeWithException(MapDownloadException("Could not start the map download: $error"))
            })
        }
        try {
            val bytes = awaitDownload(region, onProgress)
            Result(region.id, bytes)
        } catch (e: Throwable) {
            region.setDownloadState(OfflineRegion.STATE_INACTIVE)
            deleteQuietly(region)
            throw e
        }
    }

    private suspend fun awaitDownload(region: OfflineRegion, onProgress: (Float) -> Unit): Long = coroutineScope {
        var lastCount = -1L
        var lastProgressAt = System.currentTimeMillis()
        var lastError: String? = null
        val result = kotlinx.coroutines.CompletableDeferred<Long>()
        region.setObserver(object : OfflineRegion.OfflineRegionObserver {
            override fun onStatusChanged(status: OfflineRegionStatus) {
                if (status.completedResourceCount != lastCount) {
                    lastCount = status.completedResourceCount
                    lastProgressAt = System.currentTimeMillis()
                }
                if (status.requiredResourceCount > 0) {
                    onProgress((status.completedResourceCount.toFloat() / status.requiredResourceCount).coerceIn(0f, 1f))
                }
                if (status.isComplete) result.complete(status.completedResourceSize)
            }

            override fun onError(error: OfflineRegionError) {
                // MapLibre retries failed tiles by itself; the watchdog below gives up if
                // errors go on with no progress at all.
                lastError = error.message
            }

            override fun mapboxTileCountLimitExceeded(limit: Long) {
                result.completeExceptionally(
                    MapDownloadException("The map for this region needs more than the phone's limit of $limit map tiles. Remove another region's map or pick a smaller one."),
                )
            }
        })
        region.setDownloadState(OfflineRegion.STATE_ACTIVE)
        // Watchdog (no data is fetched by it): stop if nothing has arrived for 90 s after an error.
        val watchdog = launch {
            while (isActive) {
                delay(15_000)
                val err = lastError
                if (err != null && System.currentTimeMillis() - lastProgressAt > 90_000) {
                    result.completeExceptionally(MapDownloadException("The map download stalled: $err"))
                }
            }
        }
        try {
            result.await()
        } finally {
            watchdog.cancel()
            region.setObserver(null)
            region.setDownloadState(OfflineRegion.STATE_INACTIVE)
        }
    }

    suspend fun delete(mapRegionId: Long) = withContext(Dispatchers.Main) {
        list().firstOrNull { it.id == mapRegionId }?.let { deleteQuietly(it) }
        Unit
    }

    /** Deletes MapLibre regions no saved region points at (left by an interrupted save). */
    suspend fun deleteAllExcept(keep: Set<Long>) = withContext(Dispatchers.Main) {
        list().filter { it.id !in keep }.forEach { deleteQuietly(it) }
    }

    /** Forgets every map tile seen while browsing: some come from the server and show its address. */
    suspend fun forgetSeen() = withContext(Dispatchers.Main) {
        suspendCancellableCoroutine { cont ->
            manager.clearAmbientCache(object : OfflineManager.FileSourceCallback {
                override fun onSuccess() = cont.resume(Unit)
                override fun onError(message: String) = cont.resume(Unit)
            })
        }
    }

    private suspend fun list(): List<OfflineRegion> = suspendCancellableCoroutine { cont ->
        manager.listOfflineRegions(object : OfflineManager.ListOfflineRegionsCallback {
            override fun onList(offlineRegions: Array<OfflineRegion>?) = cont.resume(offlineRegions?.toList().orEmpty())
            override fun onError(error: String) = cont.resume(emptyList())
        })
    }

    private suspend fun deleteQuietly(region: OfflineRegion) = suspendCancellableCoroutine { cont ->
        region.delete(object : OfflineRegion.OfflineRegionDeleteCallback {
            override fun onDelete() = cont.resume(Unit)
            override fun onError(error: String) = cont.resume(Unit)
        })
    }

    companion object {
        const val MAX_ZOOM = 14.0
        /**
         * Across all saved regions. A 150 km × 150 km region needs roughly 5,000 (near the equator)
         * to 14,000 (far north) tiles up to zoom 14, so this leaves room for several.
         */
        const val TILE_LIMIT = 50_000L

        /** Map tiles (zoom 0 to [MAX_ZOOM]) a region's map needs. */
        fun tilesFor(b: Bbox): Long {
            fun x(lon: Double, z: Int) = floor((lon + 180) / 360 * (1 shl z)).toLong().coerceIn(0, (1L shl z) - 1)
            fun y(lat: Double, z: Int): Long {
                val r = Math.toRadians(lat.coerceIn(-85.0, 85.0))
                return floor((1 - ln(tan(r) + 1 / cos(r)) / PI) / 2 * (1 shl z)).toLong().coerceIn(0, (1L shl z) - 1)
            }
            return (0..MAX_ZOOM.toInt()).sumOf { z -> (x(b.maxLon, z) - x(b.minLon, z) + 1) * (y(b.minLat, z) - y(b.maxLat, z) + 1) }
        }
    }
}
