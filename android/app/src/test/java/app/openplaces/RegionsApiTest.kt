package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.LatLon
import app.openplaces.data.Place
import app.openplaces.data.ServerEvent
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.double
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import okio.GzipSink
import okio.buffer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test

class RegionsApiTest {
    private lateinit var server: MockWebServer
    private lateinit var api: ApiClient

    @Before fun setUp() {
        server = MockWebServer()
        server.start()
        api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
    }

    @After fun tearDown() = server.shutdown()

    private fun json(body: String, code: Int = 200) = MockResponse().setResponseCode(code).setBody(body).setHeader("Content-Type", "application/json")

    private inline fun <reified E : ApiException> expect(noinline block: suspend () -> Unit): E {
        try {
            runBlocking { block() }
        } catch (e: ApiException) {
            if (e is E) return e
            throw AssertionError("expected ${E::class.simpleName}, got $e", e)
        }
        fail("expected ${E::class.simpleName}")
        throw IllegalStateException()
    }

    // ---- live search

    @Test fun liveSearchPostsQueryAndCentre() = runBlocking {
        server.enqueue(json(Fixtures.read("search.json")))
        val places = api.searchLive("  ramen ", LatLon(51.5, -0.12))
        assertEquals(2, places.size)
        val req = server.takeRequest()
        assertEquals("POST", req.method)
        assertEquals("/api/v1/places/search/live", req.path)
        assertEquals("Bearer ${Fixtures.TOKEN}", req.getHeader("Authorization"))
        assertTrue(req.getHeader("Content-Type")!!.startsWith("application/json"))
        val body = ApiJson.parseToJsonElement(req.body.readUtf8()).jsonObject
        assertEquals("ramen", body["q"]!!.jsonPrimitive.content)
        assertEquals(51.5, body["lat"]!!.jsonPrimitive.double, 0.0)
        assertEquals(-0.12, body["lon"]!!.jsonPrimitive.double, 0.0)
    }

    @Test fun liveSearchWithoutCollectorIs503() {
        server.enqueue(json("""{"error":"no collector"}""", 503))
        expect<ApiException.Unavailable> { api.searchLive("x", LatLon(0.0, 0.0)) }
    }

    // ---- regions

    @Test fun listCreateAndDeleteRegions() = runBlocking {
        server.enqueue(json("""{"regions": [${Fixtures.read("region.json")}]}"""))
        server.enqueue(json(Fixtures.read("region.json"), 201))
        server.enqueue(MockResponse().setResponseCode(204))

        val list = api.regions()
        assertEquals("Old Town", list.single().name)
        assertEquals("/api/v1/regions", server.takeRequest().path)

        val created = api.createRegion(" Old Town ", Bbox(-0.14, 51.49, -0.10, 51.52), details = true)
        assertEquals(3L, created.id)
        val post = server.takeRequest()
        assertEquals("POST", post.method)
        assertEquals("/api/v1/regions", post.path)
        val body = ApiJson.parseToJsonElement(post.body.readUtf8()).jsonObject
        assertEquals("Old Town", body["name"]!!.jsonPrimitive.content)
        assertEquals(listOf(-0.14, 51.49, -0.10, 51.52), body["bbox"]!!.jsonArray.map { it.jsonPrimitive.double })
        assertTrue(body["details"]!!.jsonPrimitive.boolean)

        api.deleteRegion(3)
        val del = server.takeRequest()
        assertEquals("DELETE", del.method)
        assertEquals("/api/v1/regions/3", del.path)
    }

    @Test fun regionErrors() {
        server.enqueue(json("""{"error":"a side is over 50 km"}""", 400))
        assertEquals("a side is over 50 km", expect<ApiException.BadRequest> { api.createRegion("x", Bbox(0.0, 0.0, 1.0, 1.0), false) }.message)
        server.enqueue(json("""{"error":"10 unfinished regions"}""", 409))
        expect<ApiException.Conflict> { api.createRegion("x", Bbox(0.0, 0.0, 0.1, 0.1), false) }
        server.enqueue(json("""{"error":"no collector"}""", 503))
        expect<ApiException.Unavailable> { api.createRegion("x", Bbox(0.0, 0.0, 0.1, 0.1), false) }
    }

