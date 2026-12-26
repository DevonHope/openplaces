package app.openplaces

import app.openplaces.data.Bbox
import app.openplaces.data.CopySchema
import app.openplaces.data.LatLon
import app.openplaces.data.PlaceCopy
import app.openplaces.data.SyncLine
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.io.File
import kotlin.random.Random

/**
 * Fills a copy with a million made-up places spread like towns over a country, the way the
 * sync writes them (answers of 2,000), then measures size and answer times. Slow, so only
 * with OPENPLACES_BENCH=1 (and optionally OPENPLACES_BENCH_N for another count).
 */
class PlaceCopyBenchmark {
    @Test fun aMillionPlaces() {
        assumeTrue(System.getenv("OPENPLACES_BENCH") != null)
        val total = System.getenv("OPENPLACES_BENCH_N")?.toInt() ?: 1_000_000
        // Kept in build/ between runs, so the answers can be measured again without filling it again.
        val file = File("build", "bench-copy-$total.db")
        val fresh = !file.exists()
        val db = JdbcSqlDb(file.path)
        db.query("PRAGMA journal_mode=WAL") { it.string(0) }
        CopySchema.statements.forEach { db.execute(it) }
        val copy = PlaceCopy(db)
        val rnd = Random(7)
        // 400 towns: a few big cities, many small towns, in a band like southern Canada, plus an empty north.
        val towns = List(400) { i ->
            Triple(rnd.nextDouble(42.0, 55.0), rnd.nextDouble(-128.0, -55.0), if (i < 6) 40.0 else if (i < 40) 6.0 else 1.0)
        }
        val weights = towns.map { it.third }; val sum = weights.sum()
        val words = listOf("Maple", "Lake", "North", "River", "Pine", "Harbour", "Old", "Main", "Cedar", "Bay", "Hill", "Grand", "Royal", "Little", "Golden", "Blue", "Corner", "Park", "Station", "Market")
        val kinds = listOf("Restaurant", "Cafe", "Pharmacy", "Gas station", "Bakery", "Hair salon", "Dentist", "Park", "Grocery store", "Bank", "Bar", "Hotel", "Clothing store", "Hardware store", "Church", "School", "Doctor", "Car repair", "Pizza restaurant", "Library") +
            List(60) { "Kind ${it + 1}" }
        val streets = listOf("Main Street", "King Street", "Queen Street", "Maple Avenue", "Lake Road", "Church Street", "River Road", "Park Avenue")
        val hours = listOf(JsonArray(listOf(JsonPrimitive(1), JsonPrimitive("9 a.m.–5 p.m."))), JsonArray(listOf(JsonPrimitive(2), JsonPrimitive("9 a.m.–5 p.m."))),
            JsonArray(listOf(JsonPrimitive(3), JsonPrimitive("9 a.m.–5 p.m."))), JsonArray(listOf(JsonPrimitive(4), JsonPrimitive("9 a.m.–9 p.m."))),
            JsonArray(listOf(JsonPrimitive(5), JsonPrimitive("9 a.m.–9 p.m."))), JsonArray(listOf(JsonPrimitive(6), JsonPrimitive("10 a.m.–6 p.m."))))
        fun town(): Triple<Double, Double, Double> {
            var r = rnd.nextDouble(sum)
            for (t in towns) { r -= t.third; if (r <= 0) return t }
            return towns.last()
        }
        val started = System.nanoTime()
        var id = if (fresh) 1L else total + 1L
        while (id <= total) {
            val batch = ArrayList<SyncLine>(2000)
            repeat(2000) {
                if (id > total) return@repeat
                val (ty, tx, size) = town()
                val spread = 0.05 * kotlin.math.sqrt(size)
                val kind = kinds[(rnd.nextDouble().let { it * it } * kinds.size).toInt()]
                val name = "${words.random(rnd)} ${words.random(rnd)} ${if (rnd.nextInt(3) == 0) kind else ""}".trim()
                val full = rnd.nextInt(3) != 0
                batch += SyncLine(
                    id = id, n = name, c = kind, k = if (rnd.nextBoolean()) listOf(kinds.random(rnd)) else emptyList(),
                    y = ty + rnd.nextDouble(-spread, spread), x = tx + rnd.nextDouble(-spread, spread) * 1.5,
                    a = "${rnd.nextInt(1, 3000)} ${streets.random(rnd)}", w = (rnd.nextDouble().let { it * it * it } * 5000).toLong(),
                    r = if (full) rnd.nextInt(20, 50) / 10.0 else null, v = if (full) rnd.nextInt(0, 900) else 0,
                    p = if (full && rnd.nextBoolean()) "$$" else null,
                    t = if (full) "+1 555 ${rnd.nextInt(100, 999)} ${rnd.nextInt(1000, 9999)}" else null,
                    u = if (full && rnd.nextBoolean()) "https://place$id.example.org" else null,
                    h = if (full) hours else emptyList(),
                )
                id++
            }
            copy.apply("https://maps.example.org", batch, id.toString(), "2026-12-26T10:00:00Z")
        }
        val fillMs = (System.nanoTime() - started) / 1_000_000
        db.query("PRAGMA wal_checkpoint(TRUNCATE)") { it.string(0) }
        val bytes = file.length()

        val big = towns[0]
        fun box(lat: Double, lon: Double, halfLat: Double) = Bbox(lon - halfLat * 1.5, lat - halfLat, lon + halfLat * 1.5, lat + halfLat)
        val views = listOf(
            "street (z17) in the biggest city" to box(big.first, big.second, 0.004),
            "neighbourhood (z15)" to box(big.first, big.second, 0.015),
            "city (z12)" to box(big.first, big.second, 0.12),
            "province (z7)" to box(big.first, big.second, 4.0),
            "country (z4)" to Bbox(-141.0, 41.0, -52.0, 70.0),
            "empty north (z9)" to box(65.0, -100.0, 1.0),
            "small town (z13)" to box(towns[300].first, towns[300].second, 0.06),
        )
        fun timed(block: () -> Int): Pair<Long, Int> {
            var n = 0
            repeat(2) { n = block() } // warm
            val t = System.nanoTime(); repeat(5) { n = block() }
            return (System.nanoTime() - t) / 5_000_000 to n
        }
        val out = StringBuilder()
        if (fresh) out.appendLine("places: $total, filled in ${fillMs / 1000} s (${fillMs * 1000 / total} µs a place, answers of 2,000)")
        out.appendLine("file: ${bytes / 1_000_000} MB = ${bytes / total} bytes a place, all in (FTS kept merged by automerge, no optimize)")
        for ((name, b) in views) {
            val (ms, n) = timed { copy.inBbox(b, null).places.size }
            val (msK, nK) = timed { copy.inBbox(b, "Restaurant").places.size }
            out.appendLine("map $name: $ms ms ($n places); kind Restaurant: $msK ms ($nK)")
        }
        val near = LatLon(big.first, big.second)
        for (q in listOf("maple", "restaurant", "pharmacy", "ca", "golden harbour", "main street", "king st", "maple lake ba", "zzzz")) {
            val (ms, n) = timed { copy.search(q, near, 60).size }
            out.appendLine("search \"$q\" near: $ms ms ($n)")
        }
        val (msFar, nFar) = timed { copy.search("pharmacy", LatLon(65.0, -100.0), 60).size }
        out.appendLine("search \"pharmacy\" from the empty north: $msFar ms ($nFar)")
        val (msCat, nCat) = timed { copy.categories().size }
        out.appendLine("kinds: $msCat ms ($nCat)")
        val (msPlace, _) = timed { if (copy.place(424242) != null) 1 else 0 }
        out.appendLine("details: $msPlace ms")
        println(out)
        File("build", "openplaces-bench.txt").writeText(out.toString())
        db.close()
    }
}
