package com.xdesk.mobile.data

import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ServerUrlTest {
    @Test fun cleartextRequiresTheSavedOriginAndBasePath() {
        val saved = "http://desk.example:8080/base"
        assertTrue(cleartextMatchesServer(saved, "$saved/api/health".toHttpUrl()))
        assertTrue(cleartextMatchesServer(saved, "$saved/ws".toHttpUrl()))
        for (url in listOf(
            "http://desk.example:8080/basement/api",
            "http://desk.example:8081/base/api",
            "http://desk.example.other:8080/base/api",
            "https://desk.example:8080/base/api",
        )) {
            assertFalse(url, cleartextMatchesServer(saved, url.toHttpUrl()))
        }
        assertFalse(cleartextMatchesServer("", "$saved/api/health".toHttpUrl()))
    }

    @Test fun defaultsToHttpsAndKeepsExplicitSelfHostedHttp() {
        assertEquals("https://desk.home:8080/base", normalizeServerUrl(" desk.home:8080/base/ "))
        assertEquals("https://desk.home", normalizeServerUrl("HTTPS://Desk.Home/"))
        assertEquals("http://desk.example:8080", normalizeServerUrl("http://desk.example:8080"))
        assertEquals("http://192.168.0.3:8080", normalizeServerUrl("http://192.168.0.3:8080/"))
        assertEquals("http://[fd00::1]:8080", normalizeServerUrl("HTTP://[fd00::1]:8080"))
    }

    @Test fun rejectsAmbiguousOriginsAndCredentials() {
        for (value in listOf("", "//host", "http:///host", "ftp://host", "user:pass@host",
            "https://host@target", "http://host?token=foo", "host/path#frag", "host\\path", "ho st")) {
            assertNull(value, normalizeServerUrl(value))
        }
    }

    @Test fun onlyKnownLanAddressesRequirePermissionBeforeLogin() {
        for (host in listOf("10.2.3.4", "172.16.0.5", "172.31.255.254", "192.168.0.7", "169.254.1.1",
            "desk.local", "desk.local.", "[fd00::10]", "[fc00::10]", "[fe80::2]")) {
            assertTrue(host, isLanServer("https://$host:8080"))
        }
        for (host in listOf("desk.example", "desk.local.example", "localhost", "127.0.0.1", "[::1]",
            "172.15.8.7", "172.32.1.1", "192.169.2.1", "[2001:db8::1]")) {
            assertFalse(host, isLanServer("https://$host"))
        }
    }
}
