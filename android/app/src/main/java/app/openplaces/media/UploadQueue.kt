package app.openplaces.media

import android.content.Context
import androidx.core.content.edit
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiJson
import app.openplaces.data.PendingUpload
import app.openplaces.data.ResumableUpload
import app.openplaces.data.SettingsStore
import app.openplaces.data.UploadFailed
import app.openplaces.data.UploadPaused
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.builtins.ListSerializer
import java.io.File
import java.io.RandomAccessFile
import java.util.UUID
import java.util.concurrent.TimeUnit

/**
 * Files waiting to go up, kept in app-private preferences so they survive the app being closed;
 * WorkManager runs the uploads (one job per file) whenever there is a network.
 */
class UploadQueue private constructor(private val context: Context) {
    private val prefs = context.getSharedPreferences("uploads", Context.MODE_PRIVATE)
    private val serializer = ListSerializer(PendingUpload.serializer())
    private val _items = MutableStateFlow(read())
    val items: StateFlow<List<PendingUpload>> = _items


    private fun read(): List<PendingUpload> =
        prefs.getString(KEY, null)?.let { runCatching { ApiJson.decodeFromString(serializer, it) }.getOrNull() }.orEmpty()

    @Synchronized
    private fun write(change: (List<PendingUpload>) -> List<PendingUpload>) {
        val next = change(read())
        prefs.edit(commit = true) { putString(KEY, ApiJson.encodeToString(serializer, next)) }
        _items.value = next
    }

    fun get(localId: String) = read().firstOrNull { it.localId == localId }

    fun update(localId: String, change: (PendingUpload) -> PendingUpload) =
        write { list -> list.map { if (it.localId == localId) change(it) else it } }

    private fun remove(localId: String) = write { list -> list.filter { it.localId != localId } }

    /** Queues a prepared file and starts its job. */
    fun enqueue(placeId: Long, placeName: String, file: PreparedFile, visibility: String, noteId: Long?) {
        val item = PendingUpload(
            localId = UUID.randomUUID().toString(), placeId = placeId, placeName = placeName, path = file.file.path,
            size = file.file.length(), visibility = visibility, noteId = noteId, isVideo = file.isVideo,
        )
        write { it + item }
        schedule(item.localId)
    }

    private fun schedule(localId: String) {
        val work = OneTimeWorkRequestBuilder<UploadWorker>()
            .setInputData(workDataOf(UploadWorker.LOCAL_ID to localId))
            .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
            .addTag(TAG)
            .build()
        WorkManager.getInstance(context).enqueueUniqueWork(workName(localId), ExistingWorkPolicy.KEEP, work)
    }

    /** "Try again" after a refusal that may pass: the file is still here. */
    fun retry(localId: String) {
        update(localId) { it.copy(error = null, canRetry = false) }
        schedule(localId)
    }

    /** Done, cancelled or dismissed: the job, the file and the entry go. */
    fun forget(localId: String) {
        WorkManager.getInstance(context).cancelUniqueWork(workName(localId))
        get(localId)?.let { File(it.path).delete() }
        remove(localId)
    }

    /** At start: files no queued upload points at (a copy cut short by the app closing) go. */
    fun removeLeftovers() {
        val wanted = read().mapTo(HashSet()) { File(it.path).canonicalPath }
        MediaPrep.uploadsDir(context).listFiles()?.filter { it.canonicalPath !in wanted }?.forEach { it.delete() }
    }

    /** Sign-out, another server or another token: every pending upload goes. */
    fun clear() {
        WorkManager.getInstance(context).cancelAllWorkByTag(TAG)
        read().forEach { File(it.path).delete() }
        write { emptyList() }
        MediaPrep.uploadsDir(context).listFiles()?.forEach { it.delete() }
    }

    companion object {
        private const val KEY = "pending"
        const val TAG = "upload"
        private fun workName(localId: String) = "upload-$localId"

        // Holds the application context only (see get), which lives as long as the process.
        @android.annotation.SuppressLint("StaticFieldLeak")
        @Volatile private var instance: UploadQueue? = null

        fun get(context: Context): UploadQueue =
            instance ?: synchronized(this) { instance ?: UploadQueue(context.applicationContext).also { instance = it } }
    }
}

/**
 * Sends one queued file with the server's resumable upload. Each run has a few minutes (a
 * background job's window); the server keeps what arrived, so the next run goes on from there.
 */
class UploadWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        val queue = UploadQueue.get(applicationContext)
        val localId = inputData.getString(LOCAL_ID) ?: return Result.failure()
        val item = queue.get(localId) ?: return Result.success()
        val server = SettingsStore(applicationContext).server() ?: run {
            queue.forget(localId)
            return Result.failure()
        }
        val file = File(item.path)
        if (!file.exists()) {
            queue.update(localId) { it.copy(error = "The file is gone from the phone.", canRetry = false) }
            return Result.failure()
        }
        val api = ApiClient(server.serverUrl, server.token)
        return try {
            val media = RandomAccessFile(file, "r").use { raf ->
                ResumableUpload(api).run(
                    placeId = item.placeId, size = item.size, visibility = item.visibility, noteId = item.noteId,
                    uploadId = item.uploadId,
                    read = { offset, length ->
                        ByteArray(length).also { buf ->
                            raf.seek(offset)
                            raf.readFully(buf)
                        }
                    },
                    save = { id -> queue.update(localId) { it.copy(uploadId = id) } },
                    progress = { sent -> queue.update(localId) { it.copy(sent = sent) } },
                    deadline = System.currentTimeMillis() + RUN_MS,
                )
            }
            if (item.isVideo && !media.hasThumb) {
                // The server can't decode video: the phone sends the preview frame.
                MediaPrep.videoFrame(file)?.let { runCatching { api.putThumb(media.id, it) } }
            }
            queue.forget(localId)
            Result.success()
        } catch (e: UploadPaused) {
            Result.retry()
        } catch (e: UploadFailed) {
            if (e.final) File(item.path).delete()
            queue.update(localId) { it.copy(error = e.message, canRetry = !e.final) }
            Result.failure()
        } catch (e: java.io.IOException) {
            // Reading the file failed (the network is handled inside ResumableUpload).
            queue.update(localId) { it.copy(error = "Couldn't read the file: ${e.message}", canRetry = true) }
            Result.failure()
        }
    }

    companion object {
        const val LOCAL_ID = "localId"
        /** Stay well inside WorkManager's 10-minute window. */
        private val RUN_MS = TimeUnit.MINUTES.toMillis(8)
    }
}
