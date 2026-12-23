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
    /** Each thing once (a saved place as saved), the nearest to [from] first; without [from] as they came. */
    fun order(places: List<PlaceSummary>, saved: List<Saved>, from: LatLon?): List<Hit> {
        val own = saved.mapNotNullTo(HashSet()) { it.item.placeId }
        val all = saved.map { Hit.OfSaved(it) } + places.filter { it.id !in own }.map { Hit.OfPlace(it) }
        return if (from == null) all else all.sortedBy { metres(from, it.at) }
    }

    /**
     * The box the map moves to. Everything found is in it, except what lies far from all the rest
     * (30 km, and five times as far as the middle one): one such place would make the others a dot.
     * Those are still on the map and in the list.
     */
    fun frame(hits: List<Hit>, from: LatLon?): Bbox? {
        if (hits.isEmpty()) return null
        val start = from ?: hits.first().at
        val near = hits.map { it.at to metres(start, it.at) }.sortedBy { it.second }
        val reach = maxOf(30_000.0, near[near.size / 2].second * 5)
        val shown = near.filter { it.second <= reach }.ifEmpty { near.take(1) }.map { it.first }
        return Bbox(shown.minOf { it.lon }, shown.minOf { it.lat }, shown.maxOf { it.lon }, shown.maxOf { it.lat })
    }

    /** As many as the server gives for one search. */
    const val LIMIT = 100

    /** "1 place", "24 places", "100+ places" when there may be more. */
    fun count(n: Int) = if (n == 1) "1 place" else if (n < LIMIT) "$n places" else "$LIMIT+ places"
}
