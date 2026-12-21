package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.BikeLanes
import app.openplaces.data.MobilityGroup
import app.openplaces.data.MobilityMarks
import app.openplaces.data.MobilityMarks.Look
import app.openplaces.data.MobilityStation
import app.openplaces.data.MobilityVehicle
import app.openplaces.data.MobilityView
import app.openplaces.data.RentLinks
import app.openplaces.data.ServerEvent
import app.openplaces.data.SseEvent
import app.openplaces.data.TileAuth
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.double
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class MobilityMarksTest {
    private fun station(id: String, vehicles: Int, kinds: Map<String, Int> = mapOf("bike" to vehicles), known: Boolean = true, renting: Boolean = true) =
        MobilityStation("sys", id, "Station $id", 51.5, -0.12, known, vehicles, kinds, docks = 4, renting = renting)

    @Test fun levels() {
        assertEquals("some", MobilityMarks.level(true, true, 3))
        assertEquals("few", MobilityMarks.level(true, true, 2))
        assertEquals("few", MobilityMarks.level(true, true, 1))
        assertEquals("none", MobilityMarks.level(true, true, 0))
        assertEquals("off", MobilityMarks.level(false, true, 9))
        assertEquals("off", MobilityMarks.level(true, false, 9))
    }

    @Test fun stationsAreNumberedPillsColouredByWhatIsLeft() {
        val marks = MobilityMarks.marks(MobilityView(stations = listOf(
            station("a", 7), station("b", 1), station("c", 0), station("d", 5, known = false), station("e", 4, renting = false),
            station("f", 3, kinds = mapOf("scooter" to 3)),
        )))
        val looks = marks.map { it.look as Look.Pill }
        assertEquals(listOf("7", "1", "0", "\u2013", "4", "3"), looks.map { it.text })
        assertEquals(listOf("#15803D", "#B45309", "#B91C1C", "#64748B", "#64748B", "#15803D"), looks.map { it.color })
        assertEquals(listOf("bike", "bike", "bike", "bike", "bike", "scooter"), looks.map { it.glyph })
        assertEquals("s|sys|a", marks[0].key)
        assertEquals("a", marks[0].station)
        assertEquals(7, marks[0].n) // bigger numbers draw on top
    }

    @Test fun groupsStackBikesAndScooters() {
        val marks = MobilityMarks.marks(MobilityView(groups = listOf(
            MobilityGroup(51.5, -0.12, bikes = 142, scooters = 31, others = 4, stations = 12),
            MobilityGroup(51.6, -0.10, bikes = 0, scooters = 0, others = 2),
            MobilityGroup(51.7, -0.10),
        )))
        val first = marks.filter { it.lat == 51.5 }
        assertEquals(listOf("142", "31"), first.map { (it.look as Look.Pill).text }) // at most two
        assertEquals(listOf("bottom", "top"), first.map { it.anchor })
        assertTrue(first.all { it.key == null }) // a tap zooms in
        val mopeds = marks.single { it.lat == 51.6 }
        assertEquals(Look.Pill("moped", "#BE185D", "2"), mopeds.look)
        assertNull(mopeds.anchor)
        val empty = marks.single { it.lat == 51.7 }
        assertEquals(Look.Pill("bike", "#B91C1C", "0"), empty.look)
    }

    @Test fun vehiclesAreRound() {
        val m = MobilityMarks.marks(MobilityView(vehicles = listOf(MobilityVehicle("sys", "v1", "scooter", 1.0, 2.0), MobilityVehicle("sys", "v2", "car", 1.0, 2.0))))
        assertEquals(Look.Round("scooter"), m[0].look)
        assertEquals("v|sys|v1", m[0].key)
        assertEquals("v1", m[0].vehicle)
        assertEquals(Look.Round("other"), m[1].look)
        assertEquals("shared-mobility-scooter", m[0].look.imageId)
        assertTrue(MobilityMarks.marks(null).isEmpty())
    }

    @Test fun ago() {
        assertEquals("just now", MobilityMarks.ago(4))
        assertEquals("40 seconds ago", MobilityMarks.ago(37))
        assertEquals("3 minutes ago", MobilityMarks.ago(170))
        assertEquals("2 hours ago", MobilityMarks.ago(7_000))
        assertEquals("2 days ago", MobilityMarks.ago(180_000))
    }

    @Test fun appLinkFirstThenWeb() {
        assertEquals(listOf("https://app.example.com/r", "https://example.com/r"), MobilityMarks.rentLinks(RentLinks("https://example.com/r", "https://app.example.com/r", "https://ios.example.com")))
        assertEquals(listOf("https://example.com/r"), MobilityMarks.rentLinks(RentLinks(web = "https://example.com/r", android = "intent://x")))
        assertTrue(MobilityMarks.rentLinks(RentLinks()).isEmpty())
    }

    @Test fun whatViewToSend() {
        val small = Bbox(-0.2, 51.4, 0.0, 51.6)
        assertEquals(small, MobilityMarks.viewBox(listOf(small), 14.0))
        assertNull(MobilityMarks.viewBox(listOf(small), 8.9)) // zoomed out: nothing to ask
        assertNull(MobilityMarks.viewBox(listOf(Bbox(0.0, 0.0, 3.0, 1.0)), 9.5)) // over 2°
        assertNull(MobilityMarks.viewBox(listOf(small, small), 12.0)) // across the antimeridian
    }

    @Test fun newsEvent() {
        assertEquals(
            ServerEvent.Mobility(true, mapOf("example_bikes" to "2026-12-21T17:30:30Z")),
            ServerEvent.from(SseEvent("shared-mobility", """{"changed": true, "systems": {"example_bikes": "2026-12-21T17:30:30Z"}}""", null)),
        )
        assertEquals(ServerEvent.Mobility(false, emptyMap()), ServerEvent.from(SseEvent("shared-mobility", """{"changed": false, "systems": null}""", null)))
    }
}

