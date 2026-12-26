package app.openplaces.ui

import android.text.format.Formatter
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.filled.Add
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Card
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import app.openplaces.data.Bbox
import app.openplaces.data.LiveStatus
import app.openplaces.data.Region
import app.openplaces.data.RegionMath
import app.openplaces.data.SavedRegion
import java.text.NumberFormat

/** One row: a region on the server, a copy on the phone, or both. */
private data class RegionRow(val id: Long, val server: Region?, val saved: SavedRegion?) {
    val name get() = server?.name ?: saved?.name ?: ""
    val bbox: Bbox? get() = server?.box() ?: saved?.bbox
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun RegionsScreen(vm: MainViewModel, onBack: () -> Unit, onAdd: () -> Unit) {
    val model = vm.regions
    val lifecycleOwner = LocalLifecycleOwner.current
    var removing by rememberSaveable { mutableStateOf<Long?>(null) }
    BackHandler(onBack = onBack)

    // One /events connection, only while this screen is visible and the app is in front.
    LaunchedEffect(lifecycleOwner) {
        lifecycleOwner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            model.refresh()
            model.followEvents()
        }
    }

    val rows = buildList {
        model.serverRegions.forEach { add(RegionRow(it.id, it, model.saved[it.id])) }
        val shown = model.serverRegions.map { it.id }.toSet()
        model.saved.values.filter { it.id !in shown }.forEach { add(RegionRow(it.id, null, it)) }
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text("Regions") },
                navigationIcon = { IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back") } },
            )
        },
        floatingActionButton = {
            if (vm.server != null) {
                ExtendedFloatingActionButton(onClick = onAdd, icon = { Icon(Icons.Filled.Add, contentDescription = null) }, text = { Text("Add region") })
            }
        },
    ) { padding ->
        LazyColumn(
            Modifier.fillMaxSize().padding(padding),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 96.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            item { Header(vm) }
            if (rows.isEmpty() && !model.loading) {
                item {
                    Text(
                        "No regions yet. Tap \u201cAdd region\u201d and choose a city, town or region: your server collects " +
                            "every place in it, they come to this phone with the copy of all places, and its map is saved here.",
                        style = MaterialTheme.typography.bodyMedium,
                    )
                }
            }
            items(rows, key = { it.id }) { row ->
                RegionCard(
                    row = row,
                    progress = model.saving[row.id],
                    note = model.notes[row.id],
                    baseMapLabel = { url -> app.openplaces.data.Looks.nameOf(vm.looks, url) },
                    onRemove = { removing = row.id },
                )
            }
        }
    }

    removing?.let { id ->
        val row = rows.firstOrNull { it.id == id }
        if (row == null) {
            removing = null
        } else {
            RemoveDialog(row, onDismiss = { removing = null }) { alsoServer ->
                removing = null
                model.remove(id, alsoServer)
            }
        }
    }
}

@Composable
private fun Header(vm: MainViewModel) {
    val model = vm.regions
    val context = LocalContext.current
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            "Your server collects everything in a region. Its places come to this phone with the copy of all places; " +
                "once it is done, its map is saved here over Wi-Fi.",
            style = MaterialTheme.typography.bodyMedium,
        )
        val status by vm.events.status.collectAsState()
        val live = when (val l = status) {
            LiveStatus.Off -> null
            LiveStatus.Connecting -> "Connecting for live progress…"
            LiveStatus.Connected -> "Live progress on"
            is LiveStatus.Reconnecting -> "Live progress paused, retrying in ${l.seconds} s"
        }
        live?.let { Text(it, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.primary) }
        model.listError?.let { Text(it, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.error) }
        if (model.saved.isNotEmpty()) {
            Text(
                "Maps on this phone: ${model.saved.size}, ${Formatter.formatShortFileSize(context, model.mapBytes)}",
                style = MaterialTheme.typography.labelLarge,
            )
        }
        if (model.loading) LinearProgressIndicator(Modifier.fillMaxWidth())
    }
}

@Composable
private fun RegionCard(
    row: RegionRow,
    progress: Float?,
    note: String?,
    onRemove: () -> Unit,
    baseMapLabel: (String?) -> String?,
) {
    val context = LocalContext.current
    val nf = NumberFormat.getIntegerInstance()
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(row.name, style = MaterialTheme.typography.titleMedium)
            row.bbox?.let { b ->
                val size = RegionMath.size(b)
                Text("${RegionMath.format(size.widthKm)} × ${RegionMath.format(size.heightKm)}", style = MaterialTheme.typography.bodySmall)
            }
            row.server?.let { r ->
                val status = when (r.status) {
                    "queued" -> "Waiting to start"
                    "collecting" -> "Collecting places"
                    "details" -> "Collecting reviews"
                    "done" -> "Collected"
                    else -> r.status
                }
                Text("$status · ${nf.format(r.placeCount)} places known", style = MaterialTheme.typography.bodyMedium)
                if (!r.isDone && r.searchesTotal > 0) {
                    Text("Searches ${nf.format(r.searchesDone)} of ${nf.format(r.searchesTotal)}", style = MaterialTheme.typography.labelSmall)
                    LinearProgressIndicator(progress = { r.searchesDone.toFloat() / r.searchesTotal }, modifier = Modifier.fillMaxWidth())
                }
                if (!r.isDone && r.details && r.detailsTotal > 0) {
                    Text("Reviews ${nf.format(r.detailsDone)} of ${nf.format(r.detailsTotal)}", style = MaterialTheme.typography.labelSmall)
                    LinearProgressIndicator(progress = { r.detailsDone.toFloat() / r.detailsTotal }, modifier = Modifier.fillMaxWidth())
                }
            }
            val saved = row.saved
            when {
                progress != null -> SavingLine("Saving the map: ${(progress * 100).toInt()}%", progress)
                saved != null -> Text(
                    (baseMapLabel(saved.styleUrl)?.let { "$it map" } ?: "Map") + " saved on this phone, ${Formatter.formatShortFileSize(context, saved.mapBytes)}",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.primary,
                )
                row.server?.wide == true -> Text("The towns of a whole province or country: no map is saved for it.", style = MaterialTheme.typography.bodySmall)
                row.server?.isDone == true && note == null -> Text("Its map is saved over Wi-Fi.", style = MaterialTheme.typography.bodySmall)
                row.server != null && note == null -> Text("Its map is saved once it is done.", style = MaterialTheme.typography.bodySmall)
            }
            note?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) {
                TextButton(onClick = onRemove, modifier = Modifier.heightIn(min = 48.dp)) { Text("Remove") }
            }
        }
    }
}

@Composable
private fun SavingLine(text: String, fraction: Float?) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
            Spacer(Modifier.width(8.dp))
            Text(text, style = MaterialTheme.typography.bodySmall)
        }
        if (fraction != null) LinearProgressIndicator(progress = { fraction }, modifier = Modifier.fillMaxWidth())
    }
}

@Composable
private fun RemoveDialog(row: RegionRow, onDismiss: () -> Unit, onConfirm: (alsoServer: Boolean) -> Unit) {
    var alsoServer by rememberSaveable { mutableStateOf(row.saved == null) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Remove \u201c${row.name}\u201d?") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (row.saved != null) {
                    Text("Deletes this region's map from the phone. Its places stay in the copy of all places.")
                }
                if (row.server != null) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked = alsoServer, onCheckedChange = { alsoServer = it })
                        Text("Also delete it on the server (stops collecting; places already found stay there)")
                    }
                }
            }
        },
        confirmButton = {
            TextButton(onClick = { onConfirm(alsoServer && row.server != null) }, enabled = row.saved != null || alsoServer) { Text("Remove") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}
