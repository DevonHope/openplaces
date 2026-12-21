package app.openplaces

import app.openplaces.data.ConnectLink
import app.openplaces.data.DeviceToken
import app.openplaces.data.ServerUrl
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ServerUrlTest {
    private fun ok(input: String) = ServerUrl.normalize(input).getOrThrow()
    private fun bad(input: String) = assertTrue("$input should be refused", ServerUrl.normalize(input).isFailure)

    @Test fun normalizesHttpsUrls() {
        assertEquals("https://maps.example.org", ok("https://maps.example.org"))
        assertEquals("https://maps.example.org", ok("  https://maps.example.org/  "))
        assertEquals("https://maps.example.org", ok("https://maps.example.org/api/v1"))
        assertEquals("https://maps.example.org", ok("https://maps.example.org/api/v1/"))
        assertEquals("https://maps.example.org", ok("maps.example.org"))
        assertEquals("https://maps.example.org", ok("HTTPS://Maps.Example.org"))
        assertEquals("https://maps.example.org:8443", ok("https://maps.example.org:8443/"))
        assertEquals("https://maps.example.org", ok("https://maps.example.org:443"))
        assertEquals("https://example.org/places", ok("https://example.org/places/"))
    }

    @Test fun plainHttpOnlyForDevelopmentHosts() {
        bad("http://maps.example.org")
        bad("http://192.0.2.10:8080")
        assertEquals("http://localhost:8080", ok("http://localhost:8080"))
        assertEquals("http://127.0.0.1:8080", ok("http://127.0.0.1:8080/"))
        assertEquals("http://10.0.2.2:8080", ok("http://10.0.2.2:8080"))
        assertEquals("http://10.0.2.2", ok("http://10.0.2.2"))
    }

    @Test fun refusesOddAddresses() {
        bad("")
        bad("   ")
        bad("ftp://maps.example.org")
        bad("https://user:pw@maps.example.org")
        bad("https://maps.example.org/?x=1")
        bad("https://maps.example.org/#frag")
        bad("javascript:alert(1)")
    }

    @Test fun tokenFormat() {
        assertTrue(DeviceToken.isValid(Fixtures.TOKEN))
        assertTrue(DeviceToken.isValid("op_" + "-_".repeat(21) + "a"))
        assertFalse(DeviceToken.isValid(""))
        assertFalse(DeviceToken.isValid("op_short"))
        assertFalse(DeviceToken.isValid(Fixtures.TOKEN + "x"))
        assertFalse(DeviceToken.isValid("xx_" + Fixtures.TOKEN.drop(3)))
        assertFalse(DeviceToken.isValid(Fixtures.TOKEN.dropLast(1) + "+"))
        assertFalse(DeviceToken.isValid(Fixtures.TOKEN.dropLast(1) + "="))
    }
}

class ConnectLinkTest {
    private val enc = "https%3A%2F%2Fmaps.example.org"

    @Test fun parsesPortalLink() {
        val s = ConnectLink.parse("openplaces://connect?server=$enc&token=${Fixtures.TOKEN}").getOrThrow()
        assertEquals("https://maps.example.org", s.serverUrl)
        assertEquals(Fixtures.TOKEN, s.token)
        assertEquals("maps.example.org", s.host)
    }

    @Test fun parameterOrderAndTrailingSlashDoNotMatter() {
        val s = ConnectLink.parse("openplaces://connect?token=${Fixtures.TOKEN}&server=https%3A%2F%2Fmaps.example.org%2F").getOrThrow()
        assertEquals("https://maps.example.org", s.serverUrl)
    }

    @Test fun acceptsUnencodedServer() {
        val s = ConnectLink.parse("openplaces://connect?server=https://maps.example.org&token=${Fixtures.TOKEN}").getOrThrow()
        assertEquals("https://maps.example.org", s.serverUrl)
    }

    @Test fun developmentServerOverHttp() {
        val s = ConnectLink.parse("openplaces://connect?server=http%3A%2F%2F10.0.2.2%3A8080&token=${Fixtures.TOKEN}").getOrThrow()
        assertEquals("http://10.0.2.2:8080", s.serverUrl)
    }

    @Test fun refusesBadLinks() {
        val bad = listOf(
            "openplaces://connect?server=http%3A%2F%2Fmaps.example.org&token=${Fixtures.TOKEN}",
            "openplaces://connect?server=$enc",
            "openplaces://connect?token=${Fixtures.TOKEN}",
            "openplaces://connect?server=$enc&token=op_short",
            "openplaces://other?server=$enc&token=${Fixtures.TOKEN}",
            "https://connect?server=$enc&token=${Fixtures.TOKEN}",
            "not a link",
        )
        for (link in bad) assertTrue("$link should be refused", ConnectLink.parse(link).isFailure)
    }
}
