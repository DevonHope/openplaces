package app.openplaces

import androidx.compose.ui.graphics.Color
import androidx.compose.material3.lightColorScheme
import app.openplaces.data.ApiJson
import app.openplaces.data.Appearance
import app.openplaces.data.LatLon
import app.openplaces.data.Look
import app.openplaces.data.LookTiles
import app.openplaces.data.Looks
import app.openplaces.data.PlaceSummary
import app.openplaces.data.PlaceViews
import app.openplaces.data.ServerConfig
import app.openplaces.ui.Palette
import app.openplaces.ui.linesAnchor
import app.openplaces.ui.palette
import app.openplaces.ui.scheme
import app.openplaces.ui.tileSet
import app.openplaces.ui.withHighContrast
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class LooksTest {
    /** With MapLibre's own class: its way to set four bounds never returned, and the app died. */
    @Test fun picturesWithBounds() {
        val t = tileSet(LookTiles("https://tiles.example.org/{z}/{x}/{y}", maxZoom = 21, bounds = listOf(-0.5, 51.25, 0.25, 51.75)))
        assertEquals(listOf(-0.5f, 51.25f, 0.25f, 51.75f), t.bounds!!.toList())
        assertEquals(21f, t.maxZoom)
        assertNull(tileSet(LookTiles("https://tiles.example.org/{z}/{x}/{y}")).bounds)
    }

    // As docs/API.md describes /config's looks (made-up tile hosts).
    private val config = ApiJson.decodeFromString(ServerConfig.serializer(), """{"mapStyleUrl": "https://tiles.example.org/styles/liberty", "looks": [
    {"id": "standard", "name": "Standard", "styleUrl": "https://tiles.example.org/styles/liberty", "dark": false},
    {"id": "light", "name": "Light", "styleUrl": "https://tiles.example.org/styles/positron", "dark": false},
    {"id": "dark", "name": "Dark", "styleUrl": "https://tiles.example.org/styles/dark", "dark": true},
    {"id": "terrain", "name": "Terrain", "styleUrl": "https://tiles.example.org/styles/liberty", "dark": false,
     "relief": {"tiles": "https://heights.example.org/{z}/{x}/{y}.webp", "tileSize": 512, "maxZoom": 12, "credit": "© Example Heights"}},
    {"id": "satellite", "name": "Satellite", "styleUrl": "https://tiles.example.org/styles/liberty", "dark": true,
     "imagery": [{"tiles": "https://photos.example.org/{z}/{y}/{x}.jpg", "tileSize": 256, "maxZoom": 14, "credit": "Example Imagery"},
                 {"tiles": "https://city.example.org/{z}/{x}/{y}.png", "maxZoom": 19, "bounds": [-0.2, 51.4, 0.0, 51.6], "credit": "Springfield aerial photos"}]}
  ]}""")
    private val looks = Looks.offered(config.looks, config.mapStyleUrl, "https://fallback.example.org/style")

    @Test fun parsesLooks() {
        assertEquals(listOf("standard", "light", "dark", "terrain", "satellite"), looks.map { it.id })
        val sat = looks.last()
        assertEquals(2, sat.imagery.size)
        assertEquals(listOf(-0.2, 51.4, 0.0, 51.6), sat.imagery[1].bounds)
        assertEquals(256, sat.imagery[1].tileSize) // left out: 256
        assertEquals(listOf("Example Imagery", "Springfield aerial photos"), sat.credits)
        assertEquals(512, looks[3].relief?.tileSize)
        assertEquals(listOf("© Example Heights"), looks[3].credits)
    }

    @Test fun automaticFollowsTheTheme() {
        assertEquals("standard", Looks.resolve(looks, Looks.AUTO, darkTheme = false).id)
        assertEquals("dark", Looks.resolve(looks, Looks.AUTO, darkTheme = true).id)
        assertEquals("satellite", Looks.resolve(looks, "satellite", darkTheme = false).id)
        // A look this server doesn't have counts as Automatic.
        assertEquals("dark", Looks.resolve(looks, "moon", darkTheme = true).id)
        val onlyStandard = listOf(looks.first())
        assertEquals("standard", Looks.resolve(onlyStandard, Looks.AUTO, darkTheme = true).id)
    }

    @Test fun aServerWithoutLooksOffersItsStyle() {
        val old = Looks.offered(emptyList(), "https://maps.example.com/style.json", "https://fallback.example.org/style")
        assertEquals(listOf(Look("standard", "Standard", "https://maps.example.com/style.json")), old)
        assertEquals("https://fallback.example.org/style", Looks.offered(emptyList(), null, "https://fallback.example.org/style").single().styleUrl)
    }

    @Test fun offlineKeepsTheSavedStyle() {
        val dark = looks[2]
        val sat = looks[4]
        assertSame(dark, Looks.offline(dark, looks, listOf("https://tiles.example.org/styles/dark")))
        assertSame(dark, Looks.offline(dark, looks, emptyList()))
        // Saved with the plain style: its look without pictures, not Terrain or Satellite.
        assertEquals("standard", Looks.offline(dark, looks, listOf("https://tiles.example.org/styles/liberty")).id)
        assertSame(sat, Looks.offline(sat, looks, listOf("https://tiles.example.org/styles/liberty")))
        assertEquals("saved", Looks.offline(dark, looks, listOf("https://other.example.org/style")).id)
        assertEquals("Light", Looks.nameOf(looks, "https://tiles.example.org/styles/positron"))
        assertNull(Looks.nameOf(looks, "https://other.example.org/style"))
    }

    @Test fun oldBaseMapChoices() {
        assertEquals("light", Looks.fromOldBaseMap("PLAIN"))
        assertEquals("standard", Looks.fromOldBaseMap("DETAILED"))
        assertEquals("dark", Looks.fromOldBaseMap("DARK"))
        assertNull(Looks.fromOldBaseMap(null))
    }
}

