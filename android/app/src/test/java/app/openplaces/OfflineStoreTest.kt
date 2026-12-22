package app.openplaces

import app.openplaces.data.ApiException
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.LatLon
import app.openplaces.data.OfflineSchema
import app.openplaces.data.OfflineStore
import app.openplaces.data.DayHours
import app.openplaces.data.OsmInfo
import app.openplaces.data.Place
import app.openplaces.data.SavedRegion
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test

class OfflineStoreTest {
    private lateinit var db: JdbcSqlDb
    private lateinit var store: OfflineStore

    @Before fun setUp() {
        db = JdbcSqlDb()
        OfflineSchema.statements.forEach { db.execute(it) }
        store = OfflineStore(db)
    }

    @After fun tearDown() = db.close()

    private fun placeCount(): Int = db.query("SELECT COUNT(*) FROM places") { it.long(0) ?: 0 }.first().toInt()

    private fun place(id: Long, name: String, lat: Double, lon: Double, cats: List<String> = listOf("Cafe"), reviews: Int = 0, description: String? = null) =
        Place(id = id, name = name, category = cats.firstOrNull(), lat = lat, lon = lon, reviewCount = reviews,
            categories = cats, description = description, address = "$id Example Street, Springfield")

    private fun ndjson(vararg places: Place) = places.map { ApiJson.encodeToString(Place.serializer(), it) }.asSequence()

    private fun saved(id: Long, box: Bbox, map: Long? = null) =
        SavedRegion(id, "Region $id", box, 0, "2026-12-21T17:30:00Z", map, 1000, null)

    private val oldTown = Bbox(-0.14, 51.49, -0.10, 51.52)
    private val riverside = Bbox(-0.12, 51.50, -0.08, 51.53)

    private fun save(regionId: Long, box: Bbox, vararg places: Place, map: Long? = null): Long? {
        store.stage(regionId, ndjson(*places))
        return store.commit(saved(regionId, box, map))
    }

    @Test fun importsNdjsonAndAnswersQueries() {
        var progress = 0
        val n = store.stage(
            1,
            ndjson(
                place(1, "Example Café", 51.50, -0.12, listOf("Cafe", "Coffee shop"), reviews = 1505),
                place(2, "Second Bakery", 51.51, -0.11, listOf("Bakery"), reviews = 20),
                place(3, "Far Away Diner", 52.5, 1.0, listOf("Restaurant")),
            ) + sequenceOf("", "   "),
            batchSize = 2,
        ) { progress = it }
        assertEquals(3, n)
        assertEquals(3, progress)
        assertEquals(0, placeCount()) // staged only, not yet visible
        store.commit(saved(1, oldTown))
        assertEquals(3, placeCount())
        assertTrue(store.hasData())

        val inView = store.inBbox(oldTown, null)
        assertEquals(listOf(1L, 2L), inView.places.map { it.id }) // by review count
        assertFalse(inView.truncated)
        assertEquals(listOf(1L), store.inBbox(oldTown, null, limit = 1).places.map { it.id })
        assertTrue(store.inBbox(oldTown, null, limit = 1).truncated)
        assertEquals(listOf(1L), store.inBbox(oldTown, "coffee SHOP").places.map { it.id })
        assertEquals(listOf(2L), store.inBbox(oldTown, "bakery").places.map { it.id })

        val full = store.place(1)!!
        assertEquals("Example Café", full.name)
        assertEquals(listOf("Cafe", "Coffee shop"), full.categories)
        assertNull(store.place(99))

        val cats = store.categories()
        assertEquals(setOf("Cafe", "Coffee shop", "Bakery", "Restaurant"), cats.map { it.name }.toSet())
        assertTrue(cats.all { it.count == 1 })
    }

    @Test fun repeatedIdsKeepTheLastLine() {
        val n = store.stage(1, ndjson(place(7, "Old Name", 51.5, -0.12), place(7, "New Name", 51.5, -0.12)))
        assertEquals(1, n)
        store.commit(saved(1, oldTown))
        assertEquals("New Name", store.place(7)!!.name)
        assertEquals(1, store.savedRegions().single().placeCount)
    }

