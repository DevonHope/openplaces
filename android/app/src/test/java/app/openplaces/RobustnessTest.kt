package app.openplaces

import app.openplaces.data.AddressResult
import app.openplaces.data.AddressText
import app.openplaces.data.ApkFacts
import app.openplaces.data.AppUpdate
import app.openplaces.data.Departure
import app.openplaces.data.DirectionsResponse
import app.openplaces.data.ServerChange
import app.openplaces.data.ServerSettings
import app.openplaces.data.StopDetails
import app.openplaces.data.Stop
import app.openplaces.data.TransitRoute
import app.openplaces.data.TransitStop
import app.openplaces.data.TransitText
import app.openplaces.ui.ModeResult
import app.openplaces.ui.RouteStops
import app.openplaces.data.await
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.Call
import okhttp3.EventListener
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.BufferedSource
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

/** Following a route with stops in between: a new route never leads back to a stop already passed. */
class RouteStopsTest {
    private val start = Stop(51.50, -0.13, "Example Street 1")
    private val bakery = Stop(51.51, -0.12, "Corner Bakery")
    private val park = Stop(51.52, -0.11, "Old Pier")
    private fun here(n: Int) = Stop(51.5 + n / 1000.0, -0.12, "My location")

    @Test fun reroutesKeepOnlyTheStopsAhead() {
        var route = RouteStops(listOf(start, bakery, park))
        // Off the route after the bakery (leg 1): from here to the park.
        route = route.from(here(1), leg = 1)
        assertEquals(listOf(here(1), park), route.stops)
        // Off again on the new route's only leg: still only the park, not the bakery again.
        route = route.from(here(2), leg = 0)
        assertEquals(listOf(here(2), park), route.stops)
    }

    @Test fun beforeTheFirstStopBothStayAhead() {
        val route = RouteStops(listOf(start, bakery, park)).from(here(1), leg = 0)
        assertEquals(listOf(here(1), bakery, park), route.stops)
        assertEquals(emptyList<Stop>(), route.ahead(leg = 2))
    }
}

/** Offline, the route already shown is kept only for the very same stops. */
class KeptOfflineTest {
    private val a = Stop(51.50, -0.13, "Example Street 1")
    private val b = Stop(51.51, -0.12, "Corner Bakery")
    private val c = Stop(51.52, -0.11, "Old Pier")
    private val shown = ModeResult.Routes(DirectionsResponse(), emptyList(), listOf(a, b))

    @Test fun sameStopsKeepTheRoute() {
        val kept = ModeResult.keptOffline(shown, listOf(a, b), "Directions need a connection.")
        assertEquals("Directions need a connection.", kept?.note)
        assertEquals(listOf(a, b), kept?.stops)
    }

    @Test fun otherStopsDoNot() {
        assertNull(ModeResult.keptOffline(shown, listOf(a, c), "offline"))
        assertNull(ModeResult.keptOffline(shown, listOf(b, a), "offline")) // the other way round
        assertNull(ModeResult.keptOffline(ModeResult.Failed("x"), listOf(a, b), "offline"))
        assertNull(ModeResult.keptOffline(null, listOf(a, b), "offline"))
    }
}

/** An update is installed only when it is this app, signed by the same key, and newer. */
class AppUpdateTest {
    private val ours = ApkFacts("app.openplaces", 16, setOf("aa11"))

    @Test fun verdicts() {
        assertEquals(AppUpdate.Verdict.OK, AppUpdate.verdict(ApkFacts("app.openplaces", 17, setOf("aa11")), ours))
        assertEquals(AppUpdate.Verdict.OTHER_SIGNER, AppUpdate.verdict(ApkFacts("app.openplaces", 17, setOf("bb22")), ours))
        assertEquals(AppUpdate.Verdict.OTHER_APP, AppUpdate.verdict(ApkFacts("org.example.other", 17, setOf("aa11")), ours))
        assertEquals(AppUpdate.Verdict.NOT_NEWER, AppUpdate.verdict(ApkFacts("app.openplaces", 16, setOf("aa11")), ours))
        assertEquals(AppUpdate.Verdict.UNREADABLE, AppUpdate.verdict(null, ours))
        assertEquals(AppUpdate.Verdict.UNREADABLE, AppUpdate.verdict(ApkFacts("app.openplaces", 17, emptySet()), ours))
    }

    @Test fun onlyAnotherAppOrSignerIsFinal() {
        assertTrue(AppUpdate.final(AppUpdate.Verdict.OTHER_SIGNER))
        assertTrue(AppUpdate.final(AppUpdate.Verdict.OTHER_APP))
        assertFalse(AppUpdate.final(AppUpdate.Verdict.UNREADABLE)) // a broken download may pass next time
        assertNull(AppUpdate.message(AppUpdate.Verdict.OK))
    }
}

/** Another token on the same server may be another person: their lists and uploads go. */
class ServerChangeTest {
    private val one = ServerSettings("https://maps.example.org", "op_" + "a".repeat(43))

