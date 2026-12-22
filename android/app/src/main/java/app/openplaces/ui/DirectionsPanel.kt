package app.openplaces.ui

import android.Manifest
import android.speech.tts.TextToSpeech
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDownward
import androidx.compose.material.icons.filled.ArrowUpward
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.ExpandLess
import androidx.compose.material.icons.filled.ExpandMore
import androidx.compose.material.icons.filled.SwapVert
import androidx.compose.material.icons.automirrored.filled.VolumeOff
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material3.Button
import androidx.compose.material3.Checkbox
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.ScrollableTabRow
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import app.openplaces.data.DirectionsText
import app.openplaces.data.Elevation
import app.openplaces.data.Route
import java.util.Locale

/** The directions panel at the bottom of the map; the map above stays usable for picking stops. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DirectionsPanel(vm: MainViewModel, onLocate: (Int) -> Unit, modifier: Modifier = Modifier) {
    val d = vm.directions
    val context = LocalContext.current
    Surface(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp),
        shadowElevation = 8.dp,
        tonalElevation = 2.dp,
    ) {
        Column(Modifier.navigationBarsPadding()) {
            Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp, top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                val r = d.route
                Text(
                    when {
                        !d.collapsed || r == null -> "Directions"
                        d.mode == "transit" -> "${app.openplaces.data.TransitText.clock(r.departs)} – ${app.openplaces.data.TransitText.clock(r.arrives)} · ${DirectionsText.duration(r.duration)}"
                        else -> "${DirectionsText.duration(r.duration)} · ${DirectionsText.distance(r.distance, d.miles)}"
                    },
                    style = MaterialTheme.typography.titleMedium,
                    modifier = Modifier.weight(1f),
                )
                IconButton(onClick = { d.collapsed = !d.collapsed }) {
                    Icon(if (d.collapsed) Icons.Filled.ExpandLess else Icons.Filled.ExpandMore, contentDescription = if (d.collapsed) "Show" else "Make smaller")
                }
                IconButton(onClick = d::close) { Icon(Icons.Filled.Close, contentDescription = "Close directions") }
            }
            if (d.collapsed) {
                d.route?.let { Row(Modifier.padding(horizontal = 16.dp, vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) { StartButton(vm) } }
                return@Column
            }
            LazyColumn(Modifier.heightIn(max = 460.dp), contentPadding = androidx.compose.foundation.layout.PaddingValues(bottom = 16.dp)) {
                item { Stops(vm, onLocate) }
                item {
                    Row(Modifier.padding(horizontal = 12.dp)) {
                        if (d.stops.size < d.maxStops) TextButton(onClick = d::addStop) { Text("+ Add stop") }
                        TextButton(onClick = d::swap) {
                            Icon(Icons.Filled.SwapVert, contentDescription = null, Modifier.size(18.dp))
                            Spacer(Modifier.width(4.dp))
                            Text("Swap")
                        }
                    }
                }
                item { ModeTabs(vm) }
                item { Options(vm) }
                item { Answer(vm) }
                if (d.mode != "transit") d.route?.let { r -> stepItems(vm, r) }
                item {
                    if (d.complete) {
                        Column(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedButton(onClick = { Intents.openWeb(context, DirectionsText.googleMapsUrl(d.stops.filterNotNull(), d.mode)) }) { Text("Open in Google Maps") }
                                d.stops.lastOrNull()?.let { to ->
                                    OutlinedButton(onClick = { Intents.directions(context, to.lat, to.lon, to.name) }) { Text("Open in\u2026") }
                                }
                            }
                            Text("Google Maps knows live traffic; it sees this trip only once you tap.", style = MaterialTheme.typography.labelSmall)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun Stops(vm: MainViewModel, onLocate: (Int) -> Unit) {
    val d = vm.directions
    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        d.stops.forEachIndexed { i, _ ->
            val what = when (i) { 0 -> "From"; d.stops.size - 1 -> "To"; else -> "Stop $i" }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box(
                    Modifier.size(26.dp).background(Color(0xFF1D4ED8), CircleShape),
                    contentAlignment = Alignment.Center,
                ) { Text(('A' + i).toString(), color = Color.White, fontWeight = FontWeight.Bold) }
                Spacer(Modifier.width(8.dp))
                OutlinedTextField(
                    value = d.texts.getOrElse(i) { "" },
                    onValueChange = { d.type(i, it.take(200)) },
                    placeholder = { Text(what) },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                    keyboardActions = KeyboardActions(onSearch = { d.suggestions.firstOrNull { it.stop != null }?.stop?.let { d.set(i, it) } }),
                    modifier = Modifier.weight(1f).onFocusChanged { if (it.isFocused) d.focus(i) }
                        .then(if (d.active == i) Modifier.border(2.dp, MaterialTheme.colorScheme.primary, RoundedCornerShape(4.dp)) else Modifier),
                )
                if (d.stops.size > 2) {
                    Column {
                        if (i > 0) IconButton(onClick = { d.move(i, -1) }) { Icon(Icons.Filled.ArrowUpward, contentDescription = "Move $what up") }
                        if (i < d.stops.size - 1) IconButton(onClick = { d.move(i, 1) }) { Icon(Icons.Filled.ArrowDownward, contentDescription = "Move $what down") }
                    }
                    IconButton(onClick = { d.removeStop(i) }) { Icon(Icons.Filled.Close, contentDescription = "Remove $what") }
                }
            }
            if (d.active == i && d.suggestions.isNotEmpty()) {
                Column(Modifier.padding(start = 34.dp)) {
                    d.suggestions.forEach { s ->
                        val action = s.action
                        val clickable = s.stop != null || action == DirectionsModel.ACTION_LOCATE || action == DirectionsModel.ACTION_LIVE
                        Column(
                            Modifier.fillMaxWidth()
                                .then(if (clickable) Modifier.clickable {
                                    when {
                                        s.stop != null -> d.set(i, s.stop)
                                        action == DirectionsModel.ACTION_LOCATE -> onLocate(i)
                                        action == DirectionsModel.ACTION_LIVE -> d.searchLive(i)
                                    }
                                } else Modifier)
                                .padding(vertical = 6.dp),
                        ) {
                            Text(
                                when (action) {
                                    DirectionsModel.ACTION_LOCATE -> "\u25ce ${s.title}"
                                    DirectionsModel.ACTION_ADDRESS -> "\ud83d\udccd ${s.title}"
                                    else -> s.title
                                },
                                style = if (clickable) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.bodySmall,
                                color = if (clickable) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            s.sub?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ModeTabs(vm: MainViewModel) {
    val d = vm.directions
    if (d.modes.isEmpty()) return
    val index = d.modes.indexOf(d.mode).coerceAtLeast(0)
    ScrollableTabRow(selectedTabIndex = index, edgePadding = 12.dp) {
        d.modes.forEach { m ->
            val r = d.results[m]
            val time = when (r) {
                is ModeResult.Routes -> DirectionsText.duration(r.answer.routes.first().duration)
                is ModeResult.Failed -> "\u2013"
                ModeResult.Asking -> "\u2026"
                null -> ""
            }
            Tab(selected = m == d.mode, onClick = { d.chooseMode(m) }, text = {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(DirectionsText.modeLabel(m))
                    if (time.isNotEmpty()) Text(time, style = MaterialTheme.typography.labelSmall)
                }
            })
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Options(vm: MainViewModel) {
    val d = vm.directions
    var open by rememberSaveable { mutableStateOf(false) }
    Column(Modifier.padding(horizontal = 12.dp)) {
        TextButton(onClick = { open = !open }) { Text(if (open) "Hide options" else "Options") }
        if (!open) return@Column
        if (d.mode == "transit") {
            TransitOptions(vm)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("Distances in:", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 14.dp))
                FilterChip(selected = !d.miles, onClick = { d.chooseMiles(false) }, label = { Text("km") })
                FilterChip(selected = d.miles, onClick = { d.chooseMiles(true) }, label = { Text("miles") })
            }
            return@Column
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            DirectionsText.avoidable(d.mode).forEach { k ->
                FilterChip(selected = k in d.avoid, onClick = { d.toggleAvoid(k) }, label = { Text("Avoid " + DirectionsText.AVOID.getValue(k).lowercase()) })
            }
        }
        if (d.mode == "bike") {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.Center) {
                Text("Hills:", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 14.dp))
                listOf(null to "as they come", "avoid" to "avoid", "welcome" to "welcome").forEach { (v, t) ->
                    FilterChip(selected = d.hills == v, onClick = { d.chooseHills(v) }, label = { Text(t) })
                }
            }
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text("Distances in:", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 14.dp))
            FilterChip(selected = !d.miles, onClick = { d.chooseMiles(false) }, label = { Text("km") })
            FilterChip(selected = d.miles, onClick = { d.chooseMiles(true) }, label = { Text("miles") })
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Answer(vm: MainViewModel) {
    val d = vm.directions
    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (!d.complete) {
            Text("Choose where from and where to: type, pick \u201cMy location\u201d, or tap the map.", style = MaterialTheme.typography.bodySmall)
            return@Column
        }
        when (val r = d.current) {
            null -> Unit
            ModeResult.Asking -> LinearProgressIndicator(Modifier.fillMaxWidth())
            is ModeResult.Failed -> {
                Text(r.message, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
                if (d.mode == "transit" && d.transit.whenKind == "now") TextButton(onClick = d::plan) { Text("Look again") }
            }
            is ModeResult.Routes -> if (d.mode == "transit") TransitAnswer(vm) else {
                r.note?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
                val routes = r.answer.routes
                val t = routes.getOrNull(d.chosen) ?: return@Column
                val noTraffic = d.mode == "car" && t.traffic == "none"
                if (noTraffic) Notice("Times are without traffic. In busy hours it takes longer.", NoticeKind.WARN)
                if (routes.size > 1) {
                    routes.forEachIndexed { i, x ->
                        val selected = i == d.chosen
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = if (selected) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceVariant,
                            modifier = Modifier.fillMaxWidth().clickable { d.choose(i) },
                        ) {
                            Column(Modifier.padding(10.dp)) {
                                Text(
                                    DirectionsText.duration(x.duration) + (if (noTraffic) " without traffic" else "") + " · " + DirectionsText.distance(x.distance, d.miles),
                                    fontWeight = FontWeight.SemiBold,
                                )
                                DirectionsText.via(x).takeIf { it.isNotEmpty() }?.let { Text("via $it", style = MaterialTheme.typography.bodySmall) }
                            }
                        }
                    }
                } else {
                    Text(
                        DirectionsText.duration(t.duration) + (if (noTraffic) " without traffic" else "") + " · " + DirectionsText.distance(t.distance, d.miles) +
                            DirectionsText.via(t).takeIf { it.isNotEmpty() }?.let { " · via $it" }.orEmpty(),
                        fontWeight = FontWeight.SemiBold,
                    )
                }
                val has = listOfNotNull(if (t.has.tolls) "toll roads" else null, if (t.has.ferries) "a ferry" else null)
                if (has.isNotEmpty()) Text("Uses " + has.joinToString(" and ") + ".", style = MaterialTheme.typography.bodySmall)
                for (c in t.avoidedClosures) Notice("Avoids the closure on ${DirectionsText.closureName(c)}.", NoticeKind.GOOD)
                for (c in t.crossedClosures) {
                    Notice(
                        if (d.mode == "car") "Runs into the closure on ${DirectionsText.closureName(c)}."
                        else "${DirectionsText.closureName(c)} is closed to cars; you may not get through either.",
                        NoticeKind.BAD,
                    )
                }
                t.elevation?.let { Climbs(it, t, d.miles) }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) { StartButton(vm) }
                Text(
                    "Routes: " + r.answer.credits.joinToString(", ") + ". Follow the signs on the road, not only this app.",
                    style = MaterialTheme.typography.labelSmall,
                )
            }
        }
    }
}

@Composable
private fun StartButton(vm: MainViewModel) {
    val d = vm.directions
    if (d.route == null || d.following != null) return
    Button(onClick = { vm.startFollowing() }) { Text("Start") }
}

enum class NoticeKind { WARN, GOOD, BAD }

/** A boxed note in the theme's roles: a warning, good news, or trouble (also said in words). */
@Composable
fun Notice(text: String, kind: NoticeKind = NoticeKind.WARN) {
    val (back, ink) = when (kind) {
        NoticeKind.WARN -> MaterialTheme.colorScheme.tertiaryContainer to MaterialTheme.colorScheme.onTertiaryContainer
        NoticeKind.GOOD -> MaterialTheme.colorScheme.secondaryContainer to MaterialTheme.colorScheme.onSecondaryContainer
        NoticeKind.BAD -> MaterialTheme.colorScheme.errorContainer to MaterialTheme.colorScheme.onErrorContainer
    }
    Text(text, style = MaterialTheme.typography.bodyMedium, color = ink,
        modifier = Modifier.fillMaxWidth().background(back, RoundedCornerShape(12.dp)).padding(12.dp))
}

