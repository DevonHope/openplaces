package app.openplaces.data

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import java.net.URLEncoder
import java.util.Locale
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.roundToInt

// ---- the answer of POST /directions (docs/API.md, Directions)

@Serializable
data class RoutePoint(val lat: Double, val lon: Double, val name: String? = null)

@Serializable
data class SpokenTexts(val early: String? = null, val before: String? = null, val after: String? = null)

@Serializable
data class Lane(val directions: List<String> = emptyList(), val allowed: Boolean = false, val recommended: Boolean = false)

@Serializable
data class Step(
    val kind: String = "continue",
    val text: String = "",
    val spoken: SpokenTexts? = null,
    val streets: List<String> = emptyList(),
    val signs: List<String> = emptyList(),
    val distance: Double = 0.0,
    val duration: Double = 0.0,
    /** Index in the leg's line where the step begins. */
    val at: Int = 0,
    val lat: Double = 0.0,
    val lon: Double = 0.0,
    val bearing: Double? = null,
    val lanes: List<Lane>? = null,
    val exit: Int? = null,
)

/**
 * One stretch between two points. The mode is the leg's own: a transit route will mix walking
 * and riding legs, which will bring more fields (ignored here until then).
 */
@Serializable
data class Leg(
    val mode: String = "car",
    val distance: Double = 0.0,
    val duration: Double = 0.0,
    val line: String = "",
    val steps: List<Step> = emptyList(),
    /** Transit: with the place's offset (its digits are the local time). */
    val departs: String? = null,
    val arrives: String? = null,
    /** There when the leg's mode is "transit". */
    val ride: Ride? = null,
)

/** A stop on a ride, with its times (the place's offset; `expected` and `delay` null without live data). */
@Serializable
data class RideCall(
    val stop: TransitStop,
    val platform: String? = null,
    val planned: String? = null,
    val expected: String? = null,
    val delay: Int? = null,
)

/** One ride of a transit trip; `route`, stops and alerts are those of Public transit. */
@Serializable
data class Ride(
    val route: TransitRoute,
    val agency: String? = null,
    val headsign: String? = null,
    val trip: String? = null,
    val date: String? = null,
    val start: String? = null,
    val live: Boolean = false,
    /** No change: the vehicle goes on as this line. */
    val stay: Boolean = false,
    val from: RideCall,
    val to: RideCall,
    val between: List<RideCall> = emptyList(),
    val alerts: List<TransitAlert> = emptyList(),
)

@Serializable
data class RouteHas(val tolls: Boolean = false, val highways: Boolean = false, val ferries: Boolean = false)

@Serializable
data class Elevation(val interval: Double = 0.0, val heights: List<Double> = emptyList(), val climb: Double = 0.0, val descent: Double = 0.0)

@Serializable
data class Closure(
    val id: String,
    val kind: String = "closed",
    val road: String? = null,
    val from: String? = null,
    val to: String? = null,
    val description: String? = null,
    val directions: String? = null,
    val start: String? = null,
    val end: String? = null,
    val hours: String? = null,
    val inForce: Boolean = false,
    val routing: String? = null,
    /** [lon, lat] pairs; may be a single point. */
    val line: List<List<Double>> = emptyList(),
    val source: String? = null,
    val updatedAt: String? = null,
)

@Serializable
data class ClosuresResponse(
    val closures: List<Closure> = emptyList(),
    val truncated: Boolean = false,
    val credits: List<String> = emptyList(),
    /** Null while a road authority can't be reached. */
    val updatedAt: String? = null,
)

@Serializable
data class Route(
    val distance: Double = 0.0,
    val duration: Double = 0.0,
    /** "none": the time ignores traffic; say so next to car times. */
    val traffic: String? = null,
    val bbox: List<Double> = emptyList(),
    val has: RouteHas = RouteHas(),
    val avoidedClosures: List<Closure> = emptyList(),
    val crossedClosures: List<Closure> = emptyList(),
    val elevation: Elevation? = null,
    val legs: List<Leg> = emptyList(),
    /** Transit: when the trip leaves and arrives (delays included), changes, metres on foot. */
    val departs: String? = null,
    val arrives: String? = null,
    val changes: Int = 0,
    val walking: Double = 0.0,
) {
    val rides get() = legs.mapNotNull { it.ride }
}

