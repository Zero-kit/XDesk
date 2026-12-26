package com.xdesk.mobile.ui

import org.junit.Assert.assertEquals
import org.junit.Test

class SessionDisplayTest {
    private val display = SessionDisplay("Desktop", "Mobile", "Unknown client")

    @Test fun platformLabels() {
        for ((raw, name) in listOf(" darwin " to "macOS", "WIN32" to "Windows", "linux" to "Linux", "FreeBSD" to "FreeBSD")) {
            assertEquals(name, formatOsName(raw))
        }
    }

    @Test fun onlyBlankDesktopNamesFallBackToHostname() {
        val ua = "ONEXPLAYER · Windows (x86_64)"
        assertEquals(SessionIdentity("XDesk Desktop Client", "Desktop · Windows (x86_64)"), display.identity("XDesk Desktop Client", ua))
        assertEquals(SessionIdentity("ONEXPLAYER", "Desktop · Windows (x86_64)"), display.identity("  ", ua))
        assertEquals(SessionIdentity("Studio", "Desktop · macOS (arm64)"), display.identity("Studio", "Mac · darwin (arm64)"))
    }

    @Test fun mobileClientIsDistinctFromMobileBrowser() {
        val phone = "Android (2211133C)"
        for (ua in listOf("XDesk Android 15", "XDesk-Android/0.5.0")) {
            assertEquals(SessionIdentity(phone, "Mobile · Android"), display.identity(phone, ua))
        }
        assertEquals(SessionIdentity("Chrome · Android", ""), display.identity("", "Mozilla/5.0 (Linux; Android 15) Chrome/135 Mobile Safari/537"))
    }

    @Test fun browserPrecedenceAndNoDuplicateLabel() {
        val ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/135 Safari/537 Edg/135"
        assertEquals(SessionIdentity("XDesk Web 控制端", "Edge · macOS"), display.identity("XDesk Web 控制端", ua))
        assertEquals(SessionIdentity("Edge · macOS", ""), display.identity("", ua))
        assertEquals(SessionIdentity("Edge · macOS", ""), display.identity("Edge · macOS", ua))
        assertEquals(SessionIdentity("Tablet", "Safari · iPadOS"), display.identity("Tablet", "Mozilla/5.0 (iPad) Version/17 Safari/604"))
    }

    @Test fun unknownClientNeverExposesRawAgent() {
        assertEquals(SessionIdentity("Studio", "Unknown client"), display.identity("Studio", "vendor/x-".repeat(200)))
        assertEquals(SessionIdentity("Unknown client", ""), display.identity("", ""))
    }
}
