package app.openplaces.data

import java.text.Normalizer
import java.util.Locale
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min

/**
 * The few SQLite operations the copy needs. On the phone this wraps android.database.sqlite;
 * the unit tests run the same SQL on desktop SQLite through JDBC. Query arguments are bound as
 * text, as Android's rawQuery does, so numbers in queries are written into the SQL instead.
 */
interface SqlDb {
    fun execute(sql: String, vararg args: Any?)
    fun <T> query(sql: String, vararg args: Any?, row: (SqlRow) -> T): List<T>
    fun <T> transaction(block: () -> T): T
}

interface SqlRow {
    fun string(i: Int): String?
    fun long(i: Int): Long?
    fun double(i: Int): Double?
}

/** A region whose map is saved on the phone (MapLibre's offline tiles). */
data class SavedRegion(
    val id: Long,
    val name: String,
    val bbox: Bbox,
    val savedAt: String,
    /** MapLibre's offline region holding the map tiles. */
    val mapRegionId: Long?,
    val mapBytes: Long,
    /** The server's `finishedAt` when the map was saved. */
    val serverFinishedAt: String?,
    /** The map style the tiles were saved with. */
    val styleUrl: String? = null,
)

/**
 * Where a place sits, as one number: the cell of a grid of 1/64° (about 1.7 km) in Z order,
 * then 21 bits that tell places of one cell apart. A cell at any coarser level is one
 * contiguous range of keys, so an area is a few ranges of the table's own key.
 */
object Grid {
    const val PER_DEGREE = 64
    const val LOW = 21
    private const val MASK = (1L shl LOW) - 1

    fun xi(lon: Double) = floor((lon + 180) * PER_DEGREE).toInt().coerceIn(0, 360 * PER_DEGREE - 1)
    fun yi(lat: Double) = floor((lat + 90) * PER_DEGREE).toInt().coerceIn(0, 180 * PER_DEGREE - 1)

    fun morton(x: Int, y: Int): Long {
        var m = 0L
        for (b in 0 until 15) {
            m = m or (((x shr b) and 1).toLong() shl (2 * b)) or (((y shr b) and 1).toLong() shl (2 * b + 1))
        }
        return m
    }

    /** The first key a place at [lat], [lon] with id [id] tries. */
    fun key(lat: Double, lon: Double, id: Long): Long = (morton(xi(lon), yi(lat)) shl LOW) or (id and MASK)

    /** The next key to try in the same cell when [key] is taken. */
    fun next(key: Long): Long = (key and MASK.inv()) or ((key + 1) and MASK)

    /** The middle of the cell a key is in: (lat, lon), to 1/128°. */
    fun middle(key: Long): Pair<Double, Double> {
        val m = key shr LOW
        var x = 0; var y = 0
        for (b in 0 until 15) {
            x = x or (((m shr (2 * b)) and 1).toInt() shl b)
            y = y or (((m shr (2 * b + 1)) and 1).toInt() shl b)
        }
        return ((y + 0.5) / PER_DEGREE - 90) to ((x + 0.5) / PER_DEGREE - 180)
    }

    /** Places are counted by cells of 1/4°: row × 1440 + column. */
    const val COUNT_COLUMNS = 1440

    /** The 1/4° cell a key is in. */
    fun countCell(key: Long): Long {
        val m = key shr LOW
        var x = 0; var y = 0
        for (b in 0 until 15) {
            x = x or (((m shr (2 * b)) and 1).toInt() shl b)
            y = y or (((m shr (2 * b + 1)) and 1).toInt() shl b)
        }
        return (y / 16).toLong() * COUNT_COLUMNS + x / 16
    }

    /** The key ranges of the cells (as coarse as needed to stay within [maxCells]) that cover [b]. */
    fun ranges(b: Bbox, maxCells: Int): List<LongRange> {
        val x0 = xi(b.minLon); val x1 = xi(b.maxLon); val y0 = yi(b.minLat); val y1 = yi(b.maxLat)
        var s = 0
        while (s < 15 && ((x1 shr s) - (x0 shr s) + 1).toLong() * ((y1 shr s) - (y0 shr s) + 1) > maxCells) s++
        val cells = ArrayList<Long>()
        for (cx in (x0 shr s)..(x1 shr s)) for (cy in (y0 shr s)..(y1 shr s)) cells += morton(cx, cy)
        cells.sort()
        val out = ArrayList<LongRange>()
        var lo = -1L; var hi = -1L
        for (c in cells) {
            if (lo >= 0 && c == hi + 1) { hi = c; continue }
            if (lo >= 0) out += span(lo, hi, s)
            lo = c; hi = c
        }
        if (lo >= 0) out += span(lo, hi, s)
        return out
    }