class BikeLanesTest {
    @Test fun tileAddressIsThePathOnOurOrigin() {
        val tiles = "/api/v1/bike-lanes/tiles/{z}/{x}/{y}?v=1797885000123456789"
        assertEquals("https://maps.example.org/api/v1/bike-lanes/tiles/{z}/{x}/{y}?v=1797885000123456789", BikeLanes.tileUrl("https://maps.example.org", tiles))
        assertEquals("https://maps.example.org:8443$tiles", BikeLanes.tileUrl("https://maps.example.org:8443", tiles))
        assertEquals("http://10.0.2.2:8080$tiles", BikeLanes.tileUrl("http://10.0.2.2:8080", tiles))
        assertEquals("https://example.org$tiles", BikeLanes.tileUrl("https://example.org/maps", tiles)) // like location.origin
        assertEquals("https://tiles.example.com/{z}/{x}/{y}", BikeLanes.tileUrl("https://maps.example.org", "https://tiles.example.com/{z}/{x}/{y}"))
    }

    @Test fun drawnLowestFirst() {
        assertEquals(listOf("path", "shared", "painted", "trail", "protected"), BikeLanes.KINDS.map { it.id })
    }

    @Test fun parsesTheInfo() {
        val i = ApiJson.decodeFromString(app.openplaces.data.BikeLanesInfo.serializer(), """{"areas": [{"bbox": [-0.5, 51.3, 0.3, 51.7], "importedAt": "2026-12-21T17:30:00Z"}],
            "tiles": "/api/v1/bike-lanes/tiles/{z}/{x}/{y}?v=1", "minZoom": 9, "maxZoom": 15, "attribution": "© OpenStreetMap contributors"}""")
        assertEquals(15f, i.maxZoom, 0f)
        assertEquals(1, i.areas.size)
        assertTrue(ApiJson.decodeFromString(app.openplaces.data.BikeLanesInfo.serializer(), """{"areas": [], "tiles": "/t/{z}/{x}/{y}"}""").areas.isEmpty())
    }
}

class TileAuthTest {
    private lateinit var ours: MockWebServer
    private lateinit var other: MockWebServer

    @Before fun setUp() {
        ours = MockWebServer().apply { start() }
        other = MockWebServer().apply { start() }
    }

    @After fun tearDown() {
        TileAuth.use(null, null)
        ours.shutdown(); other.shutdown()
    }

    @Test fun onlyOurServersApiGetsTheToken() {
        TileAuth.use("https://maps.example.org", Fixtures.TOKEN)
        assertEquals("Bearer ${Fixtures.TOKEN}", TileAuth.headerFor("https://maps.example.org/api/v1/bike-lanes/tiles/14/1/2?v=1".toHttpUrl()))
        assertNull(TileAuth.headerFor("https://tiles.example.com/api/v1/x".toHttpUrl()))
        assertNull(TileAuth.headerFor("https://maps.example.org:8443/api/v1/x".toHttpUrl()))
        assertNull(TileAuth.headerFor("http://maps.example.org/api/v1/x".toHttpUrl()))
        assertNull(TileAuth.headerFor("https://maps.example.org/styles/liberty".toHttpUrl()))
        TileAuth.use(null, null)
        assertNull(TileAuth.headerFor("https://maps.example.org/api/v1/x".toHttpUrl()))
    }

