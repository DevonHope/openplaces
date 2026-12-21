package app.openplaces.data

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.onCompletion
import kotlinx.coroutines.flow.onEach
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.flow.shareIn

sealed interface LiveStatus {
    data object Off : LiveStatus
    data object Connecting : LiveStatus
    data object Connected : LiveStatus
    data class Reconnecting(val seconds: Long) : LiveStatus
}

/**
 * One `/events` connection for the whole app, open while any screen collects [events] (the
 * map and the regions screen, each only while visible and in front). It closes [GRACE_MS]
 * after the last one stops, so moving between screens doesn't reconnect. Reconnect back-off
 * is the client's ([ApiClient.events]).
 */
class EventHub(
    private val scope: CoroutineScope,
    private val client: () -> ApiClient?,
    private val open: (ApiClient) -> Flow<ServerEvent> = { it.events() },
) {
    private val _status = MutableStateFlow<LiveStatus>(LiveStatus.Off)
    val status: StateFlow<LiveStatus> = _status

    private var sharedFor: ApiClient? = null
    private var shared: Flow<ServerEvent> = emptyFlow()

    /** The shared stream for the current server; collecting it keeps the connection open. */
    fun events(): Flow<ServerEvent> {
        val c = client() ?: return emptyFlow()
        if (c !== sharedFor) {
            sharedFor = c
            shared = open(c)
                .onStart { _status.value = LiveStatus.Connecting }
                .onEach { e ->
                    _status.value = when (e) {
                        ServerEvent.Connected -> LiveStatus.Connected
                        is ServerEvent.Disconnected -> LiveStatus.Reconnecting((e.retryInMs + 999) / 1000)
                        ServerEvent.Unauthorized -> LiveStatus.Off
                        else -> _status.value
                    }
                }
                .onCompletion { _status.value = LiveStatus.Off }
                .shareIn(scope, SharingStarted.WhileSubscribed(stopTimeoutMillis = GRACE_MS))
        }
        return shared
    }

    companion object {
        const val GRACE_MS = 3_000L
    }
}
