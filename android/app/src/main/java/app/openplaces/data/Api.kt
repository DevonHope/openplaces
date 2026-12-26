package app.openplaces.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import java.io.File
import java.io.IOException
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** Why an API call failed, in the terms the UI cares about. */
sealed class ApiException(message: String, cause: Throwable? = null) : Exception(message, cause) {
    /** 401: the token is missing, unknown or revoked. */
    class Unauthorized : ApiException("The server did not accept this phone's token.")
    class NotFound(message: String) : ApiException(message)
    class RateLimited(val retryAfterSeconds: Int?) : ApiException("The server is busy.")
    class BadRequest(message: String) : ApiException(message)
    /** 409: e.g. too many unfinished regions; for uploads [body] holds the right offset. */
    class Conflict(message: String, val body: String? = null) : ApiException(message)
    /** 503: the server has no collector, or the source can't be reached. */
    class Unavailable(message: String, val retryAfterSeconds: Int? = null) : ApiException(message)
    class Http(val code: Int, message: String) : ApiException(message)
    /** No network, DNS failure, refused connection or timeout. */
    class Offline(cause: IOException) : ApiException("Can't reach the server.", cause)
    class BadResponse(cause: Throwable) : ApiException("The server sent something this app can't read.", cause)
    class Integrity(message: String) : ApiException(message)
}

/** One HTTP client for the whole app. No logging interceptor: the token must never reach logcat. */
object Http {
    val client: OkHttpClient by lazy {
        OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(30, TimeUnit.SECONDS)
            .build()
    }
}

/**
 * The OpenPlaces API (docs/API.md). Every request goes to [baseUrl] with the bearer token;
 * nothing else (image hosts, the map style) ever sees the token.
 */
