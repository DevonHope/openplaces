package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.Departure
import app.openplaces.data.MobilityGroup
import app.openplaces.data.MobilityMarks
import app.openplaces.data.MobilityStation
import app.openplaces.data.MobilityView
import app.openplaces.data.TransitRoute
import app.openplaces.data.TransitText
import app.openplaces.data.TransitView
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

class LiveTimesTest {
    private val route = TransitRoute("f", "1", "1", kind = "subway")
    private val now = Instant.parse("2026-12-21T17:30:00Z")

    @Test fun anExpectedTimeAloneIsLive() {
        val line = TransitText.departureLine(Departure(route, "North", planned = "2026-12-21T17:34:00Z", expected = "2026-12-21T17:35:00Z", delay = null, status = "live"), now, "UTC")!!
        assertTrue(line.live)
        assertEquals("5 min", line.main)
        assertEquals("17:35", line.sub) // no "late" or "on time" words without a delay
        val planned = TransitText.departureLine(Departure(route, "North", planned = "2026-12-21T17:34:00Z"), now, "UTC")!!
        assertFalse(planned.live)
    }

    @Test fun estimatedVehicles() = runBlocking {
        val v = ApiJson.decodeFromString(TransitView.serializer(), """{"vehicles": [
            {"feed": "f", "id": "1", "line": "1", "kind": "subway", "lat": 1, "lon": 2, "estimated": true},
            {"feed": "f", "id": "2", "line": "1", "kind": "subway", "lat": 1, "lon": 2}]}""")
        assertTrue(v.vehicles[0].estimated)
        assertFalse(v.vehicles[1].estimated)
        val server = MockWebServer().apply { start() }
        try {
            server.enqueue(MockResponse().setBody("""{"vehicles": []}"""))
            ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN).transitView("c", Bbox(0.0, 0.0, 1.0, 1.0), 12.0)
            assertTrue(ApiJson.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject["estimated"]!!.jsonPrimitive.boolean)
        } finally {
            server.shutdown()
        }
    }
}

class CrowdedBikesTest {
    @Test fun biggerCountsWinAndAGroupStaysTogether() {
        val view = MobilityView(
            stations = listOf(
                MobilityStation("s", "a", "A", 0.0, 0.0, vehicles = 3),
                MobilityStation("s", "b", "B", 0.0, 0.0001, vehicles = 12), // right next to A
                MobilityStation("s", "c", "C", 0.0, 0.01, vehicles = 1), // far away
            ),
            groups = listOf(MobilityGroup(0.0, 0.0002, bikes = 40, scooters = 9)), // close to both, biggest
        )
        val marks = MobilityMarks.marks(view)
        // A fake screen: 1° of longitude = 100,000 px.
        val kept = MobilityMarks.thinned(marks, { it.lon.toFloat() * 100_000f to it.lat.toFloat() * 100_000f }, spacingPx = 64f)
        val texts = kept.map { (it.look as MobilityMarks.Look.Pill).text }
        assertEquals(listOf("40", "9", "1"), texts) // the group (both pills) and the far station
        assertEquals(marks.size, MobilityMarks.thinned(marks, { it.lon.toFloat() * 100_000f to 0f }, spacingPx = 1f).size)
    }
}
