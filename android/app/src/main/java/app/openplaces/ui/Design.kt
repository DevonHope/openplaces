package app.openplaces.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.border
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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.AccountBalance
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.DirectionsTransit
import androidx.compose.material.icons.rounded.LocalHospital
import androidx.compose.material.icons.rounded.Museum
import androidx.compose.material.icons.rounded.Park
import androidx.compose.material.icons.rounded.Place
import androidx.compose.material.icons.rounded.Restaurant
import androidx.compose.material.icons.rounded.ShoppingBag
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.openplaces.data.PlaceMarkers
import kotlinx.coroutines.launch

/**
 * A sheet over the map that leaves it usable (docs/DESIGN.md): it opens at half height, the
 * grip drags it taller, shorter or away, and a tap on the grip does the same as dragging
 * (half ↔ full). Back closes it. The map shows its pin above it at half height.
 */
@Composable
fun DetailSheet(
    onDismiss: () -> Unit,
    /** Back: closes, unless the detail has a step to go back to. */
    onBack: () -> Unit = onDismiss,
    /** 16 dp at the sides for content that has none of its own. */
    padded: Boolean = false,
    content: LazyListScope.() -> Unit,
) {
    BackHandler(onBack = onBack)
    BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
        val density = LocalDensity.current
        val fullPx = with(density) { (maxHeight * 0.92f).toPx() }
        val halfPx = with(density) { (maxHeight * 0.5f).toPx() }
        val height = remember { Animatable(halfPx) }
        val scope = rememberCoroutineScope()
        LaunchedEffect(fullPx) { if (height.value > fullPx) height.snapTo(fullPx) }
        val full = height.value > (halfPx + fullPx) / 2
        fun settle(velocity: Float) = scope.launch {
            val v = height.value
            when {
                v < halfPx * 0.6f && velocity >= 0f -> onDismiss()
                velocity < -1500f || (v > (halfPx + fullPx) / 2 && velocity < 1500f) -> height.animateTo(fullPx, tween(250))
                else -> height.animateTo(halfPx, tween(250))
            }
        }
        val drag = rememberDraggableState { delta -> scope.launch { height.snapTo((height.value - delta).coerceIn(0f, fullPx)) } }
        Surface(
            modifier = Modifier.fillMaxWidth().height(with(density) { height.value.toDp() }),
            shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp),
            color = MaterialTheme.colorScheme.surfaceContainerLow,
            shadowElevation = 8.dp,
        ) {
            Column {
                Box(
                    Modifier
                        .fillMaxWidth()
                        .height(48.dp)
                        .draggable(drag, Orientation.Vertical, onDragStopped = { settle(it) })
                        .clickable(
                            role = Role.Button,
                            onClickLabel = if (full) "Make smaller" else "Make larger",
                        ) { scope.launch { height.animateTo(if (full) halfPx else fullPx, tween(250)) } }
                        .semantics {
                            contentDescription = "Sheet grip"
                            stateDescription = if (full) "Full height" else "Half height"
                        },
                    contentAlignment = Alignment.Center,
                ) {
                    Box(Modifier.size(width = 32.dp, height = 4.dp).background(MaterialTheme.colorScheme.onSurfaceVariant, CircleShape))
                }
                LazyColumn(
                    Modifier.fillMaxWidth().weight(1f),
                    contentPadding = PaddingValues(start = if (padded) 16.dp else 0.dp, end = if (padded) 16.dp else 0.dp, bottom = 32.dp),
                    content = content,
                )
            }
        }
    }
}

/** The top of every detail (place, address, stop, line): title 22/28, then quiet lines. */
@Composable
fun DetailHeader(title: String, lines: List<String> = emptyList(), leading: (@Composable () -> Unit)? = null) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
        if (leading != null) {
            leading()
            Spacer(Modifier.width(12.dp))
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.titleLarge, modifier = Modifier.semantics { heading() })
            lines.filter { it.isNotBlank() }.forEach {
                Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }
}

/** A section's title in a detail: 16/24 medium, a heading for screen readers. */
@Composable
fun SectionTitle(text: String, modifier: Modifier = Modifier) {
    Text(
        text, style = MaterialTheme.typography.titleMedium,
        modifier = modifier.padding(horizontal = 16.dp).padding(top = 16.dp, bottom = 4.dp).semantics { heading() },
    )
}

