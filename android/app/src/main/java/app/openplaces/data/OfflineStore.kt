package app.openplaces.data

import kotlinx.serialization.SerializationException
import java.text.Normalizer
import java.util.Locale

/**
 * The few SQLite operations the offline store needs. On the phone this wraps
 * android.database.sqlite; the unit tests run the same SQL on desktop SQLite through JDBC.
 * Query arguments are bound as text, as Android's rawQuery does.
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

/** A region saved on the phone. */
data class SavedRegion(
    val id: Long,
    val name: String,
    val bbox: Bbox,
    val placeCount: Int,
    val savedAt: String,
    /** MapLibre's offline region holding the map tiles, if any. */
    val mapRegionId: Long?,
    val mapBytes: Long,
    /** The server's `finishedAt` when this copy was taken (null: saved before it finished). */
    val serverFinishedAt: String?,
    /** The map style the tiles were saved with (null: saved by app 0.2, before this was kept). */
    val styleUrl: String? = null,
)

object OfflineSchema {
    const val VERSION = 3

    private const val PLACE_COLUMNS = """
        id INTEGER NOT NULL, name TEXT NOT NULL, category TEXT, lat REAL NOT NULL, lon REAL NOT NULL,
        address TEXT, rating REAL, review_count INTEGER NOT NULL DEFAULT 0, price_range TEXT,
        thumbnail TEXT, search_text TEXT NOT NULL, json TEXT NOT NULL,
        prominence INTEGER NOT NULL DEFAULT 0, osm_place_id INTEGER"""

    val statements = listOf(
        "CREATE TABLE IF NOT EXISTS places($PLACE_COLUMNS, PRIMARY KEY(id))",
        "CREATE INDEX IF NOT EXISTS places_lat_lon ON places(lat, lon)",
        "CREATE INDEX IF NOT EXISTS places_prominence ON places(prominence)",
        "CREATE INDEX IF NOT EXISTS places_osm_place_id ON places(osm_place_id)",
        "CREATE TABLE IF NOT EXISTS place_categories(place_id INTEGER NOT NULL, name TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY(place_id, name))",
        "CREATE INDEX IF NOT EXISTS place_categories_name ON place_categories(name)",
        "CREATE TABLE IF NOT EXISTS region_places(region_id INTEGER NOT NULL, place_id INTEGER NOT NULL, PRIMARY KEY(region_id, place_id))",
        "CREATE INDEX IF NOT EXISTS region_places_place ON region_places(place_id)",
        """CREATE TABLE IF NOT EXISTS regions(id INTEGER PRIMARY KEY, name TEXT NOT NULL,
            min_lon REAL NOT NULL, min_lat REAL NOT NULL, max_lon REAL NOT NULL, max_lat REAL NOT NULL,
            place_count INTEGER NOT NULL, saved_at TEXT NOT NULL, map_region_id INTEGER, map_bytes INTEGER NOT NULL DEFAULT 0,
            server_finished_at TEXT, style_url TEXT)""",
        // A save is written here first, then swapped in by one transaction (commit), so an
        // interrupted save never leaves a half-replaced copy.
        "CREATE TABLE IF NOT EXISTS staging_places(region_id INTEGER NOT NULL, $PLACE_COLUMNS, PRIMARY KEY(region_id, id))",
        "CREATE TABLE IF NOT EXISTS staging_categories(region_id INTEGER NOT NULL, place_id INTEGER NOT NULL, name TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY(region_id, place_id, name))",
    )

    /** Brings a database made by an older app version up to [VERSION]. */
    fun upgrade(from: Int): List<String> = buildList {
        if (from < 2) add("ALTER TABLE regions ADD COLUMN style_url TEXT")
        if (from < 3) {
            for (t in listOf("places", "staging_places")) {
                add("ALTER TABLE $t ADD COLUMN prominence INTEGER NOT NULL DEFAULT 0")
                add("ALTER TABLE $t ADD COLUMN osm_place_id INTEGER")
            }
            // Until the region is updated, rank as before.
            add("UPDATE places SET prominence = review_count")
        }
    }
}