class AppearanceTest {
    @Test fun theme() {
        assertTrue(Appearance().dark(systemDark = true))
        assertFalse(Appearance().dark(systemDark = false))
        assertFalse(Appearance(theme = Appearance.ThemeMode.LIGHT).dark(systemDark = true))
        assertTrue(Appearance(theme = Appearance.ThemeMode.DARK).dark(systemDark = false))
    }

    @Test fun colourDefaultsToTheWallpaperWhereThereIsOne() {
        assertEquals(Appearance.Colour.WALLPAPER, Appearance().colourFor(wallpaperAvailable = true))
        assertEquals(Appearance.Colour.TEAL, Appearance().colourFor(wallpaperAvailable = false))
        assertEquals(Appearance.Colour.TEAL, Appearance(colour = Appearance.Colour.WALLPAPER).colourFor(false))
        assertEquals(Appearance.Colour.SUNSET, Appearance(colour = Appearance.Colour.SUNSET).colourFor(true))
        assertEquals(Appearance.Colour.entries.drop(1), Appearance.colours(false))
        assertEquals(Appearance.Colour.WALLPAPER, Appearance.colours(true).first())
    }

    @Test fun contrastStartsFromThePhone() {
        assertTrue(Appearance().contrast(deviceHigh = true))
        assertFalse(Appearance(highContrast = false).contrast(deviceHigh = true))
        assertTrue(Appearance(highContrast = true).contrast(deviceHigh = false))
        assertTrue(Appearance.deviceHigh(0.5f))
        assertFalse(Appearance.deviceHigh(0f))
    }

    @Test fun palettesAndContrast() {
        assertSame(Palette.TEAL, palette(Appearance.Colour.WALLPAPER))
        assertSame(Palette.VIOLET.darkContrast, Palette.VIOLET.scheme(night = true, highContrast = true))
        assertSame(Palette.BLUE.light, Palette.BLUE.scheme(night = false, highContrast = false))
        val s = lightColorScheme(onSurface = Color.Black, onSurfaceVariant = Color.Gray, outline = Color.LightGray)
        val high = s.withHighContrast()
        assertEquals(Color.Black, high.onSurfaceVariant)
        assertEquals(Color.Black, high.outline)
    }

    /** docs/DESIGN.md: text 4.5:1 in every theme, also the second line. */
    @Test fun textContrastInEveryPalette() {
        fun lum(c: Color): Double {
            fun ch(v: Float) = if (v <= 0.03928) v / 12.92 else Math.pow((v + 0.055) / 1.055, 2.4)
            return 0.2126 * ch(c.red) + 0.7152 * ch(c.green) + 0.0722 * ch(c.blue)
        }
        fun ratio(a: Color, b: Color): Double { val x = lum(a); val y = lum(b); return (maxOf(x, y) + 0.05) / (minOf(x, y) + 0.05) }
        for (p in Palette.entries) for (s in listOf(p.light, p.dark, p.lightContrast, p.darkContrast)) {
            for ((fg, bg) in listOf(s.onSurface to s.surface, s.onSurfaceVariant to s.surfaceContainerHigh, s.onPrimary to s.primary, s.primary to s.surface)) {
                assertTrue("${p.label}: ${ratio(fg, bg)}", ratio(fg, bg) >= 4.5)
            }
        }
    }
}