/** One action of a detail: the first is the one filled button, the rest outlined; all with icons. */
data class DetailAction(val label: String, val icon: ImageVector, val onClick: () -> Unit)

/** The actions in their order (docs/DESIGN.md: Directions, Save, Call, Website, Share, then the rest). */
@Composable
fun DetailActions(actions: List<DetailAction>, filledFirst: Boolean = true) {
    LazyRow(
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        items(actions.size) { i ->
            val a = actions[i]
            val inside: @Composable () -> Unit = {
                Icon(a.icon, contentDescription = null, Modifier.size(18.dp))
                Spacer(Modifier.width(8.dp))
                Text(a.label)
            }
            val padding = PaddingValues(start = 16.dp, end = 24.dp)
            if (i == 0 && filledFirst) Button(onClick = a.onClick, contentPadding = padding) { inside() }
            else OutlinedButton(onClick = a.onClick, contentPadding = padding) { inside() }
        }
    }
}

/** The icon of a kind of place (the kinds' colours stand for something outside the app). */
fun kindIcon(kind: String): ImageVector = when (kind) {
    "food" -> Icons.Rounded.Restaurant
    "shop" -> Icons.Rounded.ShoppingBag
    "health" -> Icons.Rounded.LocalHospital
    "nature" -> Icons.Rounded.Park
    "culture" -> Icons.Rounded.Museum
    "travel" -> Icons.Rounded.DirectionsTransit
    "public" -> Icons.Rounded.AccountBalance
    else -> Icons.Rounded.Place
}

/** A round 40 dp icon by kind, in front of a row (no remote pictures). */
@Composable
fun KindIcon(category: String?) {
    val kind = PlaceMarkers.kindOf(category)
    Box(
        Modifier.size(40.dp).clip(CircleShape).background(Color(android.graphics.Color.parseColor(kind.color))),
        contentAlignment = Alignment.Center,
    ) {
        Icon(kindIcon(kind.id), contentDescription = null, tint = Color.White, modifier = Modifier.size(24.dp))
    }
}

/**
 * A look of the map as a small drawn picture with its name; the chosen one has a check and a
 * ring, not only a colour. The pictures stand for maps, so their colours are the maps'.
 */
@Composable
fun LookSwatch(id: String, name: String, selected: Boolean, onClick: () -> Unit) {
    val ring = MaterialTheme.colorScheme.primary
    Column(
        Modifier
            .width(80.dp)
            .clip(RoundedCornerShape(12.dp))
            .clickable(role = Role.RadioButton, onClickLabel = "Choose") { onClick() }
            .semantics { stateDescription = if (selected) "Chosen" else "Not chosen" }
            .padding(4.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box(
            Modifier
                .size(64.dp)
                .clip(RoundedCornerShape(12.dp))
                .border(if (selected) 3.dp else 1.dp, if (selected) ring else MaterialTheme.colorScheme.outline, RoundedCornerShape(12.dp)),
            contentAlignment = Alignment.Center,
        ) {
            Canvas(Modifier.fillMaxSize()) { drawLook(id) }
            if (selected) {
                Box(Modifier.size(24.dp).background(ring, CircleShape), contentAlignment = Alignment.Center) {
                    Icon(Icons.Rounded.Check, contentDescription = null, tint = MaterialTheme.colorScheme.onPrimary, modifier = Modifier.size(18.dp))
                }
            }
        }
        Text(
            name, style = MaterialTheme.typography.labelMedium, textAlign = TextAlign.Center, maxLines = 2,
            overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 4.dp).heightIn(min = 32.dp),
        )
    }
}

