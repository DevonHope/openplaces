package app.openplaces.data

/** How Explore shows the places (docs/DESIGN.md "Views of the places"). */
object PlaceViews {
    enum class View(val label: String) { MAP("Map"), SPLIT("Split"), LIST("List") }

    enum class Sort(val label: String) { KNOWN("Best known"), RATING("Highest rated"), DISTANCE("Nearest") }

    const val GOOD_RATING = 4.0

    /** Phones offer Map and List; the split view needs room for the list beside the map. */
    fun offered(wide: Boolean): List<View> = if (wide) View.entries else listOf(View.MAP, View.LIST)

    /** The remembered view as this screen can show it: split falls back to the map on phones. */
    fun shown(view: View, wide: Boolean): View = if (view in offered(wide)) view else View.MAP

    /** "4+ stars" counts for the map and the list. */
    fun filter(places: List<PlaceSummary>, fourPlus: Boolean, keep: Long? = null): List<PlaceSummary> =
        if (!fourPlus) places else places.filter { (it.rating ?: 0.0) >= GOOD_RATING || it.id == keep }

    /** Best known first; by rating (more reviews first when equal, none last); or nearest to [center] first. Ties keep the name order. */
    fun sort(places: List<PlaceSummary>, sort: Sort, center: LatLon?): List<PlaceSummary> {
        val byName = compareBy<PlaceSummary> { it.name.lowercase() }
        return when (sort) {
            Sort.KNOWN -> places.sortedWith(compareByDescending<PlaceSummary> { it.rank }.then(byName))
            Sort.RATING -> places.sortedWith(compareBy<PlaceSummary> { it.rating == null }.thenByDescending { it.rating ?: 0.0 }.thenByDescending { it.reviewCount }.then(byName))
            Sort.DISTANCE -> if (center == null) places.sortedWith(byName)
                else places.sortedWith(compareBy<PlaceSummary> { metres(center, LatLon(it.lat, it.lon)) }.then(byName))
        }
    }

    /** The list's rows: the map's places, filtered and sorted. */
    fun rows(places: List<PlaceSummary>, fourPlus: Boolean, sort: Sort, center: LatLon?): List<PlaceSummary> =
        sort(filter(places, fourPlus), sort, center)

    /** A stored view, else the map. */
    fun parse(name: String?) = View.entries.firstOrNull { it.name == name } ?: View.MAP

    fun parseSort(name: String?) = Sort.entries.firstOrNull { it.name == name } ?: Sort.KNOWN
}
