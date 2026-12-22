package app.openplaces.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import app.openplaces.data.AddressText
import app.openplaces.data.AddressResult
import app.openplaces.data.ItemPatch
import app.openplaces.data.ListItem
import app.openplaces.data.NewItem
import app.openplaces.data.SavedList
import app.openplaces.data.SavedPlaces
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.Locale

/**
 * The user's own lists: all of them with counts; one opened shows what is on it. A tap on an
 * entry goes to it on the map ([onShow]). Only the owner sees any of this.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ListsScreen(vm: MainViewModel, startKey: Int, onBack: () -> Unit, onShow: (ListItem) -> Unit) {
    val model = vm.lists
    val snackbar = remember { SnackbarHostState() }
    val scope = rememberCoroutineScope()
    var openId by rememberSaveable { mutableStateOf<Long?>(null) }
    var renaming by rememberSaveable { mutableStateOf(false) }
    var deleting by rememberSaveable { mutableStateOf(false) }
    var adding by rememberSaveable { mutableStateOf(false) }
    val open = model.lists.firstOrNull { it.id == openId }
    // Saved tapped again: back to all lists.
    LaunchedEffect(startKey) { if (startKey > 0) openId = null }
    BackHandler { if (openId != null) openId = null else onBack() }

    // Fresh when opened, then after `event: lists` and reconnects, only while visible.
    val lifecycleOwner = LocalLifecycleOwner.current
    LaunchedEffect(lifecycleOwner) {
        lifecycleOwner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            model.load()
            model.followEvents()
        }
    }
    LaunchedEffect(model.problem) { model.problem?.let { snackbar.showSnackbar(it) } }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(open?.let { "${it.icon} ${it.name}" } ?: "Saved", maxLines = 1, overflow = TextOverflow.Ellipsis) },
                navigationIcon = {
                    if (open != null) IconButton(onClick = { openId = null }) {
                        Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back to all lists")
                    }
                },
                actions = {
                    if (open != null) {
                        IconButton(onClick = { renaming = true }) { Icon(Icons.Filled.Edit, contentDescription = "Rename or change the icon") }
                        if (!open.fixed) IconButton(onClick = { deleting = true }) { Icon(Icons.Filled.Delete, contentDescription = "Delete list") }
                    }
                },
            )
        },
        snackbarHost = { SnackbarHost(snackbar) },
    ) { padding ->
        LazyColumn(
            Modifier.fillMaxSize().padding(padding),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 48.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            if (model.offline) item { Quiet("Offline: your lists as last loaded. Changes need a connection.") }
            when {
                vm.server == null -> item {
                    Text("Your lists live on your server. Connect one in Settings to save places.", style = MaterialTheme.typography.bodyLarge, modifier = Modifier.padding(vertical = 16.dp))
                }
                !model.supported -> item {
                    Text("This server has no lists yet. They come with a newer version of the server.", style = MaterialTheme.typography.bodyLarge, modifier = Modifier.padding(vertical = 16.dp))
                }
                !model.loaded -> item {
                    Box(Modifier.fillMaxWidth().padding(32.dp), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
                }
                open == null -> {
                    item { Quiet("Only you can see these.") }
                    items(model.lists, key = { it.id }) { l ->
                        Row(
                            Modifier.fillMaxWidth().clickable { openId = l.id }.heightIn(min = 72.dp).padding(vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Box(Modifier.width(44.dp), contentAlignment = Alignment.Center) { ListIcon(l.icon) }
                            Column(Modifier.weight(1f)) {
                                Text(l.name, style = MaterialTheme.typography.titleMedium)
                                Quiet(SavedPlaces.count(l.items.size))
                            }
                        }
                        HorizontalDivider()
                    }
                    item {
                        Spacer(Modifier.padding(top = 8.dp))
                        NewListForm(busy = model.busy) { n, icon, clear -> model.createList(n, icon, null, done = clear) }
                    }
                }
                else -> {
                    val homeOrWork = open.kind == SavedPlaces.HOME || open.kind == SavedPlaces.WORK
                    if (open.items.isEmpty()) item { Text(SavedPlaces.hint(open.kind), style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(vertical = 8.dp)) }
                    if (homeOrWork) item {
                        FilledTonalButton(onClick = { adding = true }, enabled = vm.server != null) {
                            Icon(Icons.Filled.Add, contentDescription = null)
                            Spacer(Modifier.width(6.dp))
                            Text("Add an address")
                        }
                    }
                    items(open.items, key = { it.id }) { i ->
                        Entry(
                            i, model,
                            others = model.lists.filter { it.id != open.id },
                            onShow = { onShow(i) },
                            onRemove = {
                                model.removeItem(i) {
                                    scope.launch {
                                        val r = snackbar.showSnackbar("Removed \u201c${i.name}\u201d", actionLabel = "Undo", duration = SnackbarDuration.Long)
                                        if (r == SnackbarResult.ActionPerformed) model.restoreItem(i)
                                    }
                                }
                            },
                        )
                        HorizontalDivider()
                    }
                }
            }
        }
    }

    if (open != null && renaming) ListDialog(open, model, onDone = { renaming = false })
    if (open != null && deleting) {
        AlertDialog(
            onDismissRequest = { deleting = false },
            title = { Text("Delete \u201c${open.name}\u201d?") },
            text = { if (open.items.isNotEmpty()) Text("The ${SavedPlaces.count(open.items.size)} on it go with it.") },
            confirmButton = { TextButton(onClick = { deleting = false; model.deleteList(open) { openId = null } }) { Text("Delete") } },
            dismissButton = { TextButton(onClick = { deleting = false }) { Text("Cancel") } },
        )
    }
    if (open != null && adding) AddAddressDialog(vm, open, onDone = { adding = false })
}

/** One entry: name, where, note and date; a tap shows it on the map; edit, move, remove in its menu. */
@Composable
private fun Entry(i: ListItem, model: ListsModel, others: List<SavedList>, onShow: () -> Unit, onRemove: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    var editing by rememberSaveable(i.id) { mutableStateOf(false) }
    var moving by rememberSaveable(i.id) { mutableStateOf(false) }
    Column {
        Row(Modifier.fillMaxWidth().clickable(onClick = onShow).heightIn(min = 72.dp).padding(vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text(i.name, style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                SavedPlaces.where(i)?.let { Text(it, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                i.note.takeIf { it.isNotBlank() }?.let { Text(it, style = MaterialTheme.typography.bodyMedium, maxLines = 3, overflow = TextOverflow.Ellipsis) }
                i.date?.let { Quiet(SavedPlaces.date(it)) }
            }
            Box {
                IconButton(onClick = { menu = true }) { Icon(Icons.Filled.MoreVert, contentDescription = "More for ${i.name}") }
                DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                    DropdownMenuItem(text = { Text("Edit") }, onClick = { menu = false; editing = true })
                    if (others.isNotEmpty()) DropdownMenuItem(text = { Text("Move to another list") }, onClick = { menu = false; moving = true })
                    DropdownMenuItem(text = { Text("Remove") }, onClick = { menu = false; onRemove() })
                }
            }
        }
        if (editing) ItemEditor(i, busy = model.busy, onSave = { p -> model.editItem(i, p) { editing = false } }, onCancel = { editing = false })
    }
    if (moving) {
        AlertDialog(
            onDismissRequest = { moving = false },
            title = { Text("Move to") },
            text = {
                LazyColumn(Modifier.heightIn(max = 360.dp)) {
                    items(others, key = { it.id }) { l ->
                        Row(
                            Modifier.fillMaxWidth().clickable { moving = false; model.editItem(i, ItemPatch(listId = l.id)) }.heightIn(min = 56.dp).padding(vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Box(Modifier.width(40.dp), contentAlignment = Alignment.Center) { ListIcon(l.icon) }
                            Text(l.name, style = MaterialTheme.typography.bodyLarge)
                        }
                    }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton(onClick = { moving = false }) { Text("Cancel") } },
        )
    }
}

/** Rename a list and change its icon. */
@Composable
private fun ListDialog(l: SavedList, model: ListsModel, onDone: () -> Unit) {
    var name by rememberSaveable(l.id) { mutableStateOf(l.name) }
    var icon by rememberSaveable(l.id) { mutableStateOf(l.icon) }
    AlertDialog(
        onDismissRequest = onDone,
        title = { Text("Name and icon") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                IconChoice(icon) { icon = it }
                OutlinedTextField(value = icon, onValueChange = { icon = it.trim().take(10) }, singleLine = true, label = { Text("Icon") }, isError = !SavedPlaces.isIcon(icon))
                OutlinedTextField(value = name, onValueChange = { name = it.take(60) }, singleLine = true, label = { Text("Name of the list") })
            }
        },
        confirmButton = {
            TextButton(enabled = !model.busy && name.isNotBlank() && SavedPlaces.isIcon(icon), onClick = { model.editList(l, name, icon, onDone) }) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onDone) { Text("Cancel") } },
    )
}

/**
 * "Add an address" on Homes and Work places: an optional name, then an address found by the
 * server's address search, or the phone's position.
 */
@Composable
private fun AddAddressDialog(vm: MainViewModel, l: SavedList, onDone: () -> Unit) {
    val model = vm.lists
    val scope = rememberCoroutineScope()
    var name by rememberSaveable { mutableStateOf("") }
    var q by rememberSaveable { mutableStateOf("") }
    var found by remember { mutableStateOf<List<AddressResult>>(emptyList()) }
    var status by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(q) {
        if (q.trim().length < 3) {
            found = emptyList(); return@LaunchedEffect
        }
        delay(250) // typing: wait for a pause
        found = vm.findHouses(q.trim())
        status = if (found.isEmpty()) "No address found. Check the spelling, or use your location." else null
    }
    fun save(lat: Double, lon: Double, address: String?) {
        val typed = name.trim().ifEmpty { null }
        val point = String.format(Locale.ROOT, "%.5f, %.5f", lat, lon)
        model.addPoint(l.id, NewItem(lat = lat, lon = lon, address = address, name = typed ?: if (address == null) point else null), onDone)
    }
    val locate = rememberLocationAsker(onDenied = { status = "Location permission was not granted." }) {
        status = "Finding where you are\u2026"
        scope.launch {
            val here = vm.addressAtPhone()
            if (here == null) status = "Couldn't find where you are. Is location on?"
            else save(here.first.lat, here.first.lon, here.second?.label?.ifBlank { null } ?: here.second?.name)
        }
    }
    AlertDialog(
        onDismissRequest = onDone,
        title = { Text("Add an address to ${l.name}") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(
                    value = name, onValueChange = { name = it.take(120) }, singleLine = true,
                    label = { Text("Name (optional)") }, placeholder = { Text("For example Mum's") },
                )
                if (vm.addressesOn) {
                    OutlinedTextField(value = q, onValueChange = { q = it.take(200) }, singleLine = true, label = { Text("Address") })
                    LazyColumn(Modifier.heightIn(max = 240.dp)) {
                        items(AddressText.rows(found), key = { AddressText.rowKey(it) }) { a ->
                            AddressRow(a) { save(a.lat, a.lon, a.label.ifBlank { a.name }) }
                        }
                    }
                }
                TextButton(onClick = locate) { Text("\u25ce Use my location") }
                (model.problem ?: status)?.let { Quiet(it) }
            }
        },
        confirmButton = {},
        dismissButton = { TextButton(onClick = onDone) { Text("Cancel") } },
    )
}