    private fun span(lo: Long, hi: Long, s: Int) = (lo shl (2 * s) shl LOW)..(((hi + 1) shl (2 * s) shl LOW) - 1)
}

/** One line of `/sync` (docs/API.md): a place, `gone`, or the last line with `after`. */
@kotlinx.serialization.Serializable
data class SyncLine(
    val id: Long? = null,
    val n: String? = null,
    val c: String? = null,
    val k: List<String> = emptyList(),
    val y: Double? = null,
    val x: Double? = null,
    val a: String? = null,
    val r: Double? = null,
    val v: Int = 0,
    val p: String? = null,
    val w: Long = 0,
    val o: Long? = null,
    val t: String? = null,
    val u: String? = null,
    val h: List<kotlinx.serialization.json.JsonArray> = emptyList(),
    val gone: Boolean = false,
    val after: String? = null,
    val more: Boolean = false,
)

object CopySchema {
    const val VERSION = 4

    val statements = listOf(
        // k: Grid key. y, x: microdegrees. w: prominence. ki: main kind. c: all kinds, the main one
        // first, separated by "|". r: rating × 10. h: opening hours as the server's JSON.
        """CREATE TABLE IF NOT EXISTS places(k INTEGER PRIMARY KEY, id INTEGER NOT NULL UNIQUE,
            y INTEGER NOT NULL, x INTEGER NOT NULL, w INTEGER NOT NULL, ki INTEGER,
            n TEXT NOT NULL, c TEXT, a TEXT, r INTEGER, v INTEGER, p TEXT, o INTEGER, t TEXT, u TEXT, h TEXT)""",
        // Best known first in any area, without reading the table (both cover what they filter on).
        "CREATE INDEX IF NOT EXISTS places_w ON places(w, y, x, ki)",
        "CREATE INDEX IF NOT EXISTS places_kw ON places(ki, w, y, x)",
        // Names, kinds and addresses; read from places (external content), so stored once.
        "CREATE VIRTUAL TABLE IF NOT EXISTS words USING fts4(content=\"places\", n, c, a, tokenize=unicode61)",
        // Merges its pieces a little on every write, so it stays quick without a long optimize.
        "INSERT INTO words(words) VALUES ('automerge=8')",
        "CREATE TABLE IF NOT EXISTS kinds(id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, n INTEGER NOT NULL DEFAULT 0)",
        "CREATE TABLE IF NOT EXISTS cells(cell INTEGER PRIMARY KEY, n INTEGER NOT NULL)",
        "CREATE TABLE IF NOT EXISTS sync(one INTEGER PRIMARY KEY CHECK (one = 1), server TEXT, after TEXT, synced_at TEXT)",
        """CREATE TABLE IF NOT EXISTS regions(id INTEGER PRIMARY KEY, name TEXT NOT NULL,
            min_lon REAL NOT NULL, min_lat REAL NOT NULL, max_lon REAL NOT NULL, max_lat REAL NOT NULL,
            saved_at TEXT NOT NULL, map_region_id INTEGER, map_bytes INTEGER NOT NULL DEFAULT 0,
            server_finished_at TEXT, style_url TEXT)""",
    )

    /**
     * From an older app: the places saved by region go (the copy brings them back); the saved
     * maps stay.
     */
    fun upgrade(from: Int): List<String> = buildList {
        if (from < 2) add("ALTER TABLE regions ADD COLUMN style_url TEXT")
        if (from < 4) {
            for (t in listOf("places", "place_categories", "region_places", "staging_places", "staging_categories")) add("DROP TABLE IF EXISTS $t")
            add("ALTER TABLE regions RENAME TO old_regions")
            addAll(statements)
            add(
                """INSERT INTO regions(id, name, min_lon, min_lat, max_lon, max_lat, saved_at, map_region_id, map_bytes, server_finished_at, style_url)
                   SELECT id, name, min_lon, min_lat, max_lon, max_lat, saved_at, map_region_id, map_bytes, server_finished_at, style_url FROM old_regions""",
            )
            add("DROP TABLE old_regions")
        }
    }
}

/**
 * The phone's copy of every place the server knows (`/sync`), and the regions whose maps are
 * saved. Answers the map, search, details and kinds when the server can't be reached. Built
 * for millions of places: an area is read through the Grid key or the prominence index,
 * whichever reads less; words go through full-text search.
 */
