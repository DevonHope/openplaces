package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiJson
import app.openplaces.data.EventHub
import app.openplaces.data.ListItem
import app.openplaces.data.ListsCache
import app.openplaces.data.ListsResponse
import app.openplaces.data.NewItem
import app.openplaces.data.SaveTarget
import app.openplaces.data.SavedList
import app.openplaces.data.SavedPlaces
import app.openplaces.data.ServerEvent
import app.openplaces.data.SseEvent
import app.openplaces.ui.ListsModel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.util.Locale

class ListsTest {
    // Made-up lists: the home list renamed, a café on two lists, a point with an address.
    private val example = """{"lists": [
  {"id": 1, "kind": "home", "name": "Where I live", "icon": "🏠", "createdAt": "2026-12-01T10:00:00Z", "items": [
    {"id": 11, "listId": 1, "placeId": null, "placeName": null, "name": "Mum's", "category": null, "address": "88 Harbour St, Springfield",
     "lat": 51.5034, "lon": -0.1276, "note": "", "date": null, "addedAt": "2026-12-01T10:00:00Z"}]},
  {"id": 2, "kind": "work", "name": "Work places", "icon": "💼", "items": []},
  {"id": 3, "kind": "want", "name": "Want to go", "icon": "🚩", "items": [
    {"id": 9, "listId": 3, "placeId": 17, "placeName": "Example Café", "name": "Example Café", "category": "Cafe",
     "address": "1 Example St", "lat": 51.5, "lon": -0.12, "note": null, "date": "2026-12-20", "addedAt": null}]},
  {"id": 4, "kind": "been", "name": "Been there", "icon": "✅", "items": [
    {"id": 10, "listId": 4, "placeId": 17, "placeName": "Example Café", "name": "Cake stop", "category": "Cafe",
     "address": "1 Example St", "lat": 51.5, "lon": -0.12, "note": "Try the cake", "date": null}]},
  {"id": 5, "kind": "custom", "name": "Summer trip", "items": [
    {"id": 12, "listId": 5, "placeId": null, "placeName": "Old Pier", "name": "Old Pier", "lat": 50.1, "lon": -1.2}]}
]}"""

    private fun lists() = ApiJson.decodeFromString(ListsResponse.serializer(), example).lists

    @Test fun parsesNullsAndLeftOutFields() {
        val l = lists()
        assertEquals(5, l.size)
        val cafe = l[2].items[0]
        assertEquals("", cafe.note) // null note: none
        assertEquals("2026-12-20", cafe.date)
        assertTrue(l[0].items[0].isPoint)
        assertFalse(cafe.isPoint)
        assertEquals("\u2b50", l[4].icon) // no icon sent: the server's default
        assertTrue(l[0].fixed)
        assertFalse(l[4].fixed)
        // A place the server lost its record of: no id, still a place by its name.
        assertNull(l[4].items[0].placeId)
        assertFalse(l[4].items[0].isPoint)
    }

    @Test fun firstListsIconForEachPlace() {
        val saved = SavedPlaces.items(lists())
        assertEquals(listOf(11L, 9L, 12L), saved.map { it.item.id }) // the café once
        assertEquals("🚩", saved[1].list.icon) // first list in the server's order
        assertEquals(setOf(17L), SavedPlaces.placeIds(lists()))
    }

    @Test fun mapFeatures() {
        val json = Json.parseToJsonElement(SavedPlaces.geoJson(SavedPlaces.items(lists()))).jsonObject
        val features = json["features"]!!.jsonArray
        assertEquals(3, features.size)
        val cafe = features[1].jsonObject
        assertEquals("p17", cafe["properties"]!!.jsonObject["key"]!!.jsonPrimitive.content)
        assertEquals("lists-1f6a9", cafe["properties"]!!.jsonObject["icon"]!!.jsonPrimitive.content)
        assertEquals("Example Café", cafe["properties"]!!.jsonObject["name"]!!.jsonPrimitive.content)
        assertEquals("[-0.12,51.5]", cafe["geometry"]!!.jsonObject["coordinates"].toString())
        assertEquals("a51.5034,-0.1276", features[0].jsonObject["properties"]!!.jsonObject["key"]!!.jsonPrimitive.content)
        assertEquals("lists-2b50", SavedPlaces.imageName("\u2b50"))
    }

