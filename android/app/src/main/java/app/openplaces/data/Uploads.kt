package app.openplaces.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import kotlin.math.min

/** A file waiting to go up, kept on the phone (app-private) until the server has it. */
@Serializable
data class PendingUpload(
    val localId: String,
    val placeId: Long,
    val placeName: String,
    /** The prepared file in app-private storage (a scaled JPEG, or the video as picked). */
    val path: String,
    val size: Long,
    val visibility: String,
    val noteId: Long? = null,
    val isVideo: Boolean = false,
    /** The server's upload id, once step 1 is done. */
    val uploadId: String? = null,
    val sent: Long = 0,
    /** Set when it stopped; the user dismisses it, or tries again when [canRetry]. */
    val error: String? = null,
    /** The file is still on the phone and the refusal may pass (a full server, too many unfinished uploads). */
    val canRetry: Boolean = false,
)

/**
 * It stopped; [message] says why, for the user. [final]: it can never succeed (too big, a kind
 * the server won't take), so the file goes; otherwise it stays for "Try again".
 */
class UploadFailed(message: String, val final: Boolean = false) : Exception(message)

/** Out of time for this run (a background job's window); everything needed to go on is saved. */
class UploadPaused : Exception("paused")

/**
 * The server's resumable upload (docs/API.md, Uploading): create, send pieces from the server's
 * offset, finish. A lost connection costs at most one piece; the upload id is saved through
 * [save] so a later run, even after the app was closed, goes on where the server stands.
 */
class ResumableUpload(
    private val api: ApiClient,
    private val wait: suspend (Long) -> Unit = { delay(it) },
    private val now: () -> Long = System::currentTimeMillis,
    /** Smaller than the server allows: on a poor link a broken piece costs less. */
    private val maxPiece: Long = 512L * 1024,
) {
    /**
     * Runs the upload of [size] bytes ([read] gives the bytes at an offset) and returns the
     * server's Media. Throws [UploadFailed] when it can't succeed, [UploadPaused] when the
     * next step would pass [deadline].
     */
    suspend fun run(
        placeId: Long,
        size: Long,
        visibility: String,
        noteId: Long?,
        uploadId: String?,
        read: (offset: Long, length: Int) -> ByteArray,
        save: (uploadId: String?) -> Unit,
        progress: (sent: Long) -> Unit = {},
        deadline: Long = Long.MAX_VALUE,
    ): Media {
        var id = uploadId
        var offset: Long? = null // null: ask the server
        var piece = maxPiece
        var backoff = MIN_BACKOFF_MS
        var restarts = 0

        suspend fun pause(ms: Long) {
            if (now() + ms > deadline) throw UploadPaused()
            wait(ms)
        }

        while (true) {
            if (now() > deadline) throw UploadPaused()
            try {
                val current = id
                if (current == null) {
                    val up = try {
                        api.createUpload(placeId, size, visibility, noteId)
                    } catch (e: ApiException.Conflict) {
                        throw UploadFailed(e.message ?: "Too many unfinished uploads.") // 20 unfinished, or this place's limit
                    }
                    id = up.id
                    save(up.id)
                    offset = up.offset
                    piece = min(up.chunkSize, maxPiece)
                    continue
                }
                val at = offset ?: api.uploadStatus(current).also { piece = min(it.chunkSize, maxPiece) }.offset
                offset = at
                progress(at)
                if (at < size) {
                    val n = min(piece, size - at).toInt()
                    offset = try {
                        api.putChunk(current, at, read(at, n)).offset
                    } catch (e: ApiException.Conflict) {
                        conflictOffset(e) // the server says where it stands
                    }
                } else {
                    try {
                        return api.finishUpload(current)
                    } catch (e: ApiException.Conflict) {
                        offset = conflictOffset(e) // not all there after all
                    }
                }
                backoff = MIN_BACKOFF_MS
            } catch (e: CancellationException) {
                throw e
            } catch (e: UploadFailed) {
                throw e
            } catch (e: UploadPaused) {
                throw e
            } catch (e: ApiException) {
                when (e) {
                    is ApiException.Unauthorized -> throw UploadFailed("The server no longer accepts this phone's token.")
                    is ApiException.NotFound -> {
                        // Cancelled, or no data for 24 hours: start again from nothing.
                        if (++restarts > MAX_RESTARTS) throw UploadFailed("The server keeps dropping this upload.")
                        id = null
                        offset = null
                        save(null)
                    }
                    is ApiException.RateLimited -> pause(e.retryAfterSeconds?.let { it * 1000L } ?: backoff)
                    is ApiException.Unavailable -> pause(e.retryAfterSeconds?.let { it * 1000L } ?: backoff)
                    is ApiException.Offline -> {
                        pause(backoff)
                        backoff = (backoff * 2).coerceAtMost(MAX_BACKOFF_MS)
                        offset = null
                    }
                    is ApiException.Http -> when (e.code) {
                        413, 415 -> throw UploadFailed(e.message ?: "The server refused the file.", final = true)
                        507 -> throw UploadFailed(e.message ?: "The server is out of space.")
                        in 500..599 -> {
                            pause(backoff)
                            backoff = (backoff * 2).coerceAtMost(MAX_BACKOFF_MS)
                            offset = null
                        }
                        else -> throw UploadFailed(e.message ?: "Upload failed (${e.code}).")
                    }
                    is ApiException.BadRequest -> throw UploadFailed(e.message ?: "The server refused the upload.")
                    else -> {
                        pause(backoff)
                        backoff = (backoff * 2).coerceAtMost(MAX_BACKOFF_MS)
                        offset = null
                    }
                }
            }
        }
    }

    companion object {
        const val MIN_BACKOFF_MS = 1_000L
        const val MAX_BACKOFF_MS = 60_000L
        const val MAX_RESTARTS = 2

        /** The offset in a 409's body (an Upload object), or null to ask the server. */
        fun conflictOffset(e: ApiException.Conflict): Long? = e.body?.let {
            runCatching { ApiJson.parseToJsonElement(it).jsonObject["offset"]?.jsonPrimitive?.longOrNull }.getOrNull()
        }
    }
}

/** Photo sizing for upload: the server keeps 2560 px and never enlarges, so neither does the phone. */
object PhotoSize {
    const val MAX_SIDE = 2560
    const val JPEG_QUALITY = 85

    /** Width and height after scaling the longer side down to [max]. */
    fun scaled(width: Int, height: Int, max: Int = MAX_SIDE): Pair<Int, Int> {
        val longest = maxOf(width, height)
        if (longest <= max || longest <= 0) return width to height
        val f = max.toDouble() / longest
        return maxOf(1, Math.round(width * f).toInt()) to maxOf(1, Math.round(height * f).toInt())
    }

    /** The power-of-two subsample that still decodes at least [max] on the longer side. */
    fun sampleSize(width: Int, height: Int, max: Int = MAX_SIDE): Int {
        var s = 1
        while (maxOf(width, height) / (s * 2) >= max) s *= 2
        return s
    }
}
