package app.openplaces.ui

import androidx.activity.compose.BackHandler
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
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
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
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.ime
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

/** How far a sheet over the map is drawn up. */
class SheetState(start: Int) {
    /** 0 its first line alone, 1 half, 2 full. */
    var stop by mutableIntStateOf(start)
    /** The first line's height in pixels: the map's buttons stay above it. */
    var peek by mutableIntStateOf(0)
    /** What it shows: anything else opens at half height again. */
    internal var shown: String? = null
}

/** The sheet of the one thing that is open (place, address, stop, shared bike ...). */
val LocalDetailSheet = staticCompositionLocalOf { SheetState(1) }

/**
 * A sheet over the map, which stays usable: it is drawn up to half and full height and down to
 * its first line, by that line or by the list itself, and never away; only its ✕ closes it
 * (docs/DESIGN.md). A tap on the first line does the same as dragging.
 */
@Composable
fun MapSheet(
    state: SheetState,
    /** Half and full height, as parts of the room there is. */
    half: Float,
    full: Float,
    onClose: () -> Unit,
    /** Of the space around and between the rows. */
    side: Dp = 0.dp,
    spacing: Dp = 0.dp,
    /** Along the top: something is still being looked for. */
    progress: @Composable () -> Unit = {},
    /** Out of the way while another sheet is open; it comes back as it was. */
    hidden: Boolean = false,
    title: @Composable () -> Unit,
    content: LazyListScope.() -> Unit,
) {
    BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
        val density = LocalDensity.current
        val scope = rememberCoroutineScope()
        var below by remember { mutableIntStateOf(0) } // the system's bar, where ours doesn't lie over it
        val top = with(density) { (maxHeight * full).toPx() }
        val peek = (state.peek + below).toFloat().coerceAtMost(top)
        val stops by rememberUpdatedState(listOf(peek, with(density) { (maxHeight * half).toPx() }.coerceAtLeast(peek), top))
        // Set at once while dragged: a flick is judged by where the sheet is when the finger leaves.
        var height by remember { mutableFloatStateOf(0f) }
        var moving by remember { mutableStateOf<Job?>(null) }
        val flick = with(density) { 350.dp.toPx() } // a second
        val list = rememberLazyListState()

        fun glide(to: Float) {
            moving?.cancel()
            moving = scope.launch { animate(height, to, animationSpec = tween(250)) { v, _ -> height = v } }
        }
        var shown by remember { mutableStateOf(false) }
        LaunchedEffect(state.stop, stops, hidden) {
            val to = if (hidden) 0f else stops[state.stop]
            if (shown) glide(to) else height = to // it is simply there at first
            shown = true
            if (state.stop == 0) list.scrollToItem(0)
        }
        // A fast flick goes one stop on, else the nearest one.
        fun settle(velocity: Float) {
            val stop = when {
                velocity < -flick -> stops.indexOfFirst { it > height }.takeIf { it >= 0 } ?: 2
                velocity > flick -> stops.indexOfLast { it < height }.coerceAtLeast(0)
                else -> stops.indices.minBy { abs(stops[it] - height) }
            }
            if (stop != state.stop) state.stop = stop else glide(stops[stop])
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
                    val at = stops.indexOfFirst { abs(it - height) < 1f }
                    if (at >= 0) {
                        state.stop = at // the finger brought it all the way
                        return Velocity.Zero
                    }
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
                Box(
                    Modifier
                        .wrapContentHeight(Alignment.Top, unbounded = true) // its own height, which is what the sheet starts from
                        .onSizeChanged { state.peek = it.height }
                        .draggable(rememberDraggableState { drag(it) }, Orientation.Vertical, onDragStopped = { settle(it) })
                        .clickable(role = Role.Button, onClickLabel = listOf("Show more", "Make larger", "Make smaller")[state.stop]) {
                            state.stop = if (state.stop == 1) 2 else 1
                        }
                        .semantics { stateDescription = listOf("Small", "Half height", "Full height")[state.stop] },
                ) {
                    Box(Modifier.fillMaxWidth().height(4.dp)) { progress() }
                    Box(Modifier.padding(top = 8.dp).size(width = 32.dp, height = 4.dp).align(Alignment.TopCenter).background(MaterialTheme.colorScheme.onSurfaceVariant, CircleShape))
                    Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 12.dp, bottom = 4.dp).heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f)) { title() }
                        FilledTonalIconButton(onClick = onClose) { Icon(Icons.Rounded.Close, contentDescription = "Close") }
                    }
                }
                // Stays until the finger that draws it down is done.
                if (state.stop != 0 || height > peek + 1f) LazyColumn(
                    Modifier.fillMaxWidth().weight(1f).nestedScroll(nested), state = list,
                    contentPadding = PaddingValues(start = side, end = side, bottom = 24.dp + maxOf(with(density) { below.toDp() }, WindowInsets.ime.asPaddingValues().calculateBottomPadding())),
                    verticalArrangement = Arrangement.spacedBy(spacing), content = content,
                )
            }
        }
    }
}

/**
 * The sheet of one thing on the map: opens at half height, the map shows its pin above it.
 * Drawn down it keeps its [title] at the bottom until its ✕ is pressed.
 */
@Composable
fun DetailSheet(
    title: String,
    /** Tells one thing from the next. */
    key: String,
    onClose: () -> Unit,
    /** Back: closes, unless the detail has a step to go back to. */
    onBack: () -> Unit = onClose,
    /** Before the title: what kind of thing it is. */
    leading: (@Composable () -> Unit)? = null,
    /** 16 dp at the sides for content that has none of its own. */
    padded: Boolean = false,
    spacing: Dp = 0.dp,
    content: LazyListScope.() -> Unit,
) {
    val state = LocalDetailSheet.current
    if (state.shown != key) {
        state.shown = key
        state.stop = 1
    }
    BackHandler(onBack = onBack)
    MapSheet(
        state, half = 0.5f, full = 0.92f, onClose = onClose, side = if (padded) 16.dp else 0.dp, spacing = spacing,
        title = {
            val small = state.stop == 0
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (leading != null) {
                    leading()
                    Spacer(Modifier.width(12.dp))
                }
                Text(
                    title, style = if (small) MaterialTheme.typography.titleMedium else MaterialTheme.typography.titleLarge,
                    maxLines = if (small) 1 else 3, overflow = TextOverflow.Ellipsis, modifier = Modifier.semantics { heading() },
                )
            }
        },
        content = content,
    )
}
