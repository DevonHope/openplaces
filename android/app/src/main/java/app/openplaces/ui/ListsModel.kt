package app.openplaces.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.EventHub
import app.openplaces.data.ItemPatch
import app.openplaces.data.ListItem
import app.openplaces.data.ListPatch
import app.openplaces.data.ListsCache
import app.openplaces.data.NewItem
import app.openplaces.data.SaveTarget
import app.openplaces.data.Saved
import app.openplaces.data.SavedList
import app.openplaces.data.SavedPlaces
import app.openplaces.data.ServerEvent
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * The user's own lists: loaded at the start, after `event: lists` and after a reconnect, never
 * on a timer. The last answer is kept on the phone, so lists read offline; changes need the
 * server. A 404 from `/lists` means the server is older: then [supported] is false and the
 * app shows nothing of lists.
 */
class ListsModel(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
    private val server: () -> String?,
    private val hub: EventHub,
    private val cache: ListsCache,
    private val onUnauthorized: () -> Unit,
    /** The lists changed: the map draws them again. */
    private val changed: () -> Unit,
) {
    var supported by mutableStateOf(true); private set
    var lists by mutableStateOf<List<SavedList>>(emptyList()); private set
    /** Everything once, with its first list's icon. */
    var saved by mutableStateOf<List<Saved>>(emptyList()); private set
    /** Lists came (from the server, or the phone's copy). */
    var loaded by mutableStateOf(false); private set
    /** Shown from the phone's copy: the server can't be reached. */
    var offline by mutableStateOf(false); private set
    /** What went wrong with the last change, in the server's own words where it gave some. */
    var problem by mutableStateOf<String?>(null); private set
    var busy by mutableStateOf(false); private set
    /** The Save sheet is open for this. */
    var saving by mutableStateOf<SaveTarget?>(null); private set

    private var loadJob: Job? = null

    private fun set(l: List<SavedList>) {
        lists = l
        saved = SavedPlaces.items(l)
        changed()
    }

    /** A new server, or the same at the start: the phone's copy for it, until it answers. */
    fun restore() {
        loadJob?.cancel()
        supported = true
        offline = false
        problem = null
        saving = null
        val copy = server()?.let { cache.read(it) }
        loaded = copy != null
        set(copy.orEmpty())
    }

    /** The server was removed or changed: its lists don't belong on the phone any more. */
    fun forget() {
        cache.clear()
        restore()
    }

    fun load() {
        val client = api() ?: return
        loadJob?.cancel()
        loadJob = scope.launch {
            try {
                val answer = client.lists().lists
                if (client !== api()) return@launch
                supported = true
                offline = false
                loaded = true
                set(answer)
                server()?.let { s -> withContext(Dispatchers.IO) { cache.write(s, answer) } }
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                if (client !== api()) return@launch
                when (e) {
                    is ApiException.NotFound -> {
                        supported = false
                        saving = null
                        set(emptyList())
                        withContext(Dispatchers.IO) { cache.clear() }
                    }
                    is ApiException.Unauthorized -> onUnauthorized()
                    is ApiException.Offline -> offline = true
                    else -> problem = "Couldn't load your lists: " + MainViewModel.userMessage(e)
                }
            }
        }
    }

    /** While the lists screen shows: reload after `event: lists` and after a reconnect. */
    suspend fun followEvents() {
        hub.events().collect { e -> onEvent(e) }
    }

    fun onEvent(e: ServerEvent) {
        if (e == ServerEvent.Lists || e == ServerEvent.Connected) load()
    }

    // ---- the Save sheet

    fun startSave(t: SaveTarget) {
        problem = null
        saving = t
    }

    fun closeSave() {
        saving = null
        problem = null
    }

    /** Puts [t] on [list], or takes it off. [name]: what the user typed (for a point). */
    fun toggle(list: SavedList, t: SaveTarget, on: Boolean, name: String) {
        if (on) change { it.addItem(list.id, SavedPlaces.newItem(t, name)) }
        else {
            val ids = list.items.filter { SavedPlaces.same(it, t) }.map { it.id }
            change { c -> ids.forEach { c.deleteItem(it) } }
        }
    }

    /** A new list, with [t] on it straight away when given. */
    fun createList(name: String, icon: String, t: SaveTarget?, itemName: String = "", done: () -> Unit = {}) = change(done) { c ->
        val l = c.createList(name, icon)
        if (t != null) c.addItem(l.id, SavedPlaces.newItem(t, itemName))
    }

    fun editList(l: SavedList, name: String, icon: String, done: () -> Unit = {}) {
        val patch = ListPatch(name.trim().takeIf { it != l.name }, icon.trim().takeIf { it != l.icon })
        if (patch.name == null && patch.icon == null) return done()
        change(done) { it.editList(l.id, patch) }
    }

    fun deleteList(l: SavedList, done: () -> Unit = {}) = change(done) { it.deleteList(l.id) }

    fun editItem(i: ListItem, patch: ItemPatch, done: () -> Unit = {}) = change(done) { it.editItem(i.id, patch) }

    fun removeItem(i: ListItem, done: () -> Unit = {}) = change(done) { it.deleteItem(i.id) }

    /** "Undo" after a removal: the same entry back on its list. */
    fun restoreItem(i: ListItem) = change { it.addItem(i.listId, SavedPlaces.again(i)) }

    fun addPoint(listId: Long, item: NewItem, done: () -> Unit = {}) = change(done) { it.addItem(listId, item) }

    /** Runs a change on the server, then loads the lists again; [done] only when it worked. */
    private fun change(done: () -> Unit = {}, act: suspend (ApiClient) -> Unit) {
        val client = api()
        problem = null
        if (client == null) {
            problem = NEED_SERVER
            return
        }
        busy = true
        scope.launch {
            try {
                act(client)
                done()
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                if (e is ApiException.Unauthorized) onUnauthorized()
                problem = when (e) {
                    is ApiException.Offline -> NEED_SERVER
                    // 409 (a name used already, on that list already, a limit) and 400: the server's own words.
                    is ApiException.Conflict, is ApiException.BadRequest -> sentence(e.message)
                    is ApiException.NotFound -> "That was changed on another device: it is gone."
                    else -> MainViewModel.userMessage(e)
                }
            } finally {
                busy = false
            }
            load()
        }
    }

    companion object {
        const val NEED_SERVER = "Changes to your lists need a connection to the server."

        /** "you already have a list with that name" → "You already have a list with that name." */
        fun sentence(s: String?): String {
            val t = s?.trim().orEmpty().ifEmpty { return "The server refused that." }
            return t.replaceFirstChar { it.uppercaseChar() } + if (t.last() in ".!?") "" else "."
        }
    }
}
