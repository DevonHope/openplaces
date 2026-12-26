package app.openplaces.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import app.openplaces.data.ApiException
import app.openplaces.data.Area
import app.openplaces.data.LatLon
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch

/** What the area search shows under its field. */
sealed interface AreaState {
    /** Fewer than 2 characters typed. */
    data object Typing : AreaState
    data object Loading : AreaState
    data class Found(val areas: List<Area>) : AreaState
    data class Problem(val message: String) : AreaState
}

/**
 * Finds cities, towns and regions by name (`/areas`) while the user types: after a pause of
 * [pauseMs], from 2 characters, near [near]; an answer to older text is dropped.
 */
class AreaSearch(
    scope: CoroutineScope,
    private val fetch: suspend (String, LatLon?) -> List<Area>,
    private val near: () -> LatLon?,
    private val pauseMs: Long = 300,
) {
    private val text = MutableStateFlow("")
    var state by mutableStateOf<AreaState>(AreaState.Typing); private set

    init {
        scope.launch {
            // collectLatest cancels the request for older text as soon as the text changes.
            text.collectLatest { t ->
                val q = t.trim()
                if (q.length < 2) {
                    state = AreaState.Typing
                    return@collectLatest
                }
                delay(pauseMs)
                state = AreaState.Loading
                state = try {
                    val found = fetch(q, near())
                    if (found.isEmpty()) AreaState.Problem("No city, town or region called \u201c$q\u201d. Check the spelling, or try a larger place.") else AreaState.Found(found)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: ApiException) {
                    AreaState.Problem(message(e))
                }
            }
        }
    }

    fun type(t: String) { text.value = t }

    companion object {
        fun message(e: ApiException): String = when (e) {
            is ApiException.Offline -> "No connection: finding places by name needs the server."
            is ApiException.Unavailable -> "The place-name service can't be reached right now. Try again in a while."
            is ApiException.NotFound -> "This server can't find places by name yet."
            else -> MainViewModel.userMessage(e)
        }
    }
}
