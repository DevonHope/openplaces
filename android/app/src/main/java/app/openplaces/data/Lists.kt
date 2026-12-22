package app.openplaces.data

import kotlinx.serialization.Serializable
import java.io.File
import java.text.Normalizer
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale
import kotlin.math.abs

// The user's own lists of places (docs/API.md, "Lists"). Only their owner sees them; a home
// address is private, so nothing here is ever logged.

@Serializable
data class SavedList(
    val id: Long,
    /** home, work, want, been (the four everybody has) or custom. */
    val kind: String = "custom",
    val name: String = "",
    val icon: String = "\u2b50",
    val createdAt: String? = null,
    /** Newest first. */
    val items: List<ListItem> = emptyList(),
) {
    /** The four everybody has can be renamed, not deleted. */
    val fixed get() = kind != "custom"
}

@Serializable
data class ListItem(
    val id: Long,
    val listId: Long = 0,
    /** Null for a point, and while the server has no record of the place. */
    val placeId: Long? = null,
    /** Null for a point. */
    val placeName: String? = null,
    /** What to show: the owner's name for it, else the place's. */
    val name: String = "",
    val category: String? = null,
    val address: String? = null,
    val lat: Double = 0.0,
    val lon: Double = 0.0,
    val note: String = "",
    /** A day such as 2026-12-20. */
    val date: String? = null,
    val addedAt: String? = null,
) {
    val isPoint get() = placeName == null
}

@Serializable
data class ListsResponse(val lists: List<SavedList> = emptyList())

@Serializable
data class NewList(val name: String, val icon: String? = null)

@Serializable
data class ListPatch(val name: String? = null, val icon: String? = null)

/** A place ([placeId]) or a point with an address; null fields are left out. */
@Serializable
data class NewItem(
    val placeId: Long? = null,
    val lat: Double? = null,
    val lon: Double? = null,
    val address: String? = null,
    val name: String? = null,
    val note: String? = null,
    val date: String? = null,
)

/** Only what changes; "" removes a date or note, and gives a place its own name back. */
@Serializable
data class ItemPatch(val name: String? = null, val note: String? = null, val date: String? = null, val listId: Long? = null)

/** What the Save button is about: a place, or a point (an address, a dropped pin). */
data class SaveTarget(val placeId: Long?, val lat: Double, val lon: Double, val title: String, val address: String?) {
    val isPoint get() = placeId == null
}

/** Something saved, with the first list (in the server's order) it is on. */
data class Saved(val item: ListItem, val list: SavedList)

/** Rules for lists, from the one `/lists` answer (mirrors lists.js and layers/lists.js). */
object SavedPlaces {
    const val HOME = "home"
    const val WORK = "work"

    /** Icons offered for a new list; any one emoji will do. */
    val ICONS = listOf("\u2b50", "\u2764\ufe0f", "\ud83c\udf7d\ufe0f", "\u2615", "\ud83c\udf7a", "\ud83d\udecd\ufe0f", "\ud83c\udf81", "\ud83c\udfd6\ufe0f", "\ud83c\udf33", "\ud83e\udd7e", "\ud83c\udfac", "\ud83c\udfb5", "\ud83c\udfdb\ufe0f", "\u2708\ufe0f", "\ud83e\uddf3", "\ud83d\udc6a", "\ud83d\udc36", "\ud83c\udfe5", "\ud83d\udd27", "\ud83d\udccc")

    /** Words that find the home and work lists by kind, also after they were renamed. */
    private val WORDS = mapOf(
        HOME to setOf("home", "homes", "house"),
        WORK to setOf("work", "works", "workplace", "workplaces", "work places", "office"),
    )

    /** One line under an empty list: how to fill it. */
    fun hint(kind: String): String = when (kind) {
        HOME -> "Your home, your parents', a cottage: add the addresses you go home to."
        WORK -> "Your office, a second site, a client: add the addresses you work at."
        "want" -> "Places to go one day. Add them with \u201cSave\u201d on any place."
        "been" -> "Places you have been to. Add them with \u201cSave\u201d on any place."
        else -> "Nothing here yet. Add places with \u201cSave\u201d on any place."
    }

    /** Lower case, without accents or apostrophes, trimmed. */
    fun plain(s: String): String =
        Normalizer.normalize(s.lowercase(Locale.ROOT), Normalizer.Form.NFD).replace(Regex("\\p{M}"), "").replace(Regex("['\u2019]"), "").trim()

    /** One place once, one point once. */
    fun key(i: ListItem): String = i.placeId?.let { "p$it" } ?: "a${i.lat},${i.lon}"

    /** Everything once, with the first list it is on. */
    fun items(lists: List<SavedList>): List<Saved> {
        val seen = LinkedHashMap<String, Saved>()
        for (l in lists) for (i in l.items) seen.getOrPut(key(i)) { Saved(i, l) }
        return seen.values.toList()
    }

    fun same(i: ListItem, t: SaveTarget): Boolean =
        if (t.placeId != null) i.placeId == t.placeId else i.isPoint && abs(i.lat - t.lat) < 1e-5 && abs(i.lon - t.lon) < 1e-5

    /** Where [t] is saved: each list with its entry there. */
    fun at(lists: List<SavedList>, t: SaveTarget): List<Pair<SavedList, ListItem>> =
        lists.flatMap { l -> l.items.filter { same(it, t) }.map { l to it } }