@Serializable
data class DirectionsResponse(
    val mode: String = "car",
    val language: String? = null,
    val credits: List<String> = emptyList(),
    val points: List<RoutePoint> = emptyList(),
    val routes: List<Route> = emptyList(),
    /** Transit: the trips are in order of departure; this one is the best. */
    val best: Int = 0,
    val timezone: String? = null,
    /** Null when only planned times were used. */
    val liveAt: String? = null,
    val notes: List<String> = emptyList(),
    /** Page tokens for more trips before or after these; null when there are none. */
    val earlier: String? = null,
    val later: String? = null,
)

/** A stop the user picked: a known place, or a point. */
data class Stop(val lat: Double, val lon: Double, val name: String, val placeId: Long? = null)

/** What a transit trip should be like (Mode `transit`). */
data class TransitWishes(
    /** "now", "depart" (leave at [time]) or "arrive" (be there by [time]). */
    val whenKind: String = "now",
    /** "2026-12-31T08:30": the clock where the trip starts. */
    val time: String? = null,
    /** "", "changes" or "walking": less of them. */
    val prefer: String = "",
    val wheelchair: Boolean = false,
    val bikeToStop: Boolean = false,
)

data class DirectionsRequest(
    val stops: List<Stop>,
    val mode: String,
    val avoid: Set<String> = emptySet(),
    val hills: String? = null,
    val miles: Boolean = false,
    val language: String = "en",
    val alternatives: Int = 2,
    val transit: TransitWishes = TransitWishes(),
    /** `earlier` or `later` from an answer: more trips, everything else as in that request. */
    val page: String? = null,
) {
    fun json(): String = if (mode == "transit") transitJson() else buildJsonObject {
        putJsonArray("points") {
            for (s in stops) add(buildJsonObject {
                if (s.placeId != null) put("placeId", s.placeId) else {
                    put("lat", s.lat)
                    put("lon", s.lon)
                }
            })
        }
        put("mode", mode)
        if (avoid.isNotEmpty()) put("avoid", JsonArray(avoid.sorted().map { JsonPrimitive(it) }))
        if (mode == "bike" && hills != null) put("hills", hills)
        put("units", if (miles) "mi" else "km")
        put("language", language.take(20))
        // Alternatives only between two points.
        put("alternatives", if (stops.size == 2) alternatives else 0)
    }.toString()

    /** Transit takes two points and its own wishes; avoid, hills, alternatives and language have no effect. */
    private fun transitJson(): String = buildJsonObject {
        putJsonArray("points") {
            for (s in stops) add(buildJsonObject {
                if (s.placeId != null) put("placeId", s.placeId) else {
                    put("lat", s.lat)
                    put("lon", s.lon)
                }
            })
        }
        put("mode", "transit")
        put("units", if (miles) "mi" else "km")
        if (transit.whenKind != "now" && transit.time != null) {
            put("time", transit.time)
            put("arriveBy", transit.whenKind == "arrive")
        }
        if (transit.prefer.isNotEmpty()) put("prefer", transit.prefer)
        if (transit.wheelchair) put("wheelchair", true)
        else if (transit.bikeToStop) put("bikeToStop", true)
        page?.let { put("page", it) }
    }.toString()
}

/** Transit trips: pages of earlier and later trips joined to those in view. */
object TripPages {
    private fun key(r: Route) = (r.departs ?: "") + (r.arrives ?: "") + r.legs.joinToString(",") { it.ride?.trip ?: it.mode }

