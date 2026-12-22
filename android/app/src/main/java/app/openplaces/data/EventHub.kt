package app.openplaces.data

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.map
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
 * is the client's ([ApiClient.events]). When the server or token changes, the connection
 * moves to the new client at once, and nothing the old one said is passed on.
 */
@OptIn(ExperimentalCoroutinesApi::class)
class EventHub(
    private val scope: CoroutineScope,
    private val client: StateFlow<ApiClient?>,
    private val open: (ApiClient) -> Flow<ServerEvent> = { it.events() },
) {
    private val _status = MutableStateFlow<LiveStatus>(LiveStatus.Off)
    val status: StateFlow<LiveStatus> = _status

    // Made on first use: until a screen asks for events nothing runs.
    private val shared: Flow<Pair<ApiClient, ServerEvent>> by lazy { client
        .flatMapLatest { c ->
            if (c == null) emptyFlow()
            else open(c)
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
                .map { c to it }
        }
        .shareIn(scope, SharingStarted.WhileSubscribed(stopTimeoutMillis = GRACE_MS)) }

    /**
     * The shared stream of the current server; collecting it keeps the connection open. An
     * event is checked against the current client right before it is handed over, so an old
     * server's 401 can't mark the new one unauthorized.
     */
    fun events(): Flow<ServerEvent> = shared.filter { it.first === client.value }.map { it.second }

    companion object {
        const val GRACE_MS = 3_000L
    }
}
