package app.openplaces.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.foundation.background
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
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.PlayCircle
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import androidx.media3.common.MediaItem
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.PlayerView
import app.openplaces.data.ApiClient
import app.openplaces.data.Http
import app.openplaces.data.Media
import app.openplaces.data.Note
import app.openplaces.data.PendingUpload
import coil.compose.AsyncImage
import coil.request.CachePolicy
import coil.request.ImageRequest
import java.io.File
import java.util.UUID

/** Notes, photos and videos of the open place: read, add, edit and delete one's own. */
fun LazyListScope.contributionItems(vm: MainViewModel, sheet: PlaceSheet) {
    val state = vm.contributions ?: return
    item(key = "contrib-title") {
        Text(
            "Notes and photos",
            style = MaterialTheme.typography.titleMedium,
            modifier = Modifier.padding(start = 20.dp, end = 20.dp, top = 20.dp, bottom = 4.dp),
        )
    }
    when (state) {
        ContributionsState.Loading -> item(key = "contrib-loading") {
            Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.Center) { CircularProgressIndicator(Modifier.size(24.dp)) }
        }
        ContributionsState.Offline -> item(key = "contrib-offline") {
            Text(
                "Notes, photos and videos need a connection; they aren't saved on the phone.",
                style = MaterialTheme.typography.bodySmall,
                modifier = Modifier.padding(horizontal = 20.dp),
            )
        }
        is ContributionsState.Failed -> item(key = "contrib-failed") {
            Text(state.message, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(horizontal = 20.dp))
        }
        is ContributionsState.Loaded -> {
            val c = state.contributions
            if (c.isEmpty) {
                item(key = "contrib-empty") {
                    Text("Nothing yet. Add a note, a photo or a video.", style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(horizontal = 20.dp))
                }
            }
            items(c.notes, key = { "note-" + it.id }) { n -> NoteItem(vm, n) }
            if (c.media.isNotEmpty()) item(key = "contrib-media") { MediaRow(vm, c.media, Modifier.padding(horizontal = 20.dp, vertical = 8.dp)) }
        }
    }
    item(key = "contrib-uploads") { PendingUploads(vm, sheet.summary.id) }
    if (state is ContributionsState.Loaded) item(key = "contrib-add") { AddButtons(vm) }
}

private fun visibilityLabel(v: String) = if (v == "me") "Only me" else "Everyone"

@Composable
private fun NoteItem(vm: MainViewModel, n: Note) {
    var editing by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    var adding by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 8.dp)) {
        val meta = listOfNotNull(n.author ?: "Someone", n.createdAt?.take(10), if (n.visibility == "me") "only you can see this" else null)
        Text(meta.joinToString(" · "), style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(n.text, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 2.dp))
        if (n.media.isNotEmpty()) MediaRow(vm, n.media, Modifier.padding(top = 6.dp))
        if (n.mine) {
            Row {
                TextButton(onClick = { editing = true }) { Text("Edit") }
                TextButton(onClick = { adding = true }) { Text("Add photo or video") }
                TextButton(onClick = { deleting = true }) { Text("Delete") }
            }
        }
    }
    if (editing) {
        NoteDialog(title = "Edit note", initialText = n.text, initialVisibility = n.visibility, onDismiss = { editing = false }) { text, vis ->
            editing = false
            vm.editNote(n, text, vis)
        }
    }
    if (deleting) {
        AlertDialog(
            onDismissRequest = { deleting = false },
            title = { Text("Delete this note?") },
            text = { Text("Its photos and videos go too.") },
            confirmButton = { TextButton(onClick = { deleting = false; vm.deleteNote(n) }) { Text("Delete") } },
            dismissButton = { TextButton(onClick = { deleting = false }) { Text("Cancel") } },
        )
    }
    if (adding) MediaSourceDialog(vm, noteId = n.id, fixedVisibility = n.visibility, onDismiss = { adding = false })
}

@Composable
private fun MediaRow(vm: MainViewModel, media: List<Media>, modifier: Modifier = Modifier) {
    val api = vm.mediaApi ?: return
    var open by remember { mutableStateOf<Media?>(null) }
    LazyRow(modifier, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        items(media, key = { it.id }) { m ->
            val described = listOfNotNull(if (m.isVideo) "Video" else "Photo", m.author?.let { "by $it" }, if (m.visibility == "me") "only me" else null).joinToString(", ")
            Box(
                Modifier.size(96.dp).clip(RoundedCornerShape(8.dp)).background(MaterialTheme.colorScheme.inverseSurface)
                    .clickable(onClickLabel = if (m.isVideo) "Play" else "Open") { open = m }
                    .clearAndSetSemantics { contentDescription = described; role = Role.Button },
            ) {
                if (m.hasThumb) {
                    AsyncImage(
                        model = authed(api, api.mediaUrl(m.id, thumb = true)),
                        contentDescription = null,
                        contentScale = ContentScale.Crop,
                        modifier = Modifier.fillMaxSize(),
                    )
                }
                if (m.isVideo) Icon(Icons.Filled.PlayCircle, contentDescription = null, tint = Color.White, modifier = Modifier.align(Alignment.Center).size(32.dp))
                if (m.visibility == "me") {
                    Text("Only me", color = MaterialTheme.colorScheme.inverseOnSurface, style = MaterialTheme.typography.labelSmall,
                        modifier = Modifier.align(Alignment.BottomStart).background(MaterialTheme.colorScheme.inverseSurface.copy(alpha = 0.8f)).padding(horizontal = 4.dp))
                }
            }
        }
    }
    open?.let { m -> MediaViewer(api, m, onDelete = { open = null; vm.deleteMedia(m) }, onDismiss = { open = null }) }
}

