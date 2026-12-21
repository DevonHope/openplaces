package app.openplaces

import app.openplaces.data.BaseMaps
import app.openplaces.data.PlaceMarkers
import app.openplaces.data.PlaceSummary
import app.openplaces.data.TapSelection
import app.openplaces.data.TapSelection.Hit
import app.openplaces.data.TapSelection.Result
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class PlaceMarkersTest {
    private fun kind(category: String?) = PlaceMarkers.kindOf(category).id

    @Test fun kindsMatchTheWebMap() {
        assertEquals("food", kind("Cafe"))
        assertEquals("food", kind("Coffee shop")) // food is checked before shop
        assertEquals("food", kind("Café"))
        assertEquals("food", kind("Ice cream shop"))
        assertEquals("food", kind("Wine bar"))
        assertEquals("shop", kind("Barber shop")) // "bar" only as a whole word
        assertEquals("shop", kind("Grocery store"))
        assertEquals("health", kind("Dentist"))
        assertEquals("health", kind("Veterinarian"))
        assertEquals("nature", kind("Park"))
        assertEquals("travel", kind("Parking lot")) // "park" only as a whole word
        assertEquals("travel", kind("Gas station"))
        assertEquals("culture", kind("Art gallery"))
        assertEquals("public", kind("Bank"))
        assertEquals("public", kind("Post office"))
        assertEquals("other", kind("Laundromat"))
        assertEquals("other", kind(null))
        assertEquals("other", kind(""))
        assertSame(PlaceMarkers.KINDS.last(), PlaceMarkers.kindOf("Laundromat"))
    }

    private fun p(id: Long, category: String? = "Cafe") = PlaceSummary(id, "Place $id", category, 51.5 + id * 1e-4, -0.12)

    @Test fun geoJsonCarriesRankInTheServersOrder() {
        val places = listOf(p(30), p(10, "Park"), p(20, null))
        val features = Json.parseToJsonElement(PlaceMarkers.geoJson(places)).jsonObject["features"]!!.jsonArray
        val props = features.map { it.jsonObject["properties"]!!.jsonObject }
        assertEquals(listOf(30L, 10L, 20L), props.map { it["id"]!!.jsonPrimitive.long })
        assertEquals(listOf(0, 1, 2), props.map { it["rank"]!!.jsonPrimitive.int })
        assertEquals(listOf("food", "nature", "other"), props.map { it["kind"]!!.jsonPrimitive.content })
        assertEquals("Place 30", props[0]["name"]!!.jsonPrimitive.content)
        val coords = features[0].jsonObject["geometry"]!!.jsonObject["coordinates"]!!.jsonArray.map { it.jsonPrimitive.content.toDouble() }
        assertEquals(listOf(-0.12, 51.503), coords)
        assertEquals("""{"type":"FeatureCollection","features":[]}""", PlaceMarkers.geoJson(emptyList()))
    }

    @Test fun selectedPlaceIsAddedLastWhenNotLoaded() {
        val loaded = listOf(p(1), p(2))
        assertEquals(listOf(1L, 2L), PlaceMarkers.shown(loaded, p(2)).map { it.id })
        assertEquals(listOf(1L, 2L, 9L), PlaceMarkers.shown(loaded, p(9)).map { it.id })
        assertEquals(listOf(1L, 2L), PlaceMarkers.shown(loaded, null).map { it.id })
    }

    @Test fun labelFontPrefersUpright() {
        assertEquals(
            listOf("Noto Sans Regular"),
            PlaceMarkers.pickFont(listOf(listOf("Noto Sans Italic"), listOf("Noto Sans Regular"), listOf("Noto Sans Bold"))),
        )
        assertEquals(listOf("Noto Sans Italic"), PlaceMarkers.pickFont(listOf(emptyList(), listOf("Noto Sans Italic"))))
        assertEquals(listOf("Open Sans Oblique"), PlaceMarkers.pickFont(listOf(listOf("Open Sans Oblique"))))
        assertEquals(listOf("Noto Sans Regular"), PlaceMarkers.pickFont(emptyList()))
    }

    @Test fun baseMapPoisAreHiddenButTransitStays() {
        assertTrue(PlaceMarkers.hidesBaseLayer("poi", "poi_r1"))
        assertTrue(PlaceMarkers.hidesBaseLayer("poi", "poi-level-2"))
        assertFalse(PlaceMarkers.hidesBaseLayer("poi", "poi_transit"))
        assertFalse(PlaceMarkers.hidesBaseLayer("transportation_name", "road_label"))
        assertFalse(PlaceMarkers.hidesBaseLayer(null, "background"))
    }
}