class ApiClient(
    baseUrl: String,
    private val token: String,
    private val http: OkHttpClient = Http.client,
    private val userAgent: String = "OpenPlaces-Android",
) {
    private val base: HttpUrl = baseUrl.toHttpUrl()

    suspend fun me(): Me = get(url("me"))

    suspend fun config(): ServerConfig = get(url("config"))

    suspend fun search(query: String, near: LatLon? = null, limit: Int = 20): List<PlaceSummary> {
        val u = url("places", "search").newBuilder()
            .addQueryParameter("q", query.trim().take(200))
            .addQueryParameter("limit", limit.toString())
        if (near != null) {
            u.addQueryParameter("lat", coord(near.lat))
            u.addQueryParameter("lon", coord(near.lon))
        }
        return get<PlacesResponse>(u.build()).places
    }

    suspend fun inBbox(bbox: Bbox, category: String?, limit: Int = 1000): PlacesResponse {
        val u = url("places", "in-bbox").newBuilder()
            .addQueryParameter("bbox", bbox.toParam())
            .addQueryParameter("limit", limit.toString())
        if (category != null) u.addQueryParameter("category", category)
        return get(u.build())
    }

    suspend fun place(id: Long): Place = get(url("places", id.toString()))

    suspend fun categories(limit: Int = 30): List<Category> =
        get<CategoriesResponse>(url("categories").newBuilder().addQueryParameter("limit", limit.toString()).build()).categories

    /**
     * Asks the server to search the source right now (1-20 s). Uses its own 45 s read timeout;
     * 503 means "no collector / source unreachable": callers keep the stored results.
     */
    suspend fun searchLive(query: String, near: LatLon): List<PlaceSummary> {
        val body = ApiJson.encodeToString(LiveSearchRequest.serializer(), LiveSearchRequest(query.trim().take(200), near.lat, near.lon))
        return fetch<PlacesResponse>(url("places", "search", "live"), "POST", body.toRequestBody(JSON), liveClient).places
    }

    suspend fun regions(): List<Region> = get<RegionsResponse>(url("regions")).regions

    suspend fun createRegion(name: String, bbox: Bbox, details: Boolean): Region {
        val req = CreateRegionRequest(name.trim(), listOf(bbox.minLon, bbox.minLat, bbox.maxLon, bbox.maxLat), details)
        return fetch(url("regions"), "POST", ApiJson.encodeToString(CreateRegionRequest.serializer(), req).toRequestBody(JSON))
    }

    suspend fun deleteRegion(id: Long) = noContent(url("regions", id.toString()), "DELETE")

    /** Cities, towns and regions by name, near [near] first (`/areas`). */
    suspend fun areas(query: String, near: LatLon?): List<Area> {
        val u = url("areas").newBuilder().addQueryParameter("q", query.trim().take(200))
        if (near != null) {
            u.addQueryParameter("lat", coord(near.lat))
            u.addQueryParameter("lon", coord(near.lon))
        }
        return get<AreasResponse>(u.build()).areas
    }

    /**
     * One answer of `/sync` (NDJSON; OkHttp asks for gzip and unpacks it), read whole before
     * anything is kept. Throws [SyncBrokenOff] when the last line (with `after`) is missing.
     * Cancelling the coroutine aborts the download.
     */
    suspend fun syncPage(after: String?, limit: Int): SyncPage = coroutineScope {
        val u = url("sync").newBuilder().apply {
            if (after != null) addQueryParameter("after", after)
            addQueryParameter("limit", limit.toString())
        }.build()
        var running: Call? = null
        val response = call(u, client = streamClient, started = { running = it })
        // Cancelling the call breaks the read on the IO thread; it never blocks the caller's thread.
        val closer = launch { try { awaitCancellation() } finally { running?.cancel() } }
        try {
            response.readOffMain { r ->
                val source = r.body?.source() ?: throw SyncBrokenOff()
                val lines = ArrayList<SyncLine>()
                var end: SyncLine? = null
                try {
                    while (end == null) {
                        val text = source.readUtf8Line() ?: break
                        if (text.isBlank()) continue
                        ensureActive()
                        val l = try {
                            ApiJson.decodeFromString(SyncLine.serializer(), text)
                        } catch (e: SerializationException) {
                            throw SyncBrokenOff()
                        } catch (e: IllegalArgumentException) {
                            throw SyncBrokenOff()
                        }
                        if (l.after != null) end = l else lines += l
                    }
                } catch (e: IOException) {
                    ensureActive()
                    throw SyncBrokenOff()
                }
                val last = end ?: throw SyncBrokenOff()
                SyncPage(lines, last.after!!, last.more)
            }
        } finally {
            closer.cancel()
        }
    }

    /**
     * `GET /events` (Server-Sent Events) for as long as the flow is collected. Reconnects after
     * a drop with an exponential backoff (1 s doubling to 60 s, reset once connected); stops
     * for good on 401. Cancelling the collector closes the connection.
     */
    fun events(client: String? = null): Flow<ServerEvent> = channelFlow {
        var backoff = MIN_BACKOFF_MS
        val eventsUrl = url("events").newBuilder().apply { if (client != null) addQueryParameter("client", client) }.build()
        while (isActive) {
            val request = Request.Builder().url(eventsUrl)
                .header("Authorization", "Bearer $token")
                .header("User-Agent", userAgent)
                .header("Accept", "text/event-stream")
                .build()
            val call = eventsClient.newCall(request)
            val closer = launch { try { awaitCancellation() } finally { call.cancel() } }
            var unauthorized = false
            try {
                withContext(Dispatchers.IO) {
                    call.execute().use { r ->
                        if (r.code == 401) {
                            unauthorized = true
                            return@withContext
                        }
                        if (!r.isSuccessful) throw IOException("HTTP ${r.code}")
                        // A 200 from something else (a hotel's login page) is not a connection: back off.
                        val type = r.body?.contentType()
                        if (type?.type != "text" || type.subtype != "event-stream") throw IOException("not an event stream")
                        send(ServerEvent.Connected)
                        backoff = MIN_BACKOFF_MS
                        val source = r.body?.source() ?: throw IOException("empty body")
                        val parser = SseParser()
                        while (true) {
                            val line = source.readUtf8Line() ?: break
                            parser.feed(line)?.let { ev -> ServerEvent.from(ev)?.let { send(it) } }
                        }
                    }
                }
            } catch (e: IOException) {
                // dropped, timed out (no keepalive within 60 s) or refused: try again below
            } finally {
                closer.cancel()
            }
            ensureActive()
            if (unauthorized) {
                send(ServerEvent.Unauthorized)
                break
            }
            send(ServerEvent.Disconnected(backoff))
            delay(backoff)
            backoff = (backoff * 2).coerceAtMost(MAX_BACKOFF_MS)
        }
    }

    // ---- Meshtastic nodes (never stored on the phone)

    suspend fun meshNodes(bbox: Bbox, limit: Int = 1000): MeshNodesResponse = get(
        url("meshtastic", "nodes").newBuilder().addQueryParameter("bbox", bbox.toParam()).addQueryParameter("limit", limit.toString()).build(),
    )

    suspend fun meshNode(id: String): MeshNodeDetail = get(url("meshtastic", "nodes", id))

    // ---- directions, closures

    /** Routes between the stops (usually 0.1 s, a few seconds after a quiet time, at most 30 s). 422: no route. */
    suspend fun directions(req: DirectionsRequest): DirectionsResponse =
        fetch(url("directions"), "POST", req.json().toRequestBody(JSON), directionsClient)

    suspend fun closures(bbox: Bbox, limit: Int = 1000): ClosuresResponse = get(
        url("closures").newBuilder().addQueryParameter("bbox", bbox.toParam()).addQueryParameter("limit", limit.toString()).build(),
    )

    // ---- addresses (never logged or sent elsewhere)

    /** Addresses for [q] as typed (the last word may be unfinished); [near]: the middle of the map. */
    suspend fun geocode(q: String, near: LatLon?, limit: Int = 5): GeocodeResponse = get(
        url("geocode").newBuilder().addQueryParameter("q", q.take(200)).addQueryParameter("limit", limit.toString()).apply {
            near?.let { addQueryParameter("lat", String.format(Locale.ROOT, "%.4f", it.lat)); addQueryParameter("lon", String.format(Locale.ROOT, "%.4f", it.lon)) }
        }.build(),
    )

    /** The address of a spot, or null when there is none within 3 km. */
    suspend fun reverse(lat: Double, lon: Double): AddressResult? =
        get<ReverseResponse>(url("reverse").newBuilder().addQueryParameter("lat", coord(lat)).addQueryParameter("lon", coord(lon)).build()).result

    // ---- public transit

    suspend fun transitInfo(): TransitInfo = get(url("transit"))

    /** What moves in view ([bbox] null: stop, answered with 204 and null here). [feeds]: those open on screen. */
    suspend fun transitView(client: String, bbox: Bbox?, zoom: Double, feeds: List<String> = emptyList()): TransitView? {
        val body = kotlinx.serialization.json.buildJsonObject {
            put("client", kotlinx.serialization.json.JsonPrimitive(client))
            if (bbox == null) {
                put("bbox", kotlinx.serialization.json.JsonNull)
            } else {
                put("bbox", kotlinx.serialization.json.JsonArray(listOf(bbox.minLon, bbox.minLat, bbox.maxLon, bbox.maxLat).map { kotlinx.serialization.json.JsonPrimitive(it) }))
                put("zoom", kotlinx.serialization.json.JsonPrimitive(Math.round(zoom * 100) / 100.0))
                put("feeds", kotlinx.serialization.json.JsonArray(feeds.take(10).map { kotlinx.serialization.json.JsonPrimitive(it) }))
                // Estimated places too: the app draws them dashed and says so.
                put("estimated", kotlinx.serialization.json.JsonPrimitive(true))
            }
        }.toString().toRequestBody(JSON)
        if (bbox == null) {
            noContent(url("transit", "view"), "POST", body)
            return null
        }
        return fetch(url("transit", "view"), "POST", body)
    }

    /** Lines that fit a text (a number, a name, an agency with either). */
    suspend fun transitSearch(q: String, near: LatLon?, limit: Int = 8): TransitSearchResponse = get(
        url("transit", "search").newBuilder().addQueryParameter("q", q.trim().take(200)).addQueryParameter("limit", limit.toString()).apply {
            near?.let { addQueryParameter("lat", String.format(Locale.ROOT, "%.4f", it.lat)); addQueryParameter("lon", String.format(Locale.ROOT, "%.4f", it.lon)) }
        }.build(),
    )

    suspend fun transitStop(feed: String, stop: String, limit: Int = 30): StopDetails = get(
        url("transit", "stop").newBuilder().addQueryParameter("feed", feed).addQueryParameter("stop", stop).addQueryParameter("limit", limit.toString()).build(),
    )

    suspend fun transitRoute(feed: String, route: String): RouteDetails =
        get(url("transit", "route").newBuilder().addQueryParameter("feed", feed).addQueryParameter("route", route).build())

    suspend fun transitTrip(feed: String, trip: String, date: String?, start: String?): TripDetails = get(
        url("transit", "trip").newBuilder().addQueryParameter("feed", feed).addQueryParameter("trip", trip).apply {
            date?.let { addQueryParameter("date", it) }
            start?.let { addQueryParameter("start", it) }
        }.build(),
    )

    // ---- bike lanes and shared bikes

    suspend fun bikeLanes(): BikeLanesInfo = get(url("bike-lanes"))

    /**
     * Tells the server what this client shows ([bbox] null: nothing any more, answered with
     * 204 and null here).
     */
    suspend fun mobilityView(client: String, bbox: Bbox?, zoom: Double): MobilityView? {
        val body = kotlinx.serialization.json.buildJsonObject {
            put("client", kotlinx.serialization.json.JsonPrimitive(client))
            if (bbox == null) {
                put("bbox", kotlinx.serialization.json.JsonNull)
            } else {
                put("bbox", kotlinx.serialization.json.JsonArray(listOf(bbox.minLon, bbox.minLat, bbox.maxLon, bbox.maxLat).map { kotlinx.serialization.json.JsonPrimitive(it) }))
                put("zoom", kotlinx.serialization.json.JsonPrimitive(Math.round(zoom * 100) / 100.0))
            }
        }.toString().toRequestBody(JSON)
        if (bbox == null) {
            noContent(url("shared-mobility", "view"), "POST", body)
            return null
        }
        return fetch(url("shared-mobility", "view"), "POST", body)
    }

    suspend fun mobilityDetails(system: String, station: String?, vehicle: String?): MobilityDetails = get(
        url("shared-mobility", "details").newBuilder().addQueryParameter("system", system).apply {
            if (station != null) addQueryParameter("station", station) else if (vehicle != null) addQueryParameter("vehicle", vehicle)
        }.build(),
    )

    // ---- the user's own lists (private: never logged)

    /** Everything on every list; 404 means the server is older than lists. */
    suspend fun lists(): ListsResponse = get(url("lists"))

    suspend fun createList(name: String, icon: String?): SavedList =
        fetch(url("lists"), "POST", json(NewList.serializer(), NewList(name.trim(), icon?.trim())))

    suspend fun editList(id: Long, patch: ListPatch) = noContent(url("lists", id.toString()), "PATCH", json(ListPatch.serializer(), patch))

    suspend fun deleteList(id: Long) = noContent(url("lists", id.toString()), "DELETE")

    suspend fun addItem(listId: Long, item: NewItem): ListItem =
        fetch(url("lists", listId.toString(), "items"), "POST", json(NewItem.serializer(), item))

    suspend fun editItem(id: Long, patch: ItemPatch): ListItem = fetch(url("list-items", id.toString()), "PATCH", json(ItemPatch.serializer(), patch))

    suspend fun deleteItem(id: Long) = noContent(url("list-items", id.toString()), "DELETE")

    // ---- notes, photos and videos

    suspend fun placeContributions(placeId: Long): Contributions = get(url("places", placeId.toString(), "contributions"))

    suspend fun contributionsInBbox(bbox: Bbox): List<ContributionPlace> = get<ContributionPlacesResponse>(
        url("contributions", "in-bbox").newBuilder().addQueryParameter("bbox", bbox.toParam()).build(),
    ).places

    suspend fun createNote(placeId: Long, text: String, visibility: String): Note =
        fetch(url("places", placeId.toString(), "notes"), "POST", json(NoteRequest.serializer(), NoteRequest(text, visibility)))

    suspend fun updateNote(id: Long, text: String? = null, visibility: String? = null): Note =
        fetch(url("notes", id.toString()), "PATCH", json(NotePatch.serializer(), NotePatch(text, visibility)))

    suspend fun deleteNote(id: Long) = noContent(url("notes", id.toString()), "DELETE")

    suspend fun deleteMedia(id: String) = noContent(url("media", id), "DELETE")

    /** The URL of a photo or video (or its preview); load it with [authorization] as the Authorization header. */
    fun mediaUrl(id: String, thumb: Boolean = false): String =
        (if (thumb) url("media", id, "thumb") else url("media", id)).toString()

    /** The header value for media requests to this server. Never put the token in a URL. */
    val authorization: String get() = "Bearer $token"

    /** True for URLs on this server, the only ones that may get [authorization]. */
    fun isOwnUrl(u: String): Boolean {
        val x = u.toHttpUrlOrNull() ?: return false
        return x.scheme == base.scheme && x.host == base.host && x.port == base.port
    }

    suspend fun putThumb(mediaId: String, jpeg: ByteArray): Media =
        fetch(url("media", mediaId, "thumb"), "PUT", jpeg.toRequestBody("image/jpeg".toMediaType()), uploadClient)

    suspend fun createUpload(placeId: Long, size: Long, visibility: String, noteId: Long?): Upload =
        fetch(url("places", placeId.toString(), "uploads"), "POST", json(UploadRequest.serializer(), UploadRequest(size, visibility, noteId)))

    /** One piece: the bytes from [offset] on. Answers the upload with its new offset. */
    suspend fun putChunk(uploadId: String, offset: Long, bytes: ByteArray): Upload = fetch(
        url("uploads", uploadId).newBuilder().addQueryParameter("offset", offset.toString()).build(),
        "PUT", bytes.toRequestBody("application/octet-stream".toMediaType()), uploadClient,
    )

    suspend fun uploadStatus(uploadId: String): Upload = get(url("uploads", uploadId))

    /** The server checks and cleans the file (allow a minute); safe to repeat. */
    suspend fun finishUpload(uploadId: String): Media =
        fetch(url("uploads", uploadId, "finish"), "POST", ByteArray(0).toRequestBody(null), uploadClient)

    suspend fun cancelUpload(uploadId: String) = noContent(url("uploads", uploadId), "DELETE")

    private suspend fun noContent(u: HttpUrl, method: String, body: RequestBody? = null) {
        call(u, method, body).readOffMain { }
    }

    private fun <T> json(serializer: kotlinx.serialization.KSerializer<T>, value: T) =
        ApiJson.encodeToString(serializer, value).toRequestBody(JSON)

    private val directionsClient by lazy { http.newBuilder().readTimeout(40, TimeUnit.SECONDS).build() }
    private val uploadClient by lazy { http.newBuilder().readTimeout(120, TimeUnit.SECONDS).writeTimeout(120, TimeUnit.SECONDS).build() }
    /** A place nobody here looked for before can take about 20 s. */
    private val liveClient by lazy { http.newBuilder().readTimeout(45, TimeUnit.SECONDS).build() }
    private val eventsClient by lazy { http.newBuilder().readTimeout(60, TimeUnit.SECONDS).build() }
    private val streamClient by lazy { http.newBuilder().readTimeout(60, TimeUnit.SECONDS).build() }

    /**
     * Downloads the APK named in `config.app` to [dest] and checks it against [release]'s sha256.
     * The path must stay on this server, so the token never goes anywhere else.
     */
    suspend fun downloadApk(release: AppRelease, dest: File, onProgress: (Float) -> Unit = {}) {
        val target = base.resolve(release.downloadPath)
        if (target == null || target.scheme != base.scheme || target.host != base.host || target.port != base.port) {
            throw ApiException.Integrity("The update is not hosted on this server.")
        }
        val response = call(target)
        response.readOffMain { r ->
            val body = r.body ?: throw ApiException.BadResponse(IOException("empty body"))
            val total = body.contentLength().takeIf { it > 0 } ?: release.size
            val digest = MessageDigest.getInstance("SHA-256")
            val tmp = File(dest.parentFile, dest.name + ".part")
            try {
                body.byteStream().use { input ->
                    tmp.outputStream().use { out ->
                        val buf = ByteArray(64 * 1024)
                        var done = 0L
                        var lastPercent = -1
                        while (true) {
                            val n = input.read(buf)
                            if (n < 0) break
                            done += n
                            // Never more than the release says: a server can't fill the phone.
                            if (release.size > 0 && done > release.size) throw ApiException.Integrity("The update is bigger than the server said.")
                            out.write(buf, 0, n)
                            digest.update(buf, 0, n)
                            val percent = if (total > 0) (done * 100 / total).toInt().coerceIn(0, 100) else 0
                            if (percent != lastPercent) {
                                lastPercent = percent
                                onProgress(percent / 100f)
                            }
                        }
                    }
                }
            } catch (e: IOException) {
                tmp.delete()
                throw ApiException.Offline(e)
            } catch (e: ApiException) {
                tmp.delete()
                throw e
            }
            val actual = digest.digest().toHex()
            if (!actual.equals(release.sha256.trim(), ignoreCase = true)) {
                tmp.delete()
                throw ApiException.Integrity("The downloaded update does not match the server's checksum.")
            }
            if (!tmp.renameTo(dest)) {
                tmp.delete()
                throw ApiException.Integrity("Could not save the update.")
            }
        }
    }

    private fun url(vararg segments: String): HttpUrl =
        base.newBuilder().addPathSegments("api/v1").apply { segments.forEach { addPathSegment(it) } }.build()

    private suspend inline fun <reified T> get(url: HttpUrl): T = fetch(url)

    private suspend inline fun <reified T> fetch(
        url: HttpUrl,
        method: String = "GET",
        body: RequestBody? = null,
        client: OkHttpClient = http,
    ): T {
        val response = call(url, method, body, client)
        val text = try {
            response.readOffMain { it.body?.string().orEmpty() }
        } catch (e: IOException) {
            throw ApiException.Offline(e)
        }
        return withContext(Dispatchers.Default) {
            val body = text
            try {
                ApiJson.decodeFromString<T>(body)
            } catch (e: SerializationException) {
                throw ApiException.BadResponse(e)
            } catch (e: IllegalArgumentException) {
                throw ApiException.BadResponse(e)
            }
        }
    }

    /** Runs the request; returns the response only when it is a 2xx, else throws [ApiException]. */
    private suspend fun call(
        url: HttpUrl,
        method: String = "GET",
        body: RequestBody? = null,
        client: OkHttpClient = http,
        started: (Call) -> Unit = {},
    ): Response {
        val request = Request.Builder()
            .url(url)
            .method(method, body)
            .header("Authorization", "Bearer $token")
            .header("User-Agent", userAgent)
            .build()
        val response = try {
            client.newCall(request).also(started).await()
        } catch (e: IOException) {
            throw ApiException.Offline(e)
        }
        if (response.isSuccessful) return response
        // Error bodies are read off the main thread too (Android forbids network reads on it).
        val raw = response.readOffMain { r -> runCatching { r.body?.string() }.getOrNull() }
        val message = errorMessage(raw) ?: "HTTP ${response.code}"
        val retryAfter = response.header("Retry-After")?.trim()?.toIntOrNull()
        throw when (response.code) {
            401 -> ApiException.Unauthorized()
            404 -> ApiException.NotFound(message)
            429 -> ApiException.RateLimited(retryAfter)
            400 -> ApiException.BadRequest(message)
            409 -> ApiException.Conflict(message, raw)
            503 -> ApiException.Unavailable(message, retryAfter)
            else -> ApiException.Http(response.code, message)
        }
    }

    private fun errorMessage(body: String?): String? = body?.let {
        runCatching { ApiJson.parseToJsonElement(it).jsonObject["error"]?.jsonPrimitive?.content }.getOrNull()
    }

    companion object {
        private val JSON = "application/json; charset=utf-8".toMediaType()
        const val MIN_BACKOFF_MS = 1_000L
        const val MAX_BACKOFF_MS = 60_000L

        fun coord(v: Double): String = String.format(Locale.ROOT, "%.6f", v)
    }
}

