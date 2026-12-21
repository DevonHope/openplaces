package app.openplaces

import app.openplaces.data.ApiJson
import app.openplaces.data.CategoriesResponse
import app.openplaces.data.Me
import app.openplaces.data.Place
import app.openplaces.data.PlacesResponse
import app.openplaces.data.ServerConfig
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Parses the examples from docs/API.md exactly as the app does. */
class ModelsTest {
    @Test fun me() {
        val me = ApiJson.decodeFromString<Me>(Fixtures.read("me.json"))
        assertEquals("alice", me.user)
        assertEquals("Pixel 8", me.tokenName)
    }

    @Test fun config() {
        val c = ApiJson.decodeFromString<ServerConfig>(Fixtures.read("config.json"))
        assertEquals("https://tiles.openfreemap.org/styles/liberty", c.mapStyleUrl)
        assertEquals(51.5, c.defaultCenter!!.lat, 1e-9)
        assertEquals(-0.12, c.defaultCenter!!.lon, 1e-9)
        assertEquals(12.0, c.defaultZoom!!, 0.0)
        assertEquals(1700L, c.placeCount)
        assertEquals("© OpenStreetMap contributors", c.attribution)
        val app = c.app!!
        assertEquals("0.1.0", app.versionName)
        assertEquals(1, app.versionCode)
        assertEquals(8123456L, app.size)
        assertEquals(64, app.sha256.length)
        assertEquals("/api/v1/app/apk", app.downloadPath)
    }

    @Test fun configWithoutApkAndWithUnknownFields() {
        val c = ApiJson.decodeFromString<ServerConfig>(Fixtures.read("config_no_app.json"))
        assertNull(c.app)
        assertNull(c.attribution)
        assertEquals(0L, c.placeCount)
    }

    @Test fun search() {
        val r = ApiJson.decodeFromString<PlacesResponse>(Fixtures.read("search.json"))
        assertEquals(2, r.places.size)
        val cafe = r.places[0]
        assertEquals(17L, cafe.id)
        assertEquals("Example Café", cafe.name)
        assertEquals("Cafe", cafe.category)
        assertEquals(51.5007321, cafe.lat, 1e-9)
        assertEquals(-0.1246254, cafe.lon, 1e-9)
        assertEquals(4.6, cafe.rating!!, 1e-9)
        assertEquals(1505, cafe.reviewCount)
        assertNull(cafe.priceRange)
        val bare = r.places[1]
        assertNull(bare.rating)
        assertNull(bare.address)
        assertNull(bare.thumbnail)
        assertEquals(0, bare.reviewCount)
        assertEquals("$$", bare.priceRange)
        assertFalse(r.truncated)
    }

    @Test fun inBbox() {
        val r = ApiJson.decodeFromString<PlacesResponse>(Fixtures.read("in_bbox.json"))
        assertEquals(1, r.places.size)
        assertTrue(r.truncated)
    }

    @Test fun categories() {
        val r = ApiJson.decodeFromString<CategoriesResponse>(Fixtures.read("categories.json"))
        assertEquals(listOf("Restaurant", "Cafe"), r.categories.map { it.name })
        assertEquals(120, r.categories[0].count)
    }

    @Test fun fullPlace() {
        val p = ApiJson.decodeFromString<Place>(Fixtures.read("place.json"))
        assertEquals(listOf("Cafe", "Coffee shop"), p.categories)
        assertEquals("+44 20 7946 0000", p.phone)
        assertEquals("https://example.com/", p.website)
        assertEquals("GV2X+CR Springfield", p.plusCode)
        assertEquals("Simple coffee shop with a garden deck", p.status)
        assertEquals(listOf("Monday", "Tuesday", "Sunday"), p.hours.map { it.day })
        assertEquals("10:30\u202fa.m.–5\u202fp.m.", p.hours[0].hours.single())
        assertEquals(2, p.hours[1].hours.size)
        assertTrue(p.hours[2].hours.isEmpty())
        assertEquals("Springfield", p.completeAddress!!.city)
        assertEquals("Wheelchair accessible seating", p.about.single().options.single().name)
        assertFalse(p.about.single().options.single().enabled)
        assertEquals(listOf(5 to 1064, 4 to 328, 3 to 67, 2 to 24, 1 to 22), p.ratingHistogram())
        val review = p.reviews.single()
        assertEquals(5, review.rating)
        assertEquals("5 months ago", review.`when`)
        assertEquals(listOf("https://images.example.com/r1.jpg"), review.images)
        assertEquals("https://images.example.com/front.jpg", p.images.single().url)
        assertEquals("https://example.com/menu", p.links!!.menu)
        assertEquals("example.com", p.links!!.reservations.single().source)
        assertEquals("https://example.com/order", p.links!!.orderOnline.single().url)
        assertEquals("Example Café Ltd", p.owner!!.name)
        assertEquals("2026-12-21T17:30:00Z", p.updatedAt)
        assertEquals(17L, p.summary().id)
        assertEquals(p.address, p.summary().address)
    }

    @Test fun placeWithEverythingMissing() {
        val p = ApiJson.decodeFromString<Place>(Fixtures.read("place_minimal.json"))
        assertNull(p.reviewsPerRating)
        assertNull(p.ratingHistogram())
        assertNull(p.completeAddress)
        assertNull(p.owner)
        assertNull(p.links!!.menu)
        assertTrue(p.reviews.isEmpty())
        assertTrue(p.hours.isEmpty())
    }

    @Test fun nullListsAndCountsFallBackToDefaults() {
        val json = """{"id":1,"name":"X","lat":0,"lon":0,"reviewCount":null,"hours":null,"reviews":null,"images":null}"""
        val p = ApiJson.decodeFromString<Place>(json)
        assertEquals(0, p.reviewCount)
        assertTrue(p.hours.isEmpty())
        assertTrue(p.reviews.isEmpty())
    }
}
