package app.openplaces.data

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

/** JSON as the server sends it (docs/API.md). Unknown fields are ignored so a newer server
 *  can add fields without breaking older apps. */
val ApiJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    coerceInputValues = true
}

@Serializable
data class Me(val user: String, val tokenName: String? = null)

@Serializable
data class LatLon(val lat: Double, val lon: Double)

/** The APK the server offers (`config.app`). */
@Serializable
data class AppRelease(
    val versionName: String,
    val versionCode: Int,
    val size: Long = 0,
    val sha256: String,
    val downloadPath: String = "/api/v1/app/apk",
)

@Serializable
data class ServerConfig(
    val name: String = "OpenPlaces",
    /** The standard look, for clients that don't know [looks]. */
    val mapStyleUrl: String? = null,
    /** Ways to draw the base map; "standard" first. */
    val looks: List<Look> = emptyList(),
    val defaultCenter: LatLon? = null,
    val defaultZoom: Double? = null,
    val placeCount: Long = 0,
    val attribution: String? = null,
    val app: AppRelease? = null,
    /** Null when the server has no router (or can't reach it now): hide directions. */
    val directions: DirectionsConfig? = null,
    val closures: ClosuresConfig? = null,
    val trafficColors: TrafficColorsConfig? = null,
    /** Null when the server knows no street addresses: hide everything about them. */
    val addresses: AddressesConfig? = null,
    /** Regions can be found by name (`/areas`); missing on older servers. */
    val areas: AreasConfig? = null,
    /** A copy of all places for the phone (`/sync`); missing on older servers. */
    val sync: SyncConfig? = null,
)

@Serializable
data class DirectionsConfig(val modes: List<String> = emptyList(), val maxStops: Int = 2)

@Serializable
data class ClosuresConfig(val credits: List<String> = emptyList())

@Serializable
data class TrafficColorsConfig(
    val tiles: String,
    val tileSize: Int = 512,
    val minZoom: Float = 8f,
    val maxZoom: Float = 17f,
    val attribution: String? = null,
    val terms: String? = null,
)

@Serializable
data class PlaceSummary(
    val id: Long,
    val name: String,
    val category: String? = null,
    val lat: Double,
    val lon: Double,
    val address: String? = null,
    val rating: Double? = null,
    val reviewCount: Int = 0,
    val priceRange: String? = null,
    val thumbnail: String? = null,
    /** How well known, on the scale of review counts (more for big parks, town halls...). */
    val prominence: Long? = null,
    /** "google", "osm" or both. */
    val sources: List<String> = emptyList(),
    /** The id this place had while only OpenStreetMap knew it; a place held under that id is replaced by this one. */
    val osmPlaceId: Long? = null,
) {
    val rank: Long get() = prominence ?: reviewCount.toLong()
}

@Serializable
data class PlacesResponse(val places: List<PlaceSummary> = emptyList(), val truncated: Boolean = false)

@Serializable
data class Category(val name: String, val count: Int = 0)

@Serializable
data class CategoriesResponse(val categories: List<Category> = emptyList())

@Serializable
data class DayHours(val day: String, val hours: List<String> = emptyList())

@Serializable
data class CompleteAddress(
    val street: String? = null,
    val city: String? = null,
    val postalCode: String? = null,
    val state: String? = null,
    val country: String? = null,
    val borough: String? = null,
)

@Serializable
data class AboutOption(val name: String, val enabled: Boolean = true)

@Serializable
data class AboutSection(val id: String? = null, val name: String, val options: List<AboutOption> = emptyList())

@Serializable
data class Review(
    val author: String? = null,
    val authorPhoto: String? = null,
    val authorUrl: String? = null,
    val rating: Int? = null,
    val `when`: String? = null,
    val publishedAt: String? = null,
    val text: String? = null,
    val images: List<String> = emptyList(),
)

@Serializable
data class PlaceImage(val title: String? = null, val url: String)

@Serializable
data class ExternalLink(val source: String? = null, val url: String)

