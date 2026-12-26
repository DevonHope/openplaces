package app.openplaces

import app.openplaces.data.ApiJson
import app.openplaces.data.DirectionsRequest
import app.openplaces.data.DirectionsResponse
import app.openplaces.data.DirectionsText
import app.openplaces.data.PlaceMarkers
import app.openplaces.data.PlaceMix
import app.openplaces.data.PlaceSummary
import app.openplaces.data.RouteGeometry
import app.openplaces.data.Stop
import app.openplaces.data.TransitWishes
import app.openplaces.data.TripPages
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TransitTripsTest {
    private val two = listOf(Stop(51.5, -0.12, "Café", placeId = 17), Stop(51.52, -0.09, "Harbour"))

    @Test fun requestBody() {
        val plain = ApiJson.parseToJsonElement(DirectionsRequest(two, "transit", avoid = setOf("tolls"), hills = "avoid").json()).jsonObject
        assertEquals("transit", plain["mode"]!!.jsonPrimitive.content)
        assertEquals(2, plain["points"]!!.jsonArray.size)
        for (k in listOf("avoid", "hills", "alternatives", "language", "time", "arriveBy", "prefer", "wheelchair", "bikeToStop", "page")) assertNull(k, plain[k])

        val at = ApiJson.parseToJsonElement(DirectionsRequest(two, "transit",
            transit = TransitWishes("arrive", "2026-12-31T08:30", "changes", wheelchair = true, bikeToStop = true)).json()).jsonObject
        assertEquals("2026-12-31T08:30", at["time"]!!.jsonPrimitive.content)
        assertTrue(at["arriveBy"]!!.jsonPrimitive.boolean)
        assertEquals("changes", at["prefer"]!!.jsonPrimitive.content)
        assertTrue(at["wheelchair"]!!.jsonPrimitive.boolean)
        assertNull(at["bikeToStop"]) // not together with step-free

        val leave = ApiJson.parseToJsonElement(DirectionsRequest(two, "transit", transit = TransitWishes("depart", "2026-12-31T08:30", bikeToStop = true), page = "LATER|1797901440").json()).jsonObject
        assertFalse(leave["arriveBy"]!!.jsonPrimitive.boolean)
        assertTrue(leave["bikeToStop"]!!.jsonPrimitive.boolean)
        assertEquals("LATER|1797901440", leave["page"]!!.jsonPrimitive.content)
        // "now" sends no time even if one was set before
        assertNull(ApiJson.parseToJsonElement(DirectionsRequest(two, "transit", transit = TransitWishes("now", "2026-12-31T08:30")).json()).jsonObject["time"])
    }

    private val answer = ApiJson.decodeFromString(DirectionsResponse.serializer(), Fixtures.read("transit_trips.json"))

    @Test fun parsesTrips() {
        assertEquals(1, answer.best)
        assertEquals("Europe/London", answer.timezone)
        assertNull(answer.liveAt)
        assertEquals("EARLIER|1797899580", answer.earlier)
        val t = answer.routes[1]
        assertEquals(0, t.changes)
        assertEquals(420.0, t.walking, 0.0)
        assertEquals(listOf("walk", "transit", "walk"), t.legs.map { it.mode })
        val ride = t.legs[1].ride!!
        assertEquals("12", ride.route.short)
        assertEquals("2", ride.from.platform)
        assertEquals(120, ride.from.delay)
        assertNull(ride.to.expected)
        assertEquals(1, ride.between.size)
        assertEquals("Works at the harbour", ride.alerts.single().title)
        assertEquals("17:32", app.openplaces.data.TransitText.clock(t.departs))
        assertTrue(answer.routes[2].legs[3].ride!!.stay)
        // the geometry works per leg (walks have steps, rides none)
        val g = RouteGeometry(t)
        assertEquals(3, g.legStarts.size)
    }

    @Test fun cardsAndLegs() {
        val far = { m: Double -> DirectionsText.distance(m, false) }
        val t = answer.routes[1]
        assertEquals(listOf("walk", "transit", "walk"), TripPages.chain(t).map { it.mode }) // walks over 150 m
        assertEquals("no changes · 420 m on foot", TripPages.summary(t, far))
        val onFoot = answer.routes[0]
        assertEquals("all the way on foot", TripPages.summary(onFoot, far))
        val change = answer.routes[2]
        assertEquals("1 change · live", TripPages.summary(change, far))
        assertEquals(4, change.legs.size)
        assertEquals(3, TripPages.legsToShow(change).size) // the 8 m walk between platforms is left out
    }

    @Test fun earlierAndLaterPages() {
        val earlier = answer.copy(routes = listOf(answer.routes[0].copy(departs = "2026-12-21T17:02:00Z"), answer.routes[0]), earlier = "EARLIER|2", best = 0)
        val joined = TripPages.join(answer, earlier, earlier = true)
        assertEquals(4, joined.routes.size) // the repeated trip only once
        assertEquals("2026-12-21T17:02:00Z", joined.routes[0].departs)
        assertEquals(2, joined.best) // still the same trip
        assertEquals("EARLIER|2", joined.earlier)
        assertEquals(answer.later, joined.later)

        val later = answer.copy(routes = listOf(answer.routes[2], answer.routes[2].copy(departs = "2026-12-21T18:40:00Z")), later = null)
        val more = TripPages.join(answer, later, earlier = false)
        assertEquals(4, more.routes.size)
        assertEquals(1, more.best)
        assertNull(more.later) // no more after these
        assertEquals("2026-12-21T18:40:00Z", more.routes.last().departs)

        val none = TripPages.join(answer, answer.copy(routes = emptyList(), later = null), earlier = false)
        assertEquals(3, none.routes.size)
    }

    @Test fun googleMapsTransit() {
        assertTrue(DirectionsText.googleMapsUrl(two, "transit").endsWith("travelmode=transit"))
    }
}

