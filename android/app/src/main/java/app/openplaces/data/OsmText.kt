package app.openplaces.data

import java.util.Locale

/** Words for the part of a place's details that comes from OpenStreetMap (mirrors osm.js). */
object OsmText {
    const val COPYRIGHT_URL = "https://www.openstreetmap.org/copyright"
    const val CREDIT = "\u00a9 OpenStreetMap contributors"

    private val FIELDS = mapOf(
        "name" to "Name", "address" to "Address", "phone" to "Phone", "website" to "Website", "hours" to "Hours",
        "description" to "Description", "emails" to "E-mail",
        "about.accessibility" to "Accessibility", "about.cuisine" to "Cuisine", "about.service_options" to "Service options",
        "about.dietary" to "Dietary options", "about.amenities" to "Amenities",
    )

    fun label(field: String): String = FIELDS[field]
        ?: field.substringAfter("about.").replace('_', ' ').replaceFirstChar { it.titlecase(Locale.getDefault()) }

    /** Listed and confirmed by OpenStreetMap, or known only there. */
    fun confirmed(sources: List<String>) = "google" in sources

    fun title(sources: List<String>) = if (confirmed(sources)) "\u2713 Confirmed by OpenStreetMap" else "From OpenStreetMap"

    fun filledLine(filled: List<String>): String? =
        filled.takeIf { it.isNotEmpty() }?.joinToString(", ", prefix = "Added from there: ", postfix = ".") { label(it).lowercase(Locale.getDefault()) }

    /** "1.2 km²", "3.4 ha" or "850 m²". */
    fun area(m2: Double): String = when {
        m2 >= 1e6 -> String.format(Locale.getDefault(), "%.1f km\u00b2", m2 / 1e6)
        m2 >= 1e4 -> String.format(Locale.getDefault(), "%.1f ha", m2 / 1e4)
        else -> String.format(Locale.getDefault(), "%.0f m\u00b2", m2)
    }

    /** Worth showing: areas under 1000 m² say little. */
    fun showsArea(m2: Double?) = m2 != null && m2 >= 1000
}
