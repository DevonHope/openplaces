package app.openplaces

import app.openplaces.data.Bbox
import app.openplaces.data.CopySchema
import app.openplaces.data.Grid
import app.openplaces.data.LatLon
import app.openplaces.data.PlaceCopy
import app.openplaces.data.SavedRegion
import app.openplaces.data.SyncLine
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class PlaceCopyTest {
    private lateinit var db: JdbcSqlDb
    private lateinit var copy: PlaceCopy
    private val server = "https://maps.example.org"
    private val now = "2026-12-26T10:00:00Z"
    private val town = Bbox(-0.14, 51.49, -0.10, 51.52)

    @Before fun setUp() {
        db = JdbcSqlDb()
        CopySchema.statements.forEach { db.execute(it) }
        copy = PlaceCopy(db)
    }

    @After fun tearDown() = db.close()

    private fun line(id: Long, n: String, y: Double, x: Double, c: String? = "Cafe", k: List<String> = emptyList(), w: Long = 0, a: String? = null, o: Long? = null) =
        SyncLine(id = id, n = n, c = c, k = k, y = y, x = x, w = w, a = a, o = o)

    @Test fun keepsPlacesAndWhereToGoOn() {
        copy.apply(server, listOf(line(1, "Café Crème", 51.50, -0.12, w = 10, a = "1 Example Street"), line(2, "Old Pier", 51.51, -0.11, "Park", w = 50)), "2", now)
        assertEquals(server to "2", copy.syncState())
        assertEquals(2L, copy.count())
        assertEquals(setOf(1L, 2L), copy.inBbox(town, null).places.map { it.id }.toSet()) // kinds take turns
        assertEquals(listOf(1L), copy.inBbox(town, "Cafe").places.map { it.id })
        assertEquals(listOf(2L), copy.inBbox(town, "Park").places.map { it.id })
        assertEquals(listOf("Park", "Cafe"), copy.categories().map { it.name }.sorted().reversed())
    }

    @Test fun laterLinesWinGoneDeletesAndAReplacementDropsTheOldOne() {
        copy.apply(server, listOf(line(1, "Corner Shop", 51.50, -0.12), line(1024000000001, "Harbour Books", 51.505, -0.125, "Book store")), "1", now)
        // Moved and renamed, then again in the same answer: the last line counts.
        copy.apply(server, listOf(line(1, "Corner Shop", 51.501, -0.121), line(1, "Corner Market", 51.502, -0.122, "Grocery")), "2", now)
        assertEquals("Corner Market", copy.place(1)!!.name)
        assertEquals(51.502, copy.place(1)!!.lat, 1e-9)
        assertEquals(emptyList<Any>(), copy.search("corner shop", null))
        // The listed place replaces its OpenStreetMap-only one.
        copy.apply(server, listOf(line(7, "Harbour Books", 51.505, -0.125, "Book store", o = 1024000000001)), "3", now)
        assertNull(copy.place(1024000000001))
        assertEquals(listOf(7L), copy.search("harbour", null).map { it.id })
        copy.apply(server, listOf(SyncLine(id = 1, gone = true)), "4", now)
        assertNull(copy.place(1))
        assertEquals(1L, copy.count())
        assertEquals(listOf("Book store"), copy.categories().map { it.name })
    }

    @Test fun searchIgnoresAccentsAndCaseTakesTheLastWordAsABeginningAndIsNearestFirst() {
        copy.apply(server, listOf(
            line(1, "Café Crème", 51.50, -0.12, k = listOf("Coffee shop"), a = "1 Example Street"),
            line(2, "Cafe North", 52.50, -0.12),
            line(3, "Springfield Bakery", 51.51, -0.11, "Bakery", a = "3 Example Street"),
        ), "1", now)
        assertEquals(listOf(1L, 2L), copy.search("CAFE", LatLon(51.5, -0.12)).map { it.id })
        assertEquals(listOf(2L, 1L), copy.search("cafe", LatLon(52.6, -0.12)).map { it.id })
        assertEquals(listOf(1L), copy.search("café cr", null).map { it.id })
        assertEquals(listOf(1L), copy.search("coffee", null).map { it.id }) // a further kind
        assertEquals(listOf(1L, 3L), copy.search("example str", LatLon(51.5, -0.12)).map { it.id }) // the address
        assertEquals(emptyList<Any>(), copy.search("  ", null))
    }

    @Test fun detailsShowWhatIsKnown() {
        val hours = listOf(JsonArray(listOf(JsonPrimitive(1), JsonPrimitive("9 a.m.–5 p.m."))), JsonArray(listOf(JsonPrimitive(7), JsonPrimitive("Closed"))))
        copy.apply(server, listOf(SyncLine(id = 5, n = "Example Café", c = "Cafe", k = listOf("Coffee shop"), y = 51.5, x = -0.12, r = 4.5, v = 120, p = "$$", w = 120, t = "+44 20 7946 0000", u = "https://cafe.example.org", h = hours)), "1", now)
        val p = copy.place(5)!!
        assertEquals("Cafe", p.category)
        assertEquals(listOf("Coffee shop"), p.categories)
        assertEquals(4.5, p.rating!!, 1e-9)
        assertEquals(120, p.reviewCount)
        assertEquals("https://cafe.example.org", p.website)
        assertEquals(listOf("Monday", "Sunday"), p.hours.map { it.day })
        assertEquals(listOf("9 a.m.–5 p.m."), p.hours.first().hours)
    }

    @Test fun clearingTheCopyKeepsTheSavedMaps() {
        copy.saveRegion(SavedRegion(3, "Springfield", town, now, 9, 1000, null, "https://tiles.example.org/style.json"))
        copy.apply(server, listOf(line(1, "Corner Shop", 51.50, -0.12)), "1", now)
        copy.clearCopy()
        assertEquals(0L, copy.count())
        assertEquals(null to null, copy.syncState())
        assertEquals(listOf("Springfield"), copy.savedRegions().map { it.name })
        copy.apply(server, listOf(line(1, "Corner Shop", 51.50, -0.12)), "1", now)
        assertEquals(1L, copy.count())
    }

    @Test fun keysOfOneCellNeverCollide() {
        // The same low bits in one cell: the second goes to the next free key.
        val a = line(1, "One", 51.5001, -0.1201)
        val b = line(1 + (1L shl Grid.LOW), "Two", 51.5002, -0.1202)
        copy.apply(server, listOf(a, b), "1", now)
        assertEquals(setOf(a.id, b.id), copy.inBbox(town, null).places.map { it.id }.toSet())
    }

    @Test fun rangesCoverTheBox() {
        val box = Bbox(-0.3, 51.3, 0.1, 51.7)
        val ranges = Grid.ranges(box, 48)
        assertTrue(ranges.size <= 48)
        for (lat in listOf(51.3, 51.5, 51.7)) for (lon in listOf(-0.3, -0.1, 0.1)) {
            val k = Grid.key(lat, lon, 12345)
            assertTrue("$lat,$lon", ranges.any { k in it })
        }
    }

    @Test fun anOldDatabaseKeepsItsSavedMapsAndDropsItsPlaces() {
        val old = JdbcSqlDb()
        old.execute("CREATE TABLE places(id INTEGER PRIMARY KEY, name TEXT NOT NULL, json TEXT NOT NULL)")
        old.execute("CREATE TABLE region_places(region_id INTEGER NOT NULL, place_id INTEGER NOT NULL)")
        old.execute(
            """CREATE TABLE regions(id INTEGER PRIMARY KEY, name TEXT NOT NULL,
            min_lon REAL NOT NULL, min_lat REAL NOT NULL, max_lon REAL NOT NULL, max_lat REAL NOT NULL,
            place_count INTEGER NOT NULL, saved_at TEXT NOT NULL, map_region_id INTEGER, map_bytes INTEGER NOT NULL DEFAULT 0,
            server_finished_at TEXT, style_url TEXT)""",
        )
        old.execute("INSERT INTO regions VALUES (1, 'Old Town', 0, 0, 1, 1, 812, '2026-12-01T00:00:00Z', 5, 2048, NULL, 'https://tiles.example.org/style.json')")
        old.execute("INSERT INTO places VALUES (1, 'Old Place', '{}')")
        CopySchema.upgrade(3).forEach { old.execute(it) }
        CopySchema.statements.forEach { old.execute(it) }
        val c = PlaceCopy(old)
        val r = c.savedRegions().single()
        assertEquals("Old Town", r.name)
        assertEquals(5L, r.mapRegionId)
        assertEquals(2048L, r.mapBytes)
        assertEquals(0L, c.count())
        assertNull(c.place(1))
        old.close()
    }
}