    @Test fun regionPlacesStreamLineByLineEvenGzipped() = runBlocking {
        val lines = (1..2500).joinToString("\n") { i ->
            ApiJson.encodeToString(Place.serializer(), Place(id = i.toLong(), name = "Place $i", lat = 51.5, lon = -0.12))
        } + "\n"
        val gz = Buffer()
        GzipSink(gz).buffer().use { it.writeUtf8(lines) }
        server.enqueue(MockResponse().setBody(gz).setHeader("Content-Encoding", "gzip").setHeader("Content-Type", "application/x-ndjson"))

        val count = api.regionPlaces(3) { seq -> seq.count { it.isNotBlank() } }
        assertEquals(2500, count)
        val req = server.takeRequest()
        assertEquals("/api/v1/regions/3/places", req.path)
        assertEquals("gzip", req.getHeader("Accept-Encoding"))
    }

    // ---- events

    @Test fun eventStreamParsesReconnectsAndStopsOn401() = runBlocking {
        val sse = ": keepalive\n\nevent: region\ndata: ${Fixtures.read("region.json").replace("\n", " ")}\n\n" +
            "event: places\ndata: {\"bbox\": [-0.14, 51.49, -0.10, 51.52]}\n\n: keepalive\n\n"
        server.enqueue(MockResponse().setBody(sse).setHeader("Content-Type", "text/event-stream"))
        server.enqueue(MockResponse().setResponseCode(503))
        server.enqueue(MockResponse().setResponseCode(401))

        val events = withTimeout(15_000) { api.events().toList() }
        assertEquals(ServerEvent.Connected, events[0])
        assertEquals(3L, (events[1] as ServerEvent.RegionUpdate).region.id)
        assertEquals(ServerEvent.Places(Bbox(-0.14, 51.49, -0.10, 51.52)), events[2])
        // stream ended: retry after 1 s; the 503 doubles the wait; 401 ends it for good
        assertEquals(ServerEvent.Disconnected(1_000), events[3])
        assertEquals(ServerEvent.Disconnected(2_000), events[4])
        assertEquals(ServerEvent.Unauthorized, events[5])
        assertEquals(6, events.size)

        val req = server.takeRequest()
        assertEquals("/api/v1/events", req.path)
        assertEquals("Bearer ${Fixtures.TOKEN}", req.getHeader("Authorization"))
        assertEquals("text/event-stream", req.getHeader("Accept"))
        assertEquals(3, server.requestCount)
    }

    @Test fun aPageThatIsNotAnEventStreamIsNoConnection() = runBlocking {
        // A hotel's login page answers 200 with HTML: no "connected", and the wait keeps doubling.
        server.enqueue(MockResponse().setBody("<html>Log in</html>").setHeader("Content-Type", "text/html"))
        server.enqueue(MockResponse().setBody("<html>Log in</html>").setHeader("Content-Type", "text/html"))
        server.enqueue(MockResponse().setResponseCode(401))
        val events = withTimeout(15_000) { api.events().toList() }
        assertEquals(listOf(ServerEvent.Disconnected(1_000), ServerEvent.Disconnected(2_000), ServerEvent.Unauthorized), events)
    }

    @Test fun cancellingTheCollectorClosesTheStream() = runBlocking {
        // A stream that never ends: the collector takes the first event and leaves.
        server.enqueue(
            MockResponse().setBody(": hi\n\nevent: region\ndata: ${Fixtures.read("region.json").replace("\n", " ")}\n\n")
                .setHeader("Content-Type", "text/event-stream")
                .setSocketPolicy(okhttp3.mockwebserver.SocketPolicy.KEEP_OPEN),
        )
        val first = withTimeout(10_000) { api.events().first { it is ServerEvent.RegionUpdate } }
        assertEquals(3L, (first as ServerEvent.RegionUpdate).region.id)
        assertEquals(1, server.requestCount)
    }
}
