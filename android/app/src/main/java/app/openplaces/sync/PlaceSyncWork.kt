package app.openplaces.sync

import android.content.Context
import android.database.sqlite.SQLiteFullException
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.storage.StorageManager
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import app.openplaces.BuildConfig
import app.openplaces.data.ApiClient
import app.openplaces.data.OfflineDb
import app.openplaces.data.PlaceSync
import app.openplaces.data.SettingsStore
import app.openplaces.data.SyncProgress
import app.openplaces.data.SyncStatus
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import java.time.Instant
import java.util.concurrent.TimeUnit

/**
 * Starts and stops the copy of all places. It starts only when the app is opened (or Wi-Fi
 * arrives while it is open), never on a timer; WorkManager lets it go on in the background
 * and stops it when the connection becomes metered (unless the user asked for it there).
 */
object PlaceSyncWork {
    private const val NAME = "place-sync"

    /** The app came to the front, or a connection that isn't metered arrived. */
    fun startIfUnmetered(context: Context) {
        val store = SettingsStore(context)
        if (!store.keepCopy || store.server() == null || metered(context)) return
        enqueue(context, NetworkType.UNMETERED, ExistingWorkPolicy.KEEP)
    }

    /** "Update now": also on a metered connection, when the user agreed. */
    fun startNow(context: Context) = enqueue(context, NetworkType.CONNECTED, ExistingWorkPolicy.REPLACE)

    fun cancel(context: Context) {
        WorkManager.getInstance(context).cancelUniqueWork(NAME)
    }

    fun metered(context: Context): Boolean {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        return cm.activeNetwork == null || cm.isActiveNetworkMetered
    }

    /** True whenever the phone's connection isn't metered, as Android announces it (no timer). */
    fun unmeteredChanges(context: Context): Flow<Boolean> = callbackFlow {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                trySend(caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED) && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET))
            }

            override fun onLost(network: Network) { trySend(false) }
        }
        cm.registerDefaultNetworkCallback(callback)
        awaitClose { cm.unregisterNetworkCallback(callback) }
    }.distinctUntilChanged()

    private fun enqueue(context: Context, network: NetworkType, policy: ExistingWorkPolicy) {
        val work = OneTimeWorkRequestBuilder<PlaceSyncWorker>()
            .setConstraints(Constraints.Builder().setRequiredNetworkType(network).setRequiresStorageNotLow(true).build())
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
            .build()
        WorkManager.getInstance(context).enqueueUniqueWork(NAME, policy, work)
    }
}

/** One run of the copy: as many answers as fit in a background job's window, then it goes on. */
class PlaceSyncWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        val store = SettingsStore(applicationContext)
        val server = store.server() ?: return Result.success()
        val db = OfflineDb.get(applicationContext)
        val storage = applicationContext.getSystemService(StorageManager::class.java)
        val dir = applicationContext.filesDir
        val sync = PlaceSync(
            api = ApiClient(server.serverUrl, server.token, userAgent = "OpenPlaces-Android/${BuildConfig.VERSION_NAME}"),
            copy = db.copy,
            server = server.serverUrl,
            room = { storage.getAllocatableBytes(storage.getUuidForPath(dir)) },
            now = { Instant.now().toString() },
            wanted = { store.server() == server },
        )
        SyncProgress.set(SyncStatus(running = true, count = db.copy.count()))
        val result = try {
            sync.run(deadline = System.currentTimeMillis() + RUN_MS) { n -> SyncProgress.set(SyncStatus(running = true, count = n)) }
        } catch (e: PlaceSync.NotWanted) {
            PlaceSync.Result.Done
        } catch (e: SQLiteFullException) {
            PlaceSync.Result.Stopped(PlaceSync.FULL)
        } catch (e: kotlinx.coroutines.CancellationException) {
            // Stopped by WorkManager (the connection changed) or cancelled: no longer running.
            SyncProgress.set(SyncStatus())
            throw e
        }
        return when (result) {
            PlaceSync.Result.Done -> { SyncProgress.set(SyncStatus()); Result.success() }
            PlaceSync.Result.Paused -> Result.retry()
            PlaceSync.Result.Unauthorized -> { SyncProgress.set(SyncStatus(problem = "The server no longer accepts this phone's token.")); Result.failure() }
            is PlaceSync.Result.Stopped -> { SyncProgress.set(SyncStatus(problem = result.why)); Result.failure() }
        }
    }

    companion object {
        /** Well inside WorkManager's 10-minute window; the next run goes on from there. */
        private val RUN_MS = TimeUnit.MINUTES.toMillis(8)
    }
}