    /** Places that are on a list: drawn by the lists layer, so not as ordinary markers too. */
    fun placeIds(lists: List<SavedList>): Set<Long> = lists.flatMapTo(HashSet()) { l -> l.items.mapNotNull { it.placeId } }

    /**
     * What is saved under a text: everything on a list named so (or found by kind: home,
     * work), then what has a name with a word starting so. [exact]: the text is the user's own
     * word for something saved, which is nobody else's business (no live search).
     */
    data class Found(val items: List<Saved>, val exact: Boolean)

    fun find(lists: List<SavedList>, text: String, limit: Int = 6): Found {
        val q = plain(text)
        if (q.length < 2) return Found(emptyList(), false)
        val named = lists.filter { l -> WORDS[l.kind]?.contains(q) == true || plain(l.name) == q }
        val namedIds = named.flatMapTo(HashSet()) { l -> l.items.map { it.id } }
        val ofList = named.flatMap { l -> l.items.map { Saved(it, l) } }
        val mine = items(lists).filter { it.item.id !in namedIds && (" " + plain(it.item.name)).contains(" $q") }
        val exact = ofList.isNotEmpty() || mine.any { it.item.isPoint && plain(it.item.name) == q }
        return Found((ofList + mine).distinctBy { key(it.item) }.take(limit), exact)
    }

    /** Homes and work places, to go to or from. */
    fun shortcuts(lists: List<SavedList>): List<Saved> =
        (lists.filter { it.kind == HOME } + lists.filter { it.kind == WORK }).flatMap { l -> l.items.map { Saved(it, l) } }

    /** The address, else the category, when it says more than the name. */
    fun where(i: ListItem): String? = i.address?.takeIf { it != i.name } ?: i.category

    /** The owner's own name for it ("" when it is the place's name, or a point's address). */
    fun ownName(i: ListItem): String = if (i.name == i.placeName || (i.isPoint && i.name == i.address)) "" else i.name

    fun count(n: Int) = if (n == 1) "1 place" else "$n places"

    /** "20 Dec 2026" (the phone's way); what the server sent when it isn't a day. */
    fun date(day: String, locale: Locale = Locale.getDefault()): String = runCatching {
        DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale).format(LocalDate.parse(day))
    }.getOrDefault(day)

    /** The same entry again, after "Undo" on a removal. */
    fun again(i: ListItem): NewItem {
        val note = i.note.ifBlank { null }
        val own = ownName(i).ifBlank { null }
        return if (i.placeId != null) NewItem(placeId = i.placeId, name = own, note = note, date = i.date)
        else NewItem(lat = i.lat, lon = i.lon, address = i.address, name = if (i.address == null) i.name else own, note = note, date = i.date)
    }

    /** What to send for [t]: a place by its id; a point with its address and the typed name, which a point without an address needs. */
    fun newItem(t: SaveTarget, name: String): NewItem {
        val typed = name.trim().ifEmpty { null }
        return if (t.placeId != null) NewItem(placeId = t.placeId, name = typed)
        else NewItem(lat = t.lat, lon = t.lon, address = t.address, name = typed ?: if (t.address == null) t.title else null)
    }

    /** One emoji, as the server takes it: no letters, digits, spaces or plain ASCII. */
    fun isIcon(s: String): Boolean {
        val t = s.trim()
        return t.codePointCount(0, t.length) in 1..10 &&
            t.codePoints().noneMatch { it < 0x80 || Character.isLetter(it) || Character.isWhitespace(it) }
    }

    /** The map image for a list's icon. */
    fun imageName(icon: String): String = "lists-" + icon.codePoints().toArray().joinToString("-") { Integer.toHexString(it) }

    /**
     * The lists layer's features: one per saved thing, with its first list's icon and its
     * name (the ordinary marker of a saved place is left out, so the name is shown here).
     */
    fun geoJson(saved: List<Saved>): String {
        val features = saved.joinToString(",") { s ->
            val props = kotlinx.serialization.json.buildJsonObject {
                put("key", kotlinx.serialization.json.JsonPrimitive(key(s.item)))
                put("icon", kotlinx.serialization.json.JsonPrimitive(imageName(s.list.icon)))
                put("name", kotlinx.serialization.json.JsonPrimitive(s.item.name))
            }
            """{"type":"Feature","geometry":{"type":"Point","coordinates":[${s.item.lon},${s.item.lat}]},"properties":$props}"""
        }
        return """{"type":"FeatureCollection","features":[$features]}"""
    }
}

/**
 * The last `/lists` answer in the app's private storage (no backup: see the backup rules), so
 * lists read offline. Kept with the server it came from; forgotten when the server changes.
 */
class ListsCache(private val file: File) {
    @Serializable
    private data class Copy(val server: String, val lists: List<SavedList>)

    fun read(server: String): List<SavedList>? = runCatching {
        ApiJson.decodeFromString(Copy.serializer(), file.readText()).takeIf { it.server == server }?.lists
    }.getOrNull()

    fun write(server: String, lists: List<SavedList>) {
        val tmp = File(file.parentFile, file.name + ".part")
        tmp.writeText(ApiJson.encodeToString(Copy.serializer(), Copy(server, lists)))
        if (!tmp.renameTo(file)) tmp.delete()
    }

    fun clear() {
        file.delete()
    }
}