/**
 * An image request with the token header, for media on our server. Never written to the disk
 * cache: some are private ("Only me"), and nothing from the server is kept on the phone.
 */
@Composable
private fun authed(api: ApiClient, url: String) =
    ImageRequest.Builder(LocalContext.current).data(url).addHeader("Authorization", api.authorization)
        .diskCachePolicy(CachePolicy.DISABLED).crossfade(true).build()

/** Full screen: the photo, or the video played in the app (range requests, token in a header). */
@Composable
private fun MediaViewer(api: ApiClient, m: Media, onDelete: () -> Unit, onDismiss: () -> Unit) {
    var confirm by remember { mutableStateOf(false) }
    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(color = Color.Black, modifier = Modifier.fillMaxSize()) {
            Box(Modifier.fillMaxSize()) {
                if (m.isVideo) VideoPlayer(api, m) else {
                    AsyncImage(
                        model = authed(api, api.mediaUrl(m.id)),
                        contentDescription = "Photo",
                        contentScale = ContentScale.Fit,
                        modifier = Modifier.fillMaxSize(),
                    )
                }
                Row(Modifier.align(Alignment.TopEnd).padding(8.dp)) {
                    if (m.mine) IconButton(onClick = { confirm = true }) { Icon(Icons.Filled.Delete, contentDescription = "Delete", tint = Color.White) }
                    IconButton(onClick = onDismiss) { Icon(Icons.Filled.Close, contentDescription = "Close", tint = Color.White) }
                }
                Text(
                    listOfNotNull(m.author, m.createdAt?.take(10), visibilityLabel(m.visibility)).joinToString(" · "),
                    color = Color.White,
                    style = MaterialTheme.typography.labelMedium,
                    modifier = Modifier.align(Alignment.BottomStart).padding(16.dp),
                )
            }
        }
    }
    if (confirm) {
        AlertDialog(
            onDismissRequest = { confirm = false },
            title = { Text(if (m.isVideo) "Delete this video?" else "Delete this photo?") },
            confirmButton = { TextButton(onClick = { confirm = false; onDelete() }) { Text("Delete") } },
            dismissButton = { TextButton(onClick = { confirm = false }) { Text("Cancel") } },
        )
    }
}

@androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
@Composable
private fun VideoPlayer(api: ApiClient, m: Media) {
    val context = LocalContext.current
    val player = remember(m.id) {
        val http = OkHttpDataSource.Factory(Http.client).setDefaultRequestProperties(mapOf("Authorization" to api.authorization))
        ExoPlayer.Builder(context).setMediaSourceFactory(DefaultMediaSourceFactory(http)).build().apply {
            setMediaItem(MediaItem.fromUri(api.mediaUrl(m.id)))
            prepare()
            playWhenReady = true
        }
    }
    // Paused when the app goes to the background; the user plays it again.
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(player, lifecycle) {
        val observer = LifecycleEventObserver { _, event -> if (event == Lifecycle.Event.ON_STOP) player.pause() }
        lifecycle.addObserver(observer)
        onDispose {
            lifecycle.removeObserver(observer)
            player.release()
        }
    }
    AndroidView(factory = { PlayerView(it).apply { this.player = player } }, modifier = Modifier.fillMaxSize())
}

