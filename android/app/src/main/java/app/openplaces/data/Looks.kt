package app.openplaces.data

import kotlinx.serialization.Serializable

/** Pictures from somebody else's server: heights (relief) or photos from above (imagery). */
@Serializable
data class LookTiles(
    /** With {z}, {x} and {y}. */
    val tiles: String,
    val tileSize: Int = 256,
    val maxZoom: Int = 22,
    /** west, south, east, north: the tiles exist only there. */
    val bounds: List<Double>? = null,
    val credit: String = "",
)

/** One way to draw the base map, from `looks` in /config (docs/API.md). */
@Serializable
data class Look(
    val id: String,
    val name: String,
    val styleUrl: String,
    /** Needs light text for our own names and markers. */
    val dark: Boolean = false,
    /** Heights in the "terrarium" encoding, shaded below the first line layer. */
    val relief: LookTiles? = null,
    /** Later ones on top, below the first layer with names. */
    val imagery: List<LookTiles> = emptyList(),
) {
    val credits: List<String> get() = (listOfNotNull(relief) + imagery).map { it.credit }.filter { it.isNotBlank() }
}

/** Which look the map draws (docs/DESIGN.md "Looks of the map"). */
object Looks {
    /** The default choice: Standard, or Dark in the dark theme. */
    const val AUTO = "auto"
    const val STANDARD = "standard"
    const val DARK = "dark"

    /** What a server offers; one without `looks` offers its own style as Standard. */
    fun offered(looks: List<Look>, mapStyleUrl: String?, fallback: String): List<Look> =
        looks.filter { it.styleUrl.isNotBlank() }.ifEmpty { listOf(Look(STANDARD, "Standard", mapStyleUrl?.takeIf { it.isNotBlank() } ?: fallback)) }

    /** The look for [choice]: a known id as it is; Automatic (or an id this server lacks) Standard, or Dark in the dark theme. */
    fun resolve(looks: List<Look>, choice: String?, darkTheme: Boolean): Look {
        looks.firstOrNull { it.id == choice && choice != AUTO }?.let { return it }
        val standard = looks.firstOrNull { it.id == STANDARD } ?: looks.first()
        return if (darkTheme) looks.firstOrNull { it.id == DARK } ?: standard else standard
    }

    /**
     * Offline the map can only draw what was saved, and a region keeps the style it was saved
     * with: the chosen look when its style is among them, else the look of the most recently
     * saved region's style.
     */
    fun offline(chosen: Look, looks: List<Look>, savedStyles: List<String?>): Look {
        val known = savedStyles.filterNotNull()
        if (known.isEmpty() || chosen.styleUrl in known) return chosen
        val style = known.first()
        return looks.firstOrNull { it.styleUrl == style && it.relief == null && it.imagery.isEmpty() } ?: Look("saved", "Saved", style)
    }

    /** The look a region was saved with, by its style. */
    fun nameOf(looks: List<Look>, styleUrl: String?): String? =
        looks.firstOrNull { it.styleUrl == styleUrl && it.relief == null && it.imagery.isEmpty() }?.name

    /** Choices of the base maps before looks (0.10 and older), as look ids. */
    fun fromOldBaseMap(name: String?): String? = when (name) {
        "PLAIN" -> "light"
        "DETAILED" -> STANDARD
        "DARK" -> DARK
        else -> null
    }
}
