package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.Media
import app.openplaces.data.PhotoSize
import app.openplaces.data.ResumableUpload
import app.openplaces.data.UploadFailed
import app.openplaces.data.UploadPaused
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test

/** The resumable upload against a scripted server (docs/API.md, Uploading). */
class UploadTest {
    private lateinit var server: MockWebServer
    private lateinit var api: ApiClient
    private val file = "0123456789".toByteArray() // 10 bytes, sent in pieces of 4
    private val waits = ArrayList<Long>()
    private val saved = ArrayList<String?>()

    @Before fun setUp() {
        server = MockWebServer()
        server.start()
        api = ApiClient(server.url("/").toString().trimEnd('/'), Fixtures.TOKEN)
    }

    @After fun tearDown() = server.shutdown()

    private fun upload(offset: Long, id: String = "up1") = MockResponse().setResponseCode(if (offset == 0L) 201 else 200).setBody(
        """{"id":"$id","placeId":17,"noteId":null,"visibility":"everyone","size":10,"offset":$offset,"chunkSize":4}""",
    )
    private fun media(id: String = "up1") = MockResponse().setResponseCode(201).setBody(
        """{"id":"$id","placeId":17,"author":"alice","mine":true,"visibility":"everyone","type":"image/jpeg","width":4,"height":3,"hasThumb":true,"size":10}""",
    )
    private fun error(code: Int, body: String = """{"error":"nope"}""") = MockResponse().setResponseCode(code).setBody(body)

    private fun engine(now: () -> Long = { 0L }) = ResumableUpload(api, wait = { waits += it }, now = now, maxPiece = 4)

    private fun run(uploadId: String? = null, deadline: Long = Long.MAX_VALUE, now: () -> Long = { 0L }): Media = runBlocking {
        engine(now).run(
            placeId = 17, size = 10, visibility = "everyone", noteId = null, uploadId = uploadId,
            read = { off, len -> file.copyOfRange(off.toInt(), off.toInt() + len) },
            save = { saved += it }, deadline = deadline,
        )
    }

    private fun takeAll(): List<RecordedRequest> = (0 until server.requestCount).map { server.takeRequest() }
    private fun RecordedRequest.line() = "$method $path"

    @Test fun sendsPiecesFromTheServersOffsetThenFinishes() {
        server.enqueue(upload(0)); server.enqueue(upload(4)); server.enqueue(upload(8)); server.enqueue(upload(10)); server.enqueue(media())
        val m = run()
        assertEquals("up1", m.id)
        val reqs = takeAll()
        assertEquals(
            listOf("POST /api/v1/places/17/uploads", "PUT /api/v1/uploads/up1?offset=0", "PUT /api/v1/uploads/up1?offset=4",
                "PUT /api/v1/uploads/up1?offset=8", "POST /api/v1/uploads/up1/finish"),
            reqs.map { it.line() },
        )
        assertEquals("""{"size":10,"visibility":"everyone"}""", reqs[0].body.readUtf8())
        assertEquals(listOf("0123", "4567", "89"), reqs.subList(1, 4).map { it.body.readUtf8() })
        assertTrue(reqs.all { it.getHeader("Authorization") == "Bearer ${Fixtures.TOKEN}" })
        assertEquals(listOf<String?>("up1"), saved)
        assertTrue(waits.isEmpty())
    }

    @Test fun resumesAnEarlierUploadWhereTheServerStands() {
        server.enqueue(upload(6)); server.enqueue(upload(10)); server.enqueue(media())
        run(uploadId = "up1")
        assertEquals(listOf("GET /api/v1/uploads/up1", "PUT /api/v1/uploads/up1?offset=6", "POST /api/v1/uploads/up1/finish"), takeAll().map { it.line() })
        assertTrue(saved.isEmpty())
    }

    @Test fun conflictOnAPieceGoesOnFromTheOffsetInIt() {
        server.enqueue(upload(0))
        server.enqueue(error(409, """{"error":"wrong offset","id":"up1","size":10,"offset":8,"chunkSize":4}"""))
        server.enqueue(upload(10)); server.enqueue(media())
        run()
        assertEquals(
            listOf("POST /api/v1/places/17/uploads", "PUT /api/v1/uploads/up1?offset=0", "PUT /api/v1/uploads/up1?offset=8", "POST /api/v1/uploads/up1/finish"),
            takeAll().map { it.line() },
        )
    }

    @Test fun conflictOnFinishSendsTheRest() {
        server.enqueue(upload(8, "up1")) // resumed: the server has 8
        server.enqueue(upload(10))
        server.enqueue(error(409, """{"error":"incomplete","offset":8}"""))
        server.enqueue(upload(10)); server.enqueue(media())
        run(uploadId = "up1")
        assertEquals(
            listOf("GET /api/v1/uploads/up1", "PUT /api/v1/uploads/up1?offset=8", "POST /api/v1/uploads/up1/finish",
                "PUT /api/v1/uploads/up1?offset=8", "POST /api/v1/uploads/up1/finish"),
            takeAll().map { it.line() },
        )
    }