class PlaceViewsTest {
    private val places = listOf(
        PlaceSummary(1, "Example Café", "Cafe", 51.5010, -0.1270, rating = 4.6, reviewCount = 120),
        PlaceSummary(2, "Harbour Books", "Book store", 51.5100, -0.1300, rating = 4.6, reviewCount = 800),
        PlaceSummary(3, "Old Pier", "Park", 51.5001, -0.1276, prominence = 5000),
        PlaceSummary(4, "Corner Shop", "Grocery store", 51.5200, -0.1276, rating = 3.9, reviewCount = 40),
    )
    private val center = LatLon(51.5000, -0.1276)

    @Test fun sorts() {
        assertEquals(listOf(3L, 2L, 1L, 4L), PlaceViews.sort(places, PlaceViews.Sort.KNOWN, center).map { it.id })
        // Same rating: more reviews first; without a rating last.
        assertEquals(listOf(2L, 1L, 4L, 3L), PlaceViews.sort(places, PlaceViews.Sort.RATING, center).map { it.id })
        assertEquals(listOf(3L, 1L, 2L, 4L), PlaceViews.sort(places, PlaceViews.Sort.DISTANCE, center).map { it.id })
        assertEquals(listOf(4L, 1L, 2L, 3L), PlaceViews.sort(places, PlaceViews.Sort.DISTANCE, null).map { it.id }) // by name
    }

    @Test fun fourPlusCountsForMapAndList() {
        assertEquals(listOf(1L, 2L), PlaceViews.filter(places, fourPlus = true).map { it.id })
        assertEquals(listOf(1L, 2L, 4L), PlaceViews.filter(places, fourPlus = true, keep = 4).map { it.id }) // the open one stays
        assertEquals(places, PlaceViews.filter(places, fourPlus = false))
        assertEquals(listOf(2L, 1L), PlaceViews.rows(places, true, PlaceViews.Sort.RATING, center).map { it.id })
    }

    @Test fun storedChoices() {
        assertEquals(PlaceViews.View.SPLIT, PlaceViews.parse("SPLIT"))
        assertEquals(PlaceViews.View.MAP, PlaceViews.parse("nonsense"))
        assertEquals(PlaceViews.Sort.KNOWN, PlaceViews.parseSort(null))
    }

    @Test fun phonesOfferMapAndList() {
        assertEquals(listOf(PlaceViews.View.MAP, PlaceViews.View.LIST), PlaceViews.offered(wide = false))
        assertEquals(PlaceViews.View.entries, PlaceViews.offered(wide = true))
        // A split remembered on a tablet shows the map on a phone, and comes back on the tablet.
        assertEquals(PlaceViews.View.MAP, PlaceViews.shown(PlaceViews.View.SPLIT, wide = false))
        assertEquals(PlaceViews.View.SPLIT, PlaceViews.shown(PlaceViews.View.SPLIT, wide = true))
        assertEquals(PlaceViews.View.LIST, PlaceViews.shown(PlaceViews.View.LIST, wide = false))
    }

    @Test fun sortNamesMatchTheWebMap() {
        assertEquals(listOf("Best known", "Highest rated", "Nearest"), PlaceViews.Sort.entries.map { it.label })
    }
}

class LinesAnchorTest {
    @Test fun linesGoAboveTheLastRoadNotBelowTheFirstName() {
        // Like the dark style: names between roads, then buildings, then more names.
        val layers = listOf(
            "background" to false, "water" to false, "water-name" to true, "road" to false,
            "road-shield" to true, "building" to false, "road-label" to true, "place-label" to true,
        )
        assertEquals("road-label", linesAnchor(layers))
    }

    @Test fun onTopWhenNoNamesFollow() {
        assertNull(linesAnchor(listOf("background" to false, "label" to true, "road" to false)))
        assertNull(linesAnchor(emptyList()))
        assertEquals("label", linesAnchor(listOf("label" to true)))
    }
}
