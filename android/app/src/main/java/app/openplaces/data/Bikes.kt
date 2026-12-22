package app.openplaces.data

import kotlinx.serialization.Serializable
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.Interceptor

// ---- bike lanes

@Serializable
data class BikeLaneArea(val bbox: List<Double> = emptyList(), val importedAt: String? = null)

@Serializable
data class BikeLanesInfo(
    val areas: List<BikeLaneArea> = emptyList(),
    /** A tile address with {z}/{x}/{y}, a path on the same server; used as given. */
    val tiles: String,
    val minZoom: Float = 9f,
    val maxZoom: Float = 15f,
    val attribution: String? = null,
)

object BikeLanes {
    data class Kind(val id: String, val label: String, val color: String, val dash: List<Float>?, val factor: Float)

    /** Lowest first, as drawn: path, shared, painted, trail, protected (mirrors bike-lanes.js). */
    val KINDS = listOf(
        Kind("path", "Park path also open to bikes", "#65A30D", listOf(2f, 1.6f), 0.6f),
        Kind("shared", "Shared with cars (signed route, sharrows)", "#B45309", listOf(0.2f, 2f), 1f),
        Kind("painted", "Painted lane", "#0284C7", listOf(3f, 1.2f), 0.9f),
        Kind("trail", "Trail shared with people walking", "#15803D", null, 1f),
        Kind("protected", "Protected from cars", "#1E40AF", null, 1.5f),
    )

    /**
     * The tile address for MapLibre: the API's path on our server's origin, like the web's
     * `location.origin + tiles`. The text is kept as given ({z} braces included); an address
     * that is already absolute stays as it is.
     */
    fun tileUrl(serverUrl: String, tiles: String): String {
        if (tiles.startsWith("https://") || tiles.startsWith("http://")) return tiles
        val base = serverUrl.toHttpUrlOrNull() ?: return tiles
        val port = if (base.port == HttpUrl.defaultPort(base.scheme)) "" else ":${base.port}"
        val host = if (base.host.contains(':')) "[${base.host}]" else base.host
        return "${base.scheme}://$host$port" + (if (tiles.startsWith("/")) tiles else "/$tiles")
    }
}

/**
 * Adds the device token to map requests (bike lane tiles) for our own server's API, and to no
 * other host: base maps, fonts and sprites come from elsewhere and must never see it.
 */
object TileAuth {
    @Volatile private var server: Pair<HttpUrl, String>? = null

    fun use(serverUrl: String?, token: String?) {
        server = serverUrl?.toHttpUrlOrNull()?.let { u -> token?.let { u to it } }
    }

    /** The Authorization header for [url], or null when it isn't our server's API. */
    fun headerFor(url: HttpUrl): String? {
        val (base, token) = server ?: return null
        if (url.scheme != base.scheme || url.host != base.host || url.port != base.port) return null
        if (!url.encodedPath.startsWith("/api/v1/") && !url.encodedPath.contains("/api/v1/")) return null
        return "Bearer $token"
    }

    val interceptor = Interceptor { chain ->
        val req = chain.request()
        val header = headerFor(req.url)
        chain.proceed(if (header != null && req.header("Authorization") == null) req.newBuilder().header("Authorization", header).build() else req)
    }
}

// ---- shared bikes and scooters

@Serializable
data class MobilitySystem(
    val id: String,
    val name: String = "",
    val url: String? = null,
    val licence: String? = null,
    val updatedAt: String? = null,
)

@Serializable
data class MobilityStation(
    val system: String,
    val id: String,
    val name: String = "",
    val lat: Double,
    val lon: Double,
    val known: Boolean = true,
    val vehicles: Int = 0,
    val kinds: Map<String, Int> = emptyMap(),
    val docks: Int? = null,
    val renting: Boolean = true,
    val returning: Boolean = true,
)

@Serializable
data class MobilityVehicle(val system: String, val id: String, val kind: String = "other", val lat: Double, val lon: Double)