/**
 * Places of saved regions, for when the server can't be reached. A place belongs to every
 * saved region that covers it and is deleted only when none does.
 */
class OfflineStore(private val db: SqlDb) {
    private val cols = "id, name, category, lat, lon, address, rating, review_count, price_range, thumbnail, search_text, json, prominence, osm_place_id"

    /** Drops what an interrupted save left behind. Call at start-up. */
    fun discardUnfinishedSaves() = db.transaction {
        db.execute("DELETE FROM staging_places")
        db.execute("DELETE FROM staging_categories")
    }

    fun discardStaging(regionId: Long) = db.transaction {
        db.execute("DELETE FROM staging_places WHERE region_id = ?", regionId)
        db.execute("DELETE FROM staging_categories WHERE region_id = ?", regionId)
    }

    /**
     * Reads NDJSON (one full Place per line) into the staging area for [regionId], in
     * transactions of [batchSize]. A repeated id keeps its last line. A line that isn't a
     * Place means a broken download: it throws, and the caller discards the staging area.
     * Returns the number of distinct places staged.
     */
    fun stage(regionId: Long, lines: Sequence<String>, batchSize: Int = 500, onProgress: (Int) -> Unit = {}): Int {
        discardStaging(regionId)
        val batch = ArrayList<Place>(batchSize)
        var read = 0
        fun flush() {
            if (batch.isEmpty()) return
            db.transaction {
                for (p in batch) {
                    db.execute(
                        "INSERT OR REPLACE INTO staging_places(region_id, $cols) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                        regionId, p.id, p.name, p.category, p.lat, p.lon, p.address, p.rating, p.reviewCount.toLong(),
                        p.priceRange, p.thumbnail, searchText(p), ApiJson.encodeToString(Place.serializer(), p),
                        p.rank, p.osmPlaceId,
                    )
                    db.execute("DELETE FROM staging_categories WHERE region_id = ? AND place_id = ?", regionId, p.id)
                    for (c in (listOfNotNull(p.category) + p.categories).filter { it.isNotBlank() }.distinctBy { it.lowercase(Locale.ROOT) }) {
                        db.execute("INSERT OR IGNORE INTO staging_categories(region_id, place_id, name) VALUES (?,?,?)", regionId, p.id, c)
                    }
                }
            }
            read += batch.size
            batch.clear()
            onProgress(read)
        }
        for (line in lines) {
            if (line.isBlank()) continue
            val place = try {
                ApiJson.decodeFromString(Place.serializer(), line)
            } catch (e: SerializationException) {
                throw ApiException.BadResponse(e)
            } catch (e: IllegalArgumentException) {
                throw ApiException.BadResponse(e)
            }
            batch += place
            if (batch.size >= batchSize) flush()
        }
        flush()
        return db.query("SELECT COUNT(*) FROM staging_places WHERE region_id = ?", regionId) { it.long(0) ?: 0 }.first().toInt()
    }

