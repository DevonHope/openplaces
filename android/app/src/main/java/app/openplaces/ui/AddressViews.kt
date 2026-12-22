package app.openplaces.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.widget.Toast
import androidx.compose.foundation.clickable
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.ui.draw.clip
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.outlined.BookmarkBorder
import androidx.compose.material.icons.rounded.ContentCopy
import androidx.compose.material.icons.rounded.Directions
import androidx.compose.material.icons.rounded.Link
import androidx.compose.material.icons.rounded.Place
import androidx.compose.material.icons.rounded.Share
import app.openplaces.data.PlaceMarkers
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Place
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.openplaces.data.AddressCredit
import app.openplaces.data.AddressResult
import app.openplaces.data.AddressText
import app.openplaces.data.PlaceLinksText
import app.openplaces.data.SavedPlaces
import java.util.Locale

/** An address in a list: a pin, its two lines, and what isn't certain about it. */
@Composable
fun AddressRow(a: AddressResult, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clickable(onClick = onClick).heightIn(min = 56.dp).padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        // The colour of a found place's marker on the map.
        Icon(Icons.Rounded.Place, contentDescription = null, tint = Color(android.graphics.Color.parseColor(PlaceMarkers.KINDS.first { it.id == "found" }.color)), modifier = Modifier.size(24.dp))
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(a.name, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(AddressText.sub(a), style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            AddressText.doubt(a)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
        }
    }
}

/** The address lists' names, under a list of addresses. */
@Composable
fun AddressCreditsBrief(credits: List<AddressCredit>) {
    if (credits.isEmpty()) return
    Text(
        "Addresses: " + credits.joinToString(", ") { it.name },
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp),
    )
}

/** The sheet of an address or a spot: header, actions, places right there, credits. */
@Composable
fun AddressSheetView(vm: MainViewModel, onDismiss: () -> Unit) {
    val s = vm.addressSheet ?: return
    val context = LocalContext.current
    val server = vm.server?.serverUrl
    DetailSheet(onDismiss = onDismiss) {
        item {
            DetailHeader(s.title, listOfNotNull(s.detail.takeIf { !s.loading }, s.note), leading = {
                Box(Modifier.size(40.dp).clip(CircleShape).background(MaterialTheme.colorScheme.errorContainer), contentAlignment = Alignment.Center) {
                    if (s.loading) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                    else Icon(Icons.Rounded.Place, contentDescription = null, tint = MaterialTheme.colorScheme.onErrorContainer)
                }
            })
            if (s.loading) Text(s.detail, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(start = 68.dp, end = 16.dp))
        }
        item {
            val saveable = vm.lists.supported && vm.server != null && !s.loading
            val target = vm.saveTarget(s)
            val saved = saveable && SavedPlaces.at(vm.lists.lists, target).isNotEmpty()
            DetailActions(buildList {
                if (vm.directions.available) add(DetailAction("Directions", Icons.Rounded.Directions) { vm.directionsToAddress(s) })
                if (saveable) add(DetailAction(if (saved) "Saved" else "Save", if (saved) Icons.Rounded.Bookmark else Icons.Outlined.BookmarkBorder) { vm.lists.startSave(target) })
                add(DetailAction("Share", Icons.Rounded.Share) { share(context, AddressText.shareText(s, server)) })
                add(DetailAction("Copy address", Icons.Rounded.ContentCopy) { copy(context, "Address", s.label) })
                if (server != null) add(DetailAction("Copy link", Icons.Rounded.Link) { copy(context, "Link", AddressText.shareLink(server, s.lat, s.lon)) })
            }, filledFirst = vm.directions.available)
        }
        if (s.spot && !s.loading) {
            val here = AddressText.placesHere(vm.places, s.lat, s.lon)
            if (here.isNotEmpty()) {
                item { SectionTitle("Places here") }
                items(here, key = { it.id }) { p ->
                    PlaceRow(p, null, onClick = { vm.closeAddress(); vm.openPlace(p, flyTo = false) })
                }
            }
        }
        item {
            Column(Modifier.padding(horizontal = 16.dp, vertical = 16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(String.format(Locale.ROOT, "%.6f, %.6f", s.lat, s.lon), style = MaterialTheme.typography.bodySmall)
                vm.addressCredits.forEach { c ->
                    val url = c.url?.takeIf { PlaceLinksText.isWebUrl(it) }
                    Text(
                        c.credit ?: c.name, style = MaterialTheme.typography.bodySmall,
                        color = if (url != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = if (url != null) Modifier.clickable { Intents.openWeb(context, url) }.heightIn(min = 48.dp) else Modifier,
                    )
                }
            }
        }
    }
}

private fun copy(context: Context, what: String, text: String) {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
    cm.setPrimaryClip(ClipData.newPlainText(what, text))
    Toast.makeText(context, "Copied", Toast.LENGTH_SHORT).show()
}

private fun share(context: Context, text: String) {
    val send = android.content.Intent(android.content.Intent.ACTION_SEND).setType("text/plain").putExtra(android.content.Intent.EXTRA_TEXT, text)
    try {
        context.startActivity(android.content.Intent.createChooser(send, "Share address"))
    } catch (e: android.content.ActivityNotFoundException) {
        Toast.makeText(context, "No app to share with.", Toast.LENGTH_SHORT).show()
    }
}