class PlaceCopy(private val db: SqlDb) {
    /** Places per 1/4° cell, for choosing how to read an area. Replaced whole after each change. */
    @Volatile private var counts: Map<Long, Int>? = null
    @Volatile private var kindIds: Map<String, Long>? = null

    // ---- the copy

    fun syncState(): Pair<String?, String?> =
        db.query("SELECT server, after FROM sync WHERE one = 1") { it.string(0) to it.string(1) }.firstOrNull() ?: (null to null)

    fun syncedAt(): String? = db.query("SELECT synced_at FROM sync WHERE one = 1") { it.string(0) }.firstOrNull()

    /** How many places the copy holds. */
    fun count(): Long = cellCounts().values.sumOf { it.toLong() }

    /**
     * One answer of `/sync`, in one transaction with where to go on, so a copy cut short anywhere
     * goes on from the last answer it kept. Later lines win.
     */
    fun apply(server: String, lines: List<SyncLine>, after: String, now: String, wanted: () -> Boolean = { true }) {
        db.transaction {
            // Checked inside the write: a sign-out or another server first changes the settings,
            // then clears the copy in its own write, so nothing of the old server comes after it.
            if (!wanted()) throw PlaceSync.NotWanted()
            val cellDelta = HashMap<Long, Int>()
            val kindDelta = HashMap<Long, Int>()
            fun drop(id: Long) {
                val old = db.query("SELECT k, ki FROM places WHERE id = $id") { it.long(0)!! to it.long(1) }.firstOrNull() ?: return
                db.execute("DELETE FROM words WHERE docid = ${old.first}")
                db.execute("DELETE FROM places WHERE k = ${old.first}")
                cellDelta.merge(Grid.countCell(old.first), -1, Int::plus)
                old.second?.let { kindDelta.merge(it, -1, Int::plus) }
            }
            for (l in lines) {
                val id = l.id ?: continue
                drop(id)
                if (l.gone) continue
                // A listed place replaces the OpenStreetMap-only one it came from.
                l.o?.let { drop(it) }
                val lat = l.y ?: continue
                val lon = l.x ?: continue
                var key = Grid.key(lat, lon, id)
                while (db.query("SELECT 1 FROM places WHERE k = $key") { 1 }.isNotEmpty()) key = Grid.next(key)
                val kinds = (listOfNotNull(l.c) + l.k).filter { it.isNotBlank() }.distinct()
                val ki = kinds.firstOrNull()?.let { kindId(it) }
                db.execute(
                    "INSERT INTO places(k, id, y, x, w, ki, n, c, a, r, v, p, o, t, u, h) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                    key, id, micro(lat), micro(lon), l.w, ki, l.n.orEmpty(), kinds.joinToString("|").ifEmpty { null }, l.a,
                    l.r?.let { Math.round(it * 10) }, l.v.takeIf { it > 0 }, l.p, l.o, l.t, l.u,
                    l.h.takeIf { it.isNotEmpty() }?.let { ApiJson.encodeToString(HOURS, it) },
                )
                db.execute("INSERT INTO words(docid, n, c, a) VALUES (?,?,?,?)", key, l.n.orEmpty(), kinds.joinToString("|").ifEmpty { null }, l.a)
                cellDelta.merge(Grid.countCell(key), 1, Int::plus)
                ki?.let { kindDelta.merge(it, 1, Int::plus) }
            }
            for ((cell, d) in cellDelta) if (d != 0) {
                db.execute("INSERT OR IGNORE INTO cells(cell, n) VALUES ($cell, 0)")
                db.execute("UPDATE cells SET n = n + ($d) WHERE cell = $cell")
            }
            for ((kind, d) in kindDelta) if (d != 0) db.execute("UPDATE kinds SET n = n + ($d) WHERE id = $kind")
            db.execute("DELETE FROM cells WHERE n <= 0")
            db.execute("INSERT OR REPLACE INTO sync(one, server, after, synced_at) VALUES (1, ?, ?, ?)", server, after, now)
            counts = null
        }
    }

    /**
     * The places go, and where to go on (the next sync starts from the beginning); the space is
     * given back to the phone. Saved maps stay.
     */
    fun clearCopy() {
        db.transaction {
            for (t in listOf("words", "places", "kinds", "cells")) db.execute("DROP TABLE IF EXISTS $t")
            db.execute("DELETE FROM sync")
            CopySchema.statements.forEach { db.execute(it) }
        }
        counts = null
        kindIds = null
        // Gives the space back; if another reader holds the database right now, the next clear does.
        runCatching { db.execute("VACUUM") }
    }

