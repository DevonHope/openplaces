package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.AppRelease
import app.openplaces.data.Bbox
import app.openplaces.data.LatLon
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.security.MessageDigest

class ApiClientTest {
    @get:Rule val tmp = TemporaryFolder()
    private lateinit var server: MockWebServer
    private lateinit var api: ApiClient

    @Before fun setUp() {
        server = MockWebServer()
        server.start()
        api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
    }

    @After fun tearDown() {
        server.shutdown()
    }

    private fun ok(fixture: String) = MockResponse().setBody(Fixtures.read(fixture)).setHeader("Content-Type", "application/json")

    private inline fun <reified E : ApiException> expect(noinline block: suspend () -> Unit): E {
        try {
            runBlocking { block() }
        } catch (e: ApiException) {
            if (e is E) return e
            throw AssertionError("expected ${E::class.simpleName}, got $e", e)
        }
        fail("expected ${E::class.simpleName}")
        throw IllegalStateException()
    }

    @Test fun sendsBearerTokenAndReadsMe() = runBlocking {
        server.enqueue(ok("me.json"))
        val me = api.me()
        assertEquals("alice", me.user)
        val req = server.takeRequest()
        assertEquals("/api/v1/me", req.path)
        assertEquals("Bearer ${Fixtures.TOKEN}", req.getHeader("Authorization"))
    }

    @Test fun config() = runBlocking {
        server.enqueue(ok("config.json"))
        assertEquals(1, api.config().app!!.versionCode)
        assertEquals("/api/v1/config", server.takeRequest().path)
    }

    @Test fun searchPassesQueryBiasAndLimit() = runBlocking {
        server.enqueue(ok("search.json"))
        val places = api.search("  coffee & cake ", near = LatLon(51.5, -0.12))
        assertEquals(2, places.size)
        val url = server.takeRequest().requestUrl!!
        assertEquals("/api/v1/places/search", url.encodedPath)
        assertEquals("coffee & cake", url.queryParameter("q"))
        assertEquals("51.500000", url.queryParameter("lat"))
        assertEquals("-0.120000", url.queryParameter("lon"))
        assertEquals("20", url.queryParameter("limit"))
    }

    @Test fun searchWithoutBiasSendsNoLatLon() = runBlocking {
        server.enqueue(ok("search.json"))
        api.search("x")
        val url = server.takeRequest().requestUrl!!
        assertNull(url.queryParameter("lat"))
        assertNull(url.queryParameter("lon"))
    }

    @Test fun inBboxPassesBboxAndCategory() = runBlocking {
        server.enqueue(ok("in_bbox.json"))
        val r = api.inBbox(Bbox(-0.3, 51.4, -0.1, 51.6), "Cafe")
        assertTrue(r.truncated)
        val url = server.takeRequest().requestUrl!!
        assertEquals("/api/v1/places/in-bbox", url.encodedPath)
        assertEquals("-0.300000,51.400000,-0.100000,51.600000", url.queryParameter("bbox"))
        assertEquals("Cafe", url.queryParameter("category"))
        assertEquals("1000", url.queryParameter("limit"))
    }

    @Test fun inBboxWithoutCategory() = runBlocking {
        server.enqueue(ok("in_bbox.json"))
        api.inBbox(Bbox(0.0, 0.0, 1.0, 1.0), null)
        assertNull(server.takeRequest().requestUrl!!.queryParameter("category"))
    }

    @Test fun placeAndCategories() = runBlocking {
        server.enqueue(ok("place.json"))
        server.enqueue(ok("categories.json"))
        assertEquals("Example Café", api.place(17).name)
        assertEquals(2, api.categories().size)
        assertEquals("/api/v1/places/17", server.takeRequest().path)
        assertEquals("/api/v1/categories?limit=30", server.takeRequest().path)
    }

    @Test fun baseUrlWithPathPrefix() = runBlocking {
        val prefixed = ApiClient(server.url("/maps").toString(), Fixtures.TOKEN)
        server.enqueue(ok("me.json"))
        prefixed.me()
        assertEquals("/maps/api/v1/me", server.takeRequest().path)
    }

    @Test fun unauthorized() {
        server.enqueue(MockResponse().setResponseCode(401).setBody(Fixtures.read("error_401.json")))
        expect<ApiException.Unauthorized> { api.me() }
    }

    @Test fun rateLimitedReadsRetryAfter() {
        server.enqueue(MockResponse().setResponseCode(429).setHeader("Retry-After", "7").setBody("""{"error":"slow down"}"""))
        assertEquals(7, expect<ApiException.RateLimited> { api.search("x") }.retryAfterSeconds)
    }

    @Test fun notFoundAndBadRequestCarryTheServerMessage() {
        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"no such place"}"""))
        assertEquals("no such place", expect<ApiException.NotFound> { api.place(5) }.message)
        server.enqueue(MockResponse().setResponseCode(400).setBody("""{"error":"bbox too large"}"""))
        assertEquals("bbox too large", expect<ApiException.BadRequest> { api.inBbox(Bbox(0.0, 0.0, 1.0, 1.0), null) }.message)
    }

    @Test fun serverErrorWithoutJsonBody() {
        server.enqueue(MockResponse().setResponseCode(502).setBody("<html>bad gateway</html>"))
        assertEquals(502, expect<ApiException.Http> { api.me() }.code)
    }

    @Test fun unreadableJsonIsBadResponse() {
        server.enqueue(MockResponse().setBody("<html>sign in</html>"))
        expect<ApiException.BadResponse> { api.config() }
    }

    @Test fun unreachableServerIsOffline() {
        server.shutdown()
        expect<ApiException.Offline> { api.me() }
    }

    // ---- APK download

    private fun sha256(bytes: ByteArray) = MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }

    @Test fun downloadsAndVerifiesApk() = runBlocking {
        val bytes = ByteArray(200_000) { (it % 251).toByte() }
        server.enqueue(MockResponse().setBody(Buffer().write(bytes)))
        val dest = tmp.newFolder().resolve("u.apk")
        var lastProgress = 0f
        api.downloadApk(AppRelease("0.2.0", 2, bytes.size.toLong(), sha256(bytes).uppercase()), dest) { lastProgress = it }
        assertTrue(dest.readBytes().contentEquals(bytes))
        assertEquals(1f, lastProgress, 0f)
        val req = server.takeRequest()
        assertEquals("/api/v1/app/apk", req.path)
        assertEquals("Bearer ${Fixtures.TOKEN}", req.getHeader("Authorization"))
    }

    @Test fun checksumMismatchLeavesNoFile() {
        server.enqueue(MockResponse().setBody("not the apk"))
        val dir = tmp.newFolder()
        val dest = dir.resolve("u.apk")
        expect<ApiException.Integrity> { api.downloadApk(AppRelease("0.2.0", 2, 11, "0".repeat(64)), dest) }
        assertFalse(dest.exists())
        assertTrue(dir.listFiles()!!.isEmpty())
    }

    @Test fun refusesDownloadPathOnAnotherHost() {
        val dest = tmp.newFolder().resolve("u.apk")
        expect<ApiException.Integrity> {
            api.downloadApk(AppRelease("0.2.0", 2, 1, "0".repeat(64), downloadPath = "https://elsewhere.invalid/apk"), dest)
        }
        assertEquals(0, server.requestCount)
    }
}
