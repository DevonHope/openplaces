package app.openplaces.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.widget.Toast
import androidx.compose.foundation.clickable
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
        Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Filled.Place, contentDescription = null, tint = Color(0xFFDC2626), modifier = Modifier.size(24.dp))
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
        style = MaterialTheme.typography.labelSmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp),
    )
}

/** The small sheet of an address or a spot: label, accuracy, Directions, places here, share, copy, credits. */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun AddressSheetView(vm: MainViewModel) {
    val s = vm.addressSheet ?: return
    val context = LocalContext.current
    val server = vm.server?.serverUrl
    ModalBottomSheet(onDismissRequest = vm::closeAddress) {
        LazyColumn(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            item {
                Text(s.title, style = MaterialTheme.typography.headlineSmall)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (s.loading) {
                        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
                        Spacer(Modifier.width(6.dp))
                    }
                    Text(s.detail, style = MaterialTheme.typography.bodyMedium)
                }
                s.note?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            }
            item {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (vm.directions.available) Button(onClick = { vm.directionsToAddress(s) }) { Text("Directions") }
                    if (vm.lists.supported && vm.server != null && !s.loading) {
                        val target = vm.saveTarget(s)
                        SaveButton(SavedPlaces.at(vm.lists.lists, target).isNotEmpty()) { vm.lists.startSave(target) }
                    }
                    OutlinedButton(onClick = { share(context, AddressText.shareText(s, server)) }) { Text("Share") }
                    OutlinedButton(onClick = { copy(context, "Address", s.label) }) { Text("Copy address") }
                    if (server != null) OutlinedButton(onClick = { copy(context, "Link", AddressText.shareLink(server, s.lat, s.lon)) }) { Text("Copy link") }
                }
            }
            if (s.spot && !s.loading) {
                val here = AddressText.placesHere(vm.places, s.lat, s.lon)
                if (here.isNotEmpty()) {
                    item { Text("Places here", style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 8.dp)) }
                    items(here, key = { it.id }) { p ->
                        Column(Modifier.fillMaxWidth().clickable { vm.closeAddress(); vm.openPlace(p, flyTo = false) }.padding(vertical = 8.dp)) {
                            Text(p.name, style = MaterialTheme.typography.bodyLarge)
                            p.category?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                        }
                        HorizontalDivider()
                    }
                }
            }
            item {
                Column(Modifier.padding(top = 8.dp, bottom = 32.dp)) {
                    Text(String.format(Locale.ROOT, "%.6f, %.6f", s.lat, s.lon), style = MaterialTheme.typography.bodySmall)
                    vm.addressCredits.forEach { c ->
                        val url = c.url?.takeIf { PlaceLinksText.isWebUrl(it) }
                        Text(
                            c.credit ?: c.name, style = MaterialTheme.typography.labelSmall,
                            color = if (url != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = if (url != null) Modifier.clickable { Intents.openWeb(context, url) } else Modifier,
                        )
                    }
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