    // ---- saved maps

    fun saveRegion(r: SavedRegion) = db.execute(
        """INSERT OR REPLACE INTO regions(id, name, min_lon, min_lat, max_lon, max_lat, saved_at, map_region_id, map_bytes, server_finished_at, style_url)
           VALUES (?,?,?,?,?,?,?,?,?,?,?)""",
        r.id, r.name, r.bbox.minLon, r.bbox.minLat, r.bbox.maxLon, r.bbox.maxLat, r.savedAt, r.mapRegionId, r.mapBytes, r.serverFinishedAt, r.styleUrl,
    )

    /** Forgets a saved map. Returns its MapLibre region id, for the caller to delete. */
    fun removeRegion(regionId: Long): Long? = db.transaction {
        val map = db.query("SELECT map_region_id FROM regions WHERE id = $regionId") { it.long(0) }.firstOrNull()
        db.execute("DELETE FROM regions WHERE id = $regionId")
        map
    }

    /** Sign-out: every saved map is forgotten. Returns the MapLibre region ids to delete. */
    fun clearRegions(): List<Long> = db.transaction {
        val maps = mapRegionIds().toList()
        db.execute("DELETE FROM regions")
        maps
    }

    fun mapRegionIds(): Set<Long> = db.query("SELECT map_region_id FROM regions WHERE map_region_id IS NOT NULL") { it.long(0)!! }.toSet()

    fun savedRegions(): List<SavedRegion> = db.query(
        "SELECT id, name, min_lon, min_lat, max_lon, max_lat, saved_at, map_region_id, map_bytes, server_finished_at, style_url FROM regions ORDER BY saved_at DESC",
    ) { r ->
        SavedRegion(
            r.long(0)!!, r.string(1)!!, Bbox(r.double(2)!!, r.double(3)!!, r.double(4)!!, r.double(5)!!),
            r.string(6)!!, r.long(7), r.long(8) ?: 0, r.string(9), r.string(10),
        )
    }

    // ---- the API's read endpoints, answered from the phone

    /**
     * As the server: with a kind simply by prominence; without one, the best known of every
     * kind take turns (PlaceMix), chosen from the best-known 5 × limit. An area is read either
     * cell by cell (all its places) or down the prominence index (until enough are in it),
     * whichever reads fewer rows by the counts.
     */
    fun inBbox(bbox: Bbox, category: String?, limit: Int = 1000): PlacesResponse {
        val n = limit.coerceIn(1, 1000)
        val pool = if (category != null) n + 1 else PlaceMix.pool(n)
        val ki = if (category != null) kindIds()[category] ?: return PlacesResponse(emptyList()) else null
        val box = "y BETWEEN ${micro(bbox.minLat)} AND ${micro(bbox.maxLat)} AND x BETWEEN ${micro(bbox.minLon)} AND ${micro(bbox.maxLon)}"
        val kind = if (ki != null) " AND ki = $ki" else ""
        val all = count().coerceAtLeast(1)
        val inView = estimate(bbox).coerceAtLeast(1.0)
        val byCells = inView <= pool.toDouble() * all / inView
        // Candidates as (key, kind) only: the rows are read for the chosen few.
        val candidates = if (byCells) {
            // "+ki": the kind must not tempt SQLite away from the key ranges.
            val parts = Grid.ranges(bbox, MAX_CELLS).joinToString(" UNION ALL ") {
                "SELECT k, w, ki FROM places WHERE k BETWEEN ${it.first} AND ${it.last} AND $box${if (ki != null) " AND +ki = $ki" else ""}"
            }
            db.query("SELECT k, ki FROM ($parts) ORDER BY w DESC, k LIMIT $pool") { it.long(0)!! to it.long(1) }
        } else {
            val index = if (ki != null) "places_kw" else "places_w"
            db.query("SELECT k, ki FROM places INDEXED BY $index WHERE $box$kind ORDER BY w DESC, k LIMIT $pool") { it.long(0)!! to it.long(1) }
        }
        val names = kindIds().entries.associate { (name, id) -> id to name }
        val chosen = if (category != null) candidates.take(n) else PlaceMix.mix(candidates, n) { c -> c.second?.let { names[it] } }
        val byKey = rows(chosen.map { it.first }).associateBy { it.first }
        return PlacesResponse(chosen.mapNotNull { byKey[it.first]?.second }, truncated = candidates.size > n)
    }

