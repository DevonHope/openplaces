package app.openplaces.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.Bbox
import app.openplaces.data.DirectionsConfig
import app.openplaces.data.DirectionsRequest
import app.openplaces.data.DirectionsResponse
import app.openplaces.data.DirectionsText
import app.openplaces.data.LatLon
import app.openplaces.data.OffRouteGate
import app.openplaces.data.PlaceSummary
import app.openplaces.data.Progress
import app.openplaces.data.Route
import app.openplaces.data.RouteGeometry
import app.openplaces.data.RouteTracker
import app.openplaces.data.Stop
import app.openplaces.data.TransitWishes
import app.openplaces.data.AddressResult
import app.openplaces.data.AddressText
import app.openplaces.data.GeocodeResponse
import kotlinx.coroutines.async
import app.openplaces.data.TripPages
import app.openplaces.data.VoicePlanner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.Locale

/** One mode's answer: still asking, the routes (with their geometry), or why not. */
sealed interface ModeResult {
    data object Asking : ModeResult
    /** Routes through [stops]. */
    data class Routes(val answer: DirectionsResponse, val geometry: List<RouteGeometry>, val stops: List<Stop>, val note: String? = null) : ModeResult
    data class Failed(val message: String) : ModeResult

    companion object {
        /** Offline, a route already shown stays usable, but only for the very same stops. */
        fun keptOffline(previous: ModeResult?, stops: List<Stop>, note: String): Routes? =
            (previous as? Routes)?.takeIf { it.stops == stops }?.copy(note = note)
    }
}

/**
 * The stops the followed route goes through, its first being where it starts; a new route
 * from here replaces the stops already passed, so leg numbers keep matching the route.
 */
data class RouteStops(val stops: List<Stop>) {
    /** The stops still ahead while on [leg]. */
    fun ahead(leg: Int): List<Stop> = stops.drop(leg + 1)

    /** A new route from [here] to what is ahead of [leg]. */
    fun from(here: Stop, leg: Int) = RouteStops(listOf(here) + ahead(leg))
}

/** What the user typed into a stop's field and what it suggests. */
data class Suggestion(val title: String, val sub: String?, val stop: Stop?, val action: String? = null)

/** Following a route: where the user is on it. */
data class Following(
    val geometry: RouteGeometry,
    val mode: String,
    val progress: Progress? = null,
    val voice: Boolean = false,
    val rerouting: Boolean = false,
    val note: String? = null,
)

/**
 * Directions (docs/API.md): stops, modes, options, routes from the server, and following one.
 * Requests go out when the user picks or changes something, never on a timer.
 */
