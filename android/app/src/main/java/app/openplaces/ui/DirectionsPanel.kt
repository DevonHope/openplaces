package app.openplaces.ui

import android.Manifest
import android.speech.tts.TextToSpeech
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.ArrowDownward
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.MoreVert
import androidx.compose.material.icons.rounded.MyLocation
import androidx.compose.material.icons.rounded.Place
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material.icons.rounded.SwapVert
import androidx.compose.material.icons.rounded.Tune
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import app.openplaces.data.TransitText
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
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
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.VolumeOff
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import kotlinx.coroutines.flow.collectLatest

/**
 * Directions, a sheet over the map like all others. While a stop is typed it is at full height, with
 * the suggestions above the keyboard; once all are known the map comes back, and moving the map
 * leaves one line with the time and distance.
 */
@Composable
fun DirectionsSheet(vm: MainViewModel, hidden: Boolean, onLocate: (Int) -> Unit) {
    val d = vm.directions
    val context = LocalContext.current
    val focus = LocalFocusManager.current
    val fields = remember { List(26) { FocusRequester() } }
    var typing by remember { mutableIntStateOf(-1) } // the field with the cursor
    var options by rememberSaveable { mutableStateOf(false) }

    // A stop chosen while typing: on to the next empty one, or back to the map.
    LaunchedEffect(d.active) {
        if (typing >= 0 && typing != d.active) if (d.active in d.stops.indices) fields[d.active].requestFocus() else focus.clearFocus()
    }
    LaunchedEffect(typing >= 0) { if (typing >= 0) d.sheet.stop = 2 else if (d.sheet.stop == 2) d.sheet.stop = 1 }
    BackHandler(enabled = typing >= 0) { focus.clearFocus(); d.doneTyping() }

    MapSheet(
        d.sheet, half = 0.5f, full = 0.92f, onClose = d::close, hidden = hidden,
        progress = { if (d.complete && d.current == ModeResult.Asking) LinearProgressIndicator(Modifier.fillMaxWidth()) },
        title = {
            val r = d.route
            if (d.sheet.stop > 0 || r == null) {
                Text("Directions", style = MaterialTheme.typography.titleLarge, modifier = Modifier.semantics { heading() })
            } else Row(verticalAlignment = Alignment.CenterVertically) {
                Icon(modeIcon(d.mode), contentDescription = DirectionsText.modeLabel(d.mode), tint = MaterialTheme.colorScheme.primary)
                Spacer(Modifier.width(12.dp))
                Column(Modifier.weight(1f)) {
                    Text(DirectionsText.duration(r.duration), style = MaterialTheme.typography.titleMedium)
                    Text(
                        if (d.mode == "transit") "${TransitText.clock(r.departs)} \u2013 ${TransitText.clock(r.arrives)}" else DirectionsText.distance(r.distance, d.miles),
                        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                StartButton(vm)
                Spacer(Modifier.width(8.dp))
            }
        },
    ) {
        item(key = "stops") {
            Stops(vm, onLocate, fields, typing) { i, has -> if (has) { typing = i; d.focus(i) } else if (typing == i) typing = -1 }
        }
        if (typing >= 0) return@MapSheet
        item(key = "change") {
            Row(Modifier.padding(horizontal = 12.dp)) {
                if (d.stops.size < d.maxStops) TextButton(onClick = d::addStop) { IconLabel(Icons.Rounded.Add, "Add stop") }
                TextButton(onClick = d::swap) { IconLabel(Icons.Rounded.SwapVert, "Swap") }
                Spacer(Modifier.weight(1f))
                TextButton(onClick = { options = !options }) { IconLabel(Icons.Rounded.Tune, if (options) "Hide options" else "Options") }
            }
        }
        item(key = "modes") { Modes(vm) }
        if (options) item(key = "options") { Options(vm) }
        item(key = "answer") { Answer(vm) }
        if (d.mode != "transit") d.route?.let { r -> stepItems(vm, r) }
        if (d.complete) item(key = "elsewhere") {
            Column(Modifier.padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(onClick = { Intents.openWeb(context, DirectionsText.googleMapsUrl(d.stops.filterNotNull(), d.mode)) }) { Text("Open in Google Maps") }
                    d.stops.lastOrNull()?.let { to ->
                        OutlinedButton(onClick = { Intents.directions(context, to.lat, to.lon, to.name) }) { Text("Open in\u2026") }
                    }
                }
                Text("Google Maps knows live traffic; it sees this trip only once you tap.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }
}

@Composable
private fun IconLabel(icon: ImageVector, text: String) {
    Icon(icon, contentDescription = null, Modifier.size(18.dp))
    Spacer(Modifier.width(6.dp))
    Text(text)
}

@Composable
private fun Stops(vm: MainViewModel, onLocate: (Int) -> Unit, fields: List<FocusRequester>, typing: Int, onFocus: (Int, Boolean) -> Unit) {
    val d = vm.directions
    Column(Modifier.padding(horizontal = 16.dp, vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        d.stops.forEachIndexed { i, _ ->
            val what = when (i) { 0 -> "From"; d.stops.size - 1 -> "To"; else -> "Stop $i" }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box(
                    Modifier.size(26.dp).background(Color(0xFF1D4ED8), CircleShape),
                    contentAlignment = Alignment.Center,
                ) { Text(('A' + i).toString(), color = Color.White, style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.Bold) }
                Spacer(Modifier.width(12.dp))
                OutlinedTextField(
                    value = d.texts.getOrElse(i) { "" },
                    onValueChange = { d.type(i, it.take(200)) },
                    placeholder = { Text(what) },
                    singleLine = true,
                    shape = RoundedCornerShape(12.dp),
                    // Without the cursor: the one a tap on the map is for.
                    colors = OutlinedTextFieldDefaults.colors(unfocusedBorderColor = if (d.active == i && typing < 0) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outline),
                    trailingIcon = if (typing == i && d.texts.getOrElse(i) { "" }.isNotEmpty()) ({
                        IconButton(onClick = { d.type(i, "") }) { Icon(Icons.Rounded.Close, contentDescription = "Clear $what") }
                    }) else null,
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                    keyboardActions = KeyboardActions(onSearch = {
                        d.suggestions.firstOrNull { it.stop != null }?.stop?.let { d.set(i, it) } ?: if (d.suggestions.any { it.action == DirectionsModel.ACTION_LIVE }) d.searchLive(i) else Unit
                    }),
                    modifier = Modifier.weight(1f).focusRequester(fields[i]).onFocusChanged { onFocus(i, it.isFocused) },
                )
                if (d.stops.size > 2 && typing < 0) StopMenu(vm, i, what)
            }
            if (typing == i) d.suggestions.forEach { s -> SuggestionRow(s) {
                when {
                    s.stop != null -> d.set(i, s.stop)
                    s.action == DirectionsModel.ACTION_LOCATE -> onLocate(i)
                    s.action == DirectionsModel.ACTION_LIVE -> d.searchLive(i)
                }
            } }
        }
    }
}

/** What can be done with one of several stops. */
@Composable
private fun StopMenu(vm: MainViewModel, i: Int, what: String) {
    val d = vm.directions
    var open by remember { mutableStateOf(false) }
    Box {
        IconButton(onClick = { open = true }) { Icon(Icons.Rounded.MoreVert, contentDescription = "Change $what") }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            if (i > 0) DropdownMenuItem(text = { Text("Move up") }, leadingIcon = { Icon(Icons.Rounded.ArrowUpward, null) }, onClick = { open = false; d.move(i, -1) })
            if (i < d.stops.size - 1) DropdownMenuItem(text = { Text("Move down") }, leadingIcon = { Icon(Icons.Rounded.ArrowDownward, null) }, onClick = { open = false; d.move(i, 1) })
            DropdownMenuItem(text = { Text("Remove") }, leadingIcon = { Icon(Icons.Rounded.Close, null) }, onClick = { open = false; d.removeStop(i) })
        }
    }
}

@Composable
private fun SuggestionRow(s: Suggestion, onPick: () -> Unit) {
    val quiet = MaterialTheme.colorScheme.onSurfaceVariant
    if (s.action == DirectionsModel.ACTION_HINT) {
        Text(s.title, style = MaterialTheme.typography.bodyMedium, color = quiet, modifier = Modifier.padding(start = 38.dp, top = 8.dp, bottom = 8.dp))
        return
    }
    Row(Modifier.fillMaxWidth().clickable(onClick = onPick).heightIn(min = 48.dp).padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(
            when (s.action) {
                DirectionsModel.ACTION_LOCATE -> Icons.Rounded.MyLocation
                DirectionsModel.ACTION_LIVE -> Icons.Rounded.Search
                else -> Icons.Rounded.Place
            },
            contentDescription = null, tint = if (s.action == DirectionsModel.ACTION_LOCATE) MaterialTheme.colorScheme.primary else quiet, modifier = Modifier.size(24.dp),
        )
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Text(s.title, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            s.sub?.let { Text(it, style = MaterialTheme.typography.bodyMedium, color = quiet, maxLines = 1, overflow = TextOverflow.Ellipsis) }
        }
    }
}

/** Car, bike, walk, transit, each with the time it takes. */
@Composable
private fun Modes(vm: MainViewModel) {
    val d = vm.directions
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp).selectableGroup(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        d.modes.forEach { m ->
            val on = m == d.mode
            val label = DirectionsText.modeLabel(m)
            Surface(
                shape = RoundedCornerShape(12.dp), color = if (on) MaterialTheme.colorScheme.secondaryContainer else Color.Transparent,
                border = BorderStroke(if (on) 2.dp else 1.dp, if (on) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant),
                modifier = Modifier.weight(1f).selectable(selected = on, role = Role.RadioButton, onClick = { d.chooseMode(m) }),
            ) {
                Column(Modifier.padding(vertical = 8.dp, horizontal = 2.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    Icon(modeIcon(m), contentDescription = label, modifier = Modifier.size(24.dp))
                    Text(
                        when (val r = d.results[m]) {
                            is ModeResult.Routes -> DirectionsText.duration(r.answer.routes.getOrNull(r.answer.best)?.duration ?: r.answer.routes.first().duration)
                            is ModeResult.Failed -> "\u2013"
                            ModeResult.Asking -> "\u2026"
                            null -> label
                        },
                        style = MaterialTheme.typography.labelMedium, maxLines = 1, softWrap = false,
                    )
                }
            }
        }
    }
}

/** A row of choices after what they are about. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun Choices(about: String?, chips: @Composable () -> Unit) = FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), itemVerticalAlignment = Alignment.CenterVertically) {
    about?.let { Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant) }
    chips()
}

@Composable
private fun Options(vm: MainViewModel) {
    val d = vm.directions
    Column(Modifier.padding(horizontal = 16.dp)) {
        if (d.mode == "transit") TransitOptions(vm) else Choices(null) {
            DirectionsText.avoidable(d.mode).forEach { k ->
                FilterChip(selected = k in d.avoid, onClick = { d.toggleAvoid(k) }, label = { Text("Avoid " + DirectionsText.AVOID.getValue(k).lowercase()) })
            }
        }
        if (d.mode == "bike") Choices("Hills") {
            listOf(null to "as they come", "avoid" to "avoid", "welcome" to "welcome").forEach { (v, t) ->
                FilterChip(selected = d.hills == v, onClick = { d.chooseHills(v) }, label = { Text(t) })
            }
        }
        Choices("Distances in") {
            FilterChip(selected = !d.miles, onClick = { d.chooseMiles(false) }, label = { Text("km") })
            FilterChip(selected = d.miles, onClick = { d.chooseMiles(true) }, label = { Text("miles") })
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Answer(vm: MainViewModel) {
    val d = vm.directions
    Column(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (!d.complete) {
            Text("Choose where from and where to: type, or tap the map.", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            return@Column
        }
        when (val r = d.current) {
            null, ModeResult.Asking -> Unit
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
                        ChoiceCard(selected = i == d.chosen, onClick = { d.choose(i) }) {
                            Text(
                                DirectionsText.duration(x.duration) + " · " + DirectionsText.distance(x.distance, d.miles),
                                fontWeight = FontWeight.SemiBold,
                            )
                            DirectionsText.via(x).takeIf { it.isNotEmpty() }?.let { Text("via $it", style = MaterialTheme.typography.bodySmall) }
                        }
                    }
                } else {
                    Text(
                        DirectionsText.duration(t.duration) + " · " + DirectionsText.distance(t.distance, d.miles) +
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
    Button(onClick = { vm.requestStart() }) { Text("Start") }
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
                .padding(horizontal = 16.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(turnIcon(s.step.kind), contentDescription = null, tint = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(end = 16.dp).size(24.dp))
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
        if (i < g.steps.size - 1) HorizontalDivider(Modifier.padding(start = 56.dp))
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
            // Location turned on later (it was off at Start, or switched off on the way): positions start again.
            PhoneLocation.enabled(context).collectLatest { on ->
                if (on) PhoneLocation.updates(context).collect { loc ->
                    d.onLocation(loc.latitude, loc.longitude, loc.accuracy.toDouble(), System.currentTimeMillis())
                }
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
                Icon(turnIcon(next?.step?.kind ?: "arrive"), contentDescription = null, modifier = Modifier.padding(end = 14.dp).size(40.dp))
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