    /**
     * Every word must be in the name, kinds or address (accents and case ignored), the last one
     * as a beginning. Nearest first: the search looks in ever larger areas around [near] until
     * it has a pool of [POOL], then sorts those by distance.
     */
    fun search(query: String, near: LatLon?, limit: Int = 20): List<PlaceSummary> {
        val match = matchQuery(query) ?: return emptyList()
        val n = limit.coerceIn(1, 100)
        if (near == null) {
            val keys = db.query("SELECT docid FROM words WHERE words MATCH ? LIMIT ${maxOf(3 * n, POOL)}", match) { it.long(0)!! }
            return summaries(keys).sortedByDescending { it.prominence ?: 0 }.take(n)
        }
        val found = LinkedHashSet<Long>()
        for (r in RADII) {
            val box = Bbox(near.lon - r / cosLat(near.lat), near.lat - r, near.lon + r / cosLat(near.lat), near.lat + r)
            // One key range a round: every full-text query reads the words' whole lists, so few rounds.
            val ranges = if (r >= 90.0) listOf(Long.MIN_VALUE..Long.MAX_VALUE) else Grid.ranges(box, 1)
            for (range in ranges) {
                found += db.query("SELECT docid FROM words WHERE words MATCH ? AND docid BETWEEN ${range.first} AND ${range.last} LIMIT $SCAN", match) { it.long(0)!! }
            }
            if (found.size >= POOL) break
        }
        fun d2(lat: Double, lon: Double): Double {
            val dx = (lon - near.lon) * cosLat(near.lat); val dy = lat - near.lat
            return dx * dx + dy * dy
        }
        fun d2(p: PlaceSummary) = d2(p.lat, p.lon)
        // The key says the cell: the nearest cells' places are read, then sorted exactly.
        val nearest = found.sortedBy { k -> Grid.middle(k).let { (lat, lon) -> d2(lat, lon) } }.take(maxOf(3 * n, POOL))
        return summaries(nearest).sortedWith(compareBy<PlaceSummary> { d2(it) }.thenByDescending { it.prominence ?: 0 }).take(n)
    }

    /** What the copy knows of a place (no reviews, photos or description: those need the server). */
    fun place(id: Long): Place? = db.query("SELECT $COLS, t, u, h FROM places WHERE id = $id") { r ->
        val kinds = r.string(2)?.split('|').orEmpty()
        Place(
            id = r.long(0)!!, name = r.string(1)!!, category = kinds.firstOrNull(), categories = kinds.drop(1),
            lat = r.long(3)!! / 1e6, lon = r.long(4)!! / 1e6, address = r.string(5), rating = r.long(6)?.let { it / 10.0 },
            reviewCount = (r.long(7) ?: 0).toInt(), priceRange = r.string(8), prominence = r.long(9), osmPlaceId = r.long(10),
            phone = r.string(11), website = r.string(12), hours = r.string(13)?.let { hours(it) }.orEmpty(),
        )
    }.firstOrNull()

    fun categories(limit: Int = 30): List<Category> =
        db.query("SELECT name, n FROM kinds WHERE n > 0 ORDER BY n DESC, name LIMIT ${limit.coerceIn(1, 100)}") {
            Category(it.string(0)!!, (it.long(1) ?: 0).toInt())
        }

    // ---- inside

    private fun summaries(keys: List<Long>): List<PlaceSummary> = rows(keys).map { it.second }

    /** The places of [keys], with their keys. */
    private fun rows(keys: List<Long>): List<Pair<Long, PlaceSummary>> {
        if (keys.isEmpty()) return emptyList()
        return keys.chunked(2000).flatMap { part ->
            db.query("SELECT $COLS, k FROM places WHERE k IN (${part.joinToString(",")})") { r ->
                r.long(11)!! to PlaceSummary(
                    id = r.long(0)!!, name = r.string(1)!!, category = r.string(2)?.substringBefore('|'),
                    lat = r.long(3)!! / 1e6, lon = r.long(4)!! / 1e6, address = r.string(5), rating = r.long(6)?.let { it / 10.0 },
                    reviewCount = (r.long(7) ?: 0).toInt(), priceRange = r.string(8), prominence = r.long(9), osmPlaceId = r.long(10),
                )
            }
        }
    }

