package app.openplaces

import app.openplaces.data.Bbox
import app.openplaces.data.PlaceSummary
import app.openplaces.data.RegionMath
import app.openplaces.data.SearchMerge
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RegionMathTest {
    @Test fun distances() {
        assertEquals(111.195, RegionMath.distanceKm(0.0, 0.0, 1.0, 0.0), 0.01)
        assertEquals(111.195, RegionMath.distanceKm(0.0, 0.0, 0.0, 1.0), 0.01)
        // a degree of longitude shrinks with latitude: cos(60°) = 0.5
        assertEquals(55.6, RegionMath.distanceKm(60.0, 0.0, 60.0, 1.0), 0.1)
        assertEquals(0.0, RegionMath.distanceKm(51.5, -0.12, 51.5, -0.12), 0.0)
    }

    @Test fun sizeUsesTheWidestEdge() {
        val north = RegionMath.size(Bbox(-0.14, 51.49, -0.10, 51.52))
        assertEquals(RegionMath.distanceKm(51.49, -0.14, 51.49, -0.10), north.widthKm, 1e-9)
        assertEquals(3.34, north.heightKm, 0.01)
        val south = RegionMath.size(Bbox(18.0, -34.0, 18.5, -33.5))
        assertEquals(RegionMath.distanceKm(-33.5, 18.0, -33.5, 18.5), south.widthKm, 1e-9)
        val acrossEquator = RegionMath.size(Bbox(10.0, -0.1, 10.2, 0.1))
        assertEquals(RegionMath.distanceKm(0.0, 10.0, 0.0, 10.2), acrossEquator.widthKm, 1e-9)
    }

    @Test fun mergeLiveFirstThenStored() {
        fun p(id: Long) = PlaceSummary(id, "P$id", null, 0.0, 0.0)
        val merged = SearchMerge.merge(live = listOf(p(5), p(2), p(5), p(9)), stored = listOf(p(1), p(2), p(3)))
        assertEquals(listOf(5L, 2L, 9L, 1L, 3L), merged.map { it.id })
        assertEquals(listOf(1L, 2L), SearchMerge.merge(emptyList(), listOf(p(1), p(2))).map { it.id })
        assertEquals(listOf(4L), SearchMerge.merge(listOf(p(4)), emptyList()).map { it.id })
    }
}
