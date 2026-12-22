package app.openplaces.data

/** Settings → Appearance, kept on the phone (docs/DESIGN.md "Themes"). */
data class Appearance(
    val theme: ThemeMode = ThemeMode.AUTO,
    /** Null: the default (Wallpaper where Android has it, else Teal). */
    val colour: Colour? = null,
    /** Null: as the phone asks for. */
    val highContrast: Boolean? = null,
) {
    enum class ThemeMode(val label: String) { AUTO("Automatic"), LIGHT("Light"), DARK("Dark") }

    /** Wallpaper colours (Android 12 and later), or one of ours (ui/Palettes.kt). */
    enum class Colour(val label: String) { WALLPAPER("Wallpaper"), TEAL("Teal"), BLUE("Blue"), VIOLET("Violet"), SUNSET("Sunset"), GRAPHITE("Graphite") }

    fun dark(systemDark: Boolean) = when (theme) {
        ThemeMode.AUTO -> systemDark
        ThemeMode.LIGHT -> false
        ThemeMode.DARK -> true
    }

    /** The colours in use; Wallpaper only where Android offers it. */
    fun colourFor(wallpaperAvailable: Boolean): Colour = when {
        colour == null -> if (wallpaperAvailable) Colour.WALLPAPER else Colour.TEAL
        colour == Colour.WALLPAPER && !wallpaperAvailable -> Colour.TEAL
        else -> colour
    }

    fun contrast(deviceHigh: Boolean) = highContrast ?: deviceHigh

    companion object {
        /** The colours to offer: Wallpaper first where Android has it. */
        fun colours(wallpaperAvailable: Boolean) = Colour.entries.filter { wallpaperAvailable || it != Colour.WALLPAPER }

        /** Android 14's contrast setting: medium (0.5) and above counts as high. */
        fun deviceHigh(contrast: Float) = contrast >= 0.5f
    }
}
