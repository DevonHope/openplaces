package app.openplaces.data

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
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

    suspend fun inBbox(bbox: Bbox, category: String?, limit: Int = 500): PlacesResponse {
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
     * Downloads the APK named in `config.app` to [dest] and checks it against [release]'s sha256.
     * The path must stay on this server, so the token never goes anywhere else.
     */
    suspend fun downloadApk(release: AppRelease, dest: File, onProgress: (Float) -> Unit = {}) {
        val target = base.resolve(release.downloadPath)
        if (target == null || target.scheme != base.scheme || target.host != base.host || target.port != base.port) {
            throw ApiException.Integrity("The update is not hosted on this server.")
        }
        val response = call(target)
        withContext(Dispatchers.IO) { response.use { r ->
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
                            out.write(buf, 0, n)
                            digest.update(buf, 0, n)
                            done += n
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
        } }
    }

    private fun url(vararg segments: String): HttpUrl =
        base.newBuilder().addPathSegments("api/v1").apply { segments.forEach { addPathSegment(it) } }.build()

    private suspend inline fun <reified T> get(url: HttpUrl): T {
        val response = call(url)
        return withContext(Dispatchers.IO) {
            val body = try {
                response.use { it.body?.string().orEmpty() }
            } catch (e: IOException) {
                throw ApiException.Offline(e)
            }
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
    private suspend fun call(url: HttpUrl): Response {
        val request = Request.Builder()
            .url(url)
            .header("Authorization", "Bearer $token")
            .header("User-Agent", userAgent)
            .build()
        val response = try {
            http.newCall(request).await()
        } catch (e: IOException) {
            throw ApiException.Offline(e)
        }
        if (response.isSuccessful) return response
        // Error bodies are read off the main thread too (Android forbids network reads on it).
        val message = withContext(Dispatchers.IO) {
            response.use { r -> errorMessage(runCatching { r.body?.string() }.getOrNull()) }
        } ?: "HTTP ${response.code}"
        throw when (response.code) {
            401 -> ApiException.Unauthorized()
            404 -> ApiException.NotFound(message)
            429 -> ApiException.RateLimited(response.header("Retry-After")?.trim()?.toIntOrNull())
            400 -> ApiException.BadRequest(message)
            else -> ApiException.Http(response.code, message)
        }
    }

    private fun errorMessage(body: String?): String? = body?.let {
        runCatching { ApiJson.parseToJsonElement(it).jsonObject["error"]?.jsonPrimitive?.content }.getOrNull()
    }

    companion object {
        fun coord(v: Double): String = String.format(Locale.ROOT, "%.6f", v)
    }
}

internal fun ByteArray.toHex(): String = joinToString("") { "%02x".format(it) }

/** OkHttp's async call as a suspending one; cancelling the coroutine cancels the request. */
private suspend fun Call.await(): Response = suspendCancellableCoroutine { cont ->
    cont.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onResponse(call: Call, response: Response) {
            cont.resume(response) { _ -> response.close() }
        }
        override fun onFailure(call: Call, e: IOException) {
            if (!cont.isCancelled) cont.resumeWithException(e)
        }
    })
}
