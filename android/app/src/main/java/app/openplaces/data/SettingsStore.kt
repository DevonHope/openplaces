package app.openplaces.data

import android.content.Context
import androidx.core.content.edit

/** Last map position, restored on the next launch. */
data class CameraSpot(val lat: Double, val lon: Double, val zoom: Double)

/**
 * App-private SharedPreferences. The token stays on the phone: backups and device transfer
 * are off (allowBackup=false, data_extraction_rules.xml excludes everything).
 */
class SettingsStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences("openplaces", Context.MODE_PRIVATE)

    fun server(): ServerSettings? {
        val url = prefs.getString(K_URL, null) ?: return null
        val token = prefs.getString(K_TOKEN, null) ?: return null
        return ServerSettings(url, token)
    }

    fun saveServer(s: ServerSettings) = prefs.edit {
        putString(K_URL, s.serverUrl)
        putString(K_TOKEN, s.token)
    }

    /** Sign out: forget the server, its token and everything learned from it. */
    fun clearServer() = prefs.edit {
        remove(K_URL); remove(K_TOKEN); remove(K_LOOKS); remove(OLD_STYLE); remove(K_REFUSED_UPDATE)
    }

    /** "Keep all places on this phone (over Wi-Fi)": on unless switched off. */
    var keepCopy: Boolean
        get() = prefs.getBoolean(K_KEEP_COPY, true)
        set(v) = prefs.edit { putBoolean(K_KEEP_COPY, v) }

    /** The server's update this phone can't install (another signer): not offered again. */
    var refusedUpdate: Int
        get() = prefs.getInt(K_REFUSED_UPDATE, 0)
        set(v) = prefs.edit { putInt(K_REFUSED_UPDATE, v) }

    /** The server's looks from the last successful /config, so the map draws at once (also offline). */
    var looks: List<Look>
        get() = prefs.getString(K_LOOKS, null)?.let { runCatching { ApiJson.decodeFromString(LOOKS, it) }.getOrNull() }.orEmpty()
        set(v) = prefs.edit {
            putString(K_LOOKS, ApiJson.encodeToString(LOOKS, v))
            remove(OLD_STYLE)
        }

    /** Directions in miles (true) or km (false); null: from the phone's language. */
    var directionsMiles: Boolean?
        get() = if (prefs.contains(K_MILES)) prefs.getBoolean(K_MILES, false) else null
        set(v) = prefs.edit { if (v == null) remove(K_MILES) else putBoolean(K_MILES, v) }

    /** Transit trip preferences (the time is never kept): prefer, step-free, bike to the first stop. */
    var transitWishes: TransitWishes
        get() = TransitWishes(
            prefer = prefs.getString(K_TRANSIT_PREFER, "").orEmpty(),
            wheelchair = prefs.getBoolean(K_TRANSIT_WHEELCHAIR, false),
            bikeToStop = prefs.getBoolean(K_TRANSIT_BIKE, false),
        )
        set(v) = prefs.edit {
            putString(K_TRANSIT_PREFER, v.prefer); putBoolean(K_TRANSIT_WHEELCHAIR, v.wheelchair); putBoolean(K_TRANSIT_BIKE, v.bikeToStop)
        }

    /** Transit kinds switched off in the Layers sheet. */
    var transitHidden: Set<String>
        get() = prefs.getStringSet(K_TRANSIT_HIDDEN, emptySet()).orEmpty().toSet()
        set(v) = prefs.edit { putStringSet(K_TRANSIT_HIDDEN, v) }

    /** The chosen look of the map (a look's id, or Looks.AUTO); per device. A base map chosen before looks counts as its look. */
    var look: String
        get() = prefs.getString(K_LOOK, null) ?: Looks.fromOldBaseMap(prefs.getString(OLD_BASE_MAP, null)) ?: Looks.AUTO
        set(v) = prefs.edit { putString(K_LOOK, v); remove(OLD_BASE_MAP) }

    var appearance: Appearance
        get() = Appearance(
            theme = Appearance.ThemeMode.entries.firstOrNull { it.name == prefs.getString(K_THEME, null) } ?: Appearance.ThemeMode.AUTO,
            colour = Appearance.Colour.entries.firstOrNull { it.name == prefs.getString(K_COLOUR, null) },
            highContrast = if (prefs.contains(K_CONTRAST)) prefs.getBoolean(K_CONTRAST, false) else null,
        )
        set(v) = prefs.edit {
            putString(K_THEME, v.theme.name)
            if (v.colour == null) remove(K_COLOUR) else putString(K_COLOUR, v.colour.name)
            if (v.highContrast == null) remove(K_CONTRAST) else putBoolean(K_CONTRAST, v.highContrast)
        }

    /** Explore's view, the list's order and the "4+ stars" filter. */
    var placesView: PlaceViews.View
        get() = PlaceViews.parse(prefs.getString(K_VIEW, null))
        set(v) = prefs.edit { putString(K_VIEW, v.name) }

    var placesSort: PlaceViews.Sort
        get() = PlaceViews.parseSort(prefs.getString(K_SORT, null))
        set(v) = prefs.edit { putString(K_SORT, v.name) }

    var fourPlus: Boolean
        get() = prefs.getBoolean(K_FOUR_PLUS, false)
        set(v) = prefs.edit { putBoolean(K_FOUR_PLUS, v) }

    /** Overlay layers switched on or off; absent means the layer's default. */
    fun overlays(): Map<String, Boolean> = prefs.all
        .filterKeys { it.startsWith(K_OVERLAY) }
        .mapNotNull { (k, v) -> (v as? Boolean)?.let { k.removePrefix(K_OVERLAY) to it } }
        .toMap()

    fun setOverlay(id: String, on: Boolean) = prefs.edit { putBoolean(K_OVERLAY + id, on) }

    var camera: CameraSpot?
        get() {
            if (!prefs.contains(K_LAT)) return null
            return CameraSpot(
                prefs.getFloat(K_LAT, 0f).toDouble(),
                prefs.getFloat(K_LON, 0f).toDouble(),
                prefs.getFloat(K_ZOOM, 1f).toDouble(),
            )
        }
        set(v) = prefs.edit {
            if (v == null) {
                remove(K_LAT); remove(K_LON); remove(K_ZOOM)
            } else {
                putFloat(K_LAT, v.lat.toFloat()); putFloat(K_LON, v.lon.toFloat()); putFloat(K_ZOOM, v.zoom.toFloat())
            }
        }

    private companion object {
        const val K_URL = "server_url"
        const val K_TOKEN = "token"
        const val K_LOOKS = "looks"
        const val K_LOOK = "look"
        const val K_THEME = "theme"
        const val K_COLOUR = "colour"
        const val K_CONTRAST = "high_contrast"
        const val K_VIEW = "places_view"
        const val K_SORT = "places_sort"
        const val K_FOUR_PLUS = "four_plus"
        const val K_REFUSED_UPDATE = "refused_update"
        const val K_KEEP_COPY = "keep_copy"
        /** Before 0.11: the style alone (now part of [K_LOOKS]) and the base map (now [K_LOOK]). */
        const val OLD_STYLE = "style_url"
        const val OLD_BASE_MAP = "base_map"
        val LOOKS = kotlinx.serialization.builtins.ListSerializer(Look.serializer())
        const val K_LAT = "camera_lat"
        const val K_LON = "camera_lon"
        const val K_ZOOM = "camera_zoom"
        const val K_MILES = "directions_miles"
        const val K_TRANSIT_HIDDEN = "transit_hidden"
        const val K_TRANSIT_PREFER = "transit_prefer"
        const val K_TRANSIT_WHEELCHAIR = "transit_wheelchair"
        const val K_TRANSIT_BIKE = "transit_bike"
        const val K_OVERLAY = "overlay."
    }
}
