package app.openplaces

import app.openplaces.data.Bbox
import app.openplaces.data.Hit
import app.openplaces.data.LatLon
import app.openplaces.data.ListItem
import app.openplaces.data.PlaceSummary
import app.openplaces.data.Saved
import app.openplaces.data.SavedList
import app.openplaces.data.SearchHits
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SearchHitsTest {
    private val here = LatLon(51.5, -0.12)
    private fun p(id: Long, north: Double, east: Double = 0.0) = PlaceSummary(id, "Place $id", "Cafe", here.lat + north, here.lon + east)
    private fun saved(name: String, north: Double, placeId: Long? = null) =
        Saved(ListItem(1, placeId = placeId, name = name, lat = here.lat + north, lon = here.lon), SavedList(1, name = "Want to go"))

    private fun order(places: List<PlaceSummary>, saved: List<Saved>, from: LatLon?, query: String = "cafe") = SearchHits.order(places, saved, from, query, from)

    @Test fun nearestFirstWhateverTheServersOrder() {
        val found = listOf(p(1, 0.03), p(2, -0.01), p(3, 0.0, 0.012))
        assertEquals(listOf("Place 3", "Place 2", "Place 1"), order(found, emptyList(), here).map { it.name })
        // From somewhere else the order is another one; from nowhere it stays as it came.
        assertEquals("Place 1", order(found, emptyList(), LatLon(51.6, -0.12)).first().name)
        assertEquals(listOf("Place 1", "Place 2", "Place 3"), order(found, emptyList(), null).map { it.name })
    }

    @Test fun aSavedPlaceIsThereOnceAndInItsPlaceByDistance() {
        val hits = order(listOf(p(1, 0.01), p(2, 0.03)), listOf(saved("My cafe", 0.03, placeId = 2), saved("A corner", 0.02)), here)
        assertEquals(listOf("Place 1", "A corner", "My cafe"), hits.map { it.name })
        assertTrue(hits.last() is Hit.OfSaved)
    }

    @Test fun theOneMeantComesFirstWhenAllAreFarAway() {
        val far = listOf(p(1, 2.0), p(2, 2.5), p(3, 3.0))
        assertEquals(listOf("Place 3", "Place 1", "Place 2"), order(far, emptyList(), here, "place 3").map { it.name })
        // Something near: by distance as always.
        assertEquals("Place 4", order(far + p(4, 0.01), emptyList(), here, "place 3").first().name)
    }

    private val city = listOf(Bbox(-0.2, 51.45, -0.04, 51.55))
    private fun frame(hits: List<PlaceSummary>, query: String = "cafe", zoom: Double = 12.0) =
        SearchHits.frame(order(hits, emptyList(), here), query, city, here, zoom)

    @Test fun theMapStaysWhereItShowsSome() {
        assertNull(frame(listOf(p(1, 0.01), p(2, -0.02), p(3, 0.03), p(4, 8.0))))
        assertNull(frame(emptyList()))
    }

    @Test fun theMapGoesNoFartherThanTheNearestFew() {
        val far = (20L..60L).map { p(it, 7.0 + it * 0.01) }
        val b = frame(listOf(p(1, 0.06), p(2, 0.1), p(3, -0.08)) + far)!!
        assertEquals(51.42, b.minLat, 1e-9)
        assertEquals(51.6, b.maxLat, 1e-9)
        // From high above, it comes down to the nearest few.
        assertEquals(51.58, frame((1L..30L).map { p(it, it * 0.01) }, zoom = 7.0)!!.maxLat, 1e-9)
    }

    @Test fun onlyASingleResultMayBeElsewhere() {
        assertEquals(54.5, frame(listOf(p(9, 3.0)))!!.maxLat, 1e-9)
        assertNull(frame(listOf(p(8, 2.0), p(9, 3.0))))
        // The one that is called just that is a single result too.
        assertEquals(54.5, frame(listOf(p(8, 2.0), p(9, 3.0)), " place 9")!!.maxLat, 1e-9)
        val twice = listOf(p(9, 3.0), p(9, 3.001).copy(id = 10), p(8, 2.0))
        assertEquals(54.501, frame(twice, "Place 9")!!.maxLat, 1e-9)
        assertNull(frame(twice + p(9, 4.0).copy(id = 11), "Place 9")) // a chain
        assertTrue(SearchHits.anyNear(order(listOf(p(1, 0.2), p(9, 3.0)), emptyList(), here), here))
        assertTrue(!SearchHits.anyNear(order(listOf(p(9, 3.0)), emptyList(), here), here))
    }

    @Test fun counts() {
        assertEquals("1 place", SearchHits.count(1))
        assertEquals("24 places", SearchHits.count(24))
        assertEquals("100+ places", SearchHits.count(130))
    }
}