@Serializable
data class PlaceLinks(
    val source: String? = null,
    val menu: String? = null,
    val reservations: List<ExternalLink> = emptyList(),
    val orderOnline: List<ExternalLink> = emptyList(),
)

@Serializable
data class OsmDiff(val field: String, val value: String)

/** `Place.osm` (docs/API.md). Showing any of it needs the ODbL credit. */
@Serializable
data class OsmInfo(
    val id: String? = null,
    val url: String? = null,
    val name: String? = null,
    val otherNames: List<String> = emptyList(),
    val updatedAt: String? = null,
    val checkedAt: String? = null,
    val distance: Double? = null,
    val openingHours: String? = null,
    val area: Double? = null,
    val filled: List<String> = emptyList(),
    val differs: List<OsmDiff> = emptyList(),
)

@Serializable
data class Owner(val name: String? = null, val url: String? = null)

@Serializable
data class Place(
    val id: Long,
    val name: String,
    val category: String? = null,
    val lat: Double,
    val lon: Double,
    val address: String? = null,
    val rating: Double? = null,
    val reviewCount: Int = 0,
    val priceRange: String? = null,
    val thumbnail: String? = null,
    val categories: List<String> = emptyList(),
    val phone: String? = null,
    val emails: List<String> = emptyList(),
    val website: String? = null,
    val plusCode: String? = null,
    val timezone: String? = null,
    val status: String? = null,
    val description: String? = null,
    val hours: List<DayHours> = emptyList(),
    val completeAddress: CompleteAddress? = null,
    val about: List<AboutSection> = emptyList(),
    val reviewsPerRating: Map<String, Int>? = null,
    val reviews: List<Review> = emptyList(),
    val images: List<PlaceImage> = emptyList(),
    val links: PlaceLinks? = null,
    val owner: Owner? = null,
    val updatedAt: String? = null,
    val prominence: Long? = null,
    val sources: List<String> = emptyList(),
    val osmPlaceId: Long? = null,
    /** What OpenStreetMap knows about the place; null when it doesn't. */
    val osm: OsmInfo? = null,
) {
    fun summary() = PlaceSummary(id, name, category, lat, lon, address, rating, reviewCount, priceRange, thumbnail, prominence, sources, osmPlaceId)

    val rank: Long get() = prominence ?: reviewCount.toLong()

    /** Star counts for 5 down to 1, for the histogram; null when the server has none. */
    fun ratingHistogram(): List<Pair<Int, Int>>? {
        val counts = reviewsPerRating ?: return null
        val rows = (5 downTo 1).map { it to (counts[it.toString()] ?: 0) }
        return rows.takeIf { r -> r.any { it.second > 0 } }
    }
}

@Serializable
data class LiveSearchRequest(val q: String, val lat: Double, val lon: Double)

/** A rectangle the user asked the server to collect in full (docs/API.md, Regions). */
@Serializable
data class Region(
    val id: Long,
    val name: String,
    /** `[minLon, minLat, maxLon, maxLat]` */
    val bbox: List<Double>,
    val details: Boolean = false,
    /** `queued`, `collecting`, `details` or `done` */
    val status: String = "queued",
    val searchesDone: Int = 0,
    val searchesTotal: Int = 0,
    val detailsDone: Int = 0,
    val detailsTotal: Int = 0,
    val placeCount: Int = 0,
    val createdAt: String? = null,
    val finishedAt: String? = null,
    /** The towns of a whole province or country: no area to save a map of. */
    val wide: Boolean = false,
) {
    val isDone get() = status == "done"
    fun box(): Bbox? = bbox.takeIf { it.size == 4 }?.let { Bbox(it[0], it[1], it[2], it[3]) }
}

@Serializable
data class RegionsResponse(val regions: List<Region> = emptyList())

@Serializable
data class CreateRegionRequest(val name: String, val bbox: List<Double>, val details: Boolean)

@Serializable
data class PlacesChanged(val bbox: List<Double> = emptyList())

// ---- Meshtastic (never stored on the phone)

