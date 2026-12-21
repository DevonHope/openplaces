package app.openplaces

import app.openplaces.data.ApiJson
import app.openplaces.data.MeshNode
import app.openplaces.data.MeshSpots
import app.openplaces.data.MeshText
import app.openplaces.data.OsmText
import app.openplaces.data.Place
import app.openplaces.data.PlaceMarkers
import app.openplaces.data.PlaceSummary
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.util.Locale

class MeshTest {
    private fun node(id: String, lat: Double, lon: Double, name: String = "Node $id", short: String = "N$id", kind: String = "client", status: String = "online") =
        MeshNode(id, name, short, lat, lon, kind, status, "2026-12-21T17:30:00Z")

    @Test fun nodesAtTheSamePositionShareAMarker() {
        val nodes = listOf(node("a1", 51.5, -0.1, kind = "router"), node("b2", 51.6, -0.2), node("c3", 51.5, -0.1), node("d4", 51.5, -0.1))
        val spots = MeshSpots.group(nodes)
        assertEquals(listOf(listOf("a1", "c3", "d4"), listOf("b2")), spots.map { s -> s.map { it.id } })
        val props = Json.parseToJsonElement(MeshSpots.geoJson(spots, listOf(0, 1))).jsonObject["features"]!!.jsonArray
            .map { it.jsonObject["properties"]!!.jsonObject }
        assertEquals("Na1 +2", props[0]["short"]!!.jsonPrimitive.content)
        assertEquals("Node a1 +2", props[0]["long"]!!.jsonPrimitive.content)
        assertEquals("router", props[0]["kind"]!!.jsonPrimitive.content)
        assertEquals("Nb2", props[1]["short"]!!.jsonPrimitive.content)
        assertEquals(listOf(0, 1), props.map { it["spot"]!!.jsonPrimitive.int })
    }

    @Test fun earlierSpotsWinWhereMarkersWouldOverlap() {
        val points = listOf(0f to 0f, 10f to 10f, 40f to 0f, 41f to 29f, 100f to 100f)
        assertEquals(listOf(0, 2, 4), MeshSpots.thin(points, spacing = 30f))
        assertEquals(listOf(0, 1, 2, 3, 4), MeshSpots.thin(points, spacing = 5f))
    }

    @Test fun labelsDropEmojiAndFallBackToTheId() {
        assertEquals("Hill Top", MeshSpots.label("\uD83C\uDFD4\uFE0F Hill Top \uD83D\uDCE1", "a1b2c3d4"))
        assertEquals("c3d4", MeshSpots.label("\uD83D\uDE00\u200D\uD83D\uDE00", "a1b2c3d4"))
        assertEquals("c3d4", MeshSpots.label("  ", "a1b2c3d4"))
        assertEquals("Café ü", MeshSpots.label("Café ü", "a1b2c3d4"))
        assertEquals("Hill", MeshSpots.label("\uD83C\uDDEC\uD83C\uDDE7Hill", "a1b2c3d4")) // a flag
    }

    @Test fun unknownStatusDrawsAsStale() {
        val props = Json.parseToJsonElement(MeshSpots.geoJson(listOf(listOf(node("a", 1.0, 2.0, status = "weird", kind = "other"))), listOf(0)))
            .jsonObject["features"]!!.jsonArray[0].jsonObject["properties"]!!.jsonObject
        assertEquals("stale", props["status"]!!.jsonPrimitive.content)
        assertEquals("client", props["kind"]!!.jsonPrimitive.content)
    }

    @Test fun precisionCircle() {
        val ring = MeshSpots.circle(51.5, -0.12, 2918.0)
        assertEquals(65, ring.size)
        assertEquals(ring.first().first, ring.last().first, 1e-9) // closed
        val north = ring[16] // a quarter of the way: straight north
        assertEquals(51.5 + 2918.0 / 111_320, north.second, 1e-6)
        val east = ring[0]
        assertEquals(-0.12 + 2918.0 / 111_320 / Math.cos(Math.toRadians(51.5)), east.first, 1e-6)
    }

    @Test fun words() {
        val now = Instant.parse("2026-12-21T19:05:00Z")
        assertEquals("just now", MeshText.ago("2026-12-21T19:04:40Z", now))
        assertEquals("35 min ago", MeshText.ago("2026-12-21T18:30:00Z", now))
        assertEquals("1 h 35 min ago", MeshText.ago("2026-12-21T17:30:00Z", now))
        assertEquals("unknown", MeshText.ago(null, now))
        assertEquals("1 d 0 h", MeshText.duration(86_400))
        assertEquals("2 h 5 min", MeshText.duration(7_500))
        assertEquals("Long fast", MeshText.words("LONG_FAST"))
        assertEquals("Router", MeshText.words("ROUTER"))
        val saved = Locale.getDefault()
        Locale.setDefault(Locale.UK)
        try {
            assertEquals("2.9 km", MeshText.metres(2918.0))
            assertEquals("730 m", MeshText.metres(730.0))
        } finally {
            Locale.setDefault(saved)
        }
    }

