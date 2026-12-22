package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.Departure
import app.openplaces.data.RouteDetails
import app.openplaces.data.ServerEvent
import app.openplaces.data.SseEvent
import app.openplaces.data.StopDetails
import app.openplaces.data.TransitFeed
import app.openplaces.data.TransitInfo
import app.openplaces.data.TransitRoute
import app.openplaces.data.TransitText
import app.openplaces.data.TransitView
import app.openplaces.data.TripDetails
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.double
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneId
import java.util.Locale

class TransitTextTest {
    private val route = TransitRoute("mdb-123", "12", "12", "Harbour line", "tram", "#b91c1c", "#ffffff")
    private val now = Instant.parse("2026-12-21T17:30:00Z")

    private fun dep(planned: String?, expected: String? = null, delay: Int? = null, status: String = "scheduled", loose: Boolean = false) =
        Departure(route, "Harbour", "t81", "20261221", "17:05:00", "2", planned, expected, delay, status, loose)

    @Test fun timesAreShownInTheStopsOwnOffset() {
        // 17:31 in a place at +05:30 is shown as 17:31, whatever the phone's zone.
        assertEquals("17:31", TransitText.clock("2026-12-21T17:31:00+05:30"))
        assertEquals("", TransitText.clock(null))
        assertEquals("", TransitText.clock(""))
    }

    @Test fun departureLines() {
        val live = TransitText.departureLine(dep("2026-12-21T17:31:00Z", "2026-12-21T17:33:00Z", 120), now, "Europe/London")!!
        assertEquals("3 min", live.main)
        assertEquals("17:33 · 2 min late", live.sub)
        assertTrue(live.live)

        val onTime = TransitText.departureLine(dep("2026-12-21T17:40:00Z", "2026-12-21T17:40:20Z", 20), now, "Europe/London")!!
        assertEquals("17:40 on time", onTime.sub)

        val planned = TransitText.departureLine(dep("2026-12-21T17:50:00Z"), now, "Europe/London")!!
        assertEquals("20 min", planned.main)
        assertEquals("17:50", planned.sub)
        assertFalse(planned.live)

        val later = TransitText.departureLine(dep("2026-12-21T19:05:00Z", loose = true), now, "Europe/London")!!
        assertEquals("19:05", later.main)
        assertEquals("about", later.sub)

        val now0 = TransitText.departureLine(dep("2026-12-21T17:30:20Z"), now, "Europe/London")!!
        assertEquals("now", now0.main)

        val cancelled = TransitText.departureLine(dep("2026-12-21T17:45:00Z", status = "cancelled"), now, "Europe/London")!!
        assertEquals("17:45", cancelled.main)
        assertEquals("cancelled", cancelled.sub)
        assertTrue(cancelled.gone)
        assertEquals("doesn't stop here", TransitText.departureLine(dep("2026-12-21T17:45:00Z", status = "skipped"), now, "Europe/London")!!.sub)
        assertEquals("extra run", TransitText.departureLine(dep("", "2026-12-21T17:45:00Z", 0, status = "added"), now, "Europe/London")!!.sub)

        assertNull(TransitText.departureLine(dep("2026-12-21T17:20:00Z"), now, "Europe/London")) // gone
        assertNull(TransitText.departureLine(dep(null), now, "Europe/London"))
    }

    @Test fun otherDaysShowTheirWeekday() {
        val saved = Locale.getDefault()
        Locale.setDefault(Locale.UK)
        try {
            val tomorrow = TransitText.departureLine(dep("2026-12-22T06:10:00Z"), now, "Europe/London")!!
            assertEquals("Tue 06:10", tomorrow.main)
        } finally {
            Locale.setDefault(saved)
        }
    }

    @Test fun words() {
        assertEquals("on time", TransitText.late(20))
        assertEquals("2 min late", TransitText.late(120))
        assertEquals("1 min early", TransitText.late(-70))
        assertEquals("Standing room only", TransitText.occupancy(3))
        assertNull(TransitText.occupancy(null))
        assertNull(TransitText.occupancy(9))
        assertEquals("Harbour Exp\u2026", TransitText.signText("Harbour Express Line"))
        assertEquals("12", TransitText.signText("12"))
        assertEquals("#b91c1c", TransitText.color("#b91c1c", "#000000"))
        assertEquals("#000000", TransitText.color("red", "#000000"))
        assertEquals(listOf("rail", "subway", "ferry", "tram", "lift", "bus"), TransitText.KINDS.map { it.id })
    }