    /**
     * [more] added before ([earlier]) or after the trips of [now], each trip once. The answer's
     * best and its tokens: the new side's token from [more], the other side's kept.
     */
    fun join(now: DirectionsResponse, more: DirectionsResponse, earlier: Boolean): DirectionsResponse {
        val had = now.routes.map(::key).toHashSet()
        val fresh = more.routes.filter { had.add(key(it)) }
        return if (earlier) {
            now.copy(routes = fresh + now.routes, best = now.best + fresh.size, earlier = more.earlier, liveAt = more.liveAt ?: now.liveAt)
        } else {
            now.copy(routes = now.routes + fresh, later = more.later, liveAt = more.liveAt ?: now.liveAt)
        }
    }

    /** A trip's line of signs: rides, and walks or bike rides longer than 150 m. */
    fun chain(r: Route): List<Leg> = r.legs.filter { it.ride != null || it.distance > 150 }

    /** The legs to list: rides, and walks of 20 m or more (or the only leg). */
    fun legsToShow(r: Route): List<Leg> = r.legs.filter { it.ride != null || it.distance >= 20 || r.legs.size == 1 }

    fun summary(r: Route, far: (Double) -> String): String {
        val rides = r.legs.any { it.ride != null }
        return listOfNotNull(
            when {
                r.changes > 0 -> "${r.changes} change${if (r.changes > 1) "s" else ""}"
                rides -> "no changes"
                else -> "all the way on foot"
            },
            if (rides && r.walking >= 50) "${far(r.walking)} on foot" else null,
            if (r.legs.any { it.ride?.live == true }) "live" else null,
        ).joinToString(" · ")
    }
}

/** Encoded polylines with 6 decimals (MapLibre and Google helpers often assume 5). */
object Polyline6 {
    /** Lat/lon pairs. */
    fun decode(s: String): List<LatLon> {
        val out = ArrayList<LatLon>()
        var i = 0
        var lat = 0L
        var lon = 0L
        while (i < s.length) {
            val v = LongArray(2)
            for (k in 0..1) {
                var n = 0L
                var shift = 0
                var c: Int
                do {
                    if (i >= s.length) return out
                    c = s[i++].code - 63
                    n = n or ((c and 31).toLong() shl shift)
                    shift += 5
                } while (c >= 32)
                v[k] = if (n and 1L != 0L) (n shr 1).inv() else n shr 1
            }
            lat += v[0]
            lon += v[1]
            out += LatLon(lat / 1e6, lon / 1e6)
        }
        return out
    }

    fun encode(points: List<LatLon>): String {
        val sb = StringBuilder()
        var pLat = 0L
        var pLon = 0L
        fun put(v: Long) {
            var n = if (v < 0) (v shl 1).inv() else v shl 1
            while (n >= 0x20) {
                sb.append(((0x20 or (n and 0x1f).toInt()) + 63).toChar())
                n = n shr 5
            }
            sb.append((n.toInt() + 63).toChar())
        }
        for (p in points) {
            val lat = Math.round(p.lat * 1e6)
            val lon = Math.round(p.lon * 1e6)
            put(lat - pLat); put(lon - pLon)
            pLat = lat; pLon = lon
        }
        return sb.toString()
    }
}

/** Ground distance in metres between two nearby points (equirectangular, as the web does). */
fun metres(a: LatLon, b: LatLon): Double =
    hypot((a.lon - b.lon) * cos(a.lat * PI / 180), a.lat - b.lat) * 111_195.0

/** Words and numbers for routes (mirrors directions.js). */
object DirectionsText {
    val MODES = mapOf("car" to ("Car" to "driving"), "bike" to ("Bike" to "bicycling"), "walk" to ("Walk" to "walking"), "transit" to ("Transit" to "transit"))
    val AVOID = mapOf("tolls" to "Tolls", "highways" to "Highways", "ferries" to "Ferries")

    fun modeLabel(mode: String) = MODES[mode]?.first ?: mode.replaceFirstChar { it.titlecase(Locale.ROOT) }

