package app.openplaces.data

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import kotlin.math.hypot

/**
 * How places look on the map, the same as the web map (server/internal/web/static/map.js):
 * every place its own coloured dot by kind, with its name; where they would overlap the better
 * known one wins (rank = position in the server's answer, best known first), and from
 * [ALL_ZOOM] every place has a dot even when names collide.
 */
object PlaceMarkers {
    const val ALL_ZOOM = 17f

    /** How many of the best known try for a name: some 80 fit on a phone. */
    const val NAMED = 300

    data class Kind(val id: String, val color: String, val pattern: Regex)

    private fun re(s: String) = Regex(s, RegexOption.IGNORE_CASE)

    /** First match wins; the last one catches everything. Keep in step with map.js KINDS. */
    val KINDS = listOf(
        Kind("food", "#c2410c", re("restaurant|cafe|café|coffee|bakery|bar\\b|pub\\b|food|pizza|dessert|ice cream|tea|deli|diner|bistro|grill|steak|sushi")),
        Kind("shop", "#1d4ed8", re("store|shop|market|mall|supplier|dealer|boutique|florist|butcher|wholesaler|grocer")),
        Kind("health", "#be123c", re("hospital|clinic|doctor|dent|pharmac|medical|physio|optom|veterinar|health|therap|chiro")),
        Kind("nature", "#15803d", re("park\\b|garden|playground|trail|beach|nature|field|zoo|lake|river|pond|creek|bay\\b|island|woods|wetland|reservoir|recreation ground")),
        Kind("culture", "#7e22ce", re("museum|gallery|theat|cinema|library|attraction|venue|church|mosque|temple|synagogue|monument|art\\b")),
        Kind("travel", "#0369a1", re("station|airport|parking|hotel|hostel|bus\\b|transit|charging|gas|rental")),
        Kind("public", "#475569", re("government|office|school|college|university|police|fire|city hall|court|embassy|bank|atm|post")),
        /** Search results, whatever they are (never matched by a category). */
        Kind("found", "#dc2626", Regex("(?!)")),
        Kind("other", "#0f766e", re(".")),
    )

    fun kindOf(category: String?): Kind = KINDS.firstOrNull { it.pattern.containsMatchIn(category.orEmpty()) } ?: KINDS.last()

    /**
     * The places to draw: [places] in the server's order (best known first), plus [selected]
     * at the end if it isn't among them (a search hit outside the loaded set).
     */
    fun shown(places: List<PlaceSummary>, selected: PlaceSummary?, found: List<PlaceSummary> = emptyList()): List<PlaceSummary> {
        val ids = found.mapTo(HashSet()) { it.id }
        val all = found + places.filter { it.id !in ids }
        return dropReplaced(if (selected == null || all.any { it.id == selected.id }) all else all + selected)
    }

    /**
     * Without places another one replaces: a listed place whose `osmPlaceId` is the id of an
     * OpenStreetMap-only one in the same list (docs/API.md, PlaceSummary).
     */
    fun dropReplaced(places: List<PlaceSummary>): List<PlaceSummary> {
        val replaced = places.mapNotNullTo(HashSet()) { it.osmPlaceId }
        return if (replaced.isEmpty()) places else places.filter { it.id !in replaced }
    }

    private val TRANSIT_STOP = Regex("\\b(bus|tram|streetcar|trolleybus|light rail|transit|subway|metro|ferry) stop\\b|\\bplatform\\b", RegexOption.IGNORE_CASE)

    /** With the transit layer on, its stops show the stop: a place that is only a stop would be there twice. */
    fun withoutTransitStops(places: List<PlaceSummary>, keep: Long?): List<PlaceSummary> =
        places.filter { it.id == keep || !TRANSIT_STOP.containsMatchIn(it.category.orEmpty()) }

    /** GeoJSON for the places source; each point carries `id`, `key`, `name`, `kind` and `rank`. */
    fun geoJson(places: List<PlaceSummary>, found: Set<Long> = emptySet()): String = buildJsonObject {
        put("type", "FeatureCollection")
        putJsonArray("features") {
            places.forEachIndexed { rank, p ->
                add(buildJsonObject {
                    put("type", "Feature")
                    putJsonObject("geometry") {
                        put("type", "Point")
                        put("coordinates", JsonArray(listOf(JsonPrimitive(p.lon), JsonPrimitive(p.lat))))
                    }
                    putJsonObject("properties") {
                        put("id", p.id)
                        put("key", p.id.toString()) // to compare with: the map does so only up to 7 digits for numbers
                        put("name", p.name)
                        put("kind", if (p.id in found) "found" else kindOf(p.category).id)
                        put("rank", rank)
                    }
                })
            }
        }
    }.toString()

    /** The label font: the first one the style itself uses, preferring an upright one. */
    fun pickFont(styleFonts: List<List<String>>): List<String> {
        val usable = styleFonts.filter { it.isNotEmpty() }
        return usable.firstOrNull { !Regex("italic|oblique", RegexOption.IGNORE_CASE).containsMatchIn(it[0]) }
            ?: usable.firstOrNull() ?: listOf("Noto Sans Regular")
    }

    /** The base map's own shop and POI symbols would show the same places twice; transit stays. */
    fun hidesBaseLayer(sourceLayer: String?, layerId: String) = sourceLayer == "poi" && !layerId.contains("transit")
}

/** What a tap on the map means, from the places under the finger. */
object TapSelection {
    /** A place under the finger: its id and how far its dot is from the touch, in px. */
    data class Hit(val id: Long, val distancePx: Float)

    sealed interface Result {
        data object Nothing : Result
        data class Open(val id: Long) : Result
        /** Several places on one spot (a mall, a market hall): let the user pick, nearest first. */
        data class Choose(val ids: List<Long>) : Result
    }

    /**
     * The nearest place opens. If others sit at practically the same spot as it (within
     * [samePlacePx] further than the nearest), the user chooses among them.
     */
    fun choose(hits: List<Hit>, samePlacePx: Float): Result {
        val nearest = hits.groupBy { it.id }.map { (id, h) -> Hit(id, h.minOf { it.distancePx }) }.sortedBy { it.distancePx }
        if (nearest.isEmpty()) return Result.Nothing
        val spot = nearest.filter { it.distancePx - nearest[0].distancePx <= samePlacePx }
        return if (spot.size == 1) Result.Open(spot[0].id) else Result.Choose(spot.map { it.id })
    }

    fun distance(ax: Float, ay: Float, bx: Float, by: Float) = hypot(ax - bx, ay - by)
}