private fun DrawScope.drawLook(id: String) {
    fun map(land: Color, water: Color, green: Color, road: Color, minor: Color) {
        drawRect(land)
        drawCircle(green, size.width * 0.28f, Offset(size.width * 0.22f, size.height * 0.25f))
        val river = Path().apply {
            moveTo(size.width * 0.55f, 0f)
            cubicTo(size.width * 0.75f, size.height * 0.4f, size.width * 0.5f, size.height * 0.6f, size.width * 0.8f, size.height)
            lineTo(size.width, size.height); lineTo(size.width, 0f); close()
        }
        drawPath(river, water)
        drawLine(minor, Offset(0f, size.height * 0.7f), Offset(size.width, size.height * 0.55f), strokeWidth = size.width * 0.05f)
        drawLine(road, Offset(size.width * 0.35f, 0f), Offset(size.width * 0.3f, size.height), strokeWidth = size.width * 0.08f)
    }
    when (id) {
        "light" -> map(Color(0xFFF5F5F3), Color(0xFFD8E3EC), Color(0xFFE4EDE0), Color(0xFFFFFFFF), Color(0xFFE2E2E2))
        "dark" -> map(Color(0xFF262A33), Color(0xFF1A2638), Color(0xFF2C3A2F), Color(0xFF4A5160), Color(0xFF363C48))
        "terrain" -> {
            map(Color(0xFFEFEADF), Color(0xFFAAD3DF), Color(0xFFD5E6C3), Color(0xFFFFFFFF), Color(0xFFF7E3A6))
            for (i in 0..2) drawCircle(Color(0x33604A2E), size.width * (0.42f - i * 0.12f), Offset(size.width * 0.7f, size.height * 0.75f), style = Stroke(size.width * 0.03f))
        }
        "satellite" -> {
            drawRect(Color(0xFF3B4A30))
            drawRect(Color(0xFF5A6B3E), Offset(0f, 0f), androidx.compose.ui.geometry.Size(size.width * 0.5f, size.height * 0.45f))
            drawRect(Color(0xFF7A6A4E), Offset(size.width * 0.55f, size.height * 0.5f), androidx.compose.ui.geometry.Size(size.width * 0.45f, size.height * 0.5f))
            drawLine(Color(0xFFBDB6A6), Offset(size.width * 0.35f, 0f), Offset(size.width * 0.3f, size.height), strokeWidth = size.width * 0.05f)
        }
        "auto" -> {
            map(Color(0xFFF2EFE9), Color(0xFFAAD3DF), Color(0xFFCDEBC0), Color(0xFFFFFFFF), Color(0xFFF7E3A6))
            val half = Path().apply { moveTo(size.width, 0f); lineTo(size.width, size.height); lineTo(0f, size.height); close() }
            drawPath(half, Color(0xFF262A33))
        }
        else -> map(Color(0xFFF2EFE9), Color(0xFFAAD3DF), Color(0xFFCDEBC0), Color(0xFFFFFFFF), Color(0xFFF7E3A6))
    }
}

/** A colour choice: a round swatch with its name; the chosen one has a check, not only a ring. */
@Composable
fun ColourSwatch(name: String, swatch: Color, onSwatch: Color, selected: Boolean, onClick: () -> Unit) {
    Column(
        Modifier
            .width(76.dp)
            .clip(RoundedCornerShape(12.dp))
            .clickable(role = Role.RadioButton, onClickLabel = "Choose") { onClick() }
            .semantics { stateDescription = if (selected) "Chosen" else "Not chosen" }
            .padding(4.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box(
            Modifier
                .size(48.dp)
                .border(if (selected) 3.dp else 1.dp, if (selected) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.outline, CircleShape)
                .padding(4.dp)
                .background(swatch, CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            if (selected) Icon(Icons.Rounded.Check, contentDescription = null, tint = onSwatch)
        }
        Text(name, style = MaterialTheme.typography.labelMedium, textAlign = TextAlign.Center, modifier = Modifier.padding(top = 4.dp))
    }
}

/**
 * One of several choices shown as cards (routes, trips): the chosen one has a border and a
 * check, not only another colour, and TalkBack hears it as selected.
 */
@Composable
fun ChoiceCard(selected: Boolean, onClick: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    Surface(
        shape = RoundedCornerShape(12.dp),
        color = if (selected) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceVariant,
        modifier = Modifier.fillMaxWidth()
            .then(if (selected) Modifier.border(2.dp, MaterialTheme.colorScheme.primary, RoundedCornerShape(12.dp)) else Modifier)
            .selectable(selected = selected, onClick = onClick, role = Role.RadioButton),
    ) {
        Row(verticalAlignment = Alignment.Top) {
            Column(Modifier.weight(1f).padding(10.dp), verticalArrangement = Arrangement.spacedBy(4.dp), content = content)
            if (selected) Icon(Icons.Rounded.Check, contentDescription = null, tint = MaterialTheme.colorScheme.primary, modifier = Modifier.padding(10.dp).size(20.dp))
        }
    }
}