    @Test fun searchIgnoresCaseAndAccentsAndSortsByDistance() {
        save(
            1, oldTown,
            place(1, "Example Café", 51.50, -0.12),
            place(2, "Cafe Nero-ish", 51.519, -0.101),
            place(3, "Book Shop", 51.505, -0.13, listOf("Bookstore"), description = "Second-hand books and coffee"),
            place(4, "100% Juice_Bar", 51.50, -0.12, listOf("Juice bar")),
        )
        assertEquals(listOf(1L, 2L), store.search("CAFE", near = LatLon(51.50, -0.12)).map { it.id })
        assertEquals(listOf(2L, 1L), store.search("café", near = LatLon(51.519, -0.101)).map { it.id })
        assertEquals(listOf(3L), store.search("books coffee", near = null).map { it.id })
        assertEquals(listOf(4L), store.search("100%", near = null).map { it.id })
        assertTrue(store.search("_", near = null).map { it.id } == listOf(4L))
        assertTrue(store.search("   ", near = null).isEmpty())
    }

    @Test fun brokenDownloadLeavesTheOldCopyInPlace() {
        save(1, oldTown, place(1, "Example Café", 51.50, -0.12), map = 10)
        val broken = ndjson(place(2, "New Place", 51.51, -0.11)) + sequenceOf("{\"id\": 3, \"name\": tru")
        try {
            store.stage(1, broken)
            fail("expected BadResponse")
        } catch (e: ApiException.BadResponse) {
            store.discardStaging(1)
        }
        assertNotNull(store.place(1))
        assertNull(store.place(2))
        assertEquals(10L, store.savedRegions().single().mapRegionId)
    }

    @Test fun updateSwapsAtomicallyAndReturnsTheOldMap() {
        save(1, oldTown, place(1, "Example Café", 51.50, -0.12), place(2, "Gone Soon", 51.51, -0.11), map = 10)
        val old = save(1, oldTown, place(1, "Example Café (new)", 51.50, -0.12), place(3, "Brand New", 51.505, -0.115), map = 11)
        assertEquals(10L, old)
        assertEquals("Example Café (new)", store.place(1)!!.name)
        assertNull(store.place(2)) // no longer in the region, in no other region
        assertNotNull(store.place(3))
        assertEquals(setOf(11L), store.mapRegionIds())
        assertEquals(2, store.savedRegions().single().placeCount)
    }

    @Test fun removingARegionKeepsPlacesAnotherRegionCovers() {
        val shared = place(5, "Shared Corner", 51.505, -0.11)
        save(1, oldTown, place(1, "Only Old Town", 51.495, -0.135), shared, map = 10)
        save(2, riverside, shared, place(6, "Only Riverside", 51.525, -0.09), map = 20)
        assertEquals(3, placeCount())

        assertEquals(10L, store.remove(1))
        assertNull(store.place(1))
        assertNotNull(store.place(5))
        assertNotNull(store.place(6))
        assertEquals(listOf(2L), store.savedRegions().map { it.id })
        assertEquals(listOf("Cafe"), store.categories().map { it.name })

        assertEquals(20L, store.remove(2))
        assertEquals(0, placeCount())
        assertFalse(store.hasData())
        assertTrue(store.categories().isEmpty())
    }

    @Test fun clearDeletesEverythingAndReportsMaps() {
        save(1, oldTown, place(1, "A", 51.50, -0.12), map = 10)
        save(2, riverside, place(2, "B", 51.51, -0.10), map = 20)
        store.stage(3, ndjson(place(3, "Staged", 51.5, -0.1)))
        assertEquals(setOf(10L, 20L), store.clear().toSet())
        assertEquals(0, placeCount())
        assertTrue(store.savedRegions().isEmpty())
        // nothing staged survives either
        store.commit(saved(3, oldTown))
        assertEquals(0, placeCount())
    }

    @Test fun interruptedSavesAreDiscardedAtStartUp() {
        store.stage(4, ndjson(place(9, "Half saved", 51.5, -0.12)))
        store.discardUnfinishedSaves()
        store.commit(saved(4, oldTown))
        assertNull(store.place(9))
    }

    @Test fun keepsTheStyleEachRegionWasSavedWith() {
        store.stage(1, ndjson(place(1, "A", 51.50, -0.12)))
        store.commit(saved(1, oldTown).copy(styleUrl = "https://tiles.example.org/styles/positron"))
        assertEquals("https://tiles.example.org/styles/positron", store.savedRegions().single().styleUrl)
    }

