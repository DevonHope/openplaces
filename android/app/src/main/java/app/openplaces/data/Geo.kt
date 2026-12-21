package app.openplaces.data

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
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

    /** The API refuses boxes over 2° × 2°. */
    fun withinApiLimit() = width > 0 && height > 0 && width <= MAX_SPAN && height <= MAX_SPAN

    fun toParam() = listOf(minLon, minLat, maxLon, maxLat).joinToString(",") { ApiClient.coord(it) }

    companion object {
        const val MAX_SPAN = 2.0

        /**
         * From the map's visible region. Returns null when the view crosses the antimeridian
         * (west > east), which the API's box cannot express.
         */
        fun fromBounds(west: Double, south: Double, east: Double, north: Double): Bbox? {
            if (west > east) return null
            return Bbox(
                r6(west.coerceIn(-180.0, 180.0)), r6(south.coerceIn(-90.0, 90.0)),
                r6(east.coerceIn(-180.0, 180.0)), r6(north.coerceIn(-90.0, 90.0)),
            )
        }

        private fun r6(v: Double) = round(v * 1e6) / 1e6
    }
}

object PlacesGeoJson {
    /** A FeatureCollection for the map's clustered source; each point carries `id` and `name`. */
    fun build(places: List<PlaceSummary>): String = buildJsonObject {
        put("type", "FeatureCollection")
        putJsonArray("features") {
            for (p in places) {
                add(buildJsonObject {
                    put("type", "Feature")
                    putJsonObject("geometry") {
                        put("type", "Point")
                        put("coordinates", JsonArray(listOf(JsonPrimitive(p.lon), JsonPrimitive(p.lat))))
                    }
                    putJsonObject("properties") {
                        put("id", p.id)
                        put("name", p.name)
                    }
                })
            }
        }
    }.toString()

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
