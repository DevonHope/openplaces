package app.openplaces.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.Sort
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.Map
import androidx.compose.material.icons.rounded.Star
import androidx.compose.material.icons.rounded.VerticalSplit
import androidx.compose.material.icons.automirrored.rounded.ViewList
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.openplaces.data.AddressText
import app.openplaces.data.LatLon
import app.openplaces.data.PlaceSummary
import app.openplaces.data.PlaceViews
import app.openplaces.data.metres

/** A place in a list: a round icon by kind, its name, then rating · kind · how far. */
@Composable
fun PlaceRow(p: PlaceSummary, distance: String?, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clickable(onClick = onClick).heightIn(min = 72.dp).padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        KindIcon(p.category)
        Spacer(Modifier.width(16.dp))
        Column(Modifier.weight(1f)) {
            Text(p.name, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val meta = listOfNotNull(ratingText(p.rating, p.reviewCount), p.category, distance).joinToString(" \u00b7 ").ifEmpty { p.address.orEmpty() }
            if (meta.isNotEmpty()) {
                Text(meta, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

private fun distanceText(vm: MainViewModel, p: PlaceSummary): String? =
    vm.lastViewport?.center?.let { AddressText.distance(metres(it, LatLon(p.lat, p.lon)), vm.directions.miles) }

/** What an empty list says, and what to do about it. */
private fun emptyText(vm: MainViewModel): String = when {
    vm.loadingPlaces -> "Loading the places in view\u2026"
    vm.fourPlus && vm.places.isNotEmpty() -> "No place here has 4 stars or more. Turn off \u201c4+ stars\u201d to see all of them."
    else -> "No places in view. Move the map or zoom out, or search above."
}

/** The rows of the places in view, as the map shows them (filter and order included). */
fun LazyListScope.placeRows(vm: MainViewModel, onPick: (PlaceSummary) -> Unit) {
    val rows = vm.listRows
    item(key = "count") {
        Text(
            if (rows.isEmpty()) emptyText(vm) else "${rows.size} place${if (rows.size == 1) "" else "s"} in view \u00b7 ${vm.placesSort.label.lowercase()} first" +
                if (vm.truncated) ". Zoom in for more." else "",
            style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
        )
    }
    items(rows, key = { it.id }) { p -> PlaceRow(p, distanceText(vm, p)) { onPick(p) } }
}

/** The list view of the places in view. */
@Composable
fun PlacesList(vm: MainViewModel, modifier: Modifier = Modifier, onPick: (PlaceSummary) -> Unit) {
    Box(modifier) {
        LazyColumn(Modifier.fillMaxWidth(), contentPadding = PaddingValues(bottom = 96.dp)) { placeRows(vm, onPick) }
        if (vm.loadingPlaces && vm.listRows.isEmpty()) CircularProgressIndicator(Modifier.align(Alignment.Center))
    }
}

/** "4+ stars" and the order (in the list views) before the kinds; the filter counts for the map too. */
@Composable
fun FilterRow(vm: MainViewModel, showSort: Boolean) {
    var sorting by remember { mutableStateOf(false) }
    LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp), contentPadding = PaddingValues(horizontal = 2.dp)) {
        item(key = "four") {
            FilterChip(
                selected = vm.fourPlus,
                onClick = { vm.filterFourPlus(!vm.fourPlus) },
                label = { Text("4+ stars") },
                leadingIcon = { Icon(if (vm.fourPlus) Icons.Rounded.Check else Icons.Rounded.Star, contentDescription = null, Modifier.size(18.dp)) },
                colors = FilterChipDefaults.filterChipColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
                elevation = FilterChipDefaults.filterChipElevation(elevation = 2.dp),
            )
        }
        if (showSort) item(key = "sort") {
            Box {
                FilterChip(
                    selected = false,
                    onClick = { sorting = true },
                    label = { Text(vm.placesSort.label) },
                    leadingIcon = { Icon(Icons.AutoMirrored.Rounded.Sort, contentDescription = null, Modifier.size(18.dp)) },
                    colors = FilterChipDefaults.filterChipColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
                    elevation = FilterChipDefaults.filterChipElevation(elevation = 2.dp),
                )
                DropdownMenu(expanded = sorting, onDismissRequest = { sorting = false }) {
                    Text("Order", style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp).semantics { heading() })
                    PlaceViews.Sort.entries.forEach { o ->
                        DropdownMenuItem(
                            text = { Text(o.label + if (o == PlaceViews.Sort.DISTANCE) " from the middle of the map" else "") },
                            leadingIcon = { if (o == vm.placesSort) Icon(Icons.Rounded.Check, contentDescription = "Chosen") else Spacer(Modifier.size(24.dp)) },
                            onClick = { vm.sortBy(o); sorting = false },
                        )
                    }
                }
            }
        }
        items(vm.categories, key = { it.name }) { c ->
            FilterChip(
                selected = vm.selectedCategory == c.name,
                onClick = { vm.selectCategory(c.name) },
                label = { Text(c.name) },
                colors = FilterChipDefaults.filterChipColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
                elevation = FilterChipDefaults.filterChipElevation(elevation = 2.dp),
            )
        }
    }
}

/** Map or list, and from 840 dp ([wide]) split; remembered on the device. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ViewSwitch(vm: MainViewModel, wide: Boolean) {
    val options = PlaceViews.offered(wide)
    val current = PlaceViews.shown(vm.placesView, wide)
    Surface(shape = CircleShape, color = MaterialTheme.colorScheme.surfaceContainerHigh, shadowElevation = 3.dp) {
        SingleChoiceSegmentedButtonRow(Modifier.padding(4.dp)) {
            options.forEachIndexed { i, v ->
                SegmentedButton(
                    selected = current == v,
                    onClick = { vm.showAs(v) },
                    shape = SegmentedButtonDefaults.itemShape(i, options.size),
                    // The chosen one shows a check, not only its colour.
                    icon = {
                        SegmentedButtonDefaults.Icon(active = current == v) {
                            Icon(
                                when (v) {
                                    PlaceViews.View.MAP -> Icons.Rounded.Map
                                    PlaceViews.View.SPLIT -> Icons.Rounded.VerticalSplit
                                    PlaceViews.View.LIST -> Icons.AutoMirrored.Rounded.ViewList
                                },
                                contentDescription = null, modifier = Modifier.size(18.dp),
                            )
                        }
                    },
                ) { Text(v.label) }
            }
        }
    }
}
