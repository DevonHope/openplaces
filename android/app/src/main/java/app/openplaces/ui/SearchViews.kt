package app.openplaces.ui

import androidx.compose.animation.core.animate
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.KeyboardArrowDown
import androidx.compose.material.icons.rounded.KeyboardArrowUp
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import app.openplaces.data.AddressCredit
import app.openplaces.data.AddressResult
import app.openplaces.data.AddressText
import app.openplaces.data.Hit
import app.openplaces.data.Saved
import app.openplaces.data.SavedPlaces
import app.openplaces.data.SearchHits
import app.openplaces.data.TransitLine
import app.openplaces.data.TransitText
import app.openplaces.data.metres
import kotlin.math.abs
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

/** What comes up under the search bar while typing: what is saved, transit lines, addresses. Gone once the search is sent off. */
@Composable
fun Suggestions(vm: MainViewModel, onPickSaved: (Saved) -> Unit, onPickLine: (TransitLine) -> Unit, onPickAddress: (AddressResult) -> Unit) {
    Surface(shape = RoundedCornerShape(16.dp), shadowElevation = 4.dp, modifier = Modifier.fillMaxWidth()) {
        Column {
            LazyColumn(Modifier.heightIn(max = 380.dp)) {
                // The user's own first: what is saved under this text.
                items(vm.savedResults, key = { "saved-${SavedPlaces.key(it.item)}" }) { s ->
                    SavedRow(s) { onPickSaved(s) }
                    HorizontalDivider()
                }
                lineItems(vm, onPickLine)
                addressItems(AddressText.toList(vm.addressLikely, vm.addressResults, 0), vm.addressCredits, onPickAddress)
            }
            vm.addressNote?.let { QuietNote(it) }
        }
    }
}

/** The rows of a search: lines or an address first when one was meant, then places by distance, then the rest. */
private fun LazyListScope.resultItems(
    vm: MainViewModel,
    onPick: (Hit) -> Unit,
    onPickLine: (TransitLine) -> Unit,
    onPickAddress: (AddressResult) -> Unit,
    onUseLocation: () -> Unit,
) {
    val addresses = AddressText.toList(vm.addressLikely, vm.addressResults, vm.hits.size)
    if (vm.lineLikely) lineItems(vm, onPickLine)
    if (vm.addressLikely) addressItems(addresses, vm.addressCredits, onPickAddress)
    if (vm.hits.isNotEmpty() && vm.me == null) item(key = "from") {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(
                "Nearest to the middle of the map first", style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.weight(1f),
            )
            TextButton(onClick = onUseLocation) { Text("Use my location") }
        }
    }
    items(vm.hits, key = { h -> when (h) { is Hit.OfPlace -> "p${h.place.id}"; is Hit.OfSaved -> "s${SavedPlaces.key(h.saved.item)}" } }) { h ->
        when (h) {
            is Hit.OfPlace -> PlaceRow(h.place, awayText(vm, h)) { onPick(h) }
            is Hit.OfSaved -> SavedRow(h.saved) { onPick(h) }
        }
    }
    if (!vm.lineLikely) lineItems(vm, onPickLine)
    if (!vm.addressLikely) addressItems(addresses, vm.addressCredits, onPickAddress)
    listOfNotNull(vm.addressNote, vm.liveNote).forEach { note -> item(key = note) { QuietNote(note) } }
}

/** How far something found is from the user, or from the middle of the map as it was searched. */
private fun awayText(vm: MainViewModel, h: Hit): String? = vm.hitsFrom?.let { AddressText.distance(metres(it, h.at), vm.directions.miles) }

private fun title(vm: MainViewModel): String = when {
    vm.hits.isNotEmpty() -> SearchHits.count(vm.hits.size)
    vm.searching || vm.liveSearching -> "Searching\u2026"
    vm.lineResults.isNotEmpty() || vm.addressResults.isNotEmpty() -> "Results"
    vm.searchResults == null -> "The search didn\u2019t work"
    else -> "No places match"
}

