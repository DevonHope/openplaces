package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.EventHub
import app.openplaces.data.LiveStatus
import app.openplaces.data.ServerEvent
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.withTimeoutOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.util.Collections
import java.util.concurrent.atomic.AtomicInteger

class EventHubTest {
    private val client = ApiClient("https://maps.example.org", Fixtures.TOKEN)

    @Test fun oneConnectionForEveryScreenAndStatusFollowsIt() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val opened = AtomicInteger()
        val upstream = MutableSharedFlow<ServerEvent>()
        val hub = EventHub(scope, MutableStateFlow(client), open = { upstream.onStart { opened.incrementAndGet() } })
        try {
            assertEquals(LiveStatus.Off, hub.status.value)
            val map = launch { hub.events().collect {} }
            val regions = launch { hub.events().collect {} }
            withTimeout(5_000) { hub.status.first { it == LiveStatus.Connecting } }
            withTimeout(5_000) { while (upstream.subscriptionCount.value == 0) delay(10) }
            upstream.emit(ServerEvent.Connected)
            withTimeout(5_000) { hub.status.first { it == LiveStatus.Connected } }
            upstream.emit(ServerEvent.Disconnected(4_000))
            assertEquals(LiveStatus.Reconnecting(4), withTimeout(5_000) { hub.status.first { it is LiveStatus.Reconnecting } })
            assertEquals(1, opened.get())

            // Both screens leave: the connection closes after the grace period.
            map.cancel(); regions.cancel()
            withTimeout(EventHub.GRACE_MS + 5_000) { hub.status.first { it == LiveStatus.Off } }
            assertEquals(0, upstream.subscriptionCount.value)
        } finally {
            scope.cancel()
        }
    }

    @Test fun noServerNoConnection() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val opened = AtomicInteger()
        val hub = EventHub(scope, MutableStateFlow(null), open = { opened.incrementAndGet(); MutableSharedFlow() })
        try {
            val seen = withTimeoutOrNull(300) { hub.events().first() }
            assertNull(seen)
            assertEquals(0, opened.get())
            assertEquals(LiveStatus.Off, hub.status.value)
        } finally {
            scope.cancel()
        }
    }

    @Test fun aNewServerTakesOverAndTheOldOneIsNotHeard() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val other = ApiClient("https://other.example.org", Fixtures.TOKEN)
        val current = MutableStateFlow<ApiClient?>(client)
        val first = MutableSharedFlow<ServerEvent>()
        val second = MutableSharedFlow<ServerEvent>()
        val hub = EventHub(scope, current, open = { if (it === client) first else second })
        val seen = Collections.synchronizedList(mutableListOf<ServerEvent>())
        try {
            val screen = launch(Dispatchers.Default) { hub.events().collect { seen += it } }
            withTimeout(5_000) { while (first.subscriptionCount.value == 0) delay(10) }
            first.emit(ServerEvent.Connected)
            withTimeout(5_000) { while (seen.isEmpty()) delay(10) }

            // A connect link switches the server while the same screen keeps collecting.
            current.value = other
            withTimeout(5_000) { while (second.subscriptionCount.value == 0) delay(10) }
            assertEquals(0, first.subscriptionCount.value)
            first.emit(ServerEvent.Unauthorized) // nobody listens to the old server any more
            second.emit(ServerEvent.Lists)
            withTimeout(5_000) { while (seen.size < 2) delay(10) }
            assertEquals(listOf(ServerEvent.Connected, ServerEvent.Lists), seen.toList())
            screen.cancel()
        } finally {
            scope.cancel()
        }
    }
}
