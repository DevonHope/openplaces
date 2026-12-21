package app.openplaces

import app.openplaces.data.AreaMerge
import app.openplaces.data.Bbox
import app.openplaces.data.PlaceSummary
import app.openplaces.data.PlacesResponse
import app.openplaces.data.PlaceLinksText
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

class GeoTest {
    @Test fun bboxRoundsAndFormatsWithDotsInAnyLocale() {
        val saved = Locale.getDefault()
        try {
            Locale.setDefault(Locale.GERMANY)
            val b = Bbox.covering(-0.12462541, 51.5007321, -0.1234567, 51.9).single()
            assertEquals("-0.124625,51.500732,-0.123457,51.900000", b.toParam())
        } finally {
            Locale.setDefault(saved)
        }
    }

    @Test fun anySizeIsOneBox() {
        // No 2° limit any more: a whole country in one request.
        assertEquals(listOf(Bbox(-8.0, 49.0, 2.0, 61.0)), Bbox.covering(-8.0, 49.0, 2.0, 61.0))
    }

    @Test fun clampsToTheWorld() {
        assertEquals(listOf(Bbox(-180.0, -90.0, 180.0, 90.0)), Bbox.covering(-200.0, -95.0, 200.0, 95.0))
        assertEquals(listOf(Bbox(-180.0, -90.0, 180.0, 90.0)), Bbox.covering(-540.0, -90.0, 0.0, 90.0))
        assertEquals(listOf(Bbox(10.0, 80.0, 20.0, 90.0)), Bbox.covering(10.0, 80.0, 20.0, 97.0))
    }

    @Test fun antimeridianBecomesTwoBoxes() {
        val expected = listOf(Bbox(179.5, -18.0, 180.0, -17.0), Bbox(-180.0, -18.0, -179.5, -17.0))
        assertEquals(expected, Bbox.covering(179.5, -18.0, -179.5, -17.0)) // east < west
        assertEquals(expected, Bbox.covering(179.5, -18.0, 180.5, -17.0)) // east past 180
        assertEquals(expected, Bbox.covering(-180.5, -18.0, -179.5, -17.0)) // west past -180
        // a world copy further along wraps back
        assertEquals(listOf(Bbox(10.0, 0.0, 20.0, 1.0)), Bbox.covering(370.0, 0.0, 380.0, 1.0))
    }

    @Test fun edgesOnTheAntimeridianStayOneBox() {
        assertEquals(listOf(Bbox(170.0, 0.0, 180.0, 1.0)), Bbox.covering(170.0, 0.0, 180.0, 1.0))
        assertEquals(listOf(Bbox(-180.0, 0.0, -170.0, 1.0)), Bbox.covering(-180.0, 0.0, -170.0, 1.0))
        assertEquals(listOf(Bbox(-180.0, 0.0, -170.0, 1.0)), Bbox.covering(180.0, 0.0, 190.0, 1.0))
    }

    @Test fun emptyViewsGiveNoBoxes() {
        assertTrue(Bbox.covering(0.0, 0.0, 0.0, 1.0).isEmpty())
        assertTrue(Bbox.covering(0.0, 1.0, 1.0, 1.0).isEmpty())
    }

    @Test fun overlap() {
        val view = Bbox(-0.14, 51.49, -0.10, 51.52)
        assertTrue(view.intersects(Bbox(-0.12, 51.50, -0.08, 51.53)))
        assertTrue(view.intersects(Bbox(-0.10, 51.52, 0.0, 51.6))) // touching corner
        assertTrue(view.intersects(Bbox(-1.0, 51.0, 1.0, 52.0))) // contains
        assertFalse(view.intersects(Bbox(-0.09, 51.49, 0.0, 51.52)))
        assertFalse(view.intersects(Bbox(-0.14, 51.53, -0.10, 51.6)))
    }

    @Test fun mergingTwoSidesKeepsBestKnownFirst() {
        fun p(id: Long, reviews: Int) = PlaceSummary(id, "P$id", null, 0.0, 0.0, reviewCount = reviews)
        val east = PlacesResponse(listOf(p(1, 900), p(2, 50)), truncated = false)
        val west = PlacesResponse(listOf(p(3, 500), p(1, 900), p(4, 10)), truncated = false)
        val merged = AreaMerge.merge(listOf(east, west))
        assertEquals(listOf(1L, 3L, 2L, 4L), merged.places.map { it.id })
        assertFalse(merged.truncated)
        val cut = AreaMerge.merge(listOf(east, west), limit = 2)
        assertEquals(listOf(1L, 3L), cut.places.map { it.id })
        assertTrue(cut.truncated)
        assertTrue(AreaMerge.merge(listOf(east, west.copy(truncated = true))).truncated)
        val single = PlacesResponse(listOf(p(9, 1), p(8, 5)), truncated = true)
        assertSame(single, AreaMerge.merge(listOf(single))) // one box: the server's order as is
    }

    @Test fun geoUriForNavigationApps() {
        assertEquals(
            "geo:51.5007321,-0.1246254?q=51.5007321,-0.1246254(Example%20Caf%C3%A9%20%26%20Co%20%28East%29)",
            PlaceLinksText.geoUri(51.5007321, -0.1246254, "Example Café & Co (East)"),
        )
        assertEquals("geo:0.0001000,1.0000000?q=0.0001000,1.0000000", PlaceLinksText.geoUri(0.0001, 1.0, null))
    }

    @Test fun shareText() {
        assertEquals(
            "Example Café\n12 Example Street\ngeo:1.0000000,2.0000000?q=1.0000000,2.0000000(Example%20Caf%C3%A9)",
            PlaceLinksText.shareText("Example Café", "12 Example Street", 1.0, 2.0),
        )
        assertEquals(
            "Park\ngeo:1.0000000,2.0000000?q=1.0000000,2.0000000(Park)",
            PlaceLinksText.shareText("Park", null, 1.0, 2.0),
        )
    }

    @Test fun onlyWebLinksAreOpened() {
        assertTrue(PlaceLinksText.isWebUrl("https://example.com/menu"))
        assertTrue(PlaceLinksText.isWebUrl("http://example.com"))
        assertFalse(PlaceLinksText.isWebUrl(null))
        assertFalse(PlaceLinksText.isWebUrl(""))
        assertFalse(PlaceLinksText.isWebUrl("https://"))
        assertFalse(PlaceLinksText.isWebUrl("javascript:alert(1)"))
        assertFalse(PlaceLinksText.isWebUrl("intent://scan#Intent;scheme=zxing;end"))
        assertFalse(PlaceLinksText.isWebUrl("file:///data/data/app.openplaces/shared_prefs/openplaces.xml"))
    }
}