/** The one line under the title: the first of the list. */
private fun first(vm: MainViewModel): String? {
    val line = vm.lineResults.firstOrNull()?.let { TransitText.lineName(it) }
    val address = vm.addressResults.firstOrNull()?.name
    val hit = vm.hits.firstOrNull()?.let { h -> listOfNotNull(h.name, awayText(vm, h)).joinToString(" \u00b7 ") }
    return when {
        vm.lineLikely && line != null -> line
        vm.addressLikely && address != null -> address
        hit != null -> "Nearest: $hit"
        vm.searching || vm.liveSearching -> vm.liveNote
        else -> line ?: address ?: "Try other words or another area."
    }
}

/**
 * The results under the map, which comes first: a small header (how many, and the nearest) that is
 * drawn up to half and full height, by the header or by the list itself. A tap on the header does the
 * same as dragging; moving the map makes it small again.
 */
@Composable
fun ResultsSheet(
    vm: MainViewModel,
    /** The small header's height in pixels: the map's buttons stay above it. */
    onPeek: (Int) -> Unit,
    onPick: (Hit) -> Unit,
    onPickLine: (TransitLine) -> Unit,
    onPickAddress: (AddressResult) -> Unit,
    onUseLocation: () -> Unit,
) {
    BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
        val density = LocalDensity.current
        val scope = rememberCoroutineScope()
        var header by remember { mutableIntStateOf(0) }
        var below by remember { mutableIntStateOf(0) } // the system's bar, where ours doesn't lie over it
        val full = with(density) { (maxHeight * 0.83f).toPx() }
        val peek = (header + below).toFloat().coerceAtMost(full)
        val stops by rememberUpdatedState(listOf(peek, (full * 0.55f).coerceAtLeast(peek), full))
        // Set at once while dragged: a flick is judged by where the sheet is when the finger leaves.
        var height by remember { mutableFloatStateOf(0f) }
        var moving by remember { mutableStateOf<Job?>(null) }
        val flick = with(density) { 350.dp.toPx() } // a second
        val list = rememberLazyListState()

        fun glide(to: Float) {
            moving?.cancel()
            moving = scope.launch { animate(height, to, animationSpec = tween(250)) { v, _ -> height = v } }
        }
        LaunchedEffect(header) { onPeek(header) }
        LaunchedEffect(vm.resultsStop, stops) {
            if (height == 0f) height = stops[vm.resultsStop] else glide(stops[vm.resultsStop])
            if (vm.resultsStop == 0) list.scrollToItem(0)
        }
        // A fast flick goes one stop on, else the nearest one.
        fun settle(velocity: Float) {
            val stop = when {
                velocity < -flick -> stops.indexOfFirst { it > height }.takeIf { it >= 0 } ?: 2
                velocity > flick -> stops.indexOfLast { it < height }.coerceAtLeast(0)
                else -> stops.indices.minBy { abs(stops[it] - height) }
            }
            if (stop != vm.resultsStop) vm.resultsStop = stop else glide(stops[stop])
        }
        fun drag(by: Float) {
            moving?.cancel()
            height = (height - by).coerceIn(stops[0], stops[2])
        }
        // The list grows the sheet before it scrolls, and shrinks it when it is at its top.
        val nested = remember {
            object : NestedScrollConnection {
                override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
                    if (available.y >= 0 || height >= stops[2]) return Offset.Zero
                    val use = available.y.coerceAtLeast(height - stops[2])
                    drag(use)
                    return Offset(0f, use)
                }

                override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
                    if (available.y <= 0 || source != NestedScrollSource.UserInput) return Offset.Zero
                    drag(available.y)
                    return Offset(0f, available.y)
                }

                override suspend fun onPreFling(available: Velocity): Velocity {
                    if (stops.any { abs(it - height) < 1f }) return Velocity.Zero
                    settle(available.y)
                    return available
                }
            }
        }

        Box(Modifier.navigationBarsPadding().onSizeChanged { below = with(density) { maxHeight.roundToPx() } - it.height }.fillMaxSize())
        Surface(
            modifier = Modifier.widthIn(max = 640.dp).fillMaxWidth().height(with(density) { height.toDp() }),
            shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp),
            color = MaterialTheme.colorScheme.surfaceContainerLow,
            shadowElevation = 8.dp,
        ) {
            Column {
                ResultsHeader(
                    vm,
                    Modifier
                        .wrapContentHeight(Alignment.Top, unbounded = true) // its own height, which is what the sheet starts from
                        .onSizeChanged { header = it.height }
                        .draggable(rememberDraggableState { drag(it) }, Orientation.Vertical, onDragStopped = { settle(it) }),
                )
                if (height > peek + 1f) LazyColumn(
                    Modifier.fillMaxWidth().weight(1f).nestedScroll(nested), state = list,
                    contentPadding = PaddingValues(bottom = 24.dp + with(density) { below.toDp() }),
                ) { resultItems(vm, onPick, onPickLine, onPickAddress, onUseLocation) }
            }
        }
    }
}

