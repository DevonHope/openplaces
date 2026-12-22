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
        remove(K_URL); remove(K_TOKEN); remove(K_STYLE)
    }

    /** The server's map style from the last successful /config, so the map draws at once. */
    var styleUrl: String?
        get() = prefs.getString(K_STYLE, null)
        set(v) = prefs.edit { if (v == null) remove(K_STYLE) else putString(K_STYLE, v) }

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

    /** The chosen base map (BaseMaps.Id name); per device. */
    var baseMap: String?
        get() = prefs.getString(K_BASE_MAP, null)
        set(v) = prefs.edit { if (v == null) remove(K_BASE_MAP) else putString(K_BASE_MAP, v) }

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
        const val K_STYLE = "style_url"
        const val K_LAT = "camera_lat"
        const val K_LON = "camera_lon"
        const val K_ZOOM = "camera_zoom"
        const val K_BASE_MAP = "base_map"
        const val K_MILES = "directions_miles"
        const val K_TRANSIT_HIDDEN = "transit_hidden"
        const val K_TRANSIT_PREFER = "transit_prefer"
        const val K_TRANSIT_WHEELCHAIR = "transit_wheelchair"
        const val K_TRANSIT_BIKE = "transit_bike"
        const val K_OVERLAY = "overlay."
    }
}
