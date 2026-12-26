package app.openplaces.data

/**
 * Who wins space on a crowded map, as the server's in-bbox orders it (store/kinds.go): the best
 * known of every kind take turns, each kind with its share, so restaurants don't push out parks,
 * malls, hotels and offices. Used for the phone's copy offline.
 */
object PlaceMix {
    private fun re(s: String) = Regex(s, RegexOption.IGNORE_CASE)

    /** Kind, share of a crowded map, pattern (first match wins; the last takes everything). Keep in step with store/kinds.go. */
    private val KINDS = listOf(
        Triple("food", 0.30, re("restaurant|cafe|café|coffee|bakery|\\bbar\\b|\\bpub\\b|food|pizza|dessert|ice cream|\\btea\\b|deli\\b|diner|bistro|grill|steak|sushi|takeaway")),
        Triple("shop", 0.18, re("store|shop|market|\\bmall\\b|supplier|dealer|boutique|florist|butcher|wholesaler|grocer|pharmac")),
        Triple("health", 0.07, re("hospital|clinic|doctor|dent|medical|physio|optom|veterinar|health|therap|chiro")),
        Triple("nature", 0.13, re("\\bpark\\b|garden|playground|trail|beach|nature|field|zoo|\\blake\\b|river|pond|creek|\\bbay\\b|island|woods|wetland|reservoir|recreation ground")),
        Triple("culture", 0.10, re("museum|gallery|theat|cinema|library|attraction|venue|church|mosque|temple|synagogue|worship|monument|\\bart\\b|landmark")),
        Triple("travel", 0.12, re("station|airport|parking|hotel|hostel|motel|\\binn\\b|lodging|\\bbus\\b|transit|charging|\\bgas\\b|rental")),
        Triple("public", 0.07, re("government|office|school|college|university|police|fire|city hall|court|embassy|bank|\\batm\\b|post")),
        Triple("other", 0.03, Regex("")),
    )

    /** How many best-known candidates to choose from for [limit] places (as the server). */
    fun pool(limit: Int) = 5 * limit

    fun kindOf(category: String?): String {
        val c = category.orEmpty()
        if (c.isEmpty()) return "other"
        return KINDS.first { it.third.containsMatchIn(c) }.first
    }

    /** The best [limit] of [best] (best known first), each kind (of [category]) taking its share of turns. */
    fun <T> mix(best: List<T>, limit: Int, category: (T) -> String?): List<T> {
        val seen = HashMap<String, Int>()
        val share = KINDS.associate { it.first to it.second }
        return best.mapIndexed { i, p ->
            val k = kindOf(category(p))
            val n = (seen[k] ?: 0) + 1
            seen[k] = n
            Triple(p, n / share.getValue(k), i)
        }.sortedWith(compareBy<Triple<T, Double, Int>> { it.second }.thenBy { it.third }).take(limit).map { it.first }
    }
}
