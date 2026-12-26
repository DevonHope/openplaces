package app.openplaces.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.MenuBook
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.rounded.Directions
import androidx.compose.material.icons.rounded.Language
import androidx.compose.material.icons.rounded.Phone
import androidx.compose.material.icons.rounded.Share
import androidx.compose.material.icons.automirrored.rounded.OpenInNew
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.outlined.BookmarkBorder
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Directions
import androidx.compose.material.icons.filled.Email
import androidx.compose.material.icons.filled.EventSeat
import androidx.compose.material.icons.filled.Language
import androidx.compose.material.icons.filled.Phone
import androidx.compose.material.icons.filled.Place
import androidx.compose.material.icons.filled.Share
import androidx.compose.material.icons.filled.ShoppingBag
import androidx.compose.material.icons.filled.Tag
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.openplaces.data.OsmInfo
import app.openplaces.data.OsmText
import app.openplaces.data.Place
import app.openplaces.data.PlaceLinksText
import app.openplaces.data.PlaceSummary
import app.openplaces.data.Review
import coil.compose.AsyncImage
import java.text.NumberFormat
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

fun ratingText(rating: Double?, reviewCount: Int): String? {
    if (rating == null) return null
    val r = String.format(java.util.Locale.getDefault(), "%.1f", rating)
    return if (reviewCount > 0) "★ $r (${NumberFormat.getIntegerInstance().format(reviewCount)})" else "★ $r"
}

private fun shortDate(iso: String): String = runCatching {
    DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withZone(ZoneId.systemDefault()).format(Instant.parse(iso))
}.getOrDefault(iso)