    @Test fun inBboxReturnsUpTo1000InRankOrder() {
        val many = (1..1100).map { place(it.toLong(), "P$it", 51.50 + it * 1e-6, -0.12, reviews = it) }.toTypedArray()
        save(1, oldTown, *many)
        val r = store.inBbox(oldTown, null)
        assertEquals(1000, r.places.size)
        assertTrue(r.truncated)
        assertEquals(1100L, r.places.first().id) // most reviews first: rank 0
    }

    @Test fun upgradesAVersion1Database() {
        val old = JdbcSqlDb()
        val v1Place = """id INTEGER NOT NULL, name TEXT NOT NULL, category TEXT, lat REAL NOT NULL, lon REAL NOT NULL,
            address TEXT, rating REAL, review_count INTEGER NOT NULL DEFAULT 0, price_range TEXT,
            thumbnail TEXT, search_text TEXT NOT NULL, json TEXT NOT NULL"""
        old.execute("CREATE TABLE places($v1Place, PRIMARY KEY(id))")
        old.execute("CREATE TABLE staging_places(region_id INTEGER NOT NULL, $v1Place, PRIMARY KEY(region_id, id))")
        old.execute(
            """CREATE TABLE regions(id INTEGER PRIMARY KEY, name TEXT NOT NULL,
            min_lon REAL NOT NULL, min_lat REAL NOT NULL, max_lon REAL NOT NULL, max_lat REAL NOT NULL,
            place_count INTEGER NOT NULL, saved_at TEXT NOT NULL, map_region_id INTEGER, map_bytes INTEGER NOT NULL DEFAULT 0,
            server_finished_at TEXT)""",
        )
        old.execute("INSERT INTO regions VALUES (1, 'Old', 0, 0, 1, 1, 0, '2026-12-01T00:00:00Z', 5, 0, NULL)")
        val json = ApiJson.encodeToString(Place.serializer(), place(1, "Old Place", 0.5, 0.5, reviews = 40))
        old.execute("INSERT INTO places VALUES (1, 'Old Place', 'Cafe', 0.5, 0.5, NULL, NULL, 40, NULL, NULL, 'old place', ?)", json)
        OfflineSchema.upgrade(1).forEach { old.execute(it) }
        OfflineSchema.statements.forEach { old.execute(it) }
        val store = OfflineStore(old)
        val r = store.savedRegions().single()
        assertEquals("Old", r.name)
        assertNull(r.styleUrl)
        val p = store.inBbox(Bbox(0.0, 0.0, 1.0, 1.0), null).places.single()
        assertEquals(40L, p.prominence) // ranked by review count until the region is updated
        assertTrue(OfflineSchema.upgrade(OfflineSchema.VERSION).isEmpty())
        old.close()
    }

    @Test fun ranksByProminenceNotReviews() {
        save(
            1, oldTown,
            place(1, "Busy Café", 51.50, -0.12, reviews = 900),
            place(2, "Big Park", 51.51, -0.11, listOf("Park"), reviews = 30).copy(prominence = 5000),
            place(3, "Small Shop", 51.505, -0.13, listOf("Shop"), reviews = 10),
        )
        // Within a category, simply by prominence: the big park first.
        save(2, riverside, place(4, "Small Garden", 51.51, -0.11, listOf("Park"), reviews = 800))
        assertEquals(listOf(2L, 4L), store.inBbox(oldTown, "park").places.map { it.id })
        assertEquals(5000L, store.inBbox(oldTown, "park").places.first().prominence)
        assertEquals(listOf(2L, 1L, 4L, 3L), store.search("example street", near = null).map { it.id })
    }

    @Test fun aCrowdedViewMixesKindsAsTheServerDoes() {
        // 30 well-known cafés and 5 lesser-known parks: the parks still get their turns.
        val cafes = (1..30).map { place(it.toLong(), "Cafe $it", 51.50, -0.12, listOf("Cafe"), reviews = 1000 - it) }
        val parks = (31..35).map { place(it.toLong(), "Park $it", 51.51, -0.11, listOf("Park"), reviews = 10 - (it - 31)) }
        save(1, oldTown, *(cafes + parks).toTypedArray())
        val view = store.inBbox(oldTown, null, limit = 10)
        assertTrue(view.truncated)
        val kinds = view.places.map { if (it.category == "Park") "park" else "cafe" }
        assertTrue("parks shown: $kinds", kinds.count { it == "park" } >= 2)
        assertEquals(1L, view.places.first().id) // the best known café still comes first
        assertEquals(listOf(31L, 32L), view.places.filter { it.category == "Park" }.take(2).map { it.id }) // best known park first
    }

