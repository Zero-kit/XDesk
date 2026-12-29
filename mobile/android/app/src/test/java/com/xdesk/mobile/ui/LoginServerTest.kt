package com.xdesk.mobile.ui

import com.xdesk.mobile.R
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.verifiedHealth
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class LoginServerTest {
    private val current = LoginServer("https://desk.example", HealthInfo("ok", "1", 9, true))
    private val draft = " new.example:8080/base/ "
    private val changed = HealthInfo("ok", "2", 18, false)

    @Test fun statusWarningFollowsTheSavedAddressOnly() {
        assertNull(current.connectionWarning())
        assertNull(LoginServer("").connectionWarning())
        assertNull(current.copy(insecureTlsUrl = "https://other.example").connectionWarning())
        assertNull(current.edit(draft).allowDraftInsecureTls(true).connectionWarning())
        assertEquals(R.string.server_http_warning, LoginServer("http://desk.example").connectionWarning())
        assertEquals(R.string.server_insecure_https_warning, current.copy(insecureTlsUrl = current.url).connectionWarning())
    }

    @Test fun requiresExactHealthFieldsIncludingBothBooleans() {
        assertEquals(changed, verifiedHealth("ok", "2", false, false, 18))
        assertEquals(changed, verifiedHealth("ok", "2", null, false, 18))
        assertEquals(current.health, verifiedHealth("ok", "1", true, true, 9))
        for (invalid in listOf(null, "", "   ", 1, true)) {
            assertThrows(IllegalArgumentException::class.java) { verifiedHealth("ok", invalid, true, false, 0) }
        }
        for (invalid in listOf(null, "OK", "error", 1)) {
            assertThrows(IllegalArgumentException::class.java) { verifiedHealth(invalid, "1", true, true, 0) }
        }
        for (invalid in listOf(null, 0, "true", "false")) {
            if (invalid != null) assertThrows(IllegalArgumentException::class.java) { verifiedHealth("ok", "1", invalid, true, 0) }
            assertThrows(IllegalArgumentException::class.java) { verifiedHealth("ok", "1", true, invalid, 0) }
        }
    }

    @Test fun failedDraftKeepsCurrentServerAndCanBeEditedOrRetried() {
        val request = current.edit(draft).test(draft, lanGranted = false)
        assertEquals("https://new.example:8080/base", request.checkUrl(false))
        assertSame(request, request.test(draft, lanGranted = false))
        val failed = request.checked(null) { _, _ -> error("Unexpected persistence") }
        assertEquals(current.url, failed.url)
        assertSame(current.health, failed.health)
        assertEquals(draft, failed.draft)
        assertNull(failed.checkUrl(false))
        assertEquals(current, failed.edit(null))
        assertEquals("fixed.example", failed.edit("fixed.example").draft)
        assertEquals(request, failed.test(draft, lanGranted = false))
    }

    @Test fun successCommitsTheTestedAddressOnceAndReusesItsHealth() {
        val saved = mutableListOf<Pair<String, Boolean>>()
        val request = current.edit(draft).test(draft, lanGranted = true)
        val verified = request.checked(changed) { url, insecure -> saved.add(url to insecure) }
        assertEquals(listOf("https://new.example:8080/base" to false), saved)
        assertEquals(saved.single().first, verified.url)
        assertSame(changed, verified.health)
        assertNull(verified.draft)
        assertEquals("", verified.insecureTlsUrl)
        assertNull(verified.checkUrl(true))
        assertNull(verified.checkUrl(false))
    }

    @Test fun invalidDraftAndEditsDuringChecksNeverQueueASave() {
        val editor = current.edit(draft)
        assertNull(editor.test("ftp://example.com", true).checkUrl(true))
        val testing = editor.test(draft, true)
        assertNull(testing.edit("other.example").checkUrl(true))
        assertEquals(current, testing.edit(null))
    }

    @Test fun permissionGatesBothLanDraftsAndSavedLanAddresses() {
        val lan = "https://desk.local"
        val editor = current.edit(lan)
        assertNull(editor.test(lan, false).checkUrl(false))
        val request = editor.test(lan, true)
        assertEquals(lan, request.checkUrl(true))
        assertNull(request.checkUrl(false))
        assertNull(LoginServer(lan).checkUrl(false))
        assertEquals(lan, LoginServer(lan).checkUrl(true))
    }

    @Test fun explicitPublicHttpCanBeTestedAndSavedDirectly() {
        val url = "http://desk.example:8080"
        val request = current.edit(url).test(url, lanGranted = false)
        assertEquals(url, request.checkUrl(false))
        val saved = request.checked(changed) { savedUrl, insecure ->
            assertEquals(url, savedUrl)
            assertFalse(insecure)
        }
        assertEquals(url, saved.url)
        assertSame(changed, saved.health)
    }

    @Test fun insecureHttpsToggleIsScopedToDraftAndCommitsOnlyOnSuccess() {
        val url = "https://desk.home:8443"
        val optedIn = current.edit(url).allowDraftInsecureTls(true)
        assertEquals(url, optedIn.draftInsecureTlsUrl)

        // Editing to a different address resets the draft toggle.
        assertEquals("", optedIn.edit("https://other.home:8443").draftInsecureTlsUrl)

        val request = optedIn.test(url, lanGranted = false)
        assertEquals("", request.checked(null) { _, _ -> error("Unexpected persistence") }.insecureTlsUrl)

        val saved = request.checked(changed) { savedUrl, insecure ->
            assertEquals(url, savedUrl)
            assertTrue(insecure)
        }
        assertEquals(url, saved.insecureTlsUrl)

        // Turning off only updates the draft so cancelling preserves the saved flag.
        val turnedOff = saved.edit(url).allowDraftInsecureTls(false)
        assertEquals(url, turnedOff.insecureTlsUrl)
        assertEquals("", turnedOff.draftInsecureTlsUrl)
        assertEquals(saved, turnedOff.edit(null))

        val strictTest = turnedOff.test(url, lanGranted = false)
        assertEquals("", strictTest.draftInsecureTlsUrl)
        val cleared = strictTest.checked(changed) { savedUrl, insecure ->
            assertEquals(url, savedUrl)
            assertFalse(insecure)
        }
        assertEquals("", cleared.insecureTlsUrl)
    }

    @Test fun initialCheckAndManualRetryNeverWritePreferences() {
        val initial = LoginServer(current.url)
        assertEquals(current.url, initial.checkUrl(false))
        val failed = initial.checked(null) { _, _ -> error("Unexpected persistence") }
        assertTrue(failed.failed)
        assertNull(failed.checkUrl(false))
        val retry = failed.copy(failed = false)
        assertEquals(current.url, retry.checkUrl(false))
        val verified = retry.checked(current.health) { _, _ -> error("Unexpected persistence") }
        assertFalse(verified.failed)
        assertEquals(current, verified)
        assertNull(verified.checkUrl(false))
    }
}
