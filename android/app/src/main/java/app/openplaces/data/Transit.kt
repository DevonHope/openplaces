package app.openplaces.data

import kotlinx.serialization.Serializable
import java.time.Instant
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.TextStyle
import java.util.Locale
import kotlin.math.abs
import kotlin.math.roundToInt

// ---- docs/API.md, Public transit

@Serializable
data class TransitFeed(
    val id: String,
    val name: String = "",
    val url: String? = null,
    val licence: String? = null,
    val bbox: List<Double> = emptyList(),
    /** The timetable's last day (YYYY-MM-DD). */
    val until: String? = null,
    /** The timetable has ended: no departures. */
    val over: Boolean = false,
    val kinds: List<String> = emptyList(),
    val realtime: Boolean = false,
)

@Serializable
data class TransitInfo(val feeds: List<TransitFeed> = emptyList(), val tiles: String = "", val minZoom: Float = 8f, val maxZoom: Float = 15f)

@Serializable
data class TransitVehicle(
    val feed: String,
    val id: String,
    val label: String? = null,
    val route: String? = null,
    val line: String = "",
    val kind: String = "bus",
    val color: String = "#0F766E",
    val textColor: String = "#FFFFFF",
    val headsign: String? = null,
    val trip: String? = null,
    val date: String? = null,
    val start: String? = null,
    val lat: Double,
    val lon: Double,
    val bearing: Double? = null,
    val delay: Int? = null,
    val occupancy: Int? = null,
    val at: String? = null,
    /** Its place is worked out from when it is due at the next stops (it can be off by a stop). */
    val estimated: Boolean = false,
)

@Serializable
data class TransitLiveFeed(val id: String, val updatedAt: String? = null)

@Serializable
data class TransitView(val loading: Boolean = false, val feeds: List<TransitLiveFeed> = emptyList(), val vehicles: List<TransitVehicle> = emptyList())

/** A line found by `/transit/search`. */
@Serializable
data class TransitLine(
    val feed: String,
    val id: String,
    val short: String? = null,
    val long: String? = null,
    val kind: String = "bus",
    val color: String = "#0F766E",
    val textColor: String = "#FFFFFF",
    val agency: String? = null,
    /** Metres to its nearest stop; null without a position. */
    val distance: Double? = null,
    val vehicles: Int? = null,
) {
    val route get() = TransitRoute(feed, id, short, long, kind, color, textColor)
}

@Serializable
data class TransitSearchResponse(val likely: Boolean = false, val results: List<TransitLine> = emptyList())

@Serializable
data class TransitNews(val changed: Boolean = false, val feeds: Map<String, String>? = null)

@Serializable
data class TransitRoute(
    val feed: String,
    val id: String,
    val short: String? = null,
    val long: String? = null,
    val kind: String = "bus",
    val color: String = "#0F766E",
    val textColor: String = "#FFFFFF",
) {
    val sign get() = short ?: long ?: id
}

@Serializable
data class TransitStop(
    val feed: String = "",
    val id: String,
    val code: String? = null,
    val name: String = "",
    val lat: Double = 0.0,
    val lon: Double = 0.0,
    val wheelchair: Boolean? = null,
    val platforms: Int? = null,
)

@Serializable
data class Departure(
    val route: TransitRoute,
    val headsign: String? = null,
    val trip: String? = null,
    val date: String? = null,
    val start: String? = null,
    val platform: String? = null,
    /** With the stop's own offset: its digits are the local time to show. Empty for added runs. */
    val planned: String? = null,
    val expected: String? = null,
    val delay: Int? = null,
    /** scheduled, live, cancelled, skipped or added */
    val status: String = "scheduled",
    /** Runs every so many minutes; the time is a guess. */
    val loose: Boolean = false,
    val number: String? = null,
)

@Serializable
data class TransitAlert(val title: String = "", val text: String? = null, val url: String? = null, val until: String? = null)

@Serializable
data class StopDetails(
    val stop: TransitStop,
    val timezone: String? = null,
    val routes: List<TransitRoute> = emptyList(),
    val departures: List<Departure> = emptyList(),
    val alerts: List<TransitAlert> = emptyList(),
    val source: TransitFeed? = null,
    val liveAt: String? = null,
)

@Serializable
data class RouteDirection(val headsign: String = "", val variants: Int = 0, val stops: List<TransitStop> = emptyList())

@Serializable
data class RouteDetails(
    val route: TransitRoute,
    val agency: String? = null,
    val agencyUrl: String? = null,
    val url: String? = null,
    val vehicles: Int? = null,
    val alerts: List<TransitAlert> = emptyList(),
    val source: TransitFeed? = null,
    val directions: List<RouteDirection> = emptyList(),
    /** Courses to draw, each a list of [lon, lat]. */
    val lines: List<List<List<Double>>> = emptyList(),
)