@Serializable
data class MobilityGroup(val lat: Double, val lon: Double, val bikes: Int = 0, val scooters: Int = 0, val others: Int = 0, val stations: Int = 0)

@Serializable
data class MobilityView(
    val loading: Boolean = false,
    val systems: List<MobilitySystem> = emptyList(),
    val stations: List<MobilityStation> = emptyList(),
    val vehicles: List<MobilityVehicle> = emptyList(),
    val groups: List<MobilityGroup> = emptyList(),
)

@Serializable
data class MobilityNews(val changed: Boolean = false, val systems: Map<String, String>? = null)

@Serializable
data class RentLinks(val web: String? = null, val android: String? = null, val ios: String? = null)

@Serializable
data class MobilityPlan(val id: String? = null, val name: String? = null, val description: String? = null, val price: String? = null, val url: String? = null)

@Serializable
data class MobilitySystemDetail(
    val id: String,
    val name: String = "",
    val updatedAt: String? = null,
    val url: String? = null,
    val licence: String? = null,
    val operator: String? = null,
    val credit: String? = null,
    val creditUrl: String? = null,
    val androidApp: String? = null,
    val iosApp: String? = null,
    val plans: List<MobilityPlan> = emptyList(),
    val morePlans: Int = 0,
)

@Serializable
data class MobilityType(val name: String? = null, val kind: String = "other", val count: Int = 0)

@Serializable
data class MobilityStationDetail(
    val system: String,
    val id: String,
    val name: String = "",
    val lat: Double = 0.0,
    val lon: Double = 0.0,
    val known: Boolean = true,
    val vehicles: Int = 0,
    val kinds: Map<String, Int> = emptyMap(),
    val docks: Int? = null,
    val renting: Boolean = true,
    val returning: Boolean = true,
    val address: String? = null,
    val capacity: Int? = null,
    val types: List<MobilityType> = emptyList(),
    val reportedAt: String? = null,
    val rent: RentLinks = RentLinks(),
)

@Serializable
data class MobilityVehicleDetail(
    val system: String,
    val id: String,
    val kind: String = "other",
    val lat: Double = 0.0,
    val lon: Double = 0.0,
    val type: String? = null,
    val rangeMeters: Double? = null,
    val batteryPercent: Int? = null,
    val reportedAt: String? = null,
    val rent: RentLinks = RentLinks(),
)

@Serializable
data class MobilityDetails(
    val system: MobilitySystemDetail,
    val station: MobilityStationDetail? = null,
    val vehicle: MobilityVehicleDetail? = null,
)

/** Markers for shared bikes and scooters (mirrors shared-mobility.js). */
object MobilityMarks {
    const val MIN_ZOOM = 9.0
    val LEVELS = mapOf("none" to "#B91C1C", "few" to "#B45309", "some" to "#15803D", "off" to "#64748B")
    val KINDS = mapOf(
        "bike" to ("Bike" to "#15803D"), "ebike" to ("E-bike" to "#15803D"), "cargo" to ("Cargo bike" to "#15803D"),
        "scooter" to ("Scooter" to "#6D28D9"), "moped" to ("Moped" to "#BE185D"), "other" to ("Vehicle" to "#BE185D"),
    )

    fun kindLabel(kind: String) = KINDS[kind]?.first ?: "Vehicle"
    fun kindColor(kind: String) = KINDS[kind]?.second ?: KINDS.getValue("other").second

    /** How a pill or round marker looks: drawn once per look and reused. */
    sealed interface Look {
        val imageId: String
        /** A pill with a vehicle glyph and a number. */
        data class Pill(val glyph: String, val color: String, val text: String) : Look {
            override val imageId get() = "shared-mobility-$glyph-$color-$text"
        }
        /** A single vehicle: a round marker. */
        data class Round(val kind: String) : Look {
            override val imageId get() = "shared-mobility-$kind"
        }
    }

    data class Mark(
        val lat: Double,
        val lon: Double,
        /** Sort key: bigger numbers draw over smaller ones. */
        val n: Int,
        val look: Look,
        /** "top"/"bottom" when a group shows bikes and scooters above each other. */
        val anchor: String? = null,
        /** Set for what can be opened: `s|system|station` or `v|system|vehicle`. */
        val key: String? = null,
        val system: String? = null,
        val station: String? = null,
        val vehicle: String? = null,
    )

