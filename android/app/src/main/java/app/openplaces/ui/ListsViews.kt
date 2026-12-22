package app.openplaces.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Checkbox
import androidx.compose.material3.DatePicker
import androidx.compose.material3.DatePickerDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberDatePickerState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.openplaces.data.ItemPatch
import app.openplaces.data.ListItem
import app.openplaces.data.Saved
import app.openplaces.data.SavedPlaces
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneOffset

/** A list's icon at a readable size. */
@Composable
fun ListIcon(icon: String, size: Int = 22) {
    Text(icon, fontSize = size.sp, maxLines = 1)
}

/** Something saved, in the search results: its list's icon, its name, the list and where. */
@Composable
fun SavedRow(s: Saved, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.widthIn(min = 44.dp), contentAlignment = Alignment.Center) { ListIcon(s.list.icon) }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(s.item.name, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(listOfNotNull(s.list.name, SavedPlaces.where(s.item)).joinToString(" \u00b7 "), style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

/** The second line of an entry: own name, date and note, as far as there are any. */
fun entryDetails(i: ListItem): String =
    listOf(SavedPlaces.ownName(i), i.date?.let { SavedPlaces.date(it) }.orEmpty(), i.note).filter { it.isNotBlank() }.joinToString(" \u00b7 ")

/**
 * The Save sheet of a place or an address: every list as a toggle, an edit for each entry,
 * and a new list. For an address, an optional name first ("Mum's"); empty, the address is used.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SaveSheet(model: ListsModel) {
    val t = model.saving ?: return
    var name by rememberSaveable(t) { mutableStateOf("") }
    var editing by rememberSaveable(t) { mutableStateOf<Long?>(null) }
    ModalBottomSheet(onDismissRequest = model::closeSave) {
        LazyColumn(Modifier.padding(horizontal = 16.dp), contentPadding = PaddingValues(bottom = 32.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            item { Text("Save \u201c${t.title}\u201d", style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis) }
            if (model.offline) item { Quiet("Offline: your lists as last loaded. Changes need a connection.") }
            if (t.isPoint) item {
                OutlinedTextField(
                    value = name, onValueChange = { name = it.take(120) }, singleLine = true,
                    label = { Text("Name (optional)") }, placeholder = { Text(t.address ?: t.title, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    modifier = Modifier.fillMaxWidth(),
                )
                Quiet(if (t.address != null) "For example \u201cMum's\u201d. Left empty, it is saved as the address." else "For example \u201cMum's\u201d. Left empty, it is saved as the point.")
            }
            val mine = SavedPlaces.at(model.lists, t)
            items(model.lists, key = { it.id }) { l ->
                val entry = mine.firstOrNull { it.first.id == l.id }?.second
                Column {
                    Row(
                        Modifier.fillMaxWidth().clickable(enabled = !model.busy) { model.toggle(l, t, entry == null, name) }.padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Box(Modifier.width(40.dp), contentAlignment = Alignment.Center) { ListIcon(l.icon) }
                        Column(Modifier.weight(1f)) {
                            Text(l.name, style = MaterialTheme.typography.bodyLarge)
                            entry?.let { e -> entryDetails(e).takeIf { it.isNotEmpty() }?.let { Quiet(it) } }
                        }
                        if (entry != null && editing != entry.id) TextButton(onClick = { editing = entry.id }) { Text("Edit") }
                        Checkbox(checked = entry != null, enabled = !model.busy, onCheckedChange = { model.toggle(l, t, it, name) })
                    }
                    if (entry != null && editing == entry.id) {
                        ItemEditor(entry, busy = model.busy, onSave = { p -> model.editItem(entry, p) { editing = null } }, onCancel = { editing = null })
                    }
                }
            }
            item {
                HorizontalDivider(Modifier.padding(vertical = 8.dp))
                NewListForm(busy = model.busy) { n, icon, clear -> model.createList(n, icon, t, name, clear) }
            }
            model.problem?.let { p -> item { Text(p, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium) } }
        }
    }
}

@Composable
fun Quiet(text: String) {
    Text(text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

/** Own name, note and date of an entry; sends only what changed. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ItemEditor(item: ListItem, busy: Boolean, onSave: (ItemPatch) -> Unit, onCancel: () -> Unit) {
    val own = SavedPlaces.ownName(item)
    var name by rememberSaveable(item.id) { mutableStateOf(own) }
    var note by rememberSaveable(item.id) { mutableStateOf(item.note) }
    var date by rememberSaveable(item.id) { mutableStateOf(item.date) }
    var picking by rememberSaveable { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().padding(start = 8.dp, bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        OutlinedTextField(
            value = name, onValueChange = { name = it.take(120) }, singleLine = true, label = { Text("Own name") },
            placeholder = { Text(item.placeName ?: item.address ?: "Name", maxLines = 1, overflow = TextOverflow.Ellipsis) },
            modifier = Modifier.fillMaxWidth(),
        )
        OutlinedTextField(value = note, onValueChange = { note = it.take(1000) }, label = { Text("Note") }, minLines = 2, modifier = Modifier.fillMaxWidth())
        Row(verticalAlignment = Alignment.CenterVertically) {
            OutlinedButton(onClick = { picking = true }) { Text(date?.let { "Date: " + SavedPlaces.date(it) } ?: "Add a date") }
            if (date != null) TextButton(onClick = { date = null }) { Text("No date") }
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
            TextButton(onClick = onCancel) { Text("Cancel") }
            TextButton(enabled = !busy, onClick = {
                val patch = ItemPatch(
                    name = name.trim().takeIf { it != own },
                    note = note.trim().takeIf { it != item.note },
                    date = date.orEmpty().takeIf { it != item.date.orEmpty() },
                )
                if (patch == ItemPatch()) onCancel() else onSave(patch)
            }) { Text("Save") }
        }
    }
    if (picking) {
        val state = rememberDatePickerState(
            initialSelectedDateMillis = date?.let { runCatching { LocalDate.parse(it).atStartOfDay(ZoneOffset.UTC).toInstant().toEpochMilli() }.getOrNull() },
        )
        DatePickerDialog(
            onDismissRequest = { picking = false },
            confirmButton = {
                TextButton(onClick = {
                    state.selectedDateMillis?.let { date = Instant.ofEpochMilli(it).atZone(ZoneOffset.UTC).toLocalDate().toString() }
                    picking = false
                }) { Text("OK") }
            },
            dismissButton = { TextButton(onClick = { picking = false }) { Text("Cancel") } },
        ) { DatePicker(state) }
    }
}

/** A list's icon: one of the usual ones, or any emoji typed in. */
@Composable
fun IconChoice(icon: String, onIcon: (String) -> Unit) {
    LazyRow(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        items(SavedPlaces.ICONS) { i ->
            FilterChip(selected = i == icon, onClick = { onIcon(i) }, label = { ListIcon(i, 18) })
        }
    }
}

/** Name and icon for a new list; [onCreate] gets a way to clear the form once it worked. */
@Composable
fun NewListForm(busy: Boolean, onCreate: (String, String, () -> Unit) -> Unit) {
    var name by rememberSaveable { mutableStateOf("") }
    var icon by rememberSaveable { mutableStateOf(SavedPlaces.ICONS[0]) }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text("New list", style = MaterialTheme.typography.titleSmall)
        IconChoice(icon) { icon = it }
        Row(verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(
                value = icon, onValueChange = { icon = it.trim().take(10) }, singleLine = true, label = { Text("Icon") },
                isError = !SavedPlaces.isIcon(icon), modifier = Modifier.size(width = 76.dp, height = 64.dp),
            )
            Spacer(Modifier.width(8.dp))
            OutlinedTextField(
                value = name, onValueChange = { name = it.take(60) }, singleLine = true, label = { Text("Name of the list") },
                modifier = Modifier.weight(1f),
            )
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
            TextButton(enabled = !busy && name.isNotBlank() && SavedPlaces.isIcon(icon), onClick = {
                onCreate(name.trim(), icon.trim()) { name = "" }
            }) { Text("Create") }
        }
    }
}