/** The bike's (or walk's) climbs: a height profile with totals. */
@Composable
private fun Climbs(e: Elevation, r: Route, miles: Boolean) {
    if (e.heights.size < 2) return
    val low = e.heights.min()
    val high = maxOf(low + 20, e.heights.max())
    val fill = MaterialTheme.colorScheme.primary.copy(alpha = 0.18f)
    val stroke = MaterialTheme.colorScheme.primary
    Column {
        Canvas(Modifier.fillMaxWidth().height(70.dp)) {
            val w = size.width
            val h = size.height
            fun x(i: Int) = i.toFloat() / (e.heights.size - 1) * w
            fun y(v: Double) = (h - 4 - (v - low) / (high - low) * (h - 10)).toFloat()
            val top = Path().apply { e.heights.forEachIndexed { i, v -> if (i == 0) moveTo(x(i), y(v)) else lineTo(x(i), y(v)) } }
            val area = Path().apply { addPath(top); lineTo(w, h); lineTo(0f, h); close() }
            drawPath(area, fill)
            drawPath(top, stroke, style = Stroke(width = 2.dp.toPx()))
            drawLine(stroke.copy(alpha = 0.2f), Offset(0f, h - 1), Offset(w, h - 1))
        }
        Text(
            "\u2191 ${DirectionsText.height(e.climb, miles)}  \u2193 ${DirectionsText.height(e.descent, miles)}  ·  " +
                "${DirectionsText.height(low, miles)} to ${DirectionsText.height(e.heights.max(), miles)} above the sea, over ${DirectionsText.distance(r.distance, miles)}",
            style = MaterialTheme.typography.bodySmall,
        )
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.stepItems(vm: MainViewModel, r: Route) {
    val d = vm.directions
    val g = d.geometry ?: return
    item { Text("Steps", style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(start = 16.dp, top = 12.dp, bottom = 4.dp)) }
    itemsIndexed(g.steps, key = { i, _ -> "step-$i" }) { i, s ->
        Row(
            Modifier.fillMaxWidth()
                .background(if (d.highlighted == i) MaterialTheme.colorScheme.secondaryContainer else Color.Transparent)
                .clickable { d.highlight(i) }
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(DirectionsText.arrow(s.step.kind), style = MaterialTheme.typography.titleMedium, modifier = Modifier.width(28.dp))
            Text(s.step.text, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
            if (s.step.distance > 0) Text(DirectionsText.distance(s.step.distance, d.miles), style = MaterialTheme.typography.bodySmall)
        }
        // Between legs: the stop reached.
        val next = g.steps.getOrNull(i + 1)
        if (next != null && next.leg != s.leg) {
            Text(
                "Stop ${'A' + next.leg}: ${d.stops.getOrNull(next.leg)?.name.orEmpty()}",
                style = MaterialTheme.typography.labelMedium,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp),
            )
        }
        if (i < g.steps.size - 1) HorizontalDivider(Modifier.padding(start = 44.dp))
    }
}

/**
 * Following a route (an early version): the step now, the distance to the next manoeuvre, what is
 * left, voice if wanted. Only while the app is in front: positions stop with it; the screen stays on.
 */
@Composable
fun FollowView(vm: MainViewModel) {
    val d = vm.directions
    val f = d.following ?: return
    val context = LocalContext.current
    val view = LocalView.current
    val lifecycleOwner = LocalLifecycleOwner.current

    DisposableEffect(Unit) {
        view.keepScreenOn = true
        onDispose { view.keepScreenOn = false }
    }
    LaunchedEffect(lifecycleOwner) {
        lifecycleOwner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            PhoneLocation.updates(context).collect { loc ->
                d.onLocation(loc.latitude, loc.longitude, loc.accuracy.toDouble(), System.currentTimeMillis())
            }
        }
    }
    // Voice: Android's own text-to-speech, only when switched on.
    var tts by remember { mutableStateOf<TextToSpeech?>(null) }
    DisposableEffect(f.voice) {
        val engine = if (f.voice) TextToSpeech(context) { status ->
            if (status != TextToSpeech.SUCCESS) d.setVoice(false)
        }.also { it.language = Locale.getDefault() } else null
        tts = engine
        onDispose { engine?.shutdown() }
    }
    LaunchedEffect(tts) {
        val engine = tts ?: return@LaunchedEffect
        for (text in d.speech) engine.speak(text, TextToSpeech.QUEUE_FLUSH, null, "op-${System.nanoTime()}")
    }

    val p = f.progress
    val steps = f.geometry.steps
    val next = p?.let { steps.getOrNull(it.step + 1) }
    Column(Modifier.fillMaxWidth()) {
        Surface(color = MaterialTheme.colorScheme.primary, contentColor = MaterialTheme.colorScheme.onPrimary, shape = RoundedCornerShape(16.dp), shadowElevation = 6.dp,
            modifier = Modifier.fillMaxWidth().statusBarsPadding().padding(12.dp)) {
            Row(Modifier.padding(14.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(DirectionsText.arrow(next?.step?.kind ?: "arrive"), style = MaterialTheme.typography.headlineMedium,
                    modifier = Modifier.width(44.dp))
                Column(Modifier.weight(1f)) {
                    if (p == null) {
                        Text("Waiting for your position\u2026", style = MaterialTheme.typography.titleMedium)
                    } else {
                        Text(DirectionsText.distance(p.toNext, d.miles), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
                        Text(next?.step?.text ?: "You have arrived.", style = MaterialTheme.typography.bodyLarge)
                    }
                }
            }
        }
    }
}

/** The bottom of follow mode: time and distance left, voice, stop, and the warning. */
@Composable
fun FollowBar(vm: MainViewModel, modifier: Modifier = Modifier) {
    val d = vm.directions
    val f = d.following ?: return
    val p = f.progress
    Surface(modifier = modifier.fillMaxWidth(), shape = RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp), shadowElevation = 8.dp) {
        Column(Modifier.navigationBarsPadding().padding(horizontal = 16.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    if (p != null) {
                        Text(
                            DirectionsText.duration(p.remainingSeconds) + (if (f.mode == "car" && f.geometry.route.traffic == "none") " without traffic" else "") +
                                " · " + DirectionsText.distance(p.remainingDistance, d.miles),
                            style = MaterialTheme.typography.titleMedium,
                        )
                        if (p.offBy > 50) Text("Off the route by ${DirectionsText.distance(p.offBy, d.miles)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                    }
                    when {
                        f.rerouting -> Text("Finding a new route\u2026", style = MaterialTheme.typography.bodySmall)
                        f.note != null -> Text(f.note, style = MaterialTheme.typography.bodySmall)
                    }
                }
                IconButton(onClick = { d.setVoice(!f.voice) }) {
                    Icon(if (f.voice) Icons.AutoMirrored.Filled.VolumeUp else Icons.AutoMirrored.Filled.VolumeOff, contentDescription = if (f.voice) "Voice off" else "Voice on")
                }
                Button(onClick = d::stopFollowing) { Text("Stop") }
            }
            Text(
                "Early version: check the road and the signs. Don't handle the phone while driving.",
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

/** Asks for location (only when tapped) and then runs [then]. */
@Composable
fun rememberLocationAsker(onDenied: () -> Unit, then: () -> Unit): () -> Unit {
    val context = LocalContext.current
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { granted ->
        if (granted.values.any { it }) then() else onDenied()
    }
    return {
        if (hasLocationPermission(context)) then()
        else launcher.launch(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION))
    }
}
