package app.openplaces.data

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import java.time.Duration
import java.time.Instant
import java.util.Locale
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.sin

/** Meshtastic nodes on the map (mirrors server/internal/web/static/layers/meshtastic.js). */
object MeshSpots {
    /** From this zoom every spot has a marker; below it markers keep [SPACING_DP] apart. */
    const val ALL_ZOOM = 12.0
    const val SPACING_DP = 15f

    /**
     * Nodes grouped by exact position (positions are rounded, so they often coincide), in the
     * server's order: routers first, then the most recently heard.
     */
    fun group(nodes: List<MeshNode>): List<List<MeshNode>> =
        nodes.groupBy { it.lat to it.lon }.values.toList()

    /** Which spots get a marker when space is short: the earlier (more useful) one wins. */
    fun thin(points: List<Pair<Float, Float>>, spacing: Float): List<Int> {
        val kept = ArrayList<Pair<Float, Float>>()
        val out = ArrayList<Int>()
        points.forEachIndexed { i, p ->
            if (kept.none { abs(it.first - p.first) < spacing && abs(it.second - p.second) < spacing }) {
                kept += p
                out += i
            }
        }
        return out
    }

    /** Map labels come from the tile host's fonts, which have no emoji: leave them out. */
    fun label(text: String, id: String): String {
        val sb = StringBuilder()
        var i = 0
        while (i < text.length) {
            val cp = text.codePointAt(i)
            if (!isEmoji(cp)) sb.appendCodePoint(cp)
            i += Character.charCount(cp)
        }
        return sb.toString().trim().ifEmpty { id.takeLast(4) }
    }

    private fun isEmoji(cp: Int) = cp == 0x200D || cp == 0xFE0F || cp == 0x20E3 ||
        cp in 0x1F000..0x1FAFF || cp in 0x2600..0x27BF || cp in 0x2300..0x23FF || cp in 0x2B00..0x2BFF ||
        cp in 0x1F1E6..0x1F1FF || cp in 0xE0020..0xE007F

    /** GeoJSON for the markers of the spots at [indices]; "SPRH +2" when three share one. */
    fun geoJson(spots: List<List<MeshNode>>, indices: List<Int>): String = buildJsonObject {
        put("type", "FeatureCollection")
        putJsonArray("features") {
            for (i in indices) {
                val nodes = spots[i]
                val n = nodes.first()
                val more = if (nodes.size > 1) " +${nodes.size - 1}" else ""
                add(buildJsonObject {
                    put("type", "Feature")
                    putJsonObject("geometry") {
                        put("type", "Point")
                        put("coordinates", JsonArray(listOf(JsonPrimitive(n.lon), JsonPrimitive(n.lat))))
                    }
                    putJsonObject("properties") {
                        put("spot", i)
                        put("kind", if (n.kind == "router") "router" else "client")
                        put("status", n.status.takeIf { it in STATUSES } ?: "stale")
                        put("short", label(n.shortName, n.id) + more)
                        put("long", label(n.name, n.id) + more)
                        put("rank", i)
                    }
                })
            }
        }
    }.toString()

    val STATUSES = listOf("online", "recent", "stale")

    /** A ring of [steps] points [meters] around a position, as lon/lat pairs (closed). */
    fun circle(lat: Double, lon: Double, meters: Double, steps: Int = 64): List<Pair<Double, Double>> {
        val dLat = meters / 111_320.0
        val dLon = dLat / max(0.01, cos(lat * PI / 180))
        return (0..steps).map { i ->
            val a = i.toDouble() / steps * 2 * PI
            (lon + dLon * cos(a)) to (lat + dLat * sin(a))
        }
    }
}

/** Words for node details (mirrors meshtastic.js). */
object MeshText {
    fun ago(iso: String?, now: Instant = Instant.now()): String {
        val t = iso?.let { runCatching { Instant.parse(it) }.getOrNull() } ?: return "unknown"
        val min = max(0L, Duration.between(t, now).toMinutes())
        return when {
            min < 1 -> "just now"
            min < 60 -> "$min min ago"
            else -> "${min / 60} h ${min % 60} min ago"
        }
    }

    fun duration(seconds: Long): String =
        if (seconds >= 86_400) "${seconds / 86_400} d ${(seconds % 86_400) / 3_600} h" else "${seconds / 3_600} h ${(seconds % 3_600) / 60} min"

    /** "LONG_FAST" → "Long fast". */
    fun words(s: String): String = s.lowercase(Locale.ROOT).replace('_', ' ').replaceFirstChar { it.titlecase(Locale.ROOT) }

    fun metres(m: Double): String = if (m >= 1000) String.format(Locale.getDefault(), "%.1f km", m / 1000) else "${m.toLong()} m"

    fun status(s: String) = when (s) {
        "online" -> "heard in the last 2 hours"
        "recent" -> "2 to 4 hours ago"
        else -> "4 to 8 hours ago"
    }
}
