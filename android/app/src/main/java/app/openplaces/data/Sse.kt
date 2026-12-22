package app.openplaces.data

/** One dispatched Server-Sent Event. */
data class SseEvent(val event: String, val data: String, val id: String?)

/**
 * A line-by-line Server-Sent Events parser (the WHATWG rules the API needs): `event:`,
 * multi-line `data:`, `id:`; `:` comment lines (the server's keepalives) are skipped; a blank
 * line dispatches. Feed it lines without their line ending.
 */
class SseParser {
    private var event: String? = null
    private val data = StringBuilder()
    private var hasData = false
    private var lastId: String? = null

    fun feed(line: String): SseEvent? {
        if (line.isEmpty()) return dispatch()
        if (line.startsWith(":")) return null
        val colon = line.indexOf(':')
        val field = if (colon < 0) line else line.substring(0, colon)
        var value = if (colon < 0) "" else line.substring(colon + 1)
        if (value.startsWith(" ")) value = value.substring(1)
        when (field) {
            "event" -> event = value
            "data" -> {
                if (hasData) data.append('\n')
                data.append(value)
                hasData = true
            }
            "id" -> if (!value.contains('\u0000')) lastId = value
            else -> Unit // "retry" and unknown fields: the client has its own backoff
        }
        return null
    }

    private fun dispatch(): SseEvent? {
        val result = if (hasData) SseEvent(event?.takeIf { it.isNotEmpty() } ?: "message", data.toString(), lastId) else null
        event = null
        data.setLength(0)
        hasData = false
        return result
    }
}

/** What `/events` tells the app, plus the connection's own ups and downs. */
sealed interface ServerEvent {
    data object Connected : ServerEvent
    /** The stream dropped; the next attempt is in [retryInMs]. */
    data class Disconnected(val retryInMs: Long) : ServerEvent
    data object Unauthorized : ServerEvent
    data class RegionUpdate(val region: Region) : ServerEvent
    data class Places(val bbox: Bbox) : ServerEvent
    /** Public transit in this client's view: `changed` means ask again; `feeds` names those with news. */
    data class Transit(val changed: Boolean, val feeds: Set<String>) : ServerEvent

    /** Road closures in that box began, ended or changed. */
    data class Closures(val bbox: Bbox) : ServerEvent
    /** Shared bikes in this client's view: `changed` means ask again; else only the times moved on. */
    data class Mobility(val changed: Boolean, val systems: Map<String, String>) : ServerEvent

    /** Notes, photos or videos on that place changed. */
    data class ContributionsChangedOn(val placeId: Long) : ServerEvent

    /** Something on the user's own lists changed, on any of their devices. */
    data object Lists : ServerEvent

    companion object {
        /** Maps a parsed event to what the app understands; unknown or unreadable ones are dropped. */
        fun from(e: SseEvent): ServerEvent? = runCatching {
            when (e.event) {
                "region" -> RegionUpdate(ApiJson.decodeFromString(Region.serializer(), e.data))
                "places" -> ApiJson.decodeFromString(PlacesChanged.serializer(), e.data).bbox
                    .takeIf { it.size == 4 }?.let { Places(Bbox(it[0], it[1], it[2], it[3])) }
                "transit" -> ApiJson.decodeFromString(TransitNews.serializer(), e.data).let { Transit(it.changed, it.feeds.orEmpty().keys) }
                "closures" -> ApiJson.decodeFromString(PlacesChanged.serializer(), e.data).bbox
                    .takeIf { it.size == 4 }?.let { Closures(Bbox(it[0], it[1], it[2], it[3])) }
                "shared-mobility" -> ApiJson.decodeFromString(MobilityNews.serializer(), e.data).let { Mobility(it.changed, it.systems.orEmpty()) }
                "lists" -> Lists
                "contributions" -> ContributionsChangedOn(ApiJson.decodeFromString(ContributionsChanged.serializer(), e.data).placeId)
                else -> null
            }
        }.getOrNull()
    }
}
