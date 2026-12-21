package app.openplaces.data

import java.net.URLEncoder
import java.util.Locale
import kotlin.math.asin
import kotlin.math.cos
import kotlin.math.pow
import kotlin.math.round
import kotlin.math.sin
import kotlin.math.sqrt

/** `minLon,minLat,maxLon,maxLat`, rounded to 6 decimals (about 10 cm). */
data class Bbox(val minLon: Double, val minLat: Double, val maxLon: Double, val maxLat: Double) {
    val width get() = maxLon - minLon
    val height get() = maxLat - minLat

    fun toParam() = listOf(minLon, minLat, maxLon, maxLat).joinToString(",") { ApiClient.coord(it) }

    fun intersects(o: Bbox) = minLon <= o.maxLon && maxLon >= o.minLon && minLat <= o.maxLat && maxLat >= o.minLat

    companion object {
        /**
         * The boxes covering what the map shows, within ±180/±90 as the API wants. A view across
         * the antimeridian (or with longitudes past ±180, as a wrapped world gives) becomes two
         * boxes, one each side; a view all the way round becomes the whole world. Accepts both
         * ways of writing a view across the antimeridian: east < west (179.5 to -179.5) and
         * east past 180 (179.5 to 180.5). Empty when the view has no width or height.
         */
        fun covering(west: Double, south: Double, east0: Double, north: Double): List<Bbox> {
            val s = r6(south.coerceIn(-90.0, 90.0))
            val n = r6(north.coerceIn(-90.0, 90.0))
            val east = if (east0 < west) east0 + 360.0 else east0
            if (n <= s || east <= west) return emptyList()
            if (east - west >= 360.0) return listOf(Bbox(-180.0, s, 180.0, n))
            val w = r6(wrap(west))
            var e = r6(wrap(east))
            if (e == -180.0) e = 180.0 // the right edge exactly on the antimeridian
            return if (w < e) {
                listOf(Bbox(w, s, e, n))
            } else {
                listOfNotNull(
                    Bbox(w, s, 180.0, n).takeIf { w < 180.0 },
                    Bbox(-180.0, s, e, n).takeIf { e > -180.0 },
                )
            }
        }

        /** Longitude into [-180, 180). */
        fun wrap(lon: Double): Double = ((lon + 180.0) % 360.0 + 360.0) % 360.0 - 180.0

        private fun r6(v: Double) = round(v * 1e6) / 1e6
    }
}

/** Places for a view made of several boxes (across the antimeridian), as one answer. */
object AreaMerge {
    /**
     * Each answer is ordered best known first (most reviews); the merged one is too, each place
     * once, cut to [limit]. Truncated if any part was, or the cut dropped some.
     */
    fun merge(parts: List<PlacesResponse>, limit: Int = 1000): PlacesResponse {
        if (parts.size == 1) return parts[0]
        val seen = HashSet<Long>()
        val all = parts.flatMap { it.places }.filter { seen.add(it.id) }.sortedByDescending { it.reviewCount }
        return PlacesResponse(all.take(limit), truncated = parts.any { it.truncated } || all.size > limit)
    }
}

/** Intents and text for handing a place to other apps. */
object PlaceLinksText {
    private fun c(v: Double) = String.format(Locale.ROOT, "%.7f", v)

    /** `geo:lat,lon?q=lat,lon(name)`: any installed maps or navigation app takes it from here. */
    fun geoUri(lat: Double, lon: Double, name: String?): String {
        val label = name?.takeIf { it.isNotBlank() }?.let { "(" + URLEncoder.encode(it, "UTF-8").replace("+", "%20") + ")" }.orEmpty()
        return "geo:${c(lat)},${c(lon)}?q=${c(lat)},${c(lon)}$label"
    }

    fun shareText(name: String, address: String?, lat: Double, lon: Double): String =
        listOfNotNull(name, address?.takeIf { it.isNotBlank() }, geoUri(lat, lon, name)).joinToString("\n")

    /** Only plain web links are opened from server data, never intent:, javascript: or file: ones. */
    fun isWebUrl(url: String?): Boolean {
        if (url.isNullOrBlank()) return false
        val scheme = url.trim().substringBefore(':', "").lowercase(Locale.ROOT)
        return (scheme == "https" || scheme == "http") && url.trim().length > scheme.length + 3
    }
}

/** Sizes of a region frame, and the server's 50 km limit. */
object RegionMath {
    const val EARTH_RADIUS_KM = 6371.0088
    const val MAX_SIDE_KM = 50.0
    /** The app stops a little short of the limit so rounding on the server never refuses a frame. */
    const val SAFE_SIDE_KM = 49.75

    data class SizeKm(val widthKm: Double, val heightKm: Double) {
        val fitsLimit get() = widthKm > 0 && heightKm > 0 && widthKm <= SAFE_SIDE_KM && heightKm <= SAFE_SIDE_KM
    }

    /** Great-circle distance between two points, in km. */
    fun distanceKm(lat1: Double, lon1: Double, lat2: Double, lon2: Double): Double {
        val p1 = Math.toRadians(lat1)
        val p2 = Math.toRadians(lat2)
        val dp = p2 - p1
        val dl = Math.toRadians(lon2 - lon1)
        val a = sin(dp / 2).pow(2) + cos(p1) * cos(p2) * sin(dl / 2).pow(2)
        return 2 * EARTH_RADIUS_KM * asin(sqrt(a.coerceIn(0.0, 1.0)))
    }

    /**
     * Width along the rectangle's edge nearest the equator (its widest), height along a
     * meridian. Using the widest edge means the server, however it measures, never sees a side
     * larger than what the app showed.
     */
    fun size(b: Bbox): SizeKm {
        val widestLat = when {
            b.minLat <= 0 && b.maxLat >= 0 -> 0.0
            b.minLat > 0 -> b.minLat
            else -> b.maxLat
        }
        val width = distanceKm(widestLat, b.minLon, widestLat, b.maxLon)
        val midLon = (b.minLon + b.maxLon) / 2
        val height = distanceKm(b.minLat, midLon, b.maxLat, midLon)
        return SizeKm(width, height)
    }

    fun format(km: Double): String = if (km < 10) String.format(Locale.getDefault(), "%.1f km", km) else String.format(Locale.getDefault(), "%.0f km", km)
}

object SearchMerge {
    /**
     * Live results first, in the source's order, then the stored ones live search did not
     * return; each id once.
     */
    fun merge(live: List<PlaceSummary>, stored: List<PlaceSummary>): List<PlaceSummary> {
        val seen = HashSet<Long>()
        return (live + stored).filter { seen.add(it.id) }
    }
}