    /** Places in [b] by the counts, each 1/4° cell counted by how much of it [b] covers. */
    private fun estimate(b: Bbox): Double {
        val c = cellCounts()
        if (c.isEmpty()) return 0.0
        val cx0 = Grid.xi(b.minLon) / 16; val cx1 = Grid.xi(b.maxLon) / 16
        val cy0 = Grid.yi(b.minLat) / 16; val cy1 = Grid.yi(b.maxLat) / 16
        fun share(cx: Int, cy: Int): Double {
            val lon = cx * 0.25 - 180; val lat = cy * 0.25 - 90
            val fx = (min(lon + 0.25, b.maxLon) - max(lon, b.minLon)) / 0.25
            val fy = (min(lat + 0.25, b.maxLat) - max(lat, b.minLat)) / 0.25
            return fx.coerceIn(0.0, 1.0) * fy.coerceIn(0.0, 1.0)
        }
        var sum = 0.0
        if ((cx1 - cx0 + 1).toLong() * (cy1 - cy0 + 1) <= c.size) {
            for (cy in cy0..cy1) for (cx in cx0..cx1) c[cy.toLong() * Grid.COUNT_COLUMNS + cx]?.let { sum += it * share(cx, cy) }
        } else {
            for ((cell, n) in c) {
                val cx = (cell % Grid.COUNT_COLUMNS).toInt(); val cy = (cell / Grid.COUNT_COLUMNS).toInt()
                if (cx in cx0..cx1 && cy in cy0..cy1) sum += n * share(cx, cy)
            }
        }
        return sum
    }

    private fun cellCounts(): Map<Long, Int> = counts
        ?: db.query("SELECT cell, n FROM cells") { it.long(0)!! to (it.long(1) ?: 0).toInt() }.toMap().also { counts = it }

    private fun kindIds(): Map<String, Long> = kindIds
        ?: db.query("SELECT name, id FROM kinds") { it.string(0)!! to it.long(1)!! }.toMap().also { kindIds = it }

    private fun kindId(name: String): Long {
        kindIds()[name]?.let { return it }
        db.execute("INSERT OR IGNORE INTO kinds(name, n) VALUES (?, 0)", name)
        val id = db.query("SELECT id FROM kinds WHERE name = ?", name) { it.long(0)!! }.first()
        kindIds = kindIds().plus(name to id)
        return id
    }

    companion object {
        private const val COLS = "id, n, c, y, x, a, r, v, p, w, o"
        private const val MAX_CELLS = 48
        /** How many places a search sorts by distance; enough that the nearest are among them. */
        const val POOL = 200
        private const val SCAN = 20000
        /** Half sides of the areas a search looks in, in degrees of latitude. */
        private val RADII = listOf(0.2, 3.0, 90.0)
        private val HOURS = kotlinx.serialization.builtins.ListSerializer(kotlinx.serialization.json.JsonArray.serializer())
        private val DAYS = listOf("Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday")

        fun micro(deg: Double): Long = Math.round(deg * 1e6)

        private fun cosLat(lat: Double) = cos(Math.toRadians(lat)).coerceAtLeast(0.05)

        /** Lower case without accents, so "cafe" finds "Café". */
        fun normalize(s: String): String =
            Normalizer.normalize(s, Normalizer.Form.NFD).replace(Regex("\\p{Mn}+"), "").lowercase(Locale.ROOT)

        /** The full-text query for what was typed: every word, the last as a beginning. Null if nothing to look for. */
        fun matchQuery(typed: String): String? {
            val words = normalize(typed).split(Regex("[^\\p{L}\\p{N}]+")).filter { it.isNotEmpty() }.take(8)
            if (words.isEmpty()) return null
            return words.mapIndexed { i, w -> if (i == words.lastIndex && w.length >= 2) "$w*" else w }.joinToString(" ")
        }

        /** `[[1, "9 a.m.–5 p.m."], …]` as the app's opening hours, Monday first. */
        fun hours(json: String): List<DayHours> = runCatching {
            ApiJson.decodeFromString(HOURS, json).mapNotNull { a ->
                val day = a.getOrNull(0)?.let { (it as? kotlinx.serialization.json.JsonPrimitive)?.content?.toIntOrNull() } ?: return@mapNotNull null
                val text = (a.getOrNull(1) as? kotlinx.serialization.json.JsonPrimitive)?.content ?: return@mapNotNull null
                DAYS.getOrNull(day - 1)?.let { day to DayHours(it, listOf(text)) }
            }.groupBy({ it.first }, { it.second }).toSortedMap().map { (_, v) -> DayHours(v.first().day, v.flatMap { it.hours }) }
        }.getOrDefault(emptyList())
    }
}