@Serializable
data class TripCall(
    val stop: TransitStop,
    val platform: String? = null,
    val planned: String? = null,
    val expected: String? = null,
    val delay: Int? = null,
    val skipped: Boolean = false,
    val passed: Boolean = false,
)

@Serializable
data class TripDetails(
    val route: TransitRoute,
    val headsign: String? = null,
    val number: String? = null,
    val timezone: String? = null,
    val status: String = "scheduled",
    val alerts: List<TransitAlert> = emptyList(),
    val liveAt: String? = null,
    val source: TransitFeed? = null,
    val calls: List<TripCall> = emptyList(),
)

/** Words, times and drawing rules for transit (mirrors layers/transit.js). */
object TransitText {
    data class Kind(val id: String, val label: String, val color: String, val width: Float, val vehicle: String)

    /** From the most to the least prominent; drawn from the last to the first (rail on top). */
    val KINDS = listOf(
        Kind("rail", "Trains", "#475569", 3.2f, "Train"),
        Kind("subway", "Subway", "#1D4ED8", 3.6f, "Train"),
        Kind("ferry", "Ferries", "#0369A1", 2.4f, "Ferry"),
        Kind("tram", "Trams and streetcars", "#B91C1C", 2.6f, "Tram"),
        Kind("lift", "Cable cars", "#7E22CE", 2.2f, "Cable car"),
        Kind("bus", "Buses", "#0F766E", 1.9f, "Bus"),
    )

    fun kind(id: String) = KINDS.firstOrNull { it.id == id } ?: KINDS.last()

    /** Zoom from which a kind's stops show as full signs (smaller beads before, for the frequent kinds). */
    fun stopZoom(kind: String) = when (kind) { "bus" -> 16f; "tram", "lift" -> 15f; else -> 11f }

    val OCCUPANCY = listOf("Empty", "Many seats free", "Few seats free", "Standing room only", "Crowded", "Full", "Not taking passengers")

    fun occupancy(o: Int?) = o?.let { OCCUPANCY.getOrNull(it) }

    /** "HH:MM" from a time with the stop's own offset: shown as it is (the local time there). */
    fun clock(t: String?): String = t?.takeIf { it.length >= 16 }?.substring(11, 16) ?: ""

    fun late(seconds: Int): String {
        val m = (seconds / 60.0).roundToInt()
        return when {
            m == 0 -> "on time"
            m > 0 -> "$m min late"
            else -> "${-m} min early"
        }
    }

    /**
     * A stop's list is running out (fewer than 5 departures still ahead of a full list of 30):
     * worth asking again, once for this list ([asked] is the list last asked again for).
     */
    fun askAgain(d: StopDetails, asked: StopDetails?, now: Instant): Boolean =
        d !== asked && d.departures.size >= 30 &&
            d.departures.count { dep -> (minutesUntil(dep.expected ?: dep.planned, now) ?: -1) > 0 } < 5

    fun minutesUntil(t: String?, now: Instant): Long? = t?.takeIf { it.isNotEmpty() }?.let {
        runCatching { Math.round((OffsetDateTime.parse(it).toInstant().toEpochMilli() - now.toEpochMilli()) / 60_000.0) }.getOrNull()
    }

    /** What a departure row says. */
    data class DepartureLine(val main: String, val sub: String, val live: Boolean, val gone: Boolean)

    /** null for departures already gone more than a minute ago. */
    fun departureLine(d: Departure, now: Instant, zone: String?): DepartureLine? {
        val whenText = d.expected?.takeIf { it.isNotEmpty() } ?: d.planned?.takeIf { it.isNotEmpty() } ?: return null
        val min = minutesUntil(whenText, now) ?: return null
        if (min < -1) return null
        val gone = d.status == "cancelled" || d.status == "skipped"
        val otherDay = runCatching {
            val local = OffsetDateTime.parse(whenText)
            val today = zone?.let { now.atZone(ZoneId.of(it)).toLocalDate() } ?: now.atOffset(local.offset).toLocalDate()
            if (local.toLocalDate() != today) local.dayOfWeek.getDisplayName(TextStyle.SHORT, Locale.getDefault()) + " " else ""
        }.getOrDefault("")
        val main = when {
            gone -> clock(d.planned)
            min < 60 -> if (min < 1) "now" else "$min min"
            else -> otherDay + clock(whenText)
        }
        // An expected time alone is live too; without a delay there are no "late" words.
        val live = !d.expected.isNullOrEmpty()
        val sub = when {
            d.status == "cancelled" -> "cancelled"
            d.status == "skipped" -> "doesn't stop here"
            d.status == "added" -> "extra run"
            live && d.delay == null -> clock(whenText)
            live -> if (abs(d.delay!!) < 45) "${clock(whenText)} on time" else "${clock(whenText)} · ${late(d.delay)}"
            min < 60 -> (if (d.loose) "about " else "") + clock(whenText)
            d.loose -> "about"
            else -> "planned"
        }
        return DepartureLine(main, sub, live, gone)
    }

