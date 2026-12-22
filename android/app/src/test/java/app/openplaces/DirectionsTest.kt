package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.DirectionsRequest
import app.openplaces.data.DirectionsResponse
import app.openplaces.data.DirectionsText
import app.openplaces.data.LatLon
import app.openplaces.data.Leg
import app.openplaces.data.OffRouteGate
import app.openplaces.data.Polyline6
import app.openplaces.data.Route
import app.openplaces.data.RouteGeometry
import app.openplaces.data.RouteTracker
import app.openplaces.data.ServerConfig
import app.openplaces.data.ServerEvent
import app.openplaces.data.SpokenTexts
import app.openplaces.data.SseEvent
import app.openplaces.data.Step
import app.openplaces.data.Stop
import app.openplaces.data.VoicePlanner
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.double
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

class Polyline6Test {
    @Test fun decodesSixDecimals() {
        // Google's example points, encoded with 6 decimals (5 would give "_p~iF~ps|U...").
        val pts = Polyline6.decode("_izlhA~rlgdF_{geC~ywl@_kwzCn`{nI")
        assertEquals(listOf(LatLon(38.5, -120.2), LatLon(40.7, -120.95), LatLon(43.252, -126.453)), pts)
        val near = Polyline6.decode("oqofaB~exFwgD_aMwrF_zf@")
        assertEquals(LatLon(51.5034, -0.1276), near[0])
        assertEquals(LatLon(51.51, -0.1), near[2])
    }

    @Test fun roundTripAndEdgeCases() {
        val pts = listOf(LatLon(0.0, 0.0), LatLon(-33.868820, 151.209296), LatLon(89.999999, -179.999999), LatLon(-0.000001, 0.000001))
        assertEquals(pts, Polyline6.decode(Polyline6.encode(pts)))
        assertTrue(Polyline6.decode("").isEmpty())
        assertEquals(1, Polyline6.decode("_izlhA~rlgdF_{").size) // a cut-off line keeps what is whole
    }
}

/** A straight route north along lon 0, 1 km long, with steps at 0, 400 and 700 m. */
private fun straightRoute(): Route {
    val pts = (0..10).map { LatLon(51.5 + it * 0.0008993, 0.0) } // ~100 m apart
    val steps = listOf(
        Step(kind = "start", text = "Head north.", distance = 400.0, duration = 60.0, at = 0, lat = pts[0].lat, lon = 0.0),
        Step(kind = "right", text = "Turn right.", distance = 300.0, duration = 45.0, at = 4, lat = pts[4].lat, lon = 0.0,
            spoken = SpokenTexts("In 300 metres, turn right.", "Turn right.", "Continue for 300 metres.")),
        Step(kind = "left", text = "Turn left.", distance = 300.0, duration = 45.0, at = 7, lat = pts[7].lat, lon = 0.0,
            spoken = SpokenTexts(early = "Soon, turn left.", before = "Turn left now.")),
        Step(kind = "arrive", text = "Arrive.", at = 10, lat = pts[10].lat, lon = 0.0),
    )
    return Route(distance = 1000.0, duration = 150.0, legs = listOf(Leg("car", 1000.0, 150.0, Polyline6.encode(pts), steps)))
}

class RouteTrackingTest {
    private val geometry = RouteGeometry(straightRoute())

    @Test fun geometry() {
        assertEquals(11, geometry.points.size)
        assertEquals(1000.0, geometry.length, 1.0)
        assertEquals(listOf(0.0, 400.0, 700.0, 1000.0), geometry.steps.map { Math.round(it.startAlong / 10) * 10.0 })
    }

    @Test fun findsTheCurrentStepAndWhatIsLeft() {
        val t = RouteTracker(geometry)
        val p = t.locate(LatLon(51.5 + 2.5 * 0.0008993, 0.0001))!! // 250 m along, 7 m to the side
        assertEquals(0, p.step)
        assertEquals(250.0, p.along, 2.0)
        assertEquals(150.0, p.toNext, 2.0)
        assertEquals(750.0, p.remainingDistance, 2.0)
        assertEquals(7.0, p.offBy, 1.0)
        // the rest of step 1 by its share (150/400 of 60 s) and the later steps (45 + 45 + 0)
        assertEquals(60.0 * 150 / 400 + 90.0, p.remainingSeconds, 1.0)

        val later = t.locate(LatLon(51.5 + 5 * 0.0008993, 0.0))!!
        assertEquals(1, later.step)
        assertEquals(200.0, later.toNext, 2.0)
        val end = t.locate(LatLon(51.5 + 10.2 * 0.0008993, 0.0))!!
        assertEquals(3, end.step)
        assertEquals(0.0, end.remainingDistance, 1.0)
    }

