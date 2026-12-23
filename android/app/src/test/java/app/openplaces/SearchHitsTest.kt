package app.openplaces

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

    @Test fun nearestFirstWhateverTheServersOrder() {
        val found = listOf(p(1, 0.03), p(2, -0.01), p(3, 0.0, 0.012))
        assertEquals(listOf("Place 3", "Place 2", "Place 1"), SearchHits.order(found, emptyList(), here).map { it.name })
        // From somewhere else the order is another one; from nowhere it stays as it came.
        assertEquals("Place 1", SearchHits.order(found, emptyList(), LatLon(51.6, -0.12)).first().name)
        assertEquals(listOf("Place 1", "Place 2", "Place 3"), SearchHits.order(found, emptyList(), null).map { it.name })
    }

    @Test fun aSavedPlaceIsThereOnceAndInItsPlaceByDistance() {
        val hits = SearchHits.order(listOf(p(1, 0.01), p(2, 0.03)), listOf(saved("My cafe", 0.03, placeId = 2), saved("A corner", 0.02)), here)
        assertEquals(listOf("Place 1", "A corner", "My cafe"), hits.map { it.name })
        assertTrue(hits.last() is Hit.OfSaved)
    }

    @Test fun theMapShowsEverythingFound() {
        val b = SearchHits.frame(SearchHits.order(listOf(p(1, 0.01, 0.02), p(2, -0.03), p(3, 0.0, -0.05)), emptyList(), here), here)!!
        assertEquals(51.47, b.minLat, 1e-9)
        assertEquals(51.51, b.maxLat, 1e-9)
        assertEquals(-0.17, b.minLon, 1e-9)
        assertEquals(-0.10, b.maxLon, 1e-9)
        assertNull(SearchHits.frame(emptyList(), here))
    }

    @Test fun onePlaceFarFromAllTheRestDoesNotShrinkThem() {
        val near = listOf(p(1, 0.01), p(2, 0.02), p(3, -0.01))
        val b = SearchHits.frame(SearchHits.order(near + p(9, 3.0), emptyList(), here), here)!!
        assertEquals(51.52, b.maxLat, 1e-9)
        // Found only far away: then that is where the map goes.
        assertEquals(54.5, SearchHits.frame(SearchHits.order(listOf(p(9, 3.0)), emptyList(), here), here)!!.maxLat, 1e-9)
    }

    @Test fun counts() {
        assertEquals("1 place", SearchHits.count(1))
        assertEquals("24 places", SearchHits.count(24))
        assertEquals("100+ places", SearchHits.count(130))
    }
}