    /** "Times are local there (…)" when the stop's clock differs from the phone's, else null. */
    fun zoneNote(zone: String?, now: Instant, phone: ZoneId = ZoneId.systemDefault()): String? {
        val z = zone?.let { runCatching { ZoneId.of(it) }.getOrNull() } ?: return null
        val there = now.atZone(z)
        if (there.offset == now.atZone(phone).offset) return null
        return "Times are local there (${zone.replace('_', ' ')}, now ${"%02d:%02d".format(there.hour, there.minute)})."
    }

    /** A timetable's state, said plainly. */
    fun feedLine(f: TransitFeed): String = f.name + when {
        f.over -> ": ended on ${f.until}, no departures"
        f.until != null -> ": until ${f.until}"
        else -> ""
    } + if (f.realtime) ", live" else ""

    /** Why a stop has nothing to list. */
    fun noDepartures(source: TransitFeed?) =
        if (source?.over == true) "This timetable ended on ${source.until}, and the agency's new one isn't here yet."
        else "Nothing leaves here in the next 24 hours."

    fun liveNote(source: TransitFeed?, liveAt: String?, phone: ZoneId = ZoneId.systemDefault()): String = when {
        source?.realtime != true -> "Planned times; this agency offers no open live data."
        liveAt == null -> "No live data at the moment; times are planned."
        else -> "Live data from " + (runCatching {
            val t = OffsetDateTime.parse(liveAt).atZoneSameInstant(phone)
            "%02d:%02d:%02d".format(t.hour, t.minute, t.second)
        }.getOrDefault(liveAt))
    }

    /** A vehicle's sign text: the line, cut to 12 characters. */
    fun signText(line: String): String {
        val cps = line.codePoints().toArray()
        return if (cps.size > 12) String(cps, 0, 11) + "\u2026" else line
    }

    /** A colour from the feed as #rrggbb, or the fallback. */
    fun color(c: String?, fallback: String): String = c?.takeIf { Regex("^#[0-9a-fA-F]{6}$").matches(it) } ?: fallback

    /** The view to send: one box (the larger side across the antimeridian), from zoom 8. */
    fun viewBox(boxes: List<Bbox>, zoom: Double): Bbox? {
        if (zoom < 8.0) return null
        return boxes.maxByOrNull { it.width * it.height }
    }

    /**
     * Each agency once for the credits, without bracketed feed descriptions: "Springfield Transit
     * Commission (STC) (Static feed for beta realtime feed)" and "Springfield Transit Commission (STC)"
     * become one "Springfield Transit Commission", linked to the first one's terms.
     */
    fun agencies(feeds: List<TransitFeed>): List<Pair<String, String?>> {
        val seen = HashSet<String>()
        return feeds.mapNotNull { f ->
            val name = f.name.replace(Regex("\\s*[(\\[][^)\\]]*[)\\]]"), "").trim().ifEmpty { f.name.trim() }
            if (name.isEmpty() || !seen.add(name.lowercase(Locale.ROOT))) null
            else name to (f.licence ?: f.url)?.takeIf { PlaceLinksText.isWebUrl(it) }
        }
    }

    /** A found line's name: its long name, else its kind and number. */
    fun lineName(l: TransitLine): String = l.long?.takeIf { it.isNotBlank() } ?: "${kind(l.kind).vehicle} ${l.short ?: l.id}"

    /** "Bus · Example Transit · 5 on the road · 4.2 km away" (the distance only over 3 km). */
    fun lineSub(l: TransitLine, miles: Boolean = false): String = listOfNotNull(
        kind(l.kind).vehicle,
        l.agency?.takeIf { it.isNotBlank() },
        l.vehicles?.takeIf { it > 0 }?.let { "$it on the road" },
        l.distance?.takeIf { it > 3000 }?.let { DirectionsText.distance(it, miles) + " away" },
    ).joinToString(" · ")

    /** How many found lines to list: all (up to 8) when a line is likely meant, else the first two. */
    fun linesToList(likely: Boolean, lines: List<TransitLine>) = lines.take(if (likely) 8 else 2)

    const val ESTIMATED_NOTE = "Where it is on the map is an estimate, from when it is due at the next stops. This line's vehicles don't report their positions."

    /** Line widths by zoom (8, 11, 14, 17) for a kind, as the web. */
    fun widths(f: Float) = listOf(8f to 0.55f * f, 11f to 0.75f * f, 14f to 1.15f * f, 17f to 1.9f * f)
}