    /** What can be avoided in a mode. */
    fun avoidable(mode: String) = when (mode) {
        "car" -> listOf("tolls", "highways", "ferries")
        "transit" -> emptyList()
        else -> listOf("ferries")
    }

    /** Miles where people use them (as the web: English in the US or the UK). */
    fun milesFor(locale: Locale) = locale.language == "en" && (locale.country == "US" || locale.country == "GB")

    fun distance(m: Double, miles: Boolean): String = if (miles) {
        if (m < 160) "${(m / 0.3048 / 10).roundToInt() * 10} ft" else String.format(Locale.getDefault(), if (m < 16_000) "%.1f mi" else "%.0f mi", m / 1609.344)
    } else {
        if (m < 995) "${(m / 10).roundToInt() * 10} m" else String.format(Locale.getDefault(), if (m < 99_500) "%.1f km" else "%.0f km", m / 1000)
    }

    fun height(m: Double, miles: Boolean) = if (miles) "${(m / 0.3048).roundToInt()} ft" else "${m.roundToInt()} m"

    fun duration(seconds: Double): String {
        val m = max(1, (seconds / 60).roundToInt())
        return when {
            m < 60 -> "$m min"
            m < 1440 -> "${m / 60} h ${m % 60} min"
            else -> "${m / 1440} d ${((m % 1440) / 60.0).roundToInt()} h"
        }
    }

    /** The two streets the route spends longest on: what tells routes apart. */
    fun via(r: Route): String {
        val sum = LinkedHashMap<String, Double>()
        for (s in r.legs.flatMap { it.steps }) s.streets.firstOrNull()?.let { sum[it] = (sum[it] ?: 0.0) + s.distance }
        return sum.entries.sortedByDescending { it.value }.take(2).joinToString(" and ") { it.key }
    }

    private val ARROWS = mapOf(
        "start" to "\u25cf", "arrive" to "\u2691", "arrive-right" to "\u2691", "arrive-left" to "\u2691",
        "slight-right" to "\u2197", "right" to "\u2192", "sharp-right" to "\u2198", "u-turn-right" to "\u21b7", "u-turn-left" to "\u21b6",
        "sharp-left" to "\u2199", "left" to "\u2190", "slight-left" to "\u2196", "ramp-right" to "\u2197", "ramp-left" to "\u2196",
        "exit-right" to "\u2197", "exit-left" to "\u2196", "keep-right" to "\u2197", "keep-left" to "\u2196",
        "roundabout" to "\u21bb", "roundabout-exit" to "\u2197", "ferry" to "\u26f4", "merge-right" to "\u2197", "merge-left" to "\u2196",
    )

    /** An arrow for a step; unknown kinds go straight on. */
    fun arrow(kind: String) = ARROWS[kind] ?: "\u2191"

    fun closureName(c: Closure): String = (c.road ?: "a road") + when {
        c.from != null && c.to != null -> " (${c.from} to ${c.to})"
        c.from != null -> " at ${c.from}"
        else -> ""
    }

    /**
     * Google Maps' documented directions URL (developers.google.com/maps/documentation/urls),
     * opened only when the user taps it.
     */
    fun googleMapsUrl(stops: List<Stop>, mode: String): String {
        fun at(s: Stop) = String.format(Locale.ROOT, "%.6f,%.6f", s.lat, s.lon)
        fun enc(v: String) = URLEncoder.encode(v, "UTF-8")
        val q = mutableListOf("api=1", "origin=" + enc(at(stops.first())), "destination=" + enc(at(stops.last())), "travelmode=" + (MODES[mode]?.second ?: "driving"))
        if (stops.size > 2) q += "waypoints=" + enc(stops.subList(1, stops.size - 1).joinToString("|") { at(it) })
        return "https://www.google.com/maps/dir/?" + q.joinToString("&")
    }