    /**
     * Swaps the staged copy of [region] in, in one transaction. Returns the MapLibre region id
     * of the copy it replaced (for the caller to delete), or null.
     */
    fun commit(region: SavedRegion): Long? = db.transaction {
        val previous = mapRegionOf(region.id)
        val id = region.id
        db.execute("DELETE FROM region_places WHERE region_id = ?", id)
        db.execute("INSERT OR REPLACE INTO places($cols) SELECT $cols FROM staging_places WHERE region_id = ?", id)
        db.execute("DELETE FROM place_categories WHERE place_id IN (SELECT id FROM staging_places WHERE region_id = ?)", id)
        db.execute("INSERT OR IGNORE INTO place_categories(place_id, name) SELECT place_id, name FROM staging_categories WHERE region_id = ?", id)
        // A place known under its OpenStreetMap-only id is replaced by the listed one.
        dropReplaced()
        db.execute(
            "INSERT INTO region_places(region_id, place_id) SELECT region_id, id FROM staging_places WHERE region_id = ? AND id IN (SELECT id FROM places)",
            id,
        )
        val count = db.query("SELECT COUNT(*) FROM region_places WHERE region_id = ?", id) { it.long(0) ?: 0 }.first()
        db.execute(
            """INSERT OR REPLACE INTO regions(id, name, min_lon, min_lat, max_lon, max_lat, place_count, saved_at, map_region_id, map_bytes, server_finished_at, style_url)
               VALUES (?,?,?,?,?,?,?,?,?,?,?,?)""",
            id, region.name, region.bbox.minLon, region.bbox.minLat, region.bbox.maxLon, region.bbox.maxLat,
            count, region.savedAt, region.mapRegionId, region.mapBytes, region.serverFinishedAt, region.styleUrl,
        )
        deleteOrphans()
        db.execute("DELETE FROM staging_places WHERE region_id = ?", id)
        db.execute("DELETE FROM staging_categories WHERE region_id = ?", id)
        previous?.takeIf { it != region.mapRegionId }
    }

    /** Forgets a saved region; places another saved region covers stay. Returns its MapLibre region id. */
    fun remove(regionId: Long): Long? = db.transaction {
        val map = mapRegionOf(regionId)
        db.execute("DELETE FROM region_places WHERE region_id = ?", regionId)
        db.execute("DELETE FROM regions WHERE id = ?", regionId)
        deleteOrphans()
        map
    }

    /** Sign-out: everything goes. Returns the MapLibre region ids to delete. */
    fun clear(): List<Long> = db.transaction {
        val maps = mapRegionIds().toList()
        for (t in listOf("places", "place_categories", "region_places", "regions", "staging_places", "staging_categories")) {
            db.execute("DELETE FROM $t")
        }
        maps
    }

    fun mapRegionIds(): Set<Long> =
        db.query("SELECT map_region_id FROM regions WHERE map_region_id IS NOT NULL") { it.long(0)!! }.toSet()

    fun savedRegions(): List<SavedRegion> = db.query(
        "SELECT id, name, min_lon, min_lat, max_lon, max_lat, place_count, saved_at, map_region_id, map_bytes, server_finished_at, style_url FROM regions ORDER BY saved_at DESC",
    ) { r ->
        SavedRegion(
            r.long(0)!!, r.string(1)!!, Bbox(r.double(2)!!, r.double(3)!!, r.double(4)!!, r.double(5)!!),
            (r.long(6) ?: 0).toInt(), r.string(7)!!, r.long(8), r.long(9) ?: 0, r.string(10), r.string(11),
        )
    }

    fun hasData(): Boolean = db.query("SELECT 1 FROM regions LIMIT 1") { 1 }.isNotEmpty()

    fun placeCount(): Int = db.query("SELECT COUNT(*) FROM places") { it.long(0) ?: 0 }.first().toInt()

    // ---- the API's read endpoints, answered from the phone

    /**
     * As the server: with a category simply by prominence; without one, the best known of every
     * kind take turns (PlaceMix), chosen from the best-known 5 × limit.
     */
    fun inBbox(bbox: Bbox, category: String?, limit: Int = 1000): PlacesResponse {
        val n = limit.coerceIn(1, 1000)
        val catFilter = if (category != null) " AND EXISTS (SELECT 1 FROM place_categories c WHERE c.place_id = p.id AND c.name = ?)" else ""
        val args = listOfNotNull<Any>(bbox.minLat, bbox.maxLat, bbox.minLon, bbox.maxLon, category)
        val pool = if (category != null) n + 1 else PlaceMix.pool(n)
        val rows = db.query(
            "SELECT $SUMMARY FROM places p WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?$catFilter ORDER BY prominence DESC, id LIMIT $pool",
            *args.toTypedArray(), row = ::summary,
        )
        val places = if (category != null) rows.take(n) else PlaceMix.mix(rows, n)
        return PlacesResponse(places, truncated = rows.size > n)
    }

