package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.Area
import app.openplaces.data.ApiException
import app.openplaces.data.CopySchema
import app.openplaces.data.PlaceCopy
import app.openplaces.data.PlaceSync
import app.openplaces.ui.AreaSearch
import app.openplaces.ui.AreaState
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import okio.GzipSink
import okio.buffer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

/** The `/sync` protocol (docs/API.md) against a made-up server. */
class SyncTest {
    private lateinit var server: MockWebServer
    private lateinit var api: ApiClient
    private lateinit var db: JdbcSqlDb
    private lateinit var copy: PlaceCopy
    private val waits = ArrayList<Long>()
    private var room = Long.MAX_VALUE
    private var wanted = true

    @Before fun setUp() {
        server = MockWebServer().apply { start() }
        api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
        db = JdbcSqlDb()
        CopySchema.statements.forEach { db.execute(it) }
        copy = PlaceCopy(db)
    }

    @After fun tearDown() {
        server.shutdown()
        db.close()
    }

    private val base get() = server.url("/").toString().trimEnd('/')
    private fun sync() = PlaceSync(api, copy, base, room = { room }, now = { "2026-12-26T10:00:00Z" }, wanted = { wanted }, wait = { waits += it }, limit = 2)
    private fun place(id: Long, n: String, extra: String = "") = """{"id": $id, "n": "$n", "c": "Cafe", "y": 51.5, "x": -0.12, "w": $id$extra}"""
    private fun answer(vararg lines: String, gzip: Boolean = false): MockResponse {
        val text = lines.joinToString("\n") + "\n"
        val r = MockResponse().setHeader("Content-Type", "application/x-ndjson")
        if (!gzip) return r.setBody(text)
        val gz = Buffer()
        GzipSink(gz).buffer().use { it.writeUtf8(text) }
        return r.setBody(gz).setHeader("Content-Encoding", "gzip")
    }
    private fun paths() = (0 until server.requestCount).map { server.takeRequest().path }

    @Test fun followsAfterUntilNoMoreAndAsksForGzip() = runBlocking {
        server.enqueue(answer(place(1, "Corner Shop"), place(2, "Old Pier"), """{"after": "2", "more": true}""", gzip = true))
        server.enqueue(answer(place(3, "Harbour Books"), """{"after": "3", "more": false}"""))
        assertEquals(PlaceSync.Result.Done, sync().run())
        assertEquals(3L, copy.count())
        assertEquals(base to "3", copy.syncState())
        val first = server.takeRequest()
        assertEquals("/api/v1/sync?limit=2", first.path)
        assertEquals("gzip", first.getHeader("Accept-Encoding"))
        assertEquals("/api/v1/sync?after=2&limit=2", server.takeRequest().path)
    }

    @Test fun goesOnFromTheLastKeptAnswer() = runBlocking {
        copy.apply(base, emptyList(), "40", "2026-12-25T10:00:00Z")
        server.enqueue(answer(place(1, "Corner Shop"), """{"after": "41", "more": false}"""))
        assertEquals(PlaceSync.Result.Done, sync().run())
        assertEquals(listOf("/api/v1/sync?after=40&limit=2"), paths())
    }

    @Test fun goneAndReplacedAndChangedWhileSyncing() = runBlocking {
        server.enqueue(answer(place(1, "Corner Shop"), place(1024000000001, "Harbour Books"), """{"after": "2", "more": true}"""))
        // While the copy was syncing, place 1 changed and came again; the OSM-only place was replaced.
        server.enqueue(answer(place(1, "Corner Market"), place(9, "Harbour Books", ""","o": 1024000000001"""), """{"after": "4", "more": true}"""))
        server.enqueue(answer("""{"id": 9, "gone": true}""", """{"after": "5", "more": false}"""))
        assertEquals(PlaceSync.Result.Done, sync().run())
        assertEquals("Corner Market", copy.place(1)!!.name)
        assertNull(copy.place(1024000000001))
        assertNull(copy.place(9))
        assertEquals(1L, copy.count())
    }

    @Test fun anAnswerThatBrokeOffIsAskedForAgain() = runBlocking {
        // The last line is missing, then cut in the middle: neither is kept.
        server.enqueue(answer(place(1, "Corner Shop")))
        server.enqueue(MockResponse().setBody(place(1, "Corner Shop") + "\n{\"after\": \"1\", \"mo"))
        server.enqueue(answer(place(1, "Corner Shop"), """{"after": "1", "more": false}"""))
        assertEquals(PlaceSync.Result.Done, sync().run())
        assertEquals(listOf(2_000L, 4_000L), waits)
        assertEquals(base to "1", copy.syncState())
        assertEquals(3, server.requestCount)
    }

    @Test fun answersThatKeepBreakingOffStop() = runBlocking {
        repeat(4) { server.enqueue(answer(place(1, "Corner Shop"))) }
        assertTrue(sync().run() is PlaceSync.Result.Stopped)
        assertEquals(0L, copy.count())
    }

