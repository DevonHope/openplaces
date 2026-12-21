package app.openplaces

import app.openplaces.data.Bbox
import app.openplaces.data.ServerEvent
import app.openplaces.data.SseEvent
import app.openplaces.data.SseParser
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SseTest {
    private fun parse(text: String): List<SseEvent> {
        val p = SseParser()
        return text.split("\n").mapNotNull { p.feed(it.removeSuffix("\r")) }
    }

    private val regionJson = """{"id": 3, "name": "Old Town", "bbox": [-0.14, 51.49, -0.10, 51.52], "details": true,
        "status": "collecting", "searchesDone": 40, "searchesTotal": 230, "detailsDone": 0, "detailsTotal": 0,
        "placeCount": 812, "createdAt": "2026-12-21T17:30:00Z", "finishedAt": null}""".replace("\n", " ")

    @Test fun eventsKeepalivesAndMultiLineData() {
        val events = parse(
            """
            : keepalive

            event: region
            data: $regionJson

            :another keepalive
            event:places
            data:{"bbox":
            data: [-0.14, 51.49, -0.10, 51.52]}
            id: 42

            data: plain message

            event: region

            """.trimIndent(),
        )
        assertEquals(3, events.size)
        assertEquals("region", events[0].event)
        assertEquals(regionJson, events[0].data)
        assertEquals("places", events[1].event)
        assertEquals("{\"bbox\":\n[-0.14, 51.49, -0.10, 51.52]}", events[1].data)
        assertEquals("42", events[1].id)
        assertEquals("message", events[2].event)
        assertEquals("plain message", events[2].data)
    }

    @Test fun crlfAndEmptyData() {
        val events = parse("event: x\r\ndata\r\n\r\n")
        assertEquals(listOf(SseEvent("x", "", null)), events)
    }

    @Test fun onlyOneLeadingSpaceIsStripped() {
        assertEquals("  two", parse("data:   two\n\n").single().data)
    }

    @Test fun mapsToServerEvents() {
        val region = ServerEvent.from(SseEvent("region", regionJson, null)) as ServerEvent.RegionUpdate
        assertEquals(3L, region.region.id)
        assertEquals(230, region.region.searchesTotal)
        assertEquals(Bbox(-0.14, 51.49, -0.10, 51.52), region.region.box())
        assertNull(region.region.finishedAt)

        val places = ServerEvent.from(SseEvent("places", """{"bbox": [1.0, 2.0, 3.0, 4.0]}""", null))
        assertEquals(ServerEvent.Places(Bbox(1.0, 2.0, 3.0, 4.0)), places)

        assertNull(ServerEvent.from(SseEvent("message", "hello", null)))
        assertNull(ServerEvent.from(SseEvent("region", "{not json", null)))
        assertNull(ServerEvent.from(SseEvent("places", """{"bbox": [1.0]}""", null)))
        assertTrue(ServerEvent.from(SseEvent("future", "{}", null)) == null)
    }
}