    /** Every word must appear (accents and case ignored); nearest first when [near] is given. */
    fun search(query: String, near: LatLon?, limit: Int = 20): List<PlaceSummary> {
        val words = normalize(query).split(Regex("\\s+")).filter { it.isNotEmpty() }.take(8)
        if (words.isEmpty()) return emptyList()
        val where = words.joinToString(" AND ") { "search_text LIKE ? ESCAPE '\\'" }
        val args = ArrayList<Any>(words.map { "%" + escapeLike(it) + "%" })
        val order = if (near != null) {
            args.addAll(listOf(near.lat, near.lat, near.lon, near.lon))
            "(lat - ?) * (lat - ?) + (lon - ?) * (lon - ?), prominence DESC"
        } else {
            "prominence DESC"
        }
        return db.query(
            "SELECT $SUMMARY FROM places p WHERE $where ORDER BY $order LIMIT ${limit.coerceIn(1, 100)}",
            *args.toTypedArray(), row = ::summary,
        )
    }

    /** The place, also when asked by the OpenStreetMap-only id a listed place replaced. */
    fun place(id: Long): Place? =
        db.query("SELECT json FROM places WHERE id = ? OR osm_place_id = ? ORDER BY id = ? DESC LIMIT 1", id, id, id) { it.string(0) }.firstOrNull()
            ?.let { runCatching { ApiJson.decodeFromString(Place.serializer(), it) }.getOrNull() }

    fun categories(limit: Int = 30): List<Category> = db.query(
        "SELECT MIN(name), COUNT(*) AS n FROM place_categories GROUP BY name ORDER BY n DESC, MIN(name) LIMIT ${limit.coerceIn(1, 100)}",
    ) { Category(it.string(0)!!, (it.long(1) ?: 0).toInt()) }

    private fun mapRegionOf(regionId: Long): Long? =
        db.query("SELECT map_region_id FROM regions WHERE id = ?", regionId) { it.long(0) }.firstOrNull()

    private fun dropReplaced() {
        val replaced = "SELECT osm_place_id FROM places WHERE osm_place_id IS NOT NULL"
        db.execute("DELETE FROM region_places WHERE place_id IN ($replaced)")
        db.execute("DELETE FROM place_categories WHERE place_id IN ($replaced)")
        db.execute("DELETE FROM places WHERE id IN ($replaced)")
    }

    private fun deleteOrphans() {
        db.execute("DELETE FROM places WHERE id NOT IN (SELECT place_id FROM region_places)")
        db.execute("DELETE FROM place_categories WHERE place_id NOT IN (SELECT id FROM places)")
    }

    private fun summary(r: SqlRow) = PlaceSummary(
        id = r.long(0)!!, name = r.string(1)!!, category = r.string(2), lat = r.double(3)!!, lon = r.double(4)!!,
        address = r.string(5), rating = r.double(6), reviewCount = (r.long(7) ?: 0).toInt(),
        priceRange = r.string(8), thumbnail = r.string(9), prominence = r.long(10), osmPlaceId = r.long(11),
    )

    companion object {
        private const val SUMMARY = "id, name, category, lat, lon, address, rating, review_count, price_range, thumbnail, prominence, osm_place_id"

        /** Lower case without accents, so "cafe" finds "Café". */
        fun normalize(s: String): String =
            Normalizer.normalize(s, Normalizer.Form.NFD).replace(Regex("\\p{Mn}+"), "").lowercase(Locale.ROOT)

        fun searchText(p: Place): String =
            normalize(listOfNotNull(p.name, p.category, p.address, p.description).plus(p.categories).joinToString(" "))

        private fun escapeLike(s: String) = s.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")
    }
}