    @Test fun plainStates() {
        val ended = TransitFeed("f", "Springfield Transit", until = "2026-11-30", over = true)
        val running = TransitFeed("f", "Springfield Transit", until = "2027-02-28", realtime = true)
        assertEquals("Springfield Transit: ended on 2026-11-30, no departures", TransitText.feedLine(ended))
        assertEquals("Springfield Transit: until 2027-02-28, live", TransitText.feedLine(running))
        assertEquals("This timetable ended on 2026-11-30, and the agency's new one isn't here yet.", TransitText.noDepartures(ended))
        assertEquals("Nothing leaves here in the next 24 hours.", TransitText.noDepartures(running))
        assertEquals("Planned times; this agency offers no open live data.", TransitText.liveNote(ended, null))
        assertEquals("No live data at the moment; times are planned.", TransitText.liveNote(running, null))
        assertEquals("Live data from 17:30:00", TransitText.liveNote(running, "2026-12-21T17:30:00Z", ZoneId.of("UTC")))
    }

    @Test fun zoneNoteOnlyWhenTheClockDiffers() {
        assertNull(TransitText.zoneNote("Europe/London", now, ZoneId.of("Europe/London")))
        assertEquals("Times are local there (America/New York, now 12:30).", TransitText.zoneNote("America/New_York", now, ZoneId.of("Europe/London")))
        assertNull(TransitText.zoneNote(null, now))
        assertNull(TransitText.zoneNote("Not/AZone", now))
    }

    @Test fun viewBox() {
        val a = Bbox(179.0, 0.0, 180.0, 1.0)
        val b = Bbox(-180.0, 0.0, -170.0, 1.0)
        assertEquals(b, TransitText.viewBox(listOf(a, b), 12.0)) // the larger side
        assertNull(TransitText.viewBox(listOf(a), 7.9))
    }
}

class TransitApiTest {
    @Test fun parsesTheContractsExamples() {
        val info = ApiJson.decodeFromString(TransitInfo.serializer(), """{"feeds": [{"id": "mdb-123", "name": "Springfield Transit", "url": "https://example.org",
            "licence": "https://example.org/terms", "bbox": [-0.5, 51.3, 0.3, 51.7], "until": "2027-02-28", "over": false, "kinds": ["subway", "tram", "bus"], "realtime": true}],
            "tiles": "/api/v1/transit/tiles/{z}/{x}/{y}?v=1797885000123456789", "minZoom": 8, "maxZoom": 15}""")
        assertEquals(listOf("subway", "tram", "bus"), info.feeds.single().kinds)
        val view = ApiJson.decodeFromString(TransitView.serializer(), """{"loading": false, "feeds": [{"id": "mdb-123", "updatedAt": "2026-12-21T17:30:00Z"}],
            "vehicles": [{"feed": "mdb-123", "id": "4507", "label": "4507", "route": "12", "line": "12", "kind": "tram", "color": "#b91c1c", "textColor": "#ffffff",
            "headsign": "Harbour", "trip": "t81", "date": "20261221", "start": "17:05:00", "lat": 51.5, "lon": -0.12, "bearing": 90, "delay": 120, "occupancy": 2, "at": "2026-12-21T17:29:50Z"},
            {"feed": "mdb-123", "id": "9", "line": "40", "kind": "bus", "color": "#0f766e", "textColor": "#ffffff", "lat": 51.5, "lon": -0.1, "bearing": null, "delay": null, "occupancy": null}]}""")
        assertEquals(90.0, view.vehicles[0].bearing!!, 0.0)
        assertNull(view.vehicles[1].bearing)
        assertNull(view.vehicles[1].trip)
        val stop = ApiJson.decodeFromString(StopDetails.serializer(), """{"stop": {"feed": "mdb-123", "id": "S1", "code": "1234", "name": "Central", "lat": 51.5, "lon": -0.12, "wheelchair": true, "platforms": 4},
            "timezone": "Europe/London", "routes": [{"feed": "mdb-123", "id": "12", "short": "12", "long": "Harbour line", "kind": "tram", "color": "#b91c1c", "textColor": "#ffffff"}],
            "departures": [{"route": {"feed": "mdb-123", "id": "12", "short": "12", "kind": "tram", "color": "#b91c1c", "textColor": "#ffffff"}, "headsign": "Harbour", "trip": "t81",
            "date": "20261221", "start": "17:05:00", "platform": "2", "planned": "2026-12-21T17:31:00Z", "expected": "2026-12-21T17:33:00Z", "delay": 120, "status": "live"},
            {"route": {"feed": "mdb-123", "id": "40", "kind": "bus"}, "planned": "2026-12-21T17:40:00Z", "expected": null, "delay": null, "status": "scheduled", "loose": true, "number": "804"}],
            "alerts": [{"title": "Works at the harbour", "text": "…", "url": "https://example.org/a", "until": null}],
            "source": {"id": "mdb-123", "name": "Springfield Transit", "realtime": true}, "liveAt": null}""")
        assertEquals(4, stop.stop.platforms)
        assertTrue(stop.departures[1].loose)
        assertEquals("40", stop.departures[1].route.sign)
        assertEquals("Works at the harbour", stop.alerts.single().title)
        val route = ApiJson.decodeFromString(RouteDetails.serializer(), """{"route": {"feed": "mdb-123", "id": "12", "short": "12", "kind": "tram"}, "agency": "Springfield Transit",
            "vehicles": 6, "alerts": [], "directions": [{"headsign": "Harbour", "variants": 2, "stops": [{"id": "S1", "name": "Central"}, {"id": "S2", "name": "Harbour"}]}],
            "lines": [[[-0.12, 51.5], [-0.11, 51.51]]]}""")
        assertEquals(2, route.directions.single().variants)
        assertEquals(-0.11, route.lines.single()[1][0], 0.0)
        val trip = ApiJson.decodeFromString(TripDetails.serializer(), """{"route": {"feed": "mdb-123", "id": "12", "kind": "tram"}, "headsign": "Harbour", "timezone": "Europe/London",
            "status": "live", "calls": [{"stop": {"id": "S1", "name": "Central"}, "platform": "2", "planned": "2026-12-21T17:31:00Z", "expected": "2026-12-21T17:33:00Z", "delay": 120, "skipped": false, "passed": true}]}""")
        assertTrue(trip.calls.single().passed)
    }