    @Test fun searchByKindListNameAndOwnName() {
        val l = lists()
        // Found by kind although the list was renamed.
        for (q in listOf("home", "Homes", " HOUSE ")) {
            val f = SavedPlaces.find(l, q)
            assertEquals(q, listOf(11L), f.items.map { it.item.id })
            assertTrue(f.exact)
        }
        assertTrue(SavedPlaces.find(l, "work").items.isEmpty()) // nothing on it yet
        // By a list's own name.
        assertEquals(listOf(12L), SavedPlaces.find(l, "summer trip").items.map { it.item.id })
        // By a word of the name, without accents or apostrophes; the café once.
        assertEquals(listOf(11L), SavedPlaces.find(l, "mums").items.map { it.item.id })
        val cafe = SavedPlaces.find(l, "cafe")
        assertEquals(listOf(9L), cafe.items.map { it.item.id })
        assertFalse(cafe.exact) // a place's own name may go to the source
        assertTrue(SavedPlaces.find(l, "mum's").exact) // a point's own name may not
        assertTrue(SavedPlaces.find(l, "afe").items.isEmpty()) // words start so, not middles
        assertTrue(SavedPlaces.find(l, "m").items.isEmpty())
    }

    @Test fun shortcutsAndSaveState() {
        val l = lists()
        assertEquals(listOf(11L), SavedPlaces.shortcuts(l).map { it.item.id })
        val cafe = SaveTarget(17, 51.5, -0.12, "Example Café", "1 Example St")
        assertEquals(listOf(3L, 4L), SavedPlaces.at(l, cafe).map { it.first.id })
        val home = SaveTarget(null, 51.503401, -0.127601, "88 Harbour St", "88 Harbour St, Springfield")
        assertEquals(listOf(1L), SavedPlaces.at(l, home).map { it.first.id })
        assertTrue(SavedPlaces.at(l, home.copy(lat = 51.5035)).isEmpty())
        assertEquals("1 Example St", SavedPlaces.where(l[2].items[0]))
        assertEquals("", SavedPlaces.ownName(l[2].items[0]))
        assertEquals("Cake stop", SavedPlaces.ownName(l[3].items[0]))
        assertEquals("20 Dec 2026", SavedPlaces.date("2026-12-20", Locale.UK))
        assertEquals("2 places", SavedPlaces.count(2))
    }

    @Test fun whatIsSent() {
        val point = SaveTarget(null, 51.5, -0.12, "88 Harbour St", "88 Harbour St, Springfield")
        assertEquals(NewItem(lat = 51.5, lon = -0.12, address = "88 Harbour St, Springfield"), SavedPlaces.newItem(point, "  "))
        assertEquals(NewItem(lat = 51.5, lon = -0.12, address = "88 Harbour St, Springfield", name = "Mum's"), SavedPlaces.newItem(point, " Mum's "))
        val spot = SaveTarget(null, 51.5, -0.12, "51.50000, -0.12000", null)
        assertEquals("51.50000, -0.12000", SavedPlaces.newItem(spot, "").name) // a point without an address needs a name
        assertEquals(NewItem(placeId = 17), SavedPlaces.newItem(SaveTarget(17, 0.0, 0.0, "Example Café", null), ""))
        assertEquals("""{"lat":51.5,"lon":-0.12,"address":"88 Harbour St, Springfield"}""", ApiJson.encodeToString(NewItem.serializer(), SavedPlaces.newItem(point, "")))
        // Undo puts back the same entry.
        val l = lists()
        assertEquals(NewItem(placeId = 17, name = "Cake stop", note = "Try the cake"), SavedPlaces.again(l[3].items[0]))
        assertEquals(NewItem(lat = 51.5034, lon = -0.1276, address = "88 Harbour St, Springfield", name = "Mum's"), SavedPlaces.again(l[0].items[0]))
        assertTrue(SavedPlaces.isIcon("🏖️"))
        assertTrue(SavedPlaces.isIcon("👨‍👩‍👧"))
        assertFalse(SavedPlaces.isIcon("A"))
        assertFalse(SavedPlaces.isIcon(""))
        assertFalse(SavedPlaces.isIcon("é"))
    }