    @Test fun farFromTheRouteSaysHowFar() {
        val p = RouteTracker(geometry).locate(LatLon(51.5 + 3 * 0.0008993, 0.003))!! // ~208 m east
        assertEquals(208.0, p.offBy, 5.0)
    }

    @Test fun legsAndStepsOfSeveralLegs() {
        val r = straightRoute()
        val two = r.copy(legs = listOf(r.legs[0], r.legs[0].copy(mode = "walk")))
        val g = RouteGeometry(two)
        assertEquals(listOf(0, 11), g.legStarts.toList())
        assertEquals(8, g.steps.size)
        assertEquals(1, g.steps[4].leg)
        assertEquals("walk", two.legs[1].mode) // the mode is the leg's own
    }
}

class OffRouteTest {
    @Test fun needsSeveralFarFixesOverSomeSeconds() {
        val g = OffRouteGate(minMetres = 50.0, fixes = 3, holdMs = 8_000, minGapMs = 20_000)
        assertFalse(g.update(80.0, 10.0, 0))
        assertFalse(g.update(80.0, 10.0, 1_000))
        assertFalse(g.update(80.0, 10.0, 2_000)) // three fixes, but only 2 s
        assertTrue(g.update(80.0, 10.0, 9_000))
    }

    @Test fun vaguePositionsCountForLess() {
        val g = OffRouteGate(minMetres = 50.0, fixes = 1, holdMs = 0)
        assertFalse(g.update(80.0, 60.0, 0)) // 80 m off, but only accurate to 60 m (limit 90)
        assertTrue(g.update(100.0, 60.0, 1_000))
    }

    @Test fun backOnTheRouteStartsOver() {
        val g = OffRouteGate(minMetres = 50.0, fixes = 3, holdMs = 0)
        g.update(80.0, 5.0, 0); g.update(80.0, 5.0, 1)
        assertFalse(g.update(10.0, 5.0, 2))
        assertFalse(g.update(80.0, 5.0, 3))
    }

    @Test fun askingIsRateLimitedAndBacksOff() {
        val g = OffRouteGate(minMetres = 50.0, fixes = 1, holdMs = 0, minGapMs = 20_000, maxGapMs = 60_000)
        assertTrue(g.update(200.0, 5.0, 0))
        assertFalse(g.update(200.0, 5.0, 10_000)) // within 20 s
        assertTrue(g.update(200.0, 5.0, 20_000))
        assertFalse(g.update(200.0, 5.0, 50_000)) // the wait doubled to 40 s
        assertTrue(g.update(200.0, 5.0, 60_000))
        assertFalse(g.update(200.0, 5.0, 110_000)) // capped at 60 s
        assertTrue(g.update(200.0, 5.0, 120_000))
        // back on the route resets the wait
        assertFalse(g.update(10.0, 5.0, 121_000))
        assertTrue(g.update(200.0, 5.0, 141_000))
    }
}

class VoiceTest {
    private val steps = straightRoute().legs[0].steps

    @Test fun earlyBeforeAndAfterEachOnce() {
        val v = VoicePlanner("car")
        assertNull(v.next(0, steps[0], steps[1], 1_500.0)) // far: nothing yet
        assertEquals("In 300 metres, turn right.", v.next(0, steps[0], steps[1], 700.0))
        assertNull(v.next(0, steps[0], steps[1], 600.0))
        assertEquals("Turn right.", v.next(0, steps[0], steps[1], 100.0))
        assertNull(v.next(0, steps[0], steps[1], 50.0))
        assertEquals("Continue for 300 metres.", v.next(1, steps[1], steps[2], 290.0)) // done: after
        assertEquals("Turn left now.", v.next(1, steps[1], steps[2], 100.0)) // skips "early" when already close
        assertNull(v.next(1, steps[1], steps[2], 90.0))
    }

    @Test fun missingTextsAreSkipped() {
        val v = VoicePlanner("walk")
        val silent = Step(kind = "left", text = "Turn left.")
        assertNull(v.next(0, steps[0], silent, 10.0))
    }
}