    @Test fun theInterceptorAddsItOnlyThere() {
        TileAuth.use(ours.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
        val client = OkHttpClient.Builder().addInterceptor(TileAuth.interceptor).build()
        ours.enqueue(MockResponse().setResponseCode(204))
        other.enqueue(MockResponse().setResponseCode(204))
        client.newCall(Request.Builder().url(ours.url("/api/v1/bike-lanes/tiles/14/1/2")).build()).execute().close()
        client.newCall(Request.Builder().url(other.url("/api/v1/bike-lanes/tiles/14/1/2")).build()).execute().close()
        assertEquals("Bearer ${Fixtures.TOKEN}", ours.takeRequest().getHeader("Authorization"))
        assertNull(other.takeRequest().getHeader("Authorization"))
    }
}

class MobilityApiTest {
    private lateinit var server: MockWebServer
    private lateinit var api: ApiClient

    @Before fun setUp() {
        server = MockWebServer().apply { start() }
        api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
    }

    @After fun tearDown() = server.shutdown()

    @Test fun sendsTheViewAndStops() = runBlocking {
        server.enqueue(MockResponse().setBody("""{"loading": true, "systems": [{"id": "example_bikes", "name": "Example Bikes", "url": "https://example.org"}],
            "stations": [{"system": "example_bikes", "id": "7001", "name": "High Street", "lat": 51.5, "lon": -0.12, "known": true, "vehicles": 7,
            "kinds": {"bike": 5, "ebike": 2}, "docks": null, "renting": true, "returning": true}], "vehicles": [], "groups": []}"""))
        server.enqueue(MockResponse().setResponseCode(204))
        val v = api.mobilityView("client123", Bbox(-0.2, 51.4, 0.0, 51.6), 14.237)!!
        assertTrue(v.loading)
        assertNull(v.stations.single().docks)
        assertEquals(2, v.stations.single().kinds["ebike"])
        assertNull(api.mobilityView("client123", null, 0.0))
        val look = server.takeRequest()
        assertEquals("POST /api/v1/shared-mobility/view", "${look.method} ${look.path}")
        val body = ApiJson.parseToJsonElement(look.body.readUtf8()).jsonObject
        assertEquals("client123", body["client"]!!.jsonPrimitive.content)
        assertEquals(listOf(-0.2, 51.4, 0.0, 51.6), body["bbox"]!!.jsonArray.map { it.jsonPrimitive.double })
        assertEquals(14.24, body["zoom"]!!.jsonPrimitive.double, 0.0)
        val stop = ApiJson.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertEquals(JsonNull, stop["bbox"]) // an explicit null, not a missing field
    }

    @Test fun details() = runBlocking {
        server.enqueue(MockResponse().setBody("""{"system": {"id": "example_bikes", "name": "Example Bikes", "updatedAt": "2026-12-21T17:30:00Z",
            "androidApp": "https://play.example.com/app", "plans": [{"id": "day", "name": "Day pass", "price": "EUR 5"}], "morePlans": 3},
            "station": {"system": "example_bikes", "id": "7001", "name": "High Street", "lat": 51.5, "lon": -0.12, "known": true, "vehicles": 7,
            "kinds": {"bike": 7}, "docks": 5, "renting": true, "returning": false, "capacity": 20,
            "types": [{"name": "City bike", "kind": "bike", "count": 7}], "reportedAt": null, "rent": {"web": "https://example.org/rent"}},
            "vehicle": null}"""))
        server.enqueue(MockResponse().setBody("""{"system": {"id": "s", "name": "S"}, "station": null,
            "vehicle": {"system": "s", "id": "a1", "kind": "scooter", "lat": 1, "lon": 2, "rangeMeters": 12000, "batteryPercent": null, "rent": {}}}"""))
        val d = api.mobilityDetails("example_bikes", "7001", null)
        assertEquals("/api/v1/shared-mobility/details?system=example_bikes&station=7001", server.takeRequest().path)
        assertEquals(3, d.system.morePlans)
        assertEquals(false, d.station!!.returning)
        assertEquals("https://example.org/rent", d.station!!.rent.web)
        val v = api.mobilityDetails("s", null, "a1")
        assertEquals("/api/v1/shared-mobility/details?system=s&vehicle=a1", server.takeRequest().path)
        assertEquals(12000.0, v.vehicle!!.rangeMeters!!, 0.0)
        assertNull(v.vehicle!!.batteryPercent)
    }

    @Test fun theEventStreamCarriesTheClientId() = runBlocking {
        server.enqueue(MockResponse().setBody("event: shared-mobility\ndata: {\"changed\": true, \"systems\": null}\n\n").setHeader("Content-Type", "text/event-stream"))
        val e = withTimeout(10_000) { api.events(client = "client123").first { it is ServerEvent.Mobility } }
        assertEquals(ServerEvent.Mobility(true, emptyMap()), e)
        assertEquals("/api/v1/events?client=client123", server.takeRequest().path)
    }
}