    @Test fun goneDatabaseStartsAgainFromNothing() = runBlocking {
        copy.apply(base, listOf(app.openplaces.data.SyncLine(id = 5, n = "Old", y = 51.5, x = -0.12)), "77", "2026-12-25T10:00:00Z")
        server.enqueue(MockResponse().setResponseCode(410).setBody("""{"error":"gone"}"""))
        server.enqueue(answer(place(1, "Corner Shop"), """{"after": "1", "more": false}"""))
        assertEquals(PlaceSync.Result.Done, sync().run())
        assertNull(copy.place(5))
        assertEquals(listOf("/api/v1/sync?after=77&limit=2", "/api/v1/sync?limit=2"), paths())
    }

    @Test fun anotherServersCopyIsDroppedFirst() = runBlocking {
        copy.apply("https://other.example.org", listOf(app.openplaces.data.SyncLine(id = 5, n = "Other", y = 51.5, x = -0.12)), "9", "2026-12-25T10:00:00Z")
        server.enqueue(answer("""{"after": "0", "more": false}"""))
        assertEquals(PlaceSync.Result.Done, sync().run())
        assertEquals(0L, copy.count())
        assertEquals(listOf("/api/v1/sync?limit=2"), paths())
    }

    @Test fun revokedTokenFullPhoneAndNotWanted() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(401))
        assertEquals(PlaceSync.Result.Unauthorized, sync().run())
        room = 100L * 1024 * 1024
        assertEquals(PlaceSync.Result.Stopped(PlaceSync.FULL), sync().run())
        room = Long.MAX_VALUE
        wanted = false
        server.enqueue(answer(place(1, "Corner Shop"), """{"after": "1", "more": false}"""))
        try { sync().run(); throw AssertionError("expected NotWanted") } catch (e: PlaceSync.NotWanted) { }
        assertEquals(0L, copy.count())
    }

    @Test fun pausesAtTheDeadlineAndGoesOnLater() = runBlocking {
        server.enqueue(answer(place(1, "Corner Shop"), """{"after": "1", "more": true}"""))
        var t = 0L
        val first = sync().run(deadline = 10, clock = { t }) { t = 20 }
        assertEquals(PlaceSync.Result.Paused, first)
        server.enqueue(answer(place(2, "Old Pier"), """{"after": "2", "more": false}"""))
        assertEquals(PlaceSync.Result.Done, sync().run())
        assertEquals(2L, copy.count())
    }
}

@OptIn(ExperimentalCoroutinesApi::class)
class AreaSearchTest {
    private val springfield = Area("R1", "Springfield", "town", "Exampleshire", 51.5, -0.12, listOf(-0.2, 51.45, -0.05, 51.55), listOf(10.4, 11.1))

    @Test fun asksAfterAPauseFromTwoLettersAndDropsOlderText() = runTest {
        val asked = ArrayList<String>()
        val search = AreaSearch(backgroundScope, fetch = { q, _ -> asked += q; listOf(springfield) }, near = { null })
        search.type("s"); runCurrent()
        assertEquals(AreaState.Typing, search.state)
        search.type("sp"); advanceTimeBy(100)
        search.type("spr"); advanceTimeBy(100)
        search.type("spri"); advanceTimeBy(301); runCurrent()
        assertEquals(listOf("spri"), asked)
        assertEquals(AreaState.Found(listOf(springfield)), search.state)
    }

    @Test fun anAnswerToOlderTextNeverShows() = runTest {
        val search = AreaSearch(backgroundScope, fetch = { q, _ ->
            if (q == "spr") kotlinx.coroutines.delay(5_000)
            listOf(springfield.copy(name = q))
        }, near = { null })
        search.type("spr"); advanceTimeBy(400)
        assertEquals(AreaState.Loading, search.state)
        search.type("sprin"); advanceTimeBy(10_000); runCurrent()
        assertEquals("sprin", (search.state as AreaState.Found).areas.single().name)
    }

    @Test fun nothingFoundOfflineAndUnavailableSayWhy() = runTest {
        var answer: () -> List<Area> = { emptyList() }
        val search = AreaSearch(backgroundScope, fetch = { _, _ -> answer() }, near = { null })
        search.type("zz"); advanceTimeBy(301); runCurrent()
        assertTrue((search.state as AreaState.Problem).message.startsWith("No city, town or region"))
        answer = { throw ApiException.Offline(java.io.IOException()) }
        search.type("zzz"); advanceTimeBy(301); runCurrent()
        assertTrue((search.state as AreaState.Problem).message.startsWith("No connection"))
        answer = { throw ApiException.Unavailable("down", null) }
        search.type("zzzz"); advanceTimeBy(301); runCurrent()
        assertTrue((search.state as AreaState.Problem).message.contains("can't be reached"))
    }
}