@Composable
private fun ResultsHeader(vm: MainViewModel, modifier: Modifier) {
    val open = vm.resultsStop > 0
    Column(
        modifier
            .fillMaxWidth()
            .clickable(role = Role.Button, onClickLabel = if (open) "Show the map" else "Show the list") { vm.resultsStop = if (open) 0 else 1 }
            .semantics { stateDescription = listOf("Small", "Half height", "Full height")[vm.resultsStop] },
    ) {
        // Still asking the source: a thin bar along the top.
        Box(Modifier.fillMaxWidth().height(4.dp)) { if (vm.searching || vm.liveSearching) LinearProgressIndicator(Modifier.fillMaxWidth()) }
        Box(Modifier.padding(top = 4.dp).size(width = 32.dp, height = 4.dp).align(Alignment.CenterHorizontally).background(MaterialTheme.colorScheme.onSurfaceVariant, CircleShape))
        Row(Modifier.fillMaxWidth().padding(start = 24.dp, end = 16.dp, top = 4.dp, bottom = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text(title(vm), style = MaterialTheme.typography.titleMedium, modifier = Modifier.semantics { heading(); liveRegion = LiveRegionMode.Polite })
                first(vm)?.let {
                    Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
            Spacer(Modifier.width(8.dp))
            Icon(if (open) Icons.Rounded.KeyboardArrowDown else Icons.Rounded.KeyboardArrowUp, contentDescription = null, tint = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

/** The same results beside the map, on screens with room for both. */
@Composable
fun ResultsPanel(
    vm: MainViewModel, modifier: Modifier, onPick: (Hit) -> Unit, onPickLine: (TransitLine) -> Unit,
    onPickAddress: (AddressResult) -> Unit, onUseLocation: () -> Unit,
) {
    Column(modifier) {
        Box(Modifier.fillMaxWidth().height(4.dp)) { if (vm.searching || vm.liveSearching) LinearProgressIndicator(Modifier.fillMaxWidth()) }
        Text(title(vm), style = MaterialTheme.typography.titleLarge, modifier = Modifier.padding(start = 24.dp, top = 12.dp, bottom = 4.dp).semantics { heading(); liveRegion = LiveRegionMode.Polite })
        if (vm.hits.isEmpty()) first(vm)?.let { QuietNote(it) }
        LazyColumn(Modifier.fillMaxWidth().weight(1f), contentPadding = PaddingValues(bottom = 24.dp)) {
            resultItems(vm, onPick, onPickLine, onPickAddress, onUseLocation)
        }
    }
}

@Composable
private fun QuietNote(text: String) {
    Text(
        text, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
    )
}

private fun LazyListScope.lineItems(vm: MainViewModel, onPick: (TransitLine) -> Unit) {
    items(TransitText.linesToList(vm.lineLikely, vm.lineResults), key = { "line-${it.feed}-${it.id}" }) { l ->
        LineRow(l, vm.directions.miles) { onPick(l) }
        HorizontalDivider()
    }
}

/** A transit line in the results: its coloured sign, name, and kind · agency · on the road · how far. */
@Composable
private fun LineRow(l: TransitLine, miles: Boolean, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.widthIn(min = 44.dp), contentAlignment = Alignment.Center) { LineSign(l.route) }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(TransitText.lineName(l), style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(TransitText.lineSub(l, miles), style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

private fun LazyListScope.addressItems(addresses: List<AddressResult>, credits: List<AddressCredit>, onPick: (AddressResult) -> Unit) {
    if (addresses.isEmpty()) return
    items(AddressText.rows(addresses), key = { "addr-" + AddressText.rowKey(it) }) { a ->
        AddressRow(a) { onPick(a) }
        HorizontalDivider()
    }
    item(key = "addr-credits") { AddressCreditsBrief(credits) }
}
