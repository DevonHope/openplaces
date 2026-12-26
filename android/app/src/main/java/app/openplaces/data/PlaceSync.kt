package app.openplaces.data

import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow

/** What the copy of all places is doing, for Settings. */
data class SyncStatus(
    val running: Boolean = false,
    /** Places in the copy, while it runs. */
    val count: Long? = null,
    /** Why the last run stopped, in words; null when it finished or never ran. */
    val problem: String? = null,
)

/** The one sync status of the process (the job and the screens share it). */
object SyncProgress {
    private val _status = MutableStateFlow(SyncStatus())
    val status: StateFlow<SyncStatus> = _status

    fun set(s: SyncStatus) { _status.value = s }
}

/**
 * Keeps the phone's copy of all places up to date with `/sync` (docs/API.md): from where the
 * last kept answer left off, one answer at a time, each kept in one transaction with its
 * `after`. A copy of another server is dropped first.
 */
class PlaceSync(
    private val api: ApiClient,
    private val copy: PlaceCopy,
    private val server: String,
    /** Bytes the copy may still use on the phone. */
    private val room: () -> Long,
    private val now: () -> String,
    /** Still the phone's server and still wanted; checked inside each write. */
    private val wanted: () -> Boolean = { true },
    private val wait: suspend (Long) -> Unit = { delay(it) },
    private val limit: Int = PAGE,
) {
    sealed interface Result {
        /** Up to date. */
        data object Done : Result
        /** Out of time for this run; the next goes on. */
        data object Paused : Result
        data object Unauthorized : Result
        data class Stopped(val why: String) : Result
    }

    /** No longer wanted (signed out, another server): nothing more is written. */
    class NotWanted : Exception("not wanted")

    suspend fun run(deadline: Long = Long.MAX_VALUE, clock: () -> Long = System::currentTimeMillis, onProgress: (Long) -> Unit = {}): Result {
        var (owner, after) = copy.syncState()
        if (owner != null && owner != server) {
            copy.clearCopy()
            after = null
        }
        var broken = 0
        var restarted = false
        while (true) {
            if (clock() > deadline) return Result.Paused
            if (room() < MIN_FREE) return Result.Stopped(FULL)
            val page = try {
                api.syncPage(after, limit)
            } catch (e: SyncBrokenOff) {
                if (++broken > MAX_BROKEN) return Result.Stopped("The server's answers keep breaking off. It will be tried again later.")
                wait(1000L shl broken)
                continue
            } catch (e: ApiException) {
                when {
                    e is ApiException.Http && e.code == 410 && !restarted -> {
                        // The server's database was replaced: start again from nothing.
                        restarted = true
                        copy.clearCopy()
                        after = null
                        continue
                    }
                    e is ApiException.Unauthorized -> return Result.Unauthorized
                    e is ApiException.Offline -> return Result.Stopped("The connection was lost. It goes on the next time.")
                    else -> return Result.Stopped("The server could not send the places: " + (e.message ?: "error"))
                }
            }
            broken = 0
            if (!wanted()) throw NotWanted()
            copy.apply(server, page.lines, page.after, now(), wanted)
            after = page.after
            onProgress(copy.count())
            if (!page.more) return Result.Done
        }
    }

    companion object {
        /** Changes per answer: one answer is one transaction, kept short so the screen never waits. */
        const val PAGE = 2000
        /** The copy leaves this much free on the phone. */
        const val MIN_FREE = 500L * 1024 * 1024
        const val MAX_BROKEN = 3
        /** About this many bytes a place travels (gzip), for the estimate before a first sync. */
        const val BYTES_PER_PLACE = 90L
        const val FULL = "The phone is almost full: the copy stopped, to keep 500 MB free."
    }
}