    @Test fun aListedPlaceReplacesItsOpenStreetMapOnlyCopy() {
        val osmOnly = place(1_000_000_000_492L, "Example Café", 51.50, -0.12).copy(sources = listOf("osm"))
        save(1, oldTown, osmOnly)
        assertNotNull(store.place(1_000_000_000_492L))

        // Riverside's download has the listed place, which names the OSM-only id it replaces.
        val listed = place(17, "Example Café", 51.50, -0.12, reviews = 1505)
            .copy(sources = listOf("google", "osm"), osmPlaceId = 1_000_000_000_492L)
        save(2, riverside, listed)
        assertEquals(listOf(17L), store.inBbox(oldTown, null).places.map { it.id })
        // Asking by the old id finds the listed place.
        assertEquals(17L, store.place(1_000_000_000_492L)!!.id)
        // Old Town no longer counts the replaced place; removing Riverside leaves nothing behind.
        store.remove(2)
        assertEquals(0, placeCount())

        // Both in one download: the replaced one is dropped at once.
        save(3, oldTown, osmOnly, listed)
        assertEquals(listOf(17L), store.inBbox(oldTown, null).places.map { it.id })
        assertEquals(1, store.savedRegions().single { it.id == 3L }.placeCount)
    }

    @Test fun osmDetailsSurviveOffline() {
        val p = place(5, "Lake", 51.5, -0.12, listOf("Lake")).copy(
            sources = listOf("osm"),
            osm = OsmInfo(id = "way/123", url = "https://www.openstreetmap.org/way/123", area = 52_000.0, filled = emptyList()),
        )
        save(1, oldTown, p)
        val back = store.place(5)!!
        assertEquals("way/123", back.osm!!.id)
        assertEquals(listOf("osm"), back.sources)
    }

    /** A city region: ~70,000 places streamed, staged in batches and swapped in. */
    @Test fun aCityOf70000Places() {
        val n = 70_000
        val city = Bbox(-0.30, 51.40, 0.05, 51.62)
        val lines = (1..n).asSequence().map { i ->
            val lat = 51.40 + (i % 997) * 0.00022
            val lon = -0.30 + (i % 1009) * 0.00034
            ApiJson.encodeToString(
                Place.serializer(),
                Place(
                    id = i.toLong(), name = "Place $i", category = if (i % 3 == 0) "Cafe" else "Shop", lat = lat, lon = lon,
                    address = "$i Example Street, Springfield", reviewCount = i % 500, prominence = (i % 500).toLong(),
                    categories = listOf(if (i % 3 == 0) "Cafe" else "Shop"), description = "Place number $i on the example street",
                    hours = listOf(DayHours("Monday", listOf("9 a.m.–5 p.m."))),
                ),
            )
        }
        val started = System.nanoTime()
        assertEquals(n, store.stage(9, lines))
        store.commit(saved(9, city))
        val saveMs = (System.nanoTime() - started) / 1_000_000
        assertEquals(n, placeCount())
        assertEquals(n, store.savedRegions().single().placeCount)

        val t0 = System.nanoTime()
        val view = store.inBbox(city, null)
        val search = store.search("place 6999", near = LatLon(51.5, -0.12))
        val cats = store.categories()
        val queryMs = (System.nanoTime() - t0) / 1_000_000
        assertEquals(1000, view.places.size)
        assertTrue(view.truncated)
        assertEquals(499L, view.places.first().prominence)
        assertTrue(search.any { it.id == 6999L })
        assertEquals(setOf("Cafe", "Shop"), cats.map { it.name }.toSet())
        println("70,000 places: save $saveMs ms, view + search + categories $queryMs ms")
        assertTrue("saving took $saveMs ms", saveMs < 120_000)
        assertTrue("queries took $queryMs ms", queryMs < 5_000)
    }

    @Test fun normalize() {
        assertEquals("cafe creme", OfflineStore.normalize("Café Crème"))
        assertEquals("strasse", OfflineStore.normalize("STRASSE"))
    }
}
