package app.openplaces.data

/** One thing a search found that has a spot on the map: a place, or something on the user's lists. */
sealed interface Hit {
    val at: LatLon
    val name: String

    data class OfPlace(val place: PlaceSummary) : Hit {
        override val at get() = LatLon(place.lat, place.lon)
        override val name get() = place.name
    }

    data class OfSaved(val saved: Saved) : Hit {
        override val at get() = LatLon(saved.item.lat, saved.item.lon)
        override val name get() = saved.item.name
    }
}

/** What a search found, as the map and the sheet under it show it (docs/DESIGN.md, Search in the app). */
object SearchHits {
    /**
     * Each thing once (a saved place as saved), the nearest to [from] first; without [from] as they came. When all
     * are far from the [middle] of the map, the one that [query] meant comes before them.
     */
    fun order(places: List<PlaceSummary>, saved: List<Saved>, from: LatLon?, query: String, middle: LatLon?): List<Hit> {
        val own = saved.mapNotNullTo(HashSet()) { it.item.placeId }
        val all = saved.map { Hit.OfSaved(it) } + places.filter { it.id !in own }.map { Hit.OfPlace(it) }
        val sorted = if (from == null) all else all.sortedBy { metres(from, it.at) }
        if (middle == null || anyNear(sorted, middle)) return sorted
        val meant = single(sorted, query)
        return meant + (sorted - meant.toSet())
    }

    /** So far from the middle of the map something still counts as near it, in metres. */
    const val REACH = 30_000.0
    private const val ONE_SPOT = 1_000.0
    private const val ENOUGH = 3
    private const val FEW = 8
    private const val CLOSE_ZOOM = 11.0

    fun anyNear(hits: List<Hit>, middle: LatLon) = hits.any { metres(middle, it.at) <= REACH }

    /**
     * Where the map goes after a search for [query], or null when it stays. Results stay local: the map goes no
     * farther than the nearest few around its middle, and not at all when it already shows some of them from close
     * by. Only a single result may be elsewhere, or a single one that is called just what was searched for.
     */
    fun frame(hits: List<Hit>, query: String, view: List<Bbox>, middle: LatLon, zoom: Double): Bbox? {
        if (hits.size == 1) return box(hits)
        val seen = hits.count { h -> view.any { h.at.lon in it.minLon..it.maxLon && h.at.lat in it.minLat..it.maxLat } }
        if (seen >= minOf(ENOUGH, hits.size) && seen > 0 && zoom >= CLOSE_ZOOM) return null
        val near = hits.filter { metres(middle, it.at) <= REACH }.sortedBy { metres(middle, it.at) }
        return box(near.take(FEW)) ?: box(single(hits, query))
    }

    /** The one result, or the only one called just what was searched for; the same place can be there twice. */
    fun single(hits: List<Hit>, query: String): List<Hit> {
        if (hits.size == 1) return hits
        val named = hits.filter { it.name.equals(query.trim(), ignoreCase = true) }
        return named.takeIf { l -> l.all { metres(l[0].at, it.at) <= ONE_SPOT } }.orEmpty()
    }

    private fun box(hits: List<Hit>) = hits.map { it.at }.takeIf { it.isNotEmpty() }
        ?.let { l -> Bbox(l.minOf { it.lon }, l.minOf { it.lat }, l.maxOf { it.lon }, l.maxOf { it.lat }) }

    /** As many as the server gives for one search. */
    const val LIMIT = 100

    /** "1 place", "24 places", "100+ places" when there may be more. */
    fun count(n: Int) = if (n == 1) "1 place" else if (n < LIMIT) "$n places" else "$LIMIT+ places"
}