internal fun ByteArray.toHex(): String = joinToString("") { "%02x".format(it) }

/** OkHttp's async call as a suspending one; cancelling the coroutine cancels the request. */
/**
 * Closes a response on an IO thread, never the caller's: closing an unread body reads from the
 * socket, which Android forbids on the main thread. Nothing it throws goes anywhere.
 */
internal fun closeOffMain(response: Response) {
    closing.launch { runCatching { response.close() } }
}

private val closing = CoroutineScope(SupervisorJob() + Dispatchers.IO)

/**
 * Runs [block] with the response on an IO thread and closes it there; also closed (off the
 * caller's thread) when the coroutine is cancelled before the block gets to run.
 */
private suspend fun <T> Response.readOffMain(block: (Response) -> T): T = try {
    withContext(Dispatchers.IO) { use(block) }
} catch (e: CancellationException) {
    closeOffMain(this)
    throw e
}

internal suspend fun Call.await(): Response = suspendCancellableCoroutine { cont ->
    cont.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onResponse(call: Call, response: Response) {
            // Cancelled between the answer and the resume: this runs on the caller's thread (main).
            cont.resume(response) { _ -> closeOffMain(response) }
        }
        override fun onFailure(call: Call, e: IOException) {
            if (!cont.isCancelled) cont.resumeWithException(e)
        }
    })
}

/** One answer of `/sync`: the changes, where to go on, and whether there is more. */
class SyncPage(val lines: List<SyncLine>, val after: String, val more: Boolean)

/** An answer of `/sync` without its last line: drop it and ask again. */
class SyncBrokenOff : Exception("The answer broke off.")
