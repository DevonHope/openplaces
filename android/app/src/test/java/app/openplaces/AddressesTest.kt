package app.openplaces

import app.openplaces.data.AddressResult
import app.openplaces.data.AddressText
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.GeocodeResponse
import app.openplaces.data.LatLon
import app.openplaces.data.PlaceSummary
import app.openplaces.data.ServerConfig
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AddressesTest {
    private val example = """{"likely": true,
 "results": [{
   "match": "near", "accuracy": "between", "closest": ["86", "90"],
   "name": "1204-88 Harbour St", "detail": "Oldtown, EX AB1 2CD", "label": "1204-88 Harbour St, Oldtown, EX AB1 2CD",
   "number": "88", "unit": "1204", "street": "Harbour St", "locality": "Oldtown", "city": "Springfield",
   "region": "EX", "postcode": "AB1 2CD",
   "lat": 51.5034, "lon": -0.1276, "distance": 350, "source": "City of Springfield"
 }]}"""

    private fun a(match: String, accuracy: String = "building", closest: List<String> = emptyList(), bbox: List<Double>? = null, number: String? = "88") =
        AddressResult(match, accuracy, closest, "88 Harbour St", "Oldtown", "88 Harbour St, Oldtown", number = number, lat = 51.5, lon = -0.12, distance = 120.0, bbox = bbox)

    @Test fun parsesTheExample() {
        val r = ApiJson.decodeFromString(GeocodeResponse.serializer(), example)
        assertTrue(r.likely)
        val x = r.results.single()
        assertEquals(listOf("86", "90"), x.closest)
        assertEquals("1204", x.unit)
        assertEquals(350.0, x.distance!!, 0.0)
        assertNull(x.bbox)
        val cfg = ApiJson.decodeFromString(ServerConfig.serializer(), Fixtures.read("config.json").replace("\"app\":",
            "\"addresses\": {\"count\": 4900000, \"credits\": [{\"name\": \"City of Springfield\", \"credit\": \"© City of Springfield, open licence\", \"url\": \"https://data.example.org/licence\", \"houses\": 520000}]}, \"app\":"))
        assertEquals("City of Springfield", cfg.addresses!!.credits.single().name)
        assertNull(ApiJson.decodeFromString(ServerConfig.serializer(), Fixtures.read("config_no_app.json")).addresses)
    }

    @Test fun honestWording() {
        assertEquals("88 isn't in the address lists. The pin is between 86 and 90.", AddressText.doubt(a("near", "between", listOf("86", "90"))))
        assertEquals("88 isn't in the address lists. The pin is at 86.", AddressText.doubt(a("near", "building", listOf("86"))))
        assertEquals("The pin shows the block, not the building.", AddressText.doubt(a("exact", "block")))
        assertEquals("The pin is at the middle of the street.", AddressText.doubt(a("street", "center")))
        assertEquals("The pin is at the middle of the area.", AddressText.doubt(a("area", "center")))
        assertNull(AddressText.doubt(a("exact")))
        assertEquals("Crossing · Oldtown", AddressText.sub(a("crossing")))
        assertEquals("Postcode · Oldtown", AddressText.sub(a("postcode")))
    }

    @Test fun whatToListBesidePlaces() {
        val list = listOf(a("exact"), a("street"), a("area"), a("postcode"))
        assertEquals(4, AddressText.toList(true, list, 30).size) // likely: all of them, first
        assertEquals(2, AddressText.toList(false, list, 2).size) // few places: one or two
        assertEquals(listOf("area"), AddressText.toList(false, list, 20).map { it.match }) // many places: only areas
    }

    @Test fun whereToLook() {
        assertEquals(AddressText.View.At(51.5, -0.12, 17.0), AddressText.view(a("exact")))
        assertEquals(AddressText.View.At(51.5, -0.12, 17.0), AddressText.view(a("crossing", bbox = listOf(0.0, 0.0, 1.0, 1.0)))) // a house: no box
        assertEquals(AddressText.View.Box(Bbox(-0.2, 51.4, 0.0, 51.6)), AddressText.view(a("street", bbox = listOf(-0.2, 51.4, 0.0, 51.6))))
        assertEquals(AddressText.View.At(51.5, -0.12, 13.0), AddressText.view(a("area")))
    }

    @Test fun sheetsForResultsAndSpots() {
        val s = AddressText.sheet(a("near", "between", listOf("86", "90")))
        assertEquals("88 Harbour St", s.title)
        assertTrue(s.spot)
        assertFalse(AddressText.sheet(a("street")).spot)

        val exact = AddressText.spotSheet(51.501, -0.121, a("exact"), me = false)
        assertEquals("88 Harbour St", exact.title)
        assertEquals(51.501, exact.lat, 0.0) // the pin stays on the spot itself
        assertNull(exact.note)
        val near = AddressText.spotSheet(51.501, -0.121, a("near"), me = true)
        assertEquals("Near 88 Harbour St", near.title)
        assertEquals("You are here. The nearest known address, 120 m away.", near.note)
        val none = AddressText.spotSheet(51.501, -0.121, null, me = false)
        assertEquals("51.50100, -0.12100", none.title)
        assertEquals("No address near this spot.", none.detail)
        assertEquals("88 Harbour St", AddressText.stopName(a("exact")))
        assertEquals("Near 88 Harbour St", AddressText.stopName(a("near")))
    }

    @Test fun sharing() {
        assertEquals("https://maps.example.org/map?at=51.503400,-0.127600#17/51.50340/-0.12760", AddressText.shareLink("https://maps.example.org/", 51.5034, -0.1276))
        val text = AddressText.shareText(AddressText.sheet(a("exact")), "https://maps.example.org")
        assertEquals(3, text.lines().size)
        assertTrue(text.lines()[1].startsWith("geo:51.5000000,-0.1200000"))
        assertEquals(2, AddressText.shareText(AddressText.sheet(a("exact")), null).lines().size)
    }

    @Test fun placesRightThere() {
        val here = PlaceSummary(1, "Corner Café", "Cafe", 51.50001, -0.12001)
        val near = PlaceSummary(2, "Bakery", "Bakery", 51.5003, -0.12) // ~33 m
        val far = PlaceSummary(3, "Far", "Park", 51.51, -0.12)
        assertEquals(listOf(1L, 2L), AddressText.placesHere(listOf(far, near, here), 51.5, -0.12).map { it.id })
        assertTrue(AddressText.worthAsking("88 H"))
        assertFalse(AddressText.worthAsking(" 8 "))
    }

    @Test fun requests() = runBlocking {
        val server = MockWebServer().apply { start() }
        try {
            val api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
            server.enqueue(MockResponse().setBody(example))
            server.enqueue(MockResponse().setBody("""{"result": {"match": "exact", "accuracy": "building", "name": "88 Harbour St", "detail": "Oldtown", "label": "88 Harbour St, Oldtown", "lat": 51.5, "lon": -0.12, "distance": 12}}"""))
            server.enqueue(MockResponse().setBody("""{"result": null}"""))
            server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"no addresses"}"""))
            assertTrue(api.geocode("88 harbour ", LatLon(51.50341, -0.12763), 5).likely)
            assertEquals("/api/v1/geocode?q=88%20harbour%20&limit=5&lat=51.5034&lon=-0.1276", server.takeRequest().path) // the trailing space says the word is complete
            assertEquals("88 Harbour St", api.reverse(51.5034, -0.1276)!!.name)
            assertEquals("/api/v1/reverse?lat=51.503400&lon=-0.127600", server.takeRequest().path)
            assertNull(api.reverse(0.0, 0.0))
            try {
                api.geocode("x y z", null); throw AssertionError()
            } catch (e: app.openplaces.data.ApiException.Unavailable) {
            }
        } finally {
            server.shutdown()
        }
    }
}