    @Test fun conflictWhenStartingIsReported() {
        server.enqueue(error(409, """{"error":"20 unfinished uploads"}"""))
        try {
            run(); fail()
        } catch (e: UploadFailed) {
            assertEquals("20 unfinished uploads", e.message)
        }
    }

    @Test fun rateLimitedAndBusyWaitRetryAfter() {
        server.enqueue(upload(0))
        server.enqueue(error(429).setHeader("Retry-After", "3"))
        server.enqueue(upload(4)); server.enqueue(upload(8)); server.enqueue(upload(10))
        server.enqueue(error(503).setHeader("Retry-After", "7"))
        server.enqueue(media())
        run()
        assertEquals(listOf(3_000L, 7_000L), waits)
        val lines = takeAll().map { it.line() }
        assertEquals(2, lines.count { it == "PUT /api/v1/uploads/up1?offset=0" })
        assertEquals(2, lines.count { it == "POST /api/v1/uploads/up1/finish" })
    }

    @Test fun badGatewayBacksOffAndAsksForTheOffset() {
        server.enqueue(upload(0))
        server.enqueue(error(502)) // was the piece stored? ask
        server.enqueue(upload(4)) // GET: yes
        server.enqueue(error(504))
        server.enqueue(upload(4)) // GET: no
        server.enqueue(upload(8)); server.enqueue(upload(10)); server.enqueue(media())
        run()
        assertEquals(listOf(1_000L, 2_000L), waits) // doubling
        assertEquals(
            listOf("POST /api/v1/places/17/uploads", "PUT /api/v1/uploads/up1?offset=0", "GET /api/v1/uploads/up1",
                "PUT /api/v1/uploads/up1?offset=4", "GET /api/v1/uploads/up1", "PUT /api/v1/uploads/up1?offset=4",
                "PUT /api/v1/uploads/up1?offset=8", "POST /api/v1/uploads/up1/finish"),
            takeAll().map { it.line() },
        )
    }

    @Test fun goneUploadStartsAgain() {
        server.enqueue(error(404)) // the old upload expired
        server.enqueue(upload(0, "up2")); server.enqueue(upload(4, "up2")); server.enqueue(upload(8, "up2")); server.enqueue(upload(10, "up2"))
        server.enqueue(media("up2"))
        assertEquals("up2", run(uploadId = "up1").id)
        assertEquals(listOf(null, "up2"), saved)
    }

    @Test fun onlyTooBigOrUnusableAreFinal() {
        for ((code, final) in listOf(413 to true, 415 to true, 507 to false, 400 to false, 403 to false)) {
            server.enqueue(error(code, """{"error":"refused $code"}"""))
            try {
                run(uploadId = "up1"); fail()
            } catch (e: UploadFailed) {
                assertEquals("refused $code", e.message)
                assertEquals("$code", final, e.final)
            }
        }
    }

    @Test fun tooManyUnfinishedOrRevokedMayPass() {
        server.enqueue(error(409, """{"error":"20 unfinished uploads"}"""))
        try { run(); fail() } catch (e: UploadFailed) { assertFalse(e.final) }
        server.enqueue(error(401))
        try { run(uploadId = "up1"); fail() } catch (e: UploadFailed) { assertFalse(e.final) }
    }

    @Test fun offlineWaitsAndPausesAtTheDeadline() {
        server.shutdownAfterFirst()
        var clock = 0L
        try {
            run(deadline = 10_000, now = { clock.also { clock += 1_000 } })
            fail()
        } catch (e: UploadPaused) {
            assertEquals(listOf<String?>("up1"), saved) // the next run resumes it
            assertTrue(waits.isNotEmpty())
        }
    }

    private fun MockWebServer.shutdownAfterFirst() {
        dispatcher = object : okhttp3.mockwebserver.QueueDispatcher() {
            var served = 0
            override fun dispatch(request: RecordedRequest): MockResponse =
                if (served++ == 0) super.dispatch(request) else MockResponse().setSocketPolicy(okhttp3.mockwebserver.SocketPolicy.DISCONNECT_AT_START)
        }.apply { enqueueResponse(upload(0)) }
    }

    @Test fun photoSizes() {
        assertEquals(2560 to 1920, PhotoSize.scaled(4032, 3024))
        assertEquals(1440 to 2560, PhotoSize.scaled(3024, 5376))
        assertEquals(800 to 600, PhotoSize.scaled(800, 600)) // never enlarged
        assertEquals(2560 to 2560, PhotoSize.scaled(2560, 2560))
        assertEquals(1, PhotoSize.sampleSize(3000, 2000))
        assertEquals(2, PhotoSize.sampleSize(6000, 4000))
        assertEquals(4, PhotoSize.sampleSize(12000, 9000))
        assertEquals(960 to 540, PhotoSize.scaled(1920, 1080, 960))
    }

    @Test fun conflictBodyWithoutOffset() {
        assertNull(ResumableUpload.conflictOffset(app.openplaces.data.ApiException.Conflict("x", "not json")))
        assertEquals(8L, ResumableUpload.conflictOffset(app.openplaces.data.ApiException.Conflict("x", """{"offset":8}""")))
    }
}