    /** "51.50734, -0.12776" typed as a stop. */
    fun parsePoint(text: String): Stop? {
        val m = Regex("""^\s*(-?\d{1,2}(?:\.\d+)?)\s*[,; ]\s*(-?\d{1,3}(?:\.\d+)?)\s*$""").find(text) ?: return null
        val lat = m.groupValues[1].toDouble()
        val lon = m.groupValues[2].toDouble()
        if (kotlin.math.abs(lat) > 90 || kotlin.math.abs(lon) > 180) return null
        return Stop(lat, lon, "${m.groupValues[1].toDouble()}, ${m.groupValues[2].toDouble()}")
    }
}

/** A route as one line with distances along it, for following it. */
class RouteGeometry(val route: Route) {
    /** Every point of every leg, in order (the joins between legs appear once per leg). */
    val points: List<LatLon>
    /** Metres from the start to each point. */
    val along: DoubleArray
    /** Each step, with its leg and where it starts along the route. */
    val steps: List<StepAt>
    val legStarts: IntArray

    data class StepAt(val leg: Int, val index: Int, val step: Step, val startAlong: Double)

    init {
        val pts = ArrayList<LatLon>()
        val starts = IntArray(route.legs.size)
        val stepsAt = ArrayList<StepAt>()
        val legPaths = route.legs.map { Polyline6.decode(it.line) }
        route.legs.forEachIndexed { li, leg ->
            starts[li] = pts.size
            pts += legPaths[li]
        }
        points = pts
        along = DoubleArray(pts.size)
        for (i in 1 until pts.size) along[i] = along[i - 1] + metres(pts[i - 1], pts[i])
        route.legs.forEachIndexed { li, leg ->
            leg.steps.forEachIndexed { si, st ->
                val idx = (starts[li] + st.at).coerceIn(0, max(0, pts.size - 1))
                stepsAt += StepAt(li, si, st, if (pts.isEmpty()) 0.0 else along[idx])
            }
        }
        steps = stepsAt
        legStarts = starts
    }

    val length get() = if (along.isEmpty()) 0.0 else along.last()
}

/** Where the user is on a route. */
data class Progress(
    /** Metres from the route line (how far off it). */
    val offBy: Double,
    val along: Double,
    /** Index into [RouteGeometry.steps] of the step being driven/ridden/walked. */
    val step: Int,
    /** Metres to the start of the next step (the next manoeuvre), or to the end. */
    val toNext: Double,
    val remainingDistance: Double,
    val remainingSeconds: Double,
    val leg: Int,
    val segment: Int,
)

/** Matches positions to a route: nearest segment, preferring to go on from the last one. */
class RouteTracker(val geometry: RouteGeometry) {
    private var lastSegment = 0

    fun locate(at: LatLon): Progress? {
        val pts = geometry.points
        if (pts.size < 2) return null
        // Go on from where we were (routes can come back near themselves); search all if that fails.
        var best = nearest(at, (lastSegment - 3).coerceAtLeast(0), pts.size - 2)
        if (best.second > NEAR_METRES) {
            val all = nearest(at, 0, pts.size - 2)
            if (all.second < best.second) best = all
        }
        val (seg, dist, frac) = best
        lastSegment = seg
        val along = geometry.along[seg] + (geometry.along[seg + 1] - geometry.along[seg]) * frac
        val steps = geometry.steps
        var current = 0
        for (i in steps.indices) if (steps[i].startAlong <= along + 0.5) current = i
        val nextStart = steps.getOrNull(current + 1)?.startAlong ?: geometry.length
        val toNext = (nextStart - along).coerceAtLeast(0.0)
        // Time left: the rest of this step by its share, and every later step.
        val cur = steps.getOrNull(current)
        val curLen = (nextStart - (cur?.startAlong ?: 0.0)).coerceAtLeast(1.0)
        val rest = (cur?.step?.duration ?: 0.0) * (toNext / curLen) + steps.drop(current + 1).sumOf { it.step.duration }
        val leg = geometry.legStarts.indexOfLast { it <= seg }.coerceAtLeast(0)
        return Progress(dist, along, current, toNext, (geometry.length - along).coerceAtLeast(0.0), rest, leg, seg)
    }

