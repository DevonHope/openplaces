package app.openplaces

import app.openplaces.data.BaseMaps
import app.openplaces.data.TransitFeed
import app.openplaces.data.TransitText
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CreditsTest {
    @Test fun eachAgencyOnceWithoutFeedDescriptions() {
        val feeds = listOf(
            TransitFeed("a", "Example Regional Rail", licence = "https://example.org/rail"),
            TransitFeed("b", "Springfield Transit Commission (STC) (Static feed for beta realtime feed)", licence = "https://example.org/stc"),
            TransitFeed("c", "Airport Express (AX)"),
            TransitFeed("d", "Springfield Transit Commission (STC)", url = "https://example.org/other"),
            TransitFeed("e", "Lakeside Buses [beta]"),
            TransitFeed("f", "(only brackets)"),
        )
        assertEquals(
            listOf(
                "Example Regional Rail" to "https://example.org/rail",
                "Springfield Transit Commission" to "https://example.org/stc",
                "Airport Express" to null,
                "Lakeside Buses" to null,
                "(only brackets)" to null,
            ),
            TransitText.agencies(feeds),
        )
    }

    @Test fun darkOrLightBaseMap() {
        assertTrue(BaseMaps.isDark("https://tiles.openfreemap.org/styles/dark"))
        assertTrue(BaseMaps.isDark("https://tiles.example.org/styles/night-mode/style.json".replace("/style.json", "")))
        assertFalse(BaseMaps.isDark("https://tiles.openfreemap.org/styles/liberty"))
        assertFalse(BaseMaps.isDark("https://tiles.openfreemap.org/styles/positron"))
        // only the style's own name counts, not the host
        assertFalse(BaseMaps.isDark("https://darkmaps.example.org/styles/bright"))
    }
}