    /** off (not renting or unknown), none, few (1-2) or some (3+). */
    fun level(known: Boolean, renting: Boolean, vehicles: Int) = when {
        !known || !renting -> "off"
        vehicles == 0 -> "none"
        vehicles < 3 -> "few"
        else -> "some"
    }

    fun marks(view: MobilityView?): List<Mark> {
        if (view == null) return emptyList()
        val out = ArrayList<Mark>()
        for (v in view.vehicles) {
            val kind = if (v.kind in KINDS) v.kind else "other"
            out += Mark(v.lat, v.lon, 0, Look.Round(kind), key = "v|${v.system}|${v.id}", system = v.system, vehicle = v.id)
        }
        for (g in view.groups) { // bikes and scooters above each other
            val pills = ArrayList<Pair<Int, Look>>()
            listOf("scooter" to g.scooters, "moped" to g.others).filter { it.second > 0 }.forEach { (k, n) ->
                pills += n to Look.Pill(k, kindColor(k), n.toString())
            }
            if (g.bikes > 0 || pills.isEmpty()) {
                pills.add(0, g.bikes to Look.Pill("bike", LEVELS.getValue(level(true, true, g.bikes)), g.bikes.toString()))
            }
            pills.take(2).forEachIndexed { i, (n, look) ->
                out += Mark(g.lat, g.lon, n, look, anchor = if (pills.size > 1) (if (i == 0) "bottom" else "top") else null)
            }
        }
        for (s in view.stations) {
            val scootersOnly = s.vehicles > 0 && s.kinds["scooter"] == s.vehicles
            val look = Look.Pill(
                if (scootersOnly) "scooter" else "bike",
                LEVELS.getValue(level(s.known, s.renting, s.vehicles)),
                if (s.known) s.vehicles.toString() else "\u2013",
            )
            out += Mark(s.lat, s.lon, s.vehicles, look, key = "s|${s.system}|${s.id}", system = s.system, station = s.id)
        }
        return out
    }

    /**
     * When the map is crowded (transit on too, zoomed out), keeps markers apart: spots are taken
     * biggest count first, and a spot within [spacingPx] of one already kept gives way. The pills
     * of one spot (a group's bikes and scooters) stay together.
     */
    fun thinned(marks: List<Mark>, screen: (Mark) -> Pair<Float, Float>, spacingPx: Float): List<Mark> {
        val spots = marks.groupBy { it.lat to it.lon }.values.sortedByDescending { spot -> spot.maxOf { it.n } }
        val kept = MeshSpots.thin(spots.map { screen(it.first()) }, spacingPx).toSet()
        return spots.filterIndexed { i, _ -> i in kept }.flatten()
    }

    /** "just now", "40 seconds ago", "3 minutes ago"... as on the web. */
    fun ago(seconds: Long): String = when {
        seconds < 10 -> "just now"
        seconds < 90 -> "${Math.round(seconds / 10.0) * 10} seconds ago"
        seconds < 5400 -> "${Math.round(seconds / 60.0)} minutes ago"
        seconds < 129_600 -> "${Math.round(seconds / 3600.0)} hours ago"
        else -> "${Math.round(seconds / 86_400.0)} days ago"
    }

    /** Rental links in the order to offer them on an Android phone: the app first, then the web. */
    fun rentLinks(rent: RentLinks): List<String> = listOfNotNull(rent.android, rent.web).filter { PlaceLinksText.isWebUrl(it) }.distinct()

    /** The view the server accepts: one box of at most 2° × 2°, from zoom 9; else nothing to ask. */
    fun viewBox(viewport: List<Bbox>, zoom: Double): Bbox? {
        if (zoom < MIN_ZOOM) return null
        return viewport.singleOrNull()?.takeIf { it.width <= 2.0 && it.height <= 2.0 }
    }
}