    @Test fun eventIsRead() {
        assertEquals(ServerEvent.Lists, ServerEvent.from(SseEvent("lists", "{}", null)))
    }

    @Test fun cacheKeepsOneServersLists() {
        val dir = Files.createTempDirectory("lists").toFile()
        try {
            val cache = ListsCache(File(dir, "lists.json"))
            cache.write("https://a.example.org", lists())
            assertEquals(lists(), cache.read("https://a.example.org"))
            assertNull(cache.read("https://b.example.org"))
            cache.clear()
            assertNull(cache.read("https://a.example.org"))
        } finally {
            dir.deleteRecursively()
        }
    }

    /** Waits for everything the model started, including what that started in turn. */
    private suspend fun CoroutineScope.settle() {
        while (true) {
            val running = coroutineContext[Job]!!.children.toList()
            if (running.isEmpty()) return
            running.forEach { it.join() }
        }
    }

    @Test fun modelLoadsCachesAndSaysWhatWentWrong() = runBlocking {
        val server = MockWebServer().apply { start() }
        val dir = Files.createTempDirectory("lists").toFile()
        try {
            val base = server.url("/").toString().trimEnd('/')
            val api = ApiClient(base, Fixtures.TOKEN)
            val cache = ListsCache(File(dir, "lists.json"))
            var drawn = 0
            fun model() = ListsModel(this, { api }, { base }, EventHub(this, MutableStateFlow(null)), cache, onUnauthorized = {}, changed = { drawn++ })
            val m = model()
            server.enqueue(MockResponse().setBody(example))
            m.load()
            settle()
            assertEquals(5, m.lists.size)
            assertEquals(3, m.saved.size)
            assertTrue(drawn > 0)
            assertEquals("/api/v1/lists", server.takeRequest().path)

            // The next start reads the phone's copy before the server answers.
            val again = model()
            again.restore()
            assertTrue(again.loaded)
            assertEquals(5, again.lists.size)

            // 409 in the server's words; the lists are loaded again after any change.
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error": "you already have a list with that name"}"""))
            server.enqueue(MockResponse().setBody(example))
            m.createList("Summer trip", "🏖️", null)
            settle()
            assertEquals("You already have a list with that name.", m.problem)
            val post = server.takeRequest()
            assertEquals("POST /api/v1/lists", "${post.method} ${post.path}")
            assertEquals("""{"name":"Summer trip","icon":"🏖️"}""", post.body.readUtf8())
            assertEquals("/api/v1/lists", server.takeRequest().path)

            // Moving an entry sends only the list.
            server.enqueue(MockResponse().setBody(Json.encodeToString(ListItem.serializer(), lists()[2].items[0])))
            server.enqueue(MockResponse().setBody(example))
            m.editItem(lists()[2].items[0], app.openplaces.data.ItemPatch(listId = 5))
            settle()
            val patch = server.takeRequest()
            assertEquals("PATCH /api/v1/list-items/9 {\"listId\":5}", "${patch.method} ${patch.path} ${patch.body.readUtf8()}")
            server.takeRequest()
            assertNull(m.problem)

            // An older server: no lists at all, and no copy kept.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error": "not found"}"""))
            m.load()
            settle()
            assertFalse(m.supported)
            assertTrue(m.lists.isEmpty())
            assertNull(cache.read(base))
        } finally {
            server.shutdown()
            dir.deleteRecursively()
        }
    }

    @Test fun changesNeedTheServer() = runBlocking {
        val server = MockWebServer().apply { start() }
        val base = server.url("/").toString().trimEnd('/')
        server.shutdown() // nobody answers
        val api = ApiClient(base, Fixtures.TOKEN)
        val m = ListsModel(this, { api }, { base }, EventHub(this, MutableStateFlow(null)), ListsCache(File("/nonexistent/lists.json")), {}, {})
        m.toggle(SavedList(1, "want", "Want to go"), SaveTarget(17, 51.5, -0.12, "Example Café", null), on = true, name = "")
        settle()
        assertEquals(ListsModel.NEED_SERVER, m.problem)
        assertTrue(m.offline) // the reload after it could not reach the server either
    }
}