    private fun nearest(p: LatLon, from: Int, to: Int): Triple<Int, Double, Double> {
        val pts = geometry.points
        var bestSeg = from
        var bestDist = Double.MAX_VALUE
        var bestFrac = 0.0
        val k = cos(p.lat * PI / 180)
        for (i in from..to) {
            val a = pts[i]
            val b = pts[i + 1]
            // In local metres around p.
            val ax = (a.lon - p.lon) * k * 111_195.0
            val ay = (a.lat - p.lat) * 111_195.0
            val bx = (b.lon - p.lon) * k * 111_195.0
            val by = (b.lat - p.lat) * 111_195.0
            val dx = bx - ax
            val dy = by - ay
            val len2 = dx * dx + dy * dy
            val t = if (len2 == 0.0) 0.0 else (-(ax * dx + ay * dy) / len2).coerceIn(0.0, 1.0)
            val d = hypot(ax + t * dx, ay + t * dy)
            if (d < bestDist) {
                bestDist = d; bestSeg = i; bestFrac = t
            }
        }
        return Triple(bestSeg, bestDist, bestFrac)
    }

    companion object {
        const val NEAR_METRES = 60.0
    }
}

/**
 * Decides when the user has clearly left the route: far from it (more than [minMetres], or more
 * when the position is vague) for several fixes in a row over some seconds; and lets a new route
 * be asked for at a bounded rate (the wait doubles while new routes don't help).
 */
class OffRouteGate(
    private val minMetres: Double = 50.0,
    private val fixes: Int = 3,
    private val holdMs: Long = 8_000,
    private val minGapMs: Long = 20_000,
    private val maxGapMs: Long = 120_000,
) {
    private var offSince = -1L
    private var offCount = 0
    private var lastAsk = Long.MIN_VALUE / 2
    /** The wait before the next ask: none at first, then [minGapMs], doubling to [maxGapMs]. */
    private var wait = 0L
    private var gap = minGapMs

    /** Feeds one position; true when a new route should be asked for now. */
    fun update(offBy: Double, accuracy: Double, nowMs: Long): Boolean {
        val limit = max(minMetres, accuracy * 1.5)
        if (offBy <= limit) {
            offCount = 0
            offSince = -1
            // Back on a route: the next detour may ask soon again.
            gap = minGapMs
            wait = minOf(wait, minGapMs)
            return false
        }
        if (offCount++ == 0) offSince = nowMs
        if (offCount < fixes || nowMs - offSince < holdMs) return false
        if (nowMs - lastAsk < wait) return false
        lastAsk = nowMs
        wait = gap
        gap = (gap * 2).coerceAtMost(maxGapMs)
        offCount = 0
        offSince = -1
        return true
    }
}

/** When to say the server's voice texts: early and right before a manoeuvre, and after it. */
class VoicePlanner(mode: String) {
    private val earlyAt = when (mode) { "car" -> 800.0; "bike" -> 250.0; else -> 120.0 }
    private val beforeAt = when (mode) { "car" -> 120.0; "bike" -> 40.0; else -> 25.0 }
    private var said = HashSet<String>()
    private var lastStep = -1

    /** What to say now, or null. [next] is the step coming up (null at the end). */
    fun next(stepIndex: Int, current: Step?, next: Step?, toNext: Double): String? {
        if (stepIndex != lastStep) {
            val first = lastStep == -1
            lastStep = stepIndex
            if (!first) current?.spoken?.after?.let { if (said.add("after-$stepIndex")) return it }
        }
        val n = next ?: return null
        val nextIndex = stepIndex + 1
        if (toNext <= beforeAt) n.spoken?.before?.let { if (said.add("before-$nextIndex")) { said.add("early-$nextIndex"); return it } }
        if (toNext <= earlyAt && toNext > beforeAt * 1.5) n.spoken?.early?.let { if (said.add("early-$nextIndex")) return it }
        return null
    }
}