class TapSelectionTest {
    @Test fun nothingUnderTheFinger() {
        assertEquals(Result.Nothing, TapSelection.choose(emptyList(), samePlacePx = 20f))
    }

    @Test fun nearestOpensWhenTheOthersAreClearlyFurther() {
        val hits = listOf(Hit(1, 40f), Hit(2, 5f), Hit(3, 60f))
        assertEquals(Result.Open(2), TapSelection.choose(hits, samePlacePx = 20f))
    }

    @Test fun severalOnOneSpotAskNearestFirst() {
        val hits = listOf(Hit(1, 12f), Hit(2, 3f), Hit(3, 10f), Hit(4, 70f))
        assertEquals(Result.Choose(listOf(2, 3, 1)), TapSelection.choose(hits, samePlacePx = 20f))
    }

    @Test fun aPlaceFoundInTwoLayersCountsOnce() {
        // The same place in the named layer and the every-place layer, plus the highlight.
        val hits = listOf(Hit(7, 9f), Hit(7, 4f), Hit(7, 4f))
        assertEquals(Result.Open(7), TapSelection.choose(hits, samePlacePx = 20f))
    }

    @Test fun distance() {
        assertEquals(5f, TapSelection.distance(0f, 0f, 3f, 4f), 0f)
    }
}

class BaseMapsTest {
    private val ofm = "https://tiles.openfreemap.org/styles/liberty"

    @Test fun offersPlainAndDarkWithAnOpenFreeMapStyle() {
        val opts = BaseMaps.options(ofm)
        assertEquals(listOf(BaseMaps.Id.PLAIN, BaseMaps.Id.DETAILED, BaseMaps.Id.DARK), opts.map { it.id })
        assertEquals("https://tiles.openfreemap.org/styles/positron", opts[0].url)
        assertEquals(ofm, opts[1].url)
        assertEquals("https://tiles.openfreemap.org/styles/dark", opts[2].url)
    }

    @Test fun onlyTheServersStyleElsewhere() {
        for (url in listOf("https://tiles.example.org/styles/liberty", "https://maps.example.com/style.json", "not a url", "https://tiles.openfreemap.org/other.json")) {
            val opts = BaseMaps.options(url)
            assertEquals(url, listOf(BaseMaps.Id.DETAILED), opts.map { it.id })
            assertEquals(url, opts.single().url)
        }
    }

    @Test fun resolveFallsBackToDetailed() {
        assertEquals("https://tiles.openfreemap.org/styles/dark", BaseMaps.resolve(ofm, BaseMaps.Id.DARK).url)
        assertEquals("https://maps.example.com/style.json", BaseMaps.resolve("https://maps.example.com/style.json", BaseMaps.Id.DARK).url)
        assertEquals(ofm, BaseMaps.resolve(ofm, null).url)
    }

    @Test fun offlineUsesASavedStyle() {
        val plain = "https://tiles.openfreemap.org/styles/positron"
        val dark = "https://tiles.openfreemap.org/styles/dark"
        assertEquals(plain, BaseMaps.offlineStyle(plain, listOf(dark, plain)))
        assertEquals(dark, BaseMaps.offlineStyle(ofm, listOf(dark, plain)))
        assertEquals(ofm, BaseMaps.offlineStyle(ofm, listOf(null)))
        assertEquals(ofm, BaseMaps.offlineStyle(ofm, emptyList()))
    }
}
