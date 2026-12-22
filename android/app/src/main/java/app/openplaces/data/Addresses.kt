package app.openplaces.data

import kotlinx.serialization.Serializable
import java.util.Locale
import kotlin.math.roundToInt

// ---- docs/API.md, Addresses

@Serializable
data class AddressCredit(val name: String = "", val credit: String? = null, val url: String? = null, val houses: Long = 0)

@Serializable
data class AddressesConfig(val count: Long = 0, val credits: List<AddressCredit> = emptyList())

@Serializable
data class AddressResult(
    /** exact, near, crossing, street, postcode or area (the best first). */
    val match: String = "exact",
    /** building, block, between or center. */
    val accuracy: String = "building",
    val closest: List<String> = emptyList(),
    val name: String = "",
    val detail: String = "",
    val label: String = "",
    val number: String? = null,
    val unit: String? = null,
    val street: String? = null,
    val crossStreet: String? = null,
    val locality: String? = null,
    val city: String? = null,
    val region: String? = null,
    val postcode: String? = null,
    val lat: Double,
    val lon: Double,
    val distance: Double? = null,
    val source: String? = null,
    val bbox: List<Double>? = null,
)

@Serializable
data class GeocodeResponse(val likely: Boolean = false, val results: List<AddressResult> = emptyList())

@Serializable
data class ReverseResponse(val result: AddressResult? = null)

/** What the small address sheet shows: from a search result, or the address of a spot. */
data class AddressSheet(
    val title: String,
    val detail: String,
    val note: String?,
    /** The pin's position: the result's, or the spot's own (for a long press or "my location"). */
    val lat: Double,
    val lon: Double,
    val label: String,
    /** A house, crossing or spot (not a street or area): show the places right there. */
    val spot: Boolean,
    /** The address to save it with (null for a spot without one: then it needs a name). */
    val address: String?,
    val loading: Boolean = false,
)

/** Wording and rules for addresses (mirrors addresses.js). What is not certain is said, not hidden. */
object AddressText {
    /** A row's identity in a list: the same spot with the same name is the same row. */
    fun rowKey(a: AddressResult): String = "${a.lat},${a.lon},${a.name}"

    /** Each row once: two equal answers would give two rows with the same key (lists refuse that). */
    fun rows(found: List<AddressResult>): List<AddressResult> = found.distinctBy { rowKey(it) }

    private val KIND = mapOf("exact" to "Address", "near" to "Address", "street" to "Street", "crossing" to "Crossing", "postcode" to "Postcode", "area" to "Area")
    private val HOUSE = setOf("exact", "near", "crossing")

    fun kind(a: AddressResult) = KIND[a.match] ?: "Address"

    /** A sub line: kind and second line. */
    fun sub(a: AddressResult) = listOf(kind(a), a.detail).filter { it.isNotBlank() }.joinToString(" · ")

    /** Honest wording for a position that isn't exactly the house. */
    fun doubt(a: AddressResult): String? = when {
        a.accuracy == "between" && a.closest.size >= 2 -> "${a.number ?: "That number"} isn't in the address lists. The pin is between ${a.closest[0]} and ${a.closest[1]}."
        a.match == "near" && a.closest.isNotEmpty() -> "${a.number ?: "That number"} isn't in the address lists. The pin is at ${a.closest[0]}."
        a.accuracy == "block" -> "The pin shows the block, not the building."
        a.match == "street" -> "The pin is at the middle of the street."
        a.match == "postcode" -> "The pin is at the middle of the postcode."
        a.match == "area" -> "The pin is at the middle of the area."
        else -> null
    }

    /** What to list beside [places] results: with [likely] all addresses (first); else one or two, only areas once there are many places. */
    fun toList(likely: Boolean, results: List<AddressResult>, places: Int): List<AddressResult> =
        if (likely) results else results.filter { it.match == "area" || places < 5 }.take(2)

    /** Where to look: the whole box for streets, postcodes and areas; else zoom 17 for houses and crossings, 13 for areas. */
    sealed interface View {
        data class Box(val bbox: Bbox) : View
        data class At(val lat: Double, val lon: Double, val zoom: Double) : View
    }

    fun view(a: AddressResult): View {
        val b = a.bbox
        return if (b != null && b.size == 4 && a.match !in HOUSE) View.Box(Bbox(b[0], b[1], b[2], b[3]))
        else View.At(a.lat, a.lon, if (a.match in HOUSE) 17.0 else 13.0)
    }

    fun sheet(a: AddressResult) = AddressSheet(a.name, a.detail, doubt(a), a.lat, a.lon, a.label.ifBlank { a.name }, spot = a.match in HOUSE, address = a.label.ifBlank { a.name })

    /** The address of a spot (a long press, or "my location"); the pin stays on the spot itself. */
    fun spotSheet(lat: Double, lon: Double, a: AddressResult?, me: Boolean, miles: Boolean = false): AddressSheet {
        val point = String.format(Locale.ROOT, "%.5f, %.5f", lat, lon)
        val you = if (me) "You are here." else null
        if (a == null) return AddressSheet(point, "No address near this spot.", you, lat, lon, point, spot = true, address = null)
        val beside = if (a.match == "exact") null else "The nearest known address, ${distance(a.distance ?: 0.0, miles)} away."
        return AddressSheet(
            (if (beside != null) "Near " else "") + a.name, a.detail, listOfNotNull(you, beside).joinToString(" ").ifEmpty { null },
            lat, lon, a.label.ifBlank { a.name }, spot = true, address = a.label.ifBlank { a.name },
        )
    }

    /** A stop's name from its address: "88 Harbour St", or "Near 88 Harbour St". */
    fun stopName(a: AddressResult) = (if (a.match == "exact") "" else "Near ") + a.name

    fun distance(m: Double, miles: Boolean) = if (miles) DirectionsText.distance(m, true) else when {
        m < 1000 -> "${m.roundToInt()} m"
        else -> String.format(Locale.getDefault(), "%.1f km", m / 1000)
    }

    /** `<server>/map?at=<lat>,<lon>#17/<lat>/<lon>`: opens the web map with a pin there. */
    fun shareLink(serverUrl: String, lat: Double, lon: Double): String =
        serverUrl.trimEnd('/') + String.format(Locale.ROOT, "/map?at=%.6f,%.6f#17/%.5f/%.5f", lat, lon, lat, lon)

    fun shareText(s: AddressSheet, serverUrl: String?): String =
        listOfNotNull(s.label, PlaceLinksText.geoUri(s.lat, s.lon, s.title), serverUrl?.let { shareLink(it, s.lat, s.lon) }).joinToString("\n")

    /** Places (from those loaded) within [metres] of the spot, nearest first. */
    fun placesHere(places: List<PlaceSummary>, lat: Double, lon: Double, metres: Double = 50.0, limit: Int = 8): List<PlaceSummary> =
        places.map { it to metres(LatLon(lat, lon), LatLon(it.lat, it.lon)) }.filter { it.second <= metres }.sortedBy { it.second }.take(limit).map { it.first }

    /** When to ask while typing: from 3 characters. */
    fun worthAsking(q: String) = q.trim().length >= 3
}
