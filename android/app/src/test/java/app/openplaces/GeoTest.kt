package app.openplaces

import app.openplaces.data.Bbox
import app.openplaces.data.PlaceLinksText
import app.openplaces.data.PlaceSummary
import app.openplaces.data.PlacesGeoJson
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

class GeoTest {
    @Test fun bboxRoundsAndFormatsWithDotsInAnyLocale() {
        val saved = Locale.getDefault()
        try {
            Locale.setDefault(Locale.GERMANY)
            val b = Bbox.fromBounds(-0.12462541, 51.5007321, -0.1234567, 51.9)!!
            assertEquals("-0.124625,51.500732,-0.123457,51.900000", b.toParam())
        } finally {
            Locale.setDefault(saved)
        }
    }

    @Test fun apiLimitIsTwoDegrees() {
        assertTrue(Bbox.fromBounds(0.0, 0.0, 2.0, 2.0)!!.withinApiLimit())
        assertTrue(Bbox.fromBounds(10.0, 50.0, 11.9999999, 51.5)!!.withinApiLimit())
        assertFalse(Bbox.fromBounds(0.0, 0.0, 2.000002, 1.0)!!.withinApiLimit())
        assertFalse(Bbox.fromBounds(0.0, 0.0, 1.0, 2.1)!!.withinApiLimit())
        assertFalse(Bbox.fromBounds(0.0, 0.0, 0.0, 0.0)!!.withinApiLimit())
    }

    @Test fun clampsAndRejectsAntimeridian() {
        val world = Bbox.fromBounds(-200.0, -95.0, 200.0, 95.0)!!
        assertEquals(-180.0, world.minLon, 0.0)
        assertEquals(90.0, world.maxLat, 0.0)
        assertNull(Bbox.fromBounds(179.5, -18.0, -179.5, -17.0))
    }

    @Test fun geoJsonForTheClusteredSource() {
        val places = listOf(
            PlaceSummary(17, "Example \"Café\"", "Cafe", 51.5007321, -0.1246254),
            PlaceSummary(18, "Park", null, 1.0, 2.0),
        )
        val fc = Json.parseToJsonElement(PlacesGeoJson.build(places)).jsonObject
        assertEquals("FeatureCollection", fc["type"]!!.jsonPrimitive.content)
        val features = fc["features"]!!.jsonArray
        assertEquals(2, features.size)
        val first = features[0].jsonObject
        val coords = first["geometry"]!!.jsonObject["coordinates"]!!.jsonArray.map { it.jsonPrimitive.content.toDouble() }
        assertEquals(listOf(-0.1246254, 51.5007321), coords)
        assertEquals(17L, first["properties"]!!.jsonObject["id"]!!.jsonPrimitive.long)
        assertEquals("Example \"Café\"", first["properties"]!!.jsonObject["name"]!!.jsonPrimitive.content)
        assertEquals("""{"type":"FeatureCollection","features":[]}""", PlacesGeoJson.build(emptyList()))
    }

    @Test fun geoUriForNavigationApps() {
        assertEquals(
            "geo:51.5007321,-0.1246254?q=51.5007321,-0.1246254(Example%20Caf%C3%A9%20%26%20Co%20%28East%29)",
            PlaceLinksText.geoUri(51.5007321, -0.1246254, "Example Café & Co (East)"),
        )
        assertEquals("geo:0.0001000,1.0000000?q=0.0001000,1.0000000", PlaceLinksText.geoUri(0.0001, 1.0, null))
    }

    @Test fun shareText() {
        assertEquals(
            "Example Café\n12 Example Street\ngeo:1.0000000,2.0000000?q=1.0000000,2.0000000(Example%20Caf%C3%A9)",
            PlaceLinksText.shareText("Example Café", "12 Example Street", 1.0, 2.0),
        )
        assertEquals(
            "Park\ngeo:1.0000000,2.0000000?q=1.0000000,2.0000000(Park)",
            PlaceLinksText.shareText("Park", null, 1.0, 2.0),
        )
    }

    @Test fun onlyWebLinksAreOpened() {
        assertTrue(PlaceLinksText.isWebUrl("https://example.com/menu"))
        assertTrue(PlaceLinksText.isWebUrl("http://example.com"))
        assertFalse(PlaceLinksText.isWebUrl(null))
        assertFalse(PlaceLinksText.isWebUrl(""))
        assertFalse(PlaceLinksText.isWebUrl("https://"))
        assertFalse(PlaceLinksText.isWebUrl("javascript:alert(1)"))
        assertFalse(PlaceLinksText.isWebUrl("intent://scan#Intent;scheme=zxing;end"))
        assertFalse(PlaceLinksText.isWebUrl("file:///data/data/app.openplaces/shared_prefs/openplaces.xml"))
    }
}