class DirectionsTextTest {
    @Test fun distancesDurationsAndUnits() {
        val saved = Locale.getDefault()
        Locale.setDefault(Locale.UK)
        try {
            assertEquals("40 m", DirectionsText.distance(38.0, false))
            assertEquals("1.2 km", DirectionsText.distance(1_234.0, false))
            assertEquals("123 km", DirectionsText.distance(123_400.0, false))
            assertEquals("330 ft", DirectionsText.distance(100.0, true))
            assertEquals("0.8 mi", DirectionsText.distance(1_300.0, true))
            assertEquals("31 mi", DirectionsText.distance(50_000.0, true))
            assertEquals("152 m", DirectionsText.height(152.4, false))
            assertEquals("500 ft", DirectionsText.height(152.4, true))
        } finally {
            Locale.setDefault(saved)
        }
        assertEquals("1 min", DirectionsText.duration(20.0))
        assertEquals("9 min", DirectionsText.duration(540.0))
        assertEquals("1 h 5 min", DirectionsText.duration(3_900.0))
        assertEquals("1 d 2 h", DirectionsText.duration(93_600.0))
        assertTrue(DirectionsText.milesFor(Locale.US))
        assertTrue(DirectionsText.milesFor(Locale.UK))
        assertFalse(DirectionsText.milesFor(Locale.CANADA))
        assertFalse(DirectionsText.milesFor(Locale.GERMANY))
    }

    @Test fun avoidableByMode() {
        assertEquals(listOf("tolls", "highways", "ferries"), DirectionsText.avoidable("car"))
        assertEquals(listOf("ferries"), DirectionsText.avoidable("bike"))
        assertTrue(DirectionsText.avoidable("transit").isEmpty())
    }

    @Test fun arrowsAndVia() {
        assertEquals("\u2192", DirectionsText.arrow("right"))
        assertEquals("\u2191", DirectionsText.arrow("something-new")) // unknown kinds go straight on
        val r = Route(legs = listOf(Leg(steps = listOf(
            Step(streets = listOf("High Street"), distance = 900.0), Step(streets = listOf("Mill Lane"), distance = 300.0),
            Step(streets = listOf("High Street"), distance = 200.0), Step(streets = listOf("Park Road"), distance = 500.0), Step(),
        ))))
        assertEquals("High Street and Park Road", DirectionsText.via(r))
    }

    @Test fun googleMapsLinkIsTheDocumentedOne() {
        val stops = listOf(Stop(51.5, -0.12, "A"), Stop(51.51, -0.1, "B", placeId = 17), Stop(51.52, -0.09, "C"))
        assertEquals(
            "https://www.google.com/maps/dir/?api=1&origin=51.500000%2C-0.120000&destination=51.520000%2C-0.090000&travelmode=bicycling" +
                "&waypoints=51.510000%2C-0.100000",
            DirectionsText.googleMapsUrl(stops, "bike"),
        )
        assertEquals(
            "https://www.google.com/maps/dir/?api=1&origin=51.500000%2C-0.120000&destination=51.510000%2C-0.100000&travelmode=driving",
            DirectionsText.googleMapsUrl(stops.take(2), "car"),
        )
    }

    @Test fun typedPoints() {
        assertEquals(Stop(51.5, -0.12, "51.5, -0.12"), DirectionsText.parsePoint(" 51.5, -0.12 "))
        assertNull(DirectionsText.parsePoint("95, 10"))
        assertNull(DirectionsText.parsePoint("Example Café"))
    }
}

class DirectionsApiTest {
    @Test fun configCanHideIt() {
        val with = ApiJson.decodeFromString(ServerConfig.serializer(), Fixtures.read("config.json").replace(
            "\"app\":", "\"directions\": {\"modes\": [\"car\", \"bike\", \"walk\"], \"maxStops\": 10}, \"closures\": {\"credits\": [\"Example Roads\"]}, " +
                "\"trafficColors\": {\"tiles\": \"/api/v1/traffic-colors/{z}/{x}/{y}\", \"tileSize\": 512, \"minZoom\": 8, \"maxZoom\": 17, \"attribution\": \"Traffic\", \"terms\": \"https://example.com/terms\"}, \"app\":",
        ))
        assertEquals(listOf("car", "bike", "walk"), with.directions!!.modes)
        assertEquals(10, with.directions!!.maxStops)
        assertEquals(512, with.trafficColors!!.tileSize)
        val without = ApiJson.decodeFromString(ServerConfig.serializer(), Fixtures.read("config_no_app.json"))
        assertNull(without.directions)
        assertNull(without.closures)
        assertNull(without.trafficColors)
    }

