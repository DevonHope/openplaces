package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiJson
import app.openplaces.data.LatLon
import app.openplaces.data.PlaceMarkers
import app.openplaces.data.PlaceSummary
import app.openplaces.data.TransitLine
import app.openplaces.data.TransitSearchResponse
import app.openplaces.data.TransitText
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

class LineSearchTest {
    private val example = """{"likely": true, "results": [{"feed": "x-1", "id": "26", "short": "26", "long": "Old Mill", "kind": "bus",
  "color": "#ed1c24", "textColor": "#ffffff", "agency": "Example Transit", "distance": 635, "vehicles": 5},
  {"feed": "x-1", "id": "26A", "short": "26A", "kind": "bus", "distance": 4200, "vehicles": 0},
  {"feed": "x-2", "id": "L1", "short": "1", "long": null, "kind": "subway", "agency": "Example Metro", "distance": null}]}"""

    @Test fun parsesAndWords() {
        val r = ApiJson.decodeFromString(TransitSearchResponse.serializer(), example)
        assertTrue(r.likely)
        val saved = Locale.getDefault()
        Locale.setDefault(Locale.UK)
        try {
            assertEquals("Old Mill", TransitText.lineName(r.results[0]))
            assertEquals("Bus · Example Transit · 5 on the road", TransitText.lineSub(r.results[0])) // 635 m: no distance under 3 km
            assertEquals("Bus 26A", TransitText.lineName(r.results[1]))
            assertEquals("Bus · 4.2 km away", TransitText.lineSub(r.results[1]))
            assertEquals("Train 1", TransitText.lineName(r.results[2]))
            assertEquals("Train · Example Metro", TransitText.lineSub(r.results[2]))
        } finally {
            Locale.setDefault(saved)
        }
        assertEquals("26", r.results[0].route.sign)
        val many = (1..12).map { TransitLine("f", "$it", "$it") }
        assertEquals(8, TransitText.linesToList(true, many).size)
        assertEquals(2, TransitText.linesToList(false, many).size)
    }

    @Test fun request() = runBlocking {
        val server = MockWebServer().apply { start() }
        try {
            server.enqueue(MockResponse().setBody(example))
            val r = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN).transitSearch(" 26 ", LatLon(51.50341, -0.12763))
            assertEquals(3, r.results.size)
            assertEquals("/api/v1/transit/search?q=26&limit=8&lat=51.5034&lon=-0.1276", server.takeRequest().path)
        } finally {
            server.shutdown()
        }
    }

    @Test fun stopsAreNotShownTwiceWithTransitOn() {
        val places = listOf(
            PlaceSummary(1, "Annex Café", "Cafe", 0.0, 0.0),
            PlaceSummary(2, "Main St at First Ave", "Bus stop", 0.0, 0.0),
            PlaceSummary(3, "Harbour", "Tram stop", 0.0, 0.0),
            PlaceSummary(4, "Central Station", "Train station", 0.0, 0.0),
            PlaceSummary(5, "Platform 2", "Platform", 0.0, 0.0),
            PlaceSummary(6, "Stop Shop", "Grocery store", 0.0, 0.0),
        )
        assertEquals(listOf(1L, 4L, 6L), PlaceMarkers.withoutTransitStops(places, keep = null).map { it.id })
        assertEquals(listOf(1L, 2L, 4L, 6L), PlaceMarkers.withoutTransitStops(places, keep = 2).map { it.id }) // the open one stays
    }
}