class SearchMarkersTest {
    private fun p(id: Long, category: String?) = PlaceSummary(id, "P$id", category, 0.0, 0.0)

    @Test fun searchResultsGetTheirOwnMarkerAndComeFirst() {
        val visible = listOf(p(1, "Cafe"), p(2, "Park"), p(3, "Bank"))
        val found = listOf(p(9, "Hotel"), p(2, "Park"))
        val shown = PlaceMarkers.shown(visible, null, found)
        assertEquals(listOf(9L, 2L, 1L, 3L), shown.map { it.id })
        val kinds = Json.parseToJsonElement(PlaceMarkers.geoJson(shown, found.map { it.id }.toSet())).jsonObject["features"]!!.jsonArray
            .map { it.jsonObject["properties"]!!.jsonObject["kind"]!!.jsonPrimitive.content }
        assertEquals(listOf("found", "found", "food", "public"), kinds)
        assertEquals("other", PlaceMarkers.kindOf("Something odd").id) // "found" is never a category's kind
        assertEquals("#dc2626", PlaceMarkers.KINDS.first { it.id == "found" }.color)
    }

    @Test fun mixingLikeTheServer() {
        assertEquals("food", PlaceMix.kindOf("Takeaway"))
        assertEquals("shop", PlaceMix.kindOf("Pharmacy")) // the server counts pharmacies as shops
        assertEquals("culture", PlaceMix.kindOf("Place of worship"))
        assertEquals("travel", PlaceMix.kindOf("Motel"))
        assertEquals("other", PlaceMix.kindOf(null))
        assertEquals("other", PlaceMix.kindOf("Laundromat"))
        // 6 cafés then 2 hotels (best known first): cafés take 0.30 of turns, hotels 0.12.
        val best = (1..6).map { p(it.toLong(), "Cafe") } + listOf(p(7, "Hotel"), p(8, "Hotel"))
        // a hotel's first turn (1/0.12 = 8.3) comes before the 3rd café (3/0.30 = 10)
        assertEquals(listOf(1L, 2L, 7L, 3L), PlaceMix.mix(best, 4) { it.category }.map { it.id })
        assertEquals(listOf(1L, 2L, 7L, 3L, 4L, 5L, 8L), PlaceMix.mix(best, 7) { it.category }.map { it.id })
        assertEquals(20, PlaceMix.pool(4))
    }
}