@Composable
private fun PendingUploads(vm: MainViewModel, placeId: Long) {
    val all by vm.uploads.items.collectAsState()
    val mine = all.filter { it.placeId == placeId }
    if (mine.isEmpty()) return
    Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        mine.forEach { u -> PendingRow(vm, u) }
        Text(
            "Uploads go on in the background, also if you close the app, whenever there is a connection.",
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun PendingRow(vm: MainViewModel, u: PendingUpload) {
    Column {
        Row(verticalAlignment = Alignment.CenterVertically) {
            val what = if (u.isVideo) "Video" else "Photo"
            Text(
                if (u.error != null) "$what not uploaded: ${u.error}" else "$what uploading… ${if (u.size > 0) (u.sent * 100 / u.size) else 0}%",
                style = MaterialTheme.typography.bodySmall,
                color = if (u.error != null) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.weight(1f),
            )
            if (u.error != null) {
                if (u.canRetry) TextButton(onClick = { vm.retryUpload(u) }) { Text("Try again") }
                TextButton(onClick = { vm.dismissUpload(u) }) { Text("Dismiss") }
            } else TextButton(onClick = { vm.cancelUpload(u) }) { Text("Cancel") }
        }
        if (u.error == null) LinearProgressIndicator(progress = { if (u.size > 0) u.sent.toFloat() / u.size else 0f }, modifier = Modifier.fillMaxWidth())
    }
}

@Composable
private fun AddButtons(vm: MainViewModel) {
    var note by remember { mutableStateOf(false) }
    var media by remember { mutableStateOf(false) }
    Row(Modifier.padding(horizontal = 20.dp, vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedButton(onClick = { note = true }) { Text("Add note") }
        OutlinedButton(onClick = { media = true }) { Text("Add photo or video") }
    }
    if (note) {
        NoteDialog(title = "Add a note", initialText = "", initialVisibility = "everyone", onDismiss = { note = false }) { text, vis ->
            note = false
            vm.addNote(text, vis)
        }
    }
    if (media) MediaSourceDialog(vm, noteId = null, fixedVisibility = null, onDismiss = { media = false })
}

@Composable
private fun VisibilityChoice(value: String, onChange: (String) -> Unit) {
    Column {
        for ((v, label) in listOf("everyone" to "Everyone on this server", "me" to "Only me")) {
            Row(
                Modifier.fillMaxWidth().selectable(selected = value == v, onClick = { onChange(v) }, role = Role.RadioButton),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                RadioButton(selected = value == v, onClick = null)
                Spacer(Modifier.width(8.dp))
                Text(label, style = MaterialTheme.typography.bodyMedium)
            }
        }
    }
}

@Composable
private fun NoteDialog(title: String, initialText: String, initialVisibility: String, onDismiss: () -> Unit, onSave: (String, String) -> Unit) {
    var text by rememberSaveable { mutableStateOf(initialText) }
    var visibility by rememberSaveable { mutableStateOf(initialVisibility) }
    val ok = text.trim().length in 1..2000
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(
                    value = text,
                    onValueChange = { text = it.take(2000) },
                    placeholder = { Text("What should people know?") },
                    modifier = Modifier.fillMaxWidth().heightIn(min = 120.dp),
                )
                Text("${text.length} / 2000", style = MaterialTheme.typography.labelSmall)
                VisibilityChoice(visibility) { visibility = it }
            }
        },
        confirmButton = { TextButton(onClick = { onSave(text, visibility) }, enabled = ok) { Text("Save") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

/**
 * Where the photo or video comes from: the system photo picker, or the camera app writing into
 * our cache through FileProvider. Neither needs a camera or storage permission.
 */
@Composable
private fun MediaSourceDialog(vm: MainViewModel, noteId: Long?, fixedVisibility: String?, onDismiss: () -> Unit) {
    val context = LocalContext.current
    var visibility by rememberSaveable { mutableStateOf(fixedVisibility ?: "everyone") }
    var capturePath by rememberSaveable { mutableStateOf<String?>(null) }

    val pick = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(10)) { uris ->
        if (uris.isNotEmpty()) vm.addMedia(uris, visibility, noteId)
        onDismiss()
    }
    fun captured(ok: Boolean) {
        val path = capturePath
        if (ok && path != null) {
            vm.addMedia(listOf(captureUri(context, File(path))), visibility, noteId, deleteAfter = true)
        } else {
            path?.let { File(it).delete() }
        }
        onDismiss()
    }
    val photo = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { captured(it) }
    val video = rememberLauncherForActivityResult(ActivityResultContracts.CaptureVideo()) { captured(it) }

    fun newCapture(ext: String): android.net.Uri {
        val f = File(File(context.cacheDir, "captures").apply { mkdirs() }, "${UUID.randomUUID()}.$ext")
        capturePath = f.path
        return captureUri(context, f)
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Add a photo or video") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (fixedVisibility == null) {
                    Text("Who can see it", style = MaterialTheme.typography.labelLarge)
                    VisibilityChoice(visibility) { visibility = it }
                } else {
                    Text("It belongs to the note and can be seen by: ${visibilityLabel(fixedVisibility).lowercase()}.", style = MaterialTheme.typography.bodySmall)
                }
                Text(
                    "Photos are made smaller (2560 px) and sent without their location or camera details.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Column(Modifier.padding(top = 4.dp)) {
                    TextButton(onClick = { pick.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo)) }) { Text("Choose from the phone") }
                    TextButton(onClick = { photo.launch(newCapture("jpg")) }) { Text("Take a photo") }
                    TextButton(onClick = { video.launch(newCapture("mp4")) }) { Text("Record a video") }
                }
            }
        },
        confirmButton = {},
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

private fun captureUri(context: android.content.Context, f: File) = FileProvider.getUriForFile(context, context.packageName + ".files", f)
