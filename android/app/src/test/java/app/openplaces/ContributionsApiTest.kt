package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.ApiJson
import app.openplaces.data.Bbox
import app.openplaces.data.ServerEvent
import app.openplaces.data.SseEvent
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class ContributionsApiTest {
    private lateinit var server: MockWebServer
    private lateinit var api: ApiClient

    @Before fun setUp() {
        server = MockWebServer()
        server.start()
        api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
    }

    @After fun tearDown() = server.shutdown()

    private val contributions = """{
      "notes": [{"id": 5, "placeId": 17, "placeName": "Example Café", "author": "alice", "mine": true,
        "visibility": "everyone", "text": "Best table is by the window",
        "createdAt": "2026-12-21T17:30:00Z", "updatedAt": "2026-12-21T17:30:00Z",
        "media": [{"id": "0f8c2f0e5b7d4a3c9e1d6b2a48c7f013", "placeId": 17, "author": "alice", "mine": true,
          "visibility": "everyone", "noteId": 5, "type": "image/jpeg", "width": 1920, "height": 2560,
          "hasThumb": true, "size": 148876, "createdAt": "2026-12-21T17:30:00Z"}]}],
      "media": [{"id": "aa", "placeId": null, "author": "bob", "mine": false, "visibility": "everyone", "noteId": null,
        "type": "video/mp4", "width": null, "height": null, "hasThumb": false, "size": 9, "createdAt": "2026-12-21T17:30:00Z"}],
      "admin": false}"""

    @Test fun readsAPlacesNotesAndMedia() = runBlocking {
        server.enqueue(MockResponse().setBody(contributions))
        val c = api.placeContributions(17)
        assertEquals("/api/v1/places/17/contributions", server.takeRequest().path)
        val note = c.notes.single()
        assertTrue(note.mine)
        assertEquals("Best table is by the window", note.text)
        assertEquals(1920, note.media.single().width)
        val video = c.media.single()
        assertTrue(video.isVideo)
        assertNull(video.width)
        assertNull(video.placeId)
        assertFalse(c.isEmpty)
    }

    @Test fun writesNotes() = runBlocking {
        val note = """{"id": 5, "placeId": 17, "text": "Hi", "visibility": "me", "mine": true}"""
        server.enqueue(MockResponse().setResponseCode(201).setBody(note))
        server.enqueue(MockResponse().setBody(note))
        server.enqueue(MockResponse().setResponseCode(204))
        server.enqueue(MockResponse().setResponseCode(204))
        api.createNote(17, "Hi", "me")
        api.updateNote(5, visibility = "everyone")
        api.deleteNote(5)
        api.deleteMedia("aa")
        val create = server.takeRequest()
        assertEquals("POST /api/v1/places/17/notes", "${create.method} ${create.path}")
        assertEquals("""{"text":"Hi","visibility":"me"}""", create.body.readUtf8())
        val patch = server.takeRequest()
        assertEquals("PATCH /api/v1/notes/5", "${patch.method} ${patch.path}")
        assertEquals("""{"visibility":"everyone"}""", patch.body.readUtf8()) // only what changed
        assertEquals("DELETE /api/v1/notes/5", server.takeRequest().let { "${it.method} ${it.path}" })
        assertEquals("DELETE /api/v1/media/aa", server.takeRequest().let { "${it.method} ${it.path}" })
    }

    @Test fun noteLimitIs409() {
        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"100 notes on this place"}"""))
        try {
            runBlocking { api.createNote(17, "x", "everyone") }
            throw AssertionError("expected 409")
        } catch (e: ApiException.Conflict) {
            assertEquals("100 notes on this place", e.message)
        }
    }

    @Test fun ringsAndThumbs() = runBlocking {
        server.enqueue(MockResponse().setBody("""{"places": [{"id": 17, "name": "Example Café", "lat": 51.5, "lon": -0.12, "notes": 2, "media": 3}]}"""))
        server.enqueue(MockResponse().setBody("""{"id": "aa", "type": "video/mp4", "hasThumb": true, "mine": true}"""))
        val rings = api.contributionsInBbox(Bbox(-0.2, 51.4, 0.0, 51.6))
        assertEquals(3, rings.single().media)
        assertEquals("/api/v1/contributions/in-bbox?bbox=-0.200000%2C51.400000%2C0.000000%2C51.600000", server.takeRequest().path)
        assertTrue(api.putThumb("aa", byteArrayOf(1, 2, 3)).hasThumb)
        val put = server.takeRequest()
        assertEquals("PUT /api/v1/media/aa/thumb", "${put.method} ${put.path}")
        assertEquals("image/jpeg", put.getHeader("Content-Type"))
        assertEquals(3L, put.bodySize)
    }

    @Test fun mediaUrlsCarryNoToken() {
        val u = api.mediaUrl("0f8c", thumb = true)
        assertTrue(u.endsWith("/api/v1/media/0f8c/thumb"))
        assertFalse(u.contains(Fixtures.TOKEN))
        assertEquals("Bearer ${Fixtures.TOKEN}", api.authorization)
        assertTrue(api.isOwnUrl(u))
        assertFalse(api.isOwnUrl("https://images.example.com/a.jpg"))
    }

    @Test fun meshNodes() = runBlocking {
        server.enqueue(MockResponse().setBody("""{"nodes": [{"id": "a1b2c3d4", "name": "Springfield Hill", "shortName": "SPRH", "lat": 51.511296,
            "lon": -0.131072, "kind": "router", "status": "online", "lastHeard": "2026-12-21T17:30:00Z"}], "truncated": false}"""))
        server.enqueue(MockResponse().setBody(Fixtures.read("mesh_node.json")))
        server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"source unreachable"}"""))
        assertEquals("router", api.meshNodes(Bbox(-1.0, 51.0, 1.0, 52.0)).nodes.single().kind)
        assertEquals("/api/v1/meshtastic/nodes?bbox=-1.000000%2C51.000000%2C1.000000%2C52.000000&limit=1000", server.takeRequest().path)
        assertEquals(12, api.meshNode("a1b2c3d4").onlineLocalNodes)
        assertEquals("/api/v1/meshtastic/nodes/a1b2c3d4", server.takeRequest().path)
        try {
            runBlocking { api.meshNodes(Bbox(0.0, 0.0, 1.0, 1.0)) }
            throw AssertionError("expected 503")
        } catch (e: ApiException.Unavailable) {
            assertEquals("source unreachable", e.message)
        }
    }

    @Test fun contributionsEvent() {
        assertEquals(ServerEvent.ContributionsChangedOn(17), ServerEvent.from(SseEvent("contributions", """{"placeId": 17}""", null)))
        assertNull(ServerEvent.from(SseEvent("contributions", "{}", null)))
        // the encoded upload request leaves out an absent note
        assertFalse(ApiJson.parseToJsonElement(ApiJson.encodeToString(app.openplaces.data.UploadRequest.serializer(),
            app.openplaces.data.UploadRequest(10, "me", null))).jsonObject.containsKey("noteId"))
    }
}