    @Test fun parsesNodeDetails() {
        val n = ApiJson.decodeFromString(app.openplaces.data.MeshNodeDetail.serializer(), Fixtures.read("mesh_node.json"))
        assertEquals("a1b2c3d4", n.id)
        assertEquals(2918.0, n.precisionMeters, 0.0)
        assertEquals(listOf("LongFast"), n.channels)
        assertEquals("via", n.links.single().direction)
        assertEquals(87, n.batteryLevel)
        assertNull(ApiJson.decodeFromString(app.openplaces.data.MeshNodeDetail.serializer(),
            """{"id":"x","lat":1,"lon":2,"precisionMeters":10,"hardware":null,"batteryLevel":null,"externalPower":true}""").batteryLevel)
    }
}

class OsmTest {
    @Test fun parsesOsmFieldsAndKeepsTheNewId() {
        val p = ApiJson.decodeFromString(Place.serializer(), Fixtures.read("place_osm.json"))
        assertEquals(1505L, p.prominence)
        assertEquals(listOf("google", "osm"), p.sources)
        assertEquals(1_000_000_000_492L, p.osmPlaceId)
        val osm = p.osm!!
        assertEquals("way/123", osm.id)
        assertEquals(listOf("website", "about.accessibility"), osm.filled)
        assertEquals("phone", osm.differs.single().field)
        assertEquals(12.0, osm.distance!!, 0.0)
        assertNull(osm.area)
        assertEquals(1_000_000_000_492L, p.summary().osmPlaceId)
        assertEquals(1505L, p.summary().rank)
    }

    @Test fun summaryWithoutProminenceRanksByReviews() {
        assertEquals(42L, PlaceSummary(1, "x", null, 0.0, 0.0, reviewCount = 42).rank)
        assertEquals(9000L, PlaceSummary(1, "x", null, 0.0, 0.0, reviewCount = 42, prominence = 9000).rank)
    }

    @Test fun replacedPlacesDropOut() {
        val osmOnly = PlaceSummary(1_000_000_000_492L, "Example Café", "Cafe", 0.0, 0.0, sources = listOf("osm"))
        val listed = PlaceSummary(17, "Example Café", "Cafe", 0.0, 0.0, sources = listOf("google", "osm"), osmPlaceId = 1_000_000_000_492L)
        val other = PlaceSummary(18, "Bakery", "Bakery", 0.0, 0.0)
        assertEquals(listOf(17L, 18L), PlaceMarkers.dropReplaced(listOf(osmOnly, listed, other)).map { it.id })
        assertEquals(listOf(1_000_000_000_492L, 18L), PlaceMarkers.dropReplaced(listOf(osmOnly, other)).map { it.id })
        assertEquals(listOf(17L), PlaceMarkers.shown(listOf(osmOnly), listed).map { it.id })
    }

    @Test fun wording() {
        assertEquals("\u2713 Confirmed by OpenStreetMap", OsmText.title(listOf("google", "osm")))
        assertEquals("From OpenStreetMap", OsmText.title(listOf("osm")))
        assertEquals("Added from there: website, accessibility, e-mail.", OsmText.filledLine(listOf("website", "about.accessibility", "emails")))
        assertNull(OsmText.filledLine(emptyList()))
        assertEquals("Wheelchair", OsmText.label("about.wheelchair"))
        val saved = Locale.getDefault()
        Locale.setDefault(Locale.UK)
        try {
            assertEquals("1.5 km\u00b2", OsmText.area(1_500_000.0))
            assertEquals("5.2 ha", OsmText.area(52_000.0))
            assertEquals("850 m\u00b2", OsmText.area(850.0))
        } finally {
            Locale.setDefault(saved)
        }
        assertTrue(OsmText.showsArea(1000.0))
        assertFalse(OsmText.showsArea(999.0))
        assertFalse(OsmText.showsArea(null))
    }

    @Test fun natureKindsFollowTheWebMap() {
        for (c in listOf("Creek", "Bay", "Island", "Woods", "Wetland", "Reservoir", "Recreation ground")) {
            assertEquals(c, "nature", PlaceMarkers.kindOf(c).id)
        }
        assertEquals("shop", PlaceMarkers.kindOf("Bayonet shop").id) // "bay" only as a whole word
    }
}