@Serializable
data class MeshNode(
    val id: String,
    val name: String = "",
    val shortName: String = "",
    val lat: Double,
    val lon: Double,
    /** `router` or `client` */
    val kind: String = "client",
    /** `online`, `recent` or `stale` */
    val status: String = "stale",
    val lastHeard: String? = null,
)

@Serializable
data class MeshNodesResponse(val nodes: List<MeshNode> = emptyList(), val truncated: Boolean = false)

@Serializable
data class MeshLink(val id: String, val name: String = "", val lat: Double, val lon: Double, val direction: String = "via", val lastHeard: String? = null)

@Serializable
data class MeshNodeDetail(
    val id: String,
    val name: String = "",
    val shortName: String = "",
    val lat: Double,
    val lon: Double,
    val kind: String = "client",
    val status: String = "stale",
    val lastHeard: String? = null,
    val role: String? = null,
    val hardware: String? = null,
    val firmware: String? = null,
    val region: String? = null,
    val modemPreset: String? = null,
    val channels: List<String> = emptyList(),
    val altitude: Double? = null,
    val precisionBits: Int? = null,
    val precisionMeters: Double = 0.0,
    val batteryLevel: Int? = null,
    val externalPower: Boolean = false,
    val voltage: Double? = null,
    val uptimeSeconds: Long? = null,
    val onlineLocalNodes: Int? = null,
    val links: List<MeshLink> = emptyList(),
)

// ---- notes, photos and videos

@Serializable
data class Media(
    val id: String,
    val placeId: Long? = null,
    val placeName: String? = null,
    val author: String? = null,
    val mine: Boolean = false,
    val visibility: String = "everyone",
    val noteId: Long? = null,
    val type: String = "image/jpeg",
    val width: Int? = null,
    val height: Int? = null,
    val hasThumb: Boolean = false,
    val size: Long = 0,
    val createdAt: String? = null,
) {
    val isVideo get() = type.startsWith("video/")
}

@Serializable
data class Note(
    val id: Long,
    val placeId: Long? = null,
    val placeName: String? = null,
    val author: String? = null,
    val mine: Boolean = false,
    val visibility: String = "everyone",
    val text: String = "",
    val createdAt: String? = null,
    val updatedAt: String? = null,
    val media: List<Media> = emptyList(),
)

@Serializable
data class Contributions(val notes: List<Note> = emptyList(), val media: List<Media> = emptyList(), val admin: Boolean = false) {
    val isEmpty get() = notes.isEmpty() && media.isEmpty()
}

@Serializable
data class ContributionPlace(val id: Long, val name: String = "", val lat: Double, val lon: Double, val notes: Int = 0, val media: Int = 0)

@Serializable
data class ContributionPlacesResponse(val places: List<ContributionPlace> = emptyList())

@Serializable
data class NoteRequest(val text: String, val visibility: String)

@Serializable
data class NotePatch(val text: String? = null, val visibility: String? = null)

@Serializable
data class UploadRequest(val size: Long, val visibility: String, val noteId: Long? = null)

/** A resumable upload on the server. */
@Serializable
data class Upload(
    val id: String,
    val placeId: Long? = null,
    val noteId: Long? = null,
    val visibility: String = "everyone",
    val size: Long,
    val offset: Long = 0,
    val chunkSize: Long = 1_048_576,
)

@Serializable
data class ContributionsChanged(val placeId: Long)

@Serializable
data class AreasConfig(val credit: String? = null)

@Serializable
data class SyncConfig(val places: Long = 0)

/** A city, town, village or larger region found by name (`/areas`), to add as a region. */
@Serializable
data class Area(
    val id: String,
    val name: String,
    /** city, town, village, suburb, region or province */
    val kind: String = "",
    @kotlinx.serialization.SerialName("in") val inside: String? = null,
    val lat: Double,
    val lon: Double,
    /** `[minLon, minLat, maxLon, maxLat]` */
    val bbox: List<Double>,
    /** Width and height. */
    val km: List<Double> = emptyList(),
    /** Over 150 km wide or high: its towns have to be added one by one. */
    val tooLarge: Boolean = false,
)

@Serializable
data class AreasResponse(val areas: List<Area> = emptyList())