    @Test fun requestBody() {
        val req = DirectionsRequest(
            listOf(Stop(51.5, -0.12, "Café", placeId = 17), Stop(51.51, -0.1, "here")), "bike",
            avoid = setOf("ferries"), hills = "avoid", miles = true, language = "en-GB",
        )
        val j = ApiJson.parseToJsonElement(req.json()).jsonObject
        val points = j["points"]!!.jsonArray.map { it.jsonObject }
        assertEquals(17L, points[0]["placeId"]!!.jsonPrimitive.long)
        assertNull(points[0]["lat"])
        assertEquals(51.51, points[1]["lat"]!!.jsonPrimitive.double, 0.0)
        assertEquals("bike", j["mode"]!!.jsonPrimitive.content)
        assertEquals(listOf("ferries"), j["avoid"]!!.jsonArray.map { it.jsonPrimitive.content })
        assertEquals("avoid", j["hills"]!!.jsonPrimitive.content)
        assertEquals("mi", j["units"]!!.jsonPrimitive.content)
        assertEquals("en-GB", j["language"]!!.jsonPrimitive.content)
        assertEquals(2, j["alternatives"]!!.jsonPrimitive.int)
        // three stops: no alternatives; a car never sends hills
        val three = ApiJson.parseToJsonElement(req.copy(stops = req.stops + Stop(51.52, -0.09, "c"), mode = "car").json()).jsonObject
        assertEquals(0, three["alternatives"]!!.jsonPrimitive.int)
        assertNull(three["hills"])
    }

    @Test fun postsAndReadsRoutes() = runBlocking {
        val server = MockWebServer().apply { start() }
        try {
            val api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
            server.enqueue(MockResponse().setBody(Fixtures.read("directions.json")))
            server.enqueue(MockResponse().setResponseCode(422).setBody("""{"error":"No route between these points."}"""))
            server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"no router"}"""))
            val r: DirectionsResponse = api.directions(DirectionsRequest(listOf(Stop(51.5, -0.12, "a"), Stop(51.51, -0.1, "b")), "car"))
            val req = server.takeRequest()
            assertEquals("POST /api/v1/directions", "${req.method} ${req.path}")
            assertEquals("Bearer ${Fixtures.TOKEN}", req.getHeader("Authorization"))
            val route = r.routes.single()
            assertEquals("none", route.traffic)
            assertEquals("Example Street", route.legs[0].steps[1].streets.single())
            assertEquals(2, route.legs[0].steps[1].lanes!!.size)
            assertEquals("Turn right onto Example Street.", route.legs[0].steps[1].spoken!!.before)
            assertEquals("Old Road", route.avoidedClosures.single().road)
            assertNotNull(RouteGeometry(route).points.firstOrNull())
            try {
                api.directions(DirectionsRequest(listOf(Stop(0.0, 0.0, "a"), Stop(1.0, 1.0, "b")), "walk")); throw AssertionError()
            } catch (e: ApiException.Http) {
                assertEquals(422, e.code)
                assertEquals("No route between these points.", e.message)
            }
            try {
                api.directions(DirectionsRequest(listOf(Stop(0.0, 0.0, "a"), Stop(1.0, 1.0, "b")), "car")); throw AssertionError()
            } catch (e: ApiException.Unavailable) {
            }
        } finally {
            server.shutdown()
        }
    }

    @Test fun closuresAndTheirEvent() = runBlocking {
        val server = MockWebServer().apply { start() }
        try {
            val api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
            server.enqueue(MockResponse().setBody("""{"closures": [{"id": "9079bea543e751e3", "kind": "closed", "road": "Example St", "from": "First Ave",
                "to": "Second Ave", "description": null, "directions": "both", "start": "2026-12-01T05:00:00Z", "end": null, "hours": "Mon-Fri 07:00-17:00",
                "inForce": true, "routing": "closed", "line": [[-0.1276, 51.5072]], "source": "Example Roads", "updatedAt": "2026-12-04T15:00:00Z"}],
                "truncated": false, "credits": ["Example Roads"], "updatedAt": null}"""))
            val c = api.closures(Bbox(-0.2, 51.4, 0.0, 51.6))
            assertEquals("/api/v1/closures?bbox=-0.200000%2C51.400000%2C0.000000%2C51.600000&limit=1000", server.takeRequest().path)
            assertEquals(1, c.closures.single().line.size) // a single point
            assertNull(c.updatedAt) // an authority can't be reached
            assertTrue(c.closures.single().inForce)
        } finally {
            server.shutdown()
        }
        assertEquals(ServerEvent.Closures(Bbox(-0.2, 51.4, 0.0, 51.6)), ServerEvent.from(SseEvent("closures", """{"bbox": [-0.2, 51.4, 0.0, 51.6]}""", null)))
    }
}