    @Test fun requests() = runBlocking {
        val server = MockWebServer().apply { start() }
        try {
            val api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
            server.enqueue(MockResponse().setBody("""{"loading": true, "feeds": [], "vehicles": []}"""))
            server.enqueue(MockResponse().setResponseCode(204))
            server.enqueue(MockResponse().setBody("""{"stop": {"id": "S1", "name": "Central"}}"""))
            server.enqueue(MockResponse().setBody("""{"route": {"feed": "f", "id": "12"}}"""))
            server.enqueue(MockResponse().setBody("""{"route": {"feed": "f", "id": "12"}}"""))
            assertTrue(api.transitView("client123", Bbox(-0.2, 51.4, 0.0, 51.6), 12.345, listOf("mdb-123"))!!.loading)
            val body = ApiJson.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
            assertEquals("client123", body["client"]!!.jsonPrimitive.content)
            assertEquals(12.35, body["zoom"]!!.jsonPrimitive.double, 0.0)
            assertEquals(listOf("mdb-123"), body["feeds"]!!.jsonArray.map { it.jsonPrimitive.content })
            assertEquals(4, body["bbox"]!!.jsonArray.size)
            assertNull(api.transitView("client123", null, 0.0))
            assertEquals(JsonNull, ApiJson.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject["bbox"])
            api.transitStop("mdb-123", "S1")
            assertEquals("/api/v1/transit/stop?feed=mdb-123&stop=S1&limit=30", server.takeRequest().path)
            api.transitRoute("f", "12")
            assertEquals("/api/v1/transit/route?feed=f&route=12", server.takeRequest().path)
            api.transitTrip("f", "t81", "20261221", "17:05:00")
            assertEquals("/api/v1/transit/trip?feed=f&trip=t81&date=20261221&start=17%3A05%3A00", server.takeRequest().path)
        } finally {
            server.shutdown()
        }
    }

    @Test fun transitEvent() {
        assertEquals(ServerEvent.Transit(true, setOf("mdb-123")), ServerEvent.from(SseEvent("transit", """{"changed": true, "feeds": {"mdb-123": "2026-12-21T17:30:20Z"}}""", null)))
        assertEquals(ServerEvent.Transit(false, emptySet()), ServerEvent.from(SseEvent("transit", """{"changed": false, "feeds": null}""", null)))
    }
}
