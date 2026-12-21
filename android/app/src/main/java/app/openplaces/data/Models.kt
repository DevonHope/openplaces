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
    val mapStyleUrl: String? = null,
    val defaultCenter: LatLon? = null,
    val defaultZoom: Double? = null,
    val placeCount: Long = 0,
    val attribution: String? = null,
    val app: AppRelease? = null,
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
)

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
) {
    fun summary() = PlaceSummary(id, name, category, lat, lon, address, rating, reviewCount, priceRange, thumbnail)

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