class DirectionsModel(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val config: () -> DirectionsConfig?,
    private val near: () -> LatLon?,
    private val placeById: (Long) -> PlaceSummary?,
    private val camera: (CameraCommand) -> Unit,
    private val milesStore: Pair<() -> Boolean?, (Boolean) -> Unit>,
    private val transitStore: Pair<() -> TransitWishes, (TransitWishes) -> Unit>,
    private val changed: () -> Unit,
    /** Addresses for a typed stop (null when the server has none, or it failed). */
    private val geocode: suspend (String) -> GeocodeResponse? = { null },
    /** The address of a point stop, to name it. */
    private val reverse: suspend (Double, Double) -> AddressResult? = { _, _ -> null },
    /** Homes and work places from the user's lists, offered for an empty field. */
    private val shortcuts: () -> List<Suggestion> = { emptyList() },
) {
    /** Transit: when to go (not kept) and what to prefer (kept on the phone). */
    var transit by mutableStateOf(transitStore.first()); private set
    /** "Earlier" or "Later" is being asked for. */
    var paging by mutableStateOf<String?>(null); private set
    var open by mutableStateOf(false); private set
    /** The panel: small it says the time and distance of the route, and the map is free. */
    val sheet = SheetState(1)
    var stops by mutableStateOf<List<Stop?>>(listOf(null, null)); private set
    var texts by mutableStateOf(listOf("", "")); private set
    var active by mutableIntStateOf(-1); private set
    var mode by mutableStateOf("car"); private set
    var results by mutableStateOf<Map<String, ModeResult>>(emptyMap()); private set
    var chosen by mutableIntStateOf(0); private set
    var avoid by mutableStateOf<Set<String>>(emptySet()); private set
    var hills by mutableStateOf<String?>(null); private set
    var miles by mutableStateOf(milesStore.first() ?: DirectionsText.milesFor(Locale.getDefault())); private set
    var suggestions by mutableStateOf<List<Suggestion>>(emptyList()); private set
    var following by mutableStateOf<Following?>(null); private set
    /** A step the user tapped in the list: highlighted on the map. */
    var highlighted by mutableStateOf<Int?>(null); private set

    /** Texts for the phone to say (voice guidance, when on). */
    val speech = Channel<String>(Channel.CONFLATED)

    private var planJob: Job? = null
    private var suggestJob: Job? = null
    private var rerouteJob: Job? = null
    private var tracker: RouteTracker? = null
    private var trackStops = RouteStops(emptyList())
    private var gate = OffRouteGate()
    private var voice: VoicePlanner? = null

    val modes: List<String> get() = config()?.modes.orEmpty()
    val maxStops: Int get() = config()?.maxStops?.coerceAtLeast(2) ?: 2
    val available get() = config() != null && modes.isNotEmpty()
    val picking get() = open && active >= 0
    val complete get() = stops.all { it != null }
    val current: ModeResult? get() = results[mode]
    val route: Route? get() = (current as? ModeResult.Routes)?.answer?.routes?.getOrNull(chosen)
    val geometry: RouteGeometry? get() = (current as? ModeResult.Routes)?.geometry?.getOrNull(chosen)

    // ---- opening

    /** Opens the panel; with a place, to it (from the first stop if it is another place). */
    fun openTo(place: PlaceSummary?) {
        if (!available) return
        if (mode !in modes) mode = modes.first()
        if (place != null) {
            val to = Stop(place.lat, place.lon, place.name, place.id)
            val from = stops.firstOrNull()?.takeIf { it.placeId != place.id }
            stops = listOf(from, to)
            texts = stops.map { it?.name.orEmpty() }
        }
        open = true
        sheet.stop = 1
        active = stops.indexOfFirst { it == null }
        changed()
        if (place != null || results.isEmpty()) plan()
    }

    fun close() {
        stopFollowing()
        planJob?.cancel(); suggestJob?.cancel()
        open = false
        stops = listOf(null, null)
        texts = listOf("", "")
        results = emptyMap()
        suggestions = emptyList()
        active = -1
        highlighted = null
        changed()
    }

    // ---- stops

    /** Typing ends without a choice: the fields say what is planned, and a tap on the map picks only what is missing. */
    fun doneTyping() {
        suggestJob?.cancel()
        suggestions = emptyList()
        texts = stops.mapIndexed { i, s -> s?.name ?: texts[i] }
        active = stops.indexOfFirst { it == null }
    }

    fun focus(i: Int) {
        active = i
        suggest(i, texts.getOrElse(i) { "" })
    }

    fun type(i: Int, text: String) {
        texts = texts.toMutableList().also { it[i] = text }
        active = i
        suggest(i, text)
    }

    fun set(i: Int, stop: Stop) {
        if (i !in stops.indices) return
        stops = stops.toMutableList().also { it[i] = stop }
        texts = texts.toMutableList().also { it[i] = stop.name }
        suggestions = emptyList()
        active = stops.indexOfFirst { it == null }
        stopsChanged()
        if (stop.placeId == null && (stop.name == MY_LOCATION || DirectionsText.parsePoint(stop.name) != null)) nameByAddress(stop)
    }

    /** A point (a map tap, "my location") is called by its address once that is known; it stays a point. */
    private fun nameByAddress(stop: Stop) {
        scope.launch {
            val a = reverse(stop.lat, stop.lon) ?: return@launch
            val i = stops.indexOf(stop)
            if (i < 0) return@launch
            val name = if (stop.name == MY_LOCATION) "$MY_LOCATION (${a.name})" else AddressText.stopName(a)
            val named = stop.copy(name = name)
            stops = stops.toMutableList().also { it[i] = named }
            if (active != i) texts = texts.toMutableList().also { it[i] = name }
            changed()
        }
    }

    /** Opens the panel with a point as the destination (an address). */
    fun openToPoint(to: Stop) {
        if (!available) return
        if (mode !in modes) mode = modes.first()
        stops = listOf(stops.firstOrNull()?.takeIf { it != to }, to)
        texts = stops.map { it?.name.orEmpty() }
        open = true
        sheet.stop = 1
        active = stops.indexOfFirst { it == null }
        changed()
        plan()
    }

    fun addStop() {
        if (stops.size >= maxStops) return
        stops = stops.toMutableList().also { it.add(it.size - 1, null) }
        texts = texts.toMutableList().also { it.add(it.size - 1, "") }
        active = stops.size - 2
        stopsChanged()
    }

    fun removeStop(i: Int) {
        if (stops.size <= 2) return
        stops = stops.toMutableList().also { it.removeAt(i) }
        texts = texts.toMutableList().also { it.removeAt(i) }
        active = stops.indexOfFirst { it == null }
        stopsChanged()
    }

    fun move(i: Int, by: Int) {
        val j = i + by
        if (i !in stops.indices || j !in stops.indices) return
        stops = stops.toMutableList().also { val t = it[i]; it[i] = it[j]; it[j] = t }
        texts = texts.toMutableList().also { val t = it[i]; it[i] = it[j]; it[j] = t }
        stopsChanged()
    }

    fun swap() {
        stops = stops.reversed()
        texts = texts.reversed()
        stopsChanged()
    }

    /** A tap on the map while a stop is being picked: the place there, or the point. */
    fun pick(lat: Double, lon: Double, placeId: Long?): Boolean {
        if (!picking) return false
        val place = placeId?.let(placeById)
        set(active, place?.let { Stop(it.lat, it.lon, it.name, it.id) } ?: Stop(lat, lon, String.format(Locale.ROOT, "%.5f, %.5f", lat, lon)))
        return true
    }

    private fun stopsChanged() {
        changed()
        plan()
    }

    private fun suggest(i: Int, text: String) {
        suggestJob?.cancel()
        val q = text.trim()
        val fixed = listOf(Suggestion("My location", null, null, ACTION_LOCATE))
        val same = q == stops.getOrNull(i)?.name
        if (q.isEmpty() || same) {
            suggestions = fixed + shortcuts() + Suggestion("or type a place or address, or tap the map", null, null, ACTION_HINT)
            return
        }
        DirectionsText.parsePoint(q)?.let { suggestions = listOf(Suggestion(it.name, "Point on the map", it)); return }
        val client = api() ?: return
        suggestJob = scope.launch {
            delay(250) // typing: wait for a pause (a debounce, not a timer)
            val streets = if (AddressText.worthAsking(q)) async { geocode(q) } else null
            val found = try {
                client.search(q, near(), limit = 6)
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                suggestions = fixed + Suggestion(if (e is ApiException.Offline) "Searching needs a connection." else MainViewModel.userMessage(e), null, null, ACTION_HINT)
                return@launch
            }
            val g = streets?.await()
            if (active != i) return@launch
            val likely = g?.likely == true
            val addresses = AddressText.toList(likely, g?.results.orEmpty(), found.size).map { a ->
                Suggestion(a.name, listOfNotNull(AddressText.sub(a), AddressText.doubt(a)).joinToString(" · "), Stop(a.lat, a.lon, a.name), ACTION_ADDRESS)
            }
            val places = found.map { Suggestion(it.name, listOfNotNull(it.category, it.address).joinToString(" · ").ifEmpty { null }, Stop(it.lat, it.lon, it.name, it.id)) }
            // An address is looked up only here, never sent to the source.
            val live = if (likely) emptyList() else listOf(Suggestion("Search live for \u201c$q\u201d", null, null, ACTION_LIVE))
            suggestions = (if (likely) addresses + places else places + addresses) + live + fixed
        }
    }

    fun searchLive(i: Int) {
        val q = texts.getOrNull(i)?.trim().orEmpty()
        val client = api() ?: return
        val center = near() ?: return
        suggestJob?.cancel()
        suggestions = listOf(Suggestion("Searching live\u2026", null, null, ACTION_HINT))
        suggestJob = scope.launch {
            suggestions = try {
                val places = client.searchLive(q, center)
                if (places.isEmpty()) listOf(Suggestion("Nothing found.", null, null, ACTION_HINT))
                else places.take(8).map { Suggestion(it.name, listOfNotNull(it.category, it.address).joinToString(" · ").ifEmpty { null }, Stop(it.lat, it.lon, it.name, it.id)) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                listOf(Suggestion(MainViewModel.userMessage(e), null, null, ACTION_HINT))
            }
        }
    }

    // ---- options

    fun chooseMode(m: String) {
        mode = m
        chosen = (results[m] as? ModeResult.Routes)?.answer?.best ?: 0
        highlighted = null
        changed()
        fit()
    }

    fun toggleAvoid(what: String) {
        avoid = if (what in avoid) avoid - what else avoid + what
        plan()
    }

    fun chooseHills(h: String?) {
        hills = h
        plan()
    }

    fun chooseMiles(m: Boolean) {
        miles = m
        milesStore.second(m)
        plan()
    }

    // ---- transit wishes

    /** "now", "depart" or "arrive"; a time defaults to now on the clock where the trip starts. */
    fun setWhen(kind: String, defaultTime: () -> String) {
        transit = transit.copy(whenKind = kind, time = if (kind != "now") (transit.time ?: defaultTime()) else transit.time)
        plan()
    }

    fun setTime(time: String) {
        transit = transit.copy(time = time)
        plan()
    }

    fun setPrefer(p: String) = keep(transit.copy(prefer = p))

    /** Step-free and bike-to-stop exclude each other. */
    fun setWheelchair(on: Boolean) = keep(transit.copy(wheelchair = on, bikeToStop = if (on) false else transit.bikeToStop))

    fun setBikeToStop(on: Boolean) = keep(transit.copy(bikeToStop = on, wheelchair = if (on) false else transit.wheelchair))

    private fun keep(w: TransitWishes) {
        transit = w
        transitStore.second(w)
        plan()
    }

    /** More trips before or after those in view, added to them. */
    fun more(which: String) {
        val now = results["transit"] as? ModeResult.Routes ?: return
        val token = if (which == "earlier") now.answer.earlier else now.answer.later
        val client = api() ?: return
        if (token == null || paging != null) return
        val all = stops.filterNotNull()
        paging = which
        scope.launch {
            try {
                val more = client.directions(request(all, "transit").copy(page = token))
                val current = results["transit"] as? ModeResult.Routes ?: return@launch
                val joined = TripPages.join(current.answer, more, which == "earlier")
                val added = joined.routes.size - current.answer.routes.size
                results = results + ("transit" to ModeResult.Routes(joined, joined.routes.map { RouteGeometry(it) }, current.stops))
                if (which == "earlier" && mode == "transit") chosen += added
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                val current = results["transit"] as? ModeResult.Routes
                if (current != null) results = results + ("transit" to current.copy(note = failure(e)))
            } finally {
                paging = null
                changed()
            }
        }
    }

    private fun request(all: List<Stop>, m: String) = DirectionsRequest(
        all, m, avoid.filter { it in DirectionsText.avoidable(m) }.toSet(), hills, miles, Locale.getDefault().toLanguageTag(), transit = transit,
    )

    fun choose(i: Int) {
        if (i == chosen) return
        chosen = i
        highlighted = null
        changed()
    }

    fun highlight(stepIndex: Int?) {
        highlighted = stepIndex
        changed()
        val g = geometry ?: return
        val s = stepIndex?.let { g.steps.getOrNull(it) } ?: return
        camera(CameraCommand.FlyTo(s.step.lat, s.step.lon, 16.5))
    }

    // ---- asking

    /** Asks for every mode: the one in view first, the others for the times on their tabs. */
    fun plan() {
        planJob?.cancel()
        highlighted = null
        chosen = 0
        val all = stops.filterNotNull()
        if (all.size < stops.size || all.size < 2) {
            results = emptyMap()
            changed()
            return
        }
        val client = api() ?: return
        val before = results
        results = modes.associateWith { ModeResult.Asking }
        changed()
        val order = listOf(mode) + modes.filter { it != mode }
        planJob = scope.launch {
            for (m in order) launch {
                val r = ask(client, m, all, before[m])
                results = results + (m to r)
                // Transit trips come in order of departure: select the best.
                if (m == mode && r is ModeResult.Routes) chosen = r.answer.best.coerceIn(0, r.answer.routes.size - 1)
                changed()
                if (m == mode && r is ModeResult.Routes) fit()
            }
        }
    }

    private suspend fun ask(client: ApiClient, m: String, all: List<Stop>, previous: ModeResult?): ModeResult = try {
        if (m == "transit" && all.size != 2) {
            ModeResult.Failed("By public transit, directions go between two places only. Remove the stops between to see trips.")
        } else {
            val answer = client.directions(request(all, m))
            if (answer.routes.isEmpty()) {
                ModeResult.Failed(answer.notes.firstOrNull() ?: if (m == "transit") "No trip found around that time." else "No route found.")
            } else {
                ModeResult.Routes(answer, answer.routes.map { RouteGeometry(it) }, all)
            }
        }
    } catch (e: CancellationException) {
        throw e
    } catch (e: ApiException) {
        val message = failure(e)
        (if (e is ApiException.Offline) ModeResult.keptOffline(previous, all, message) else null) ?: ModeResult.Failed(message)
    }

    private fun failure(e: ApiException) = when (e) {
        is ApiException.Offline -> "Directions need a connection."
        is ApiException.Http -> if (e.code == 422) e.message ?: "No route found." else MainViewModel.userMessage(e)
        is ApiException.RateLimited -> "Too many requests at once. Try again in a moment."
        is ApiException.Unavailable -> "Directions aren't available on the server right now."
        is ApiException.BadRequest -> e.message ?: "The server refused the request."
        else -> MainViewModel.userMessage(e)
    }

    fun fit() {
        val r = route ?: return
        if (r.bbox.size != 4) return
        var b = Bbox(r.bbox[0], r.bbox[1], r.bbox[2], r.bbox[3])
        for (s in stops.filterNotNull()) b = Bbox(minOf(b.minLon, s.lon), minOf(b.minLat, s.lat), maxOf(b.maxLon, s.lon), maxOf(b.maxLat, s.lat))
        camera(CameraCommand.Fit(b))
    }

    /** Closures changed in [bbox]: a car route through it may be another one now. */
    fun closuresChanged(bbox: Bbox) {
        val r = (results["car"] as? ModeResult.Routes)?.answer?.routes?.firstOrNull() ?: return
        if (r.bbox.size != 4) return
        val box = Bbox(r.bbox[0], r.bbox[1], r.bbox[2], r.bbox[3])
        if (!box.intersects(bbox)) return
        if (following != null) {
            if (following?.mode == "car") following?.progress?.let { reroute(it, force = true) }
        } else {
            plan()
        }
    }

    // ---- following (early version: while the app is in front)

    /** Follow mode is for car, bike and walk routes; not for transit trips. */
    val canFollow get() = mode != "transit" && route != null

    fun startFollowing() {
        if (mode == "transit") return
        val g = geometry ?: return
        tracker = RouteTracker(g)
        trackStops = RouteStops(stops.filterNotNull())
        gate = OffRouteGate()
        voice = VoicePlanner(mode)
        following = Following(g, mode, voice = following?.voice ?: false)
        sheet.stop = 0
        changed()
    }

    fun stopFollowing() {
        rerouteJob?.cancel()
        val moved = following != null && trackStops.stops != stops
        tracker = null
        voice = null
        following = null
        if (moved) { // a new route was taken on the way: the trip is the one from there now
            stops = trackStops.stops
            texts = trackStops.stops.map { it.name }
            plan()
        }
        changed()
    }

    fun setVoice(on: Boolean) {
        following = following?.copy(voice = on)
    }

    private var lastLocation: LatLon? = null

    fun onLocation(lat: Double, lon: Double, accuracy: Double, nowMs: Long) {
        val f = following ?: return
        val t = tracker ?: return
        val here = LatLon(lat, lon)
        lastLocation = here
        val p = t.locate(here) ?: return
        following = f.copy(progress = p)
        if (f.voice) {
            val steps = f.geometry.steps
            voice?.next(p.step, steps.getOrNull(p.step)?.step, steps.getOrNull(p.step + 1)?.step, p.toNext)?.let { speech.trySend(it) }
        }
        if (gate.update(p.offBy, accuracy, nowMs)) reroute(p, force = false)
        changed()
    }

    /** Off the route: a new one from here to the stops still ahead. */
    private fun reroute(p: Progress, force: Boolean) {
        val here = lastLocation ?: return
        val client = api() ?: return
        if (rerouteJob?.isActive == true && !force) return
        val next = trackStops.from(Stop(here.lat, here.lon, MY_LOCATION), p.leg)
        if (next.stops.size < 2) return
        following = following?.copy(rerouting = true, note = null)
        rerouteJob?.cancel()
        rerouteJob = scope.launch {
            val r = ask(client, following?.mode ?: mode, next.stops, null)
            val f = following ?: return@launch
            if (r is ModeResult.Routes) {
                results = results + (f.mode to r)
                chosen = 0
                tracker = RouteTracker(r.geometry[0])
                trackStops = next
                voice = VoicePlanner(f.mode)
                following = f.copy(geometry = r.geometry[0], rerouting = false, note = "New route")
            } else {
                following = f.copy(rerouting = false, note = (r as? ModeResult.Failed)?.message)
            }
            changed()
        }
    }

    companion object {
        const val MY_LOCATION = "My location"
        const val ACTION_LOCATE = "locate"
        const val ACTION_LIVE = "live"
        const val ACTION_HINT = "hint"
        const val ACTION_ADDRESS = "address"
    }
}