/** A place's details over the map: header, actions, then sections (docs/DESIGN.md). */
@Composable
fun PlaceDetailsSheet(
    sheet: PlaceSheet,
    onDismiss: () -> Unit,
    onRetry: () -> Unit,
    /** Our directions to the place; null when the server has none (then another app's). */
    onDirections: ((PlaceSummary) -> Unit)?,
    /** On any of the user's lists; null when the server has no lists. */
    saved: Boolean?,
    onSave: () -> Unit,
    extra: LazyListScope.() -> Unit = {},
) {
    DetailSheet(onDismiss = onDismiss) {
        item { Header(sheet.summary, sheet.place) }
        item { Actions(sheet.summary, sheet.place, onDirections, saved, onSave) }
        if (sheet.fromCopy) item {
            Notice("From the copy on this phone: reviews, photos and descriptions need a connection.", NoticeKind.WARN)
        }
        val place = sheet.place
        when {
            place != null -> details(place)
            sheet.error != null -> item {
                Column(Modifier.fillMaxWidth().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(sheet.error, color = MaterialTheme.colorScheme.error)
                    TextButton(onClick = onRetry) { Text("Try again") }
                }
            }
            else -> item {
                Box(Modifier.fillMaxWidth().padding(32.dp), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
            }
        }
        extra()
        place?.let { p -> item { Footer(p) } }
    }
}

@Composable
private fun Header(s: PlaceSummary, place: Place?) {
    val category = place?.categories?.takeIf { it.isNotEmpty() }?.joinToString(", ") ?: s.category
    DetailHeader(
        title = s.name,
        lines = listOfNotNull(
            listOfNotNull(ratingText(s.rating, s.reviewCount), category, s.priceRange).joinToString(" \u00b7 "),
            s.address,
        ),
        leading = { KindIcon(s.category) },
    )
    // Free text from the source (often a tagline): never shown as live open/closed state.
    place?.status?.takeIf { it.isNotBlank() }?.let {
        Text(it, style = MaterialTheme.typography.bodyMedium, fontStyle = FontStyle.Italic, color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(start = 68.dp, end = 16.dp, top = 2.dp))
    }
}

/** Directions, Save, Call, Website, Share, then handing the trip to another app. */
@Composable
private fun Actions(s: PlaceSummary, place: Place?, onDirections: ((PlaceSummary) -> Unit)?, saved: Boolean?, onSave: () -> Unit) {
    val context = LocalContext.current
    val elsewhere = { Intents.directions(context, s.lat, s.lon, s.name) }
    DetailActions(buildList {
        add(DetailAction("Directions", Icons.Rounded.Directions) { if (onDirections != null) onDirections(s) else elsewhere() })
        if (saved != null) add(DetailAction(if (saved) "Saved" else "Save", if (saved) Icons.Rounded.Bookmark else Icons.Outlined.BookmarkBorder, onSave))
        place?.phone?.takeIf { it.isNotBlank() }?.let { phone -> add(DetailAction("Call", Icons.Rounded.Phone) { Intents.dial(context, phone) }) }
        place?.website?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { site -> add(DetailAction("Website", Icons.Rounded.Language) { Intents.openWeb(context, site) }) }
        add(DetailAction("Share", Icons.Rounded.Share) { Intents.share(context, s.name, s.address, s.lat, s.lon) })
        if (onDirections != null) add(DetailAction("Open in\u2026", Icons.AutoMirrored.Rounded.OpenInNew, elsewhere))
    })
}

private fun LazyListScope.details(p: Place) {
    val photos = p.images.map { it.url }.ifEmpty { listOfNotNull(p.thumbnail) }.filter { PlaceLinksText.isWebUrl(it) }
    if (photos.isNotEmpty()) item {
        LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            items(photos) { url ->
                AsyncImage(
                    model = url,
                    contentDescription = null,
                    contentScale = ContentScale.Crop,
                    modifier = Modifier.size(width = 180.dp, height = 130.dp).clip(RoundedCornerShape(12.dp)),
                )
            }
        }
    }
    p.description?.takeIf { it.isNotBlank() }?.let { item { Section(null) { Text(it, style = MaterialTheme.typography.bodyMedium) } } }

    item { Contacts(p) }

    if (p.hours.isNotEmpty()) item {
        Section("Hours") {
            p.hours.forEach { d ->
                Row(Modifier.fillMaxWidth().padding(vertical = 2.dp)) {
                    Text(d.day, Modifier.width(110.dp), style = MaterialTheme.typography.bodyMedium)
                    Text(d.hours.ifEmpty { listOf("Closed") }.joinToString("\n"), style = MaterialTheme.typography.bodyMedium)
                }
            }
        }
    }

    val about = p.about.filter { it.options.isNotEmpty() }
    if (about.isNotEmpty()) item {
        Section("About") {
            about.forEach { section ->
                Text(section.name, style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 8.dp, bottom = 2.dp))
                section.options.forEach { o ->
                    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 1.dp)) {
                        Icon(
                            if (o.enabled) Icons.Filled.Check else Icons.Filled.Close,
                            contentDescription = if (o.enabled) "Yes" else "No",
                            tint = if (o.enabled) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.size(16.dp),
                        )
                        Spacer(Modifier.width(8.dp))
                        Text(o.name, style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
        }
    }

    p.ratingHistogram()?.let { rows ->
        item {
            Section("Ratings") {
                val max = rows.maxOf { it.second }.coerceAtLeast(1)
                rows.forEach { (stars, count) ->
                    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 2.dp)) {
                        Text("$stars", Modifier.width(16.dp), style = MaterialTheme.typography.bodySmall)
                        LinearProgressIndicator(
                            progress = { count.toFloat() / max },
                            modifier = Modifier.weight(1f).height(8.dp).clip(CircleShape),
                            drawStopIndicator = {},
                        )
                        Text(NumberFormat.getIntegerInstance().format(count), Modifier.width(56.dp).padding(start = 8.dp), style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
    }

    if (p.reviews.isNotEmpty()) {
        item { SectionTitle("Reviews") }
        items(p.reviews) { r -> ReviewItem(r) }
    }

    p.osm?.let { osm -> item { OsmSection(p, osm) } }
}

@Composable
private fun Contacts(p: Place) {
    val context = LocalContext.current
    val links = p.links
    val rows = buildList<Triple<ImageVector, String, (() -> Unit)?>> {
        val addr = p.completeAddress?.let { a -> listOfNotNull(a.street, a.city, a.state, a.postalCode, a.country).joinToString(", ") }
            ?.takeIf { it.isNotBlank() } ?: p.address
        addr?.let { add(Triple(Icons.Filled.Place, it, null)) }
        p.phone?.takeIf { it.isNotBlank() }?.let { add(Triple(Icons.Filled.Phone, it) { Intents.dial(context, it) }) }
        p.website?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { add(Triple(Icons.Filled.Language, it) { Intents.openWeb(context, it) }) }
        p.emails.filter { it.contains('@') && !it.contains(' ') }.forEach { mail -> add(Triple(Icons.Filled.Email, mail) { Intents.email(context, mail) }) }
        p.plusCode?.takeIf { it.isNotBlank() }?.let { add(Triple(Icons.Filled.Tag, it, null)) }
        links?.menu?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { add(Triple(Icons.AutoMirrored.Filled.MenuBook, "Menu") { Intents.openWeb(context, it) }) }
        links?.reservations?.filter { PlaceLinksText.isWebUrl(it.url) }?.forEach { l ->
            add(Triple(Icons.Filled.EventSeat, "Reserve" + (l.source?.let { " · $it" } ?: "")) { Intents.openWeb(context, l.url) })
        }
        links?.orderOnline?.filter { PlaceLinksText.isWebUrl(it.url) }?.forEach { l ->
            add(Triple(Icons.Filled.ShoppingBag, "Order online" + (l.source?.let { " · $it" } ?: "")) { Intents.openWeb(context, l.url) })
        }
    }
    if (rows.isEmpty()) return
    Column(Modifier.padding(top = 8.dp)) {
        HorizontalDivider()
        rows.forEach { (icon, text, onClick) ->
            Row(
                Modifier
                    .fillMaxWidth()
                    .then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier)
                    .heightIn(min = 48.dp)
                    .padding(horizontal = 16.dp, vertical = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(icon, contentDescription = null, tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(24.dp))
                Spacer(Modifier.width(16.dp))
                Text(
                    text,
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (onClick != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        HorizontalDivider()
    }
}

@Composable
private fun Section(title: String?, content: @Composable () -> Unit) {
    Column(Modifier.fillMaxWidth()) {
        if (title != null) SectionTitle(title) else Spacer(Modifier.height(12.dp))
        Column(Modifier.padding(horizontal = 16.dp)) { content() }
    }
}

@Composable
private fun ReviewItem(r: Review) {
    var expanded by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            if (PlaceLinksText.isWebUrl(r.authorPhoto)) {
                AsyncImage(
                    model = r.authorPhoto,
                    contentDescription = null,
                    contentScale = ContentScale.Crop,
                    modifier = Modifier.size(32.dp).clip(CircleShape),
                )
                Spacer(Modifier.width(10.dp))
            }
            Column {
                Text(r.author ?: "Anonymous", style = MaterialTheme.typography.titleSmall)
                val meta = listOfNotNull(r.rating?.let { "★".repeat(it.coerceIn(0, 5)) + "☆".repeat((5 - it).coerceIn(0, 5)) }, r.`when`).joinToString("  ")
                if (meta.isNotEmpty()) Text(meta, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        r.text?.takeIf { it.isNotBlank() }?.let { text ->
            Text(
                text,
                style = MaterialTheme.typography.bodyMedium,
                maxLines = if (expanded) Int.MAX_VALUE else 5,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.padding(top = 6.dp).clickable { expanded = !expanded },
            )
        }
        val images = r.images.filter { PlaceLinksText.isWebUrl(it) }
        if (images.isNotEmpty()) {
            LazyRow(Modifier.padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                items(images) { url ->
                    AsyncImage(
                        model = url,
                        contentDescription = null,
                        contentScale = ContentScale.Crop,
                        modifier = Modifier.size(84.dp).clip(RoundedCornerShape(8.dp)),
                    )
                }
            }
        }
    }
}

/** What OpenStreetMap says about the place, with the ODbL credit (shown offline too). */
@Composable
private fun OsmSection(p: Place, osm: OsmInfo) {
    val context = LocalContext.current
    Section(OsmText.title(p.sources)) {
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            if (!OsmText.confirmed(p.sources)) {
                Text("Found only in OpenStreetMap so far, so there are no ratings or reviews.", style = MaterialTheme.typography.bodySmall)
            }
            OsmText.filledLine(osm.filled)?.let { Text(it, style = MaterialTheme.typography.bodyMedium) }
            if (osm.differs.isNotEmpty()) {
                Text("OpenStreetMap says something else:", style = MaterialTheme.typography.bodyMedium)
                osm.differs.forEach { d ->
                    Row {
                        Text(OsmText.label(d.field), Modifier.width(110.dp), style = MaterialTheme.typography.bodySmall)
                        val isLink = d.field == "website" && PlaceLinksText.isWebUrl(d.value)
                        Text(
                            d.value,
                            style = MaterialTheme.typography.bodyMedium,
                            color = if (isLink) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                            modifier = if (isLink) Modifier.clickable { Intents.openWeb(context, d.value) } else Modifier,
                        )
                    }
                }
            }
            if (osm.otherNames.isNotEmpty()) Text("Also called " + osm.otherNames.joinToString(", "), style = MaterialTheme.typography.bodyMedium)
            if (OsmText.showsArea(osm.area)) Text("Area " + OsmText.area(osm.area!!), style = MaterialTheme.typography.bodyMedium)
            if (osm.openingHours != null && p.hours.isEmpty()) {
                Text("Opening hours as noted there: " + osm.openingHours, style = MaterialTheme.typography.bodyMedium)
            }
            val dates = listOfNotNull(osm.updatedAt?.let { "last edited " + shortDate(it) }, osm.checkedAt?.let { "checked on site $it" })
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (PlaceLinksText.isWebUrl(osm.url)) {
                    Text(
                        "View on OpenStreetMap",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.primary,
                        modifier = Modifier.clickable { Intents.openWeb(context, osm.url) },
                    )
                    if (dates.isNotEmpty()) Text(" · ", style = MaterialTheme.typography.bodySmall)
                }
                if (dates.isNotEmpty()) Text(dates.joinToString(" · "), style = MaterialTheme.typography.bodySmall)
            }
            Row {
                Text(
                    OsmText.CREDIT,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.primary,
                    modifier = Modifier.clickable { Intents.openWeb(context, OsmText.COPYRIGHT_URL) },
                )
                Text(", available under the Open Database License", style = MaterialTheme.typography.bodySmall)
            }
        }
    }
}

@Composable
private fun Footer(p: Place) {
    val context = LocalContext.current
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        p.owner?.name?.takeIf { it.isNotBlank() }?.let { name ->
            Text(
                "Owner: $name",
                style = MaterialTheme.typography.bodySmall,
                modifier = if (PlaceLinksText.isWebUrl(p.owner.url)) Modifier.clickable { Intents.openWeb(context, p.owner.url) } else Modifier,
            )
        }
        p.links?.source?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { src ->
            AssistChip(
                onClick = { Intents.openWeb(context, src) },
                label = { Text("View source listing") },
                leadingIcon = { Icon(Icons.AutoMirrored.Filled.OpenInNew, contentDescription = null, Modifier.size(18.dp)) },
            )
        }
        p.updatedAt?.let { Text("Updated ${shortDate(it)}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
    }
}
