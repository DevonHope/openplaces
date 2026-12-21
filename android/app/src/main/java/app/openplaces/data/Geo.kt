package app.openplaces.data

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import java.net.URLEncoder
import java.util.Locale
import kotlin.math.round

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
