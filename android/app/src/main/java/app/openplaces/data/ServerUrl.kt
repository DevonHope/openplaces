package app.openplaces.data

import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import java.net.URI
import java.net.URLDecoder

/** Where the app's server lives and the device token for it. */
data class ServerSettings(val serverUrl: String, val token: String) {
    val host: String get() = serverUrl.toHttpUrlOrNull()?.host ?: serverUrl
}

/** What goes when the phone is connected again, to [next] after [previous]. */
data class ServerChange(
    /** Lists and queued uploads are a person's own: another server or token may be somebody else. */
    val forgetsPersonal: Boolean,
    /** Saved regions belong to the server they came from (place ids are per server). */
    val forgetsRegions: Boolean,
) {
    companion object {
        fun of(previous: ServerSettings?, next: ServerSettings) = ServerChange(
            forgetsPersonal = previous != next,
            forgetsRegions = previous != null && previous.serverUrl != next.serverUrl,
        )
    }
}

object ServerUrl {
    /** The only hosts allowed over plain http (development: the phone itself, or the
     *  emulator's alias for the computer it runs on). Matches network_security_config.xml. */
    val CLEARTEXT_HOSTS = setOf("localhost", "127.0.0.1", "10.0.2.2")

    /**
     * Checks what the user typed or a connect link carried and returns the base URL as the
     * API wants it: scheme + host (+ port, + path prefix), no trailing slash, no `/api/v1`.
     */
    fun normalize(input: String): Result<String> {
        var s = input.trim()
        if (s.isEmpty()) return fail("Enter the server address.")
        if (!s.contains("://")) s = "https://$s"
        val url = s.toHttpUrlOrNull() ?: return fail("That is not a web address.")
        if (url.username.isNotEmpty() || url.password.isNotEmpty()) return fail("The address must not contain a user name or password.")
        if (url.query != null || url.fragment != null) return fail("The address must not contain ? or #.")
        if (!url.isHttps && url.host !in CLEARTEXT_HOSTS) return fail("The server must use https://.")
        val path = url.encodedPath.trimEnd('/').removeSuffix("/api/v1").trimEnd('/')
        val origin = buildString {
            append(url.scheme).append("://")
            append(if (url.host.contains(':')) "[${url.host}]" else url.host)
            val defaultPort = if (url.isHttps) 443 else 80
            if (url.port != defaultPort) append(':').append(url.port)
        }
        return Result.success(origin + path)
    }

    private fun fail(msg: String) = Result.failure<String>(IllegalArgumentException(msg))
}

object DeviceToken {
    /** `op_` + 43 url-safe base64 characters (docs/API.md). */
    private val FORMAT = Regex("^op_[A-Za-z0-9_-]{43}$")

    fun isValid(token: String) = FORMAT.matches(token)
}

/** `openplaces://connect?server=<url-encoded base URL>&token=<token>` from the web portal. */
object ConnectLink {
    fun parse(link: String): Result<ServerSettings> {
        val uri = runCatching { URI(link.trim()) }.getOrNull()
            ?: return fail("The link is not readable.")
        if (!uri.scheme.equals("openplaces", ignoreCase = true) || !uri.host.equals("connect", ignoreCase = true)) {
            return fail("This is not an OpenPlaces connect link.")
        }
        val params = uri.rawQuery.orEmpty().split('&').filter { it.isNotEmpty() }.associate { pair ->
            val k = pair.substringBefore('=')
            val v = pair.substringAfter('=', "")
            decode(k) to decode(v)
        }
        val server = params["server"] ?: return fail("The link has no server address.")
        val token = params["token"]?.trim() ?: return fail("The link has no token.")
        val url = ServerUrl.normalize(server).getOrElse { return Result.failure(it) }
        if (!DeviceToken.isValid(token)) return fail("The link's token is not valid.")
        return Result.success(ServerSettings(url, token))
    }

    private fun decode(s: String) = URLDecoder.decode(s, Charsets.UTF_8.name())
    private fun fail(msg: String) = Result.failure<ServerSettings>(IllegalArgumentException(msg))
}