    @Test fun whatGoes() {
        assertEquals(ServerChange(forgetsPersonal = false, forgetsRegions = false), ServerChange.of(one, one))
        assertEquals(ServerChange(forgetsPersonal = true, forgetsRegions = false), ServerChange.of(one, one.copy(token = "op_" + "b".repeat(43))))
        assertEquals(ServerChange(forgetsPersonal = true, forgetsRegions = true), ServerChange.of(one, one.copy(serverUrl = "https://other.example.org")))
        assertEquals(ServerChange(forgetsPersonal = true, forgetsRegions = false), ServerChange.of(null, one)) // first connection
    }
}

/** A stop's departures are asked again once when the list runs out, never on every tick. */
class AskAgainTest {
    private val route = TransitRoute("mdb-123", "12", "12", "Harbour line", "tram", "#b91c1c", "#ffffff")
    private val now = Instant.parse("2026-12-21T17:30:00Z")
    private fun list(ahead: Int, total: Int = 30) = StopDetails(
        TransitStop(id = "s1", name = "Harbour"),
        departures = (0 until total).map { i ->
            val minutes = if (i < total - ahead) -10 - i else 5 + i
            Departure(route, planned = now.plusSeconds(minutes * 60L).toString())
        },
    )

    @Test fun onceForEachList() {
        val short = list(ahead = 3)
        assertTrue(TransitText.askAgain(short, asked = null, now = now))
        assertFalse(TransitText.askAgain(short, asked = short, now = now)) // already asked for this one
        val again = list(ahead = 3)
        assertTrue(TransitText.askAgain(again, asked = short, now = now)) // a new list that is short again: once more
    }

    @Test fun notWhileEnoughAreAheadOrTheListIsShortAnyway() {
        assertFalse(TransitText.askAgain(list(ahead = 10), null, now))
        assertFalse(TransitText.askAgain(list(ahead = 2, total = 12), null, now)) // the stop has few runs: nothing more to get
    }
}

/** Back from a detail opened in Saved leads there, until that detail closes by other means. */
class BackToTest {
    @Test fun aMapTapForgetsTheWayBack() {
        var back = BackTo("saved")
        back = back.detail(open = false) // the detail is still loading
        assertEquals("saved", back.to)
        back = back.detail(open = true)
        assertEquals("saved", back.to)
        back = back.detail(open = false) // closed by a tap on the map, or Directions
        assertNull(back.to)
    }

    @Test fun nothingToForget() {
        val none = BackTo<String>()
        assertSame(none, none.detail(open = false))
        assertNull(none.detail(open = true).detail(open = false).to)
    }
}

/** Two equal address answers make one row: list keys must be unique. */
class AddressRowsTest {
    @Test fun equalAnswersOnce() {
        val a = AddressResult(name = "1 Example Street", lat = 51.5, lon = -0.12)
        val b = AddressResult(name = "1 Example Street", lat = 51.5, lon = -0.12, detail = "Springfield")
        val c = AddressResult(name = "3 Example Street", lat = 51.5, lon = -0.12)
        val rows = AddressText.rows(listOf(a, b, c))
        assertEquals(listOf(a, c), rows)
        assertEquals(rows.size, rows.map { AddressText.rowKey(it) }.toSet().size)
    }
}

/**
 * A request cancelled after its answer arrived but before the caller ran again: the unread
 * body is closed, and not on the caller's thread (on a phone that is the main thread, where
 * closing reads from the socket and Android throws).
 */
class AwaitTest {
    @Test fun aCancelledAnswerIsClosedOffTheCallersThread() = runBlocking {
        val server = MockWebServer().apply { start() }
        val main = Executors.newSingleThreadExecutor { Thread(it, "main-like") }
        try {
            // A body far too big to have been read: closing it is real work on the socket.
            server.enqueue(MockResponse().setBody("x".repeat(1_000_000)).throttleBody(16 * 1024, 1, TimeUnit.SECONDS))
            val closedOn = CompletableDeferred<String>()
            val answered = CountDownLatch(1)
            val client = OkHttpClient.Builder()
                .addNetworkInterceptor { chain ->
                    val r = chain.proceed(chain.request())
                    val body = r.body!!
                    r.newBuilder().body(object : ResponseBody() {
                        override fun contentType() = body.contentType()
                        override fun contentLength() = body.contentLength()
                        override fun source(): BufferedSource = body.source()
                        override fun close() {
                            closedOn.complete(Thread.currentThread().name)
                            body.close()
                        }
                    }).build()
                }
                .eventListener(object : EventListener() {
                    override fun responseHeadersEnd(call: Call, response: Response) = answered.countDown()
                })
                .build()

            val job = launch(main.asCoroutineDispatcher()) { client.newCall(Request.Builder().url(server.url("/")).build()).await() }
            val gate = CountDownLatch(1)
            main.execute { gate.await() } // the caller's thread is busy: the answer waits to be handed over
            assertTrue(answered.await(5, TimeUnit.SECONDS))
            delay(300) // OkHttp hands the answer over (queued behind the busy thread)
            job.cancel()
            gate.countDown()
            val thread = withTimeout(5_000) { closedOn.await() }
            assertFalse("closed on $thread", thread.startsWith("main-like"))
        } finally {
            main.shutdownNow()
            server.shutdown()
        }
    }
}
