package com.xdesk.mobile.ui

import com.xdesk.mobile.R
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.ServerPin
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
        assertNull(current.edit(draft).probe(true).connectionWarning())
        assertEquals(R.string.server_http_warning, LoginServer("http://desk.example").connectionWarning())
        assertNull(current.copy(pin = ServerPin(current.url, "ab".repeat(32))).connectionWarning())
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
        val saved = mutableListOf<Pair<String, ServerPin?>>()
        val request = current.edit(draft).test(draft, lanGranted = true)
        val verified = request.checked(changed) { url, pin -> saved.add(url to pin) }
        assertEquals(listOf("https://new.example:8080/base" to null), saved)
        assertEquals(saved.single().first, verified.url)
        assertSame(changed, verified.health)
        assertNull(verified.draft)
        assertNull(verified.pin)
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
        val saved = request.checked(changed) { savedUrl, pin ->
            assertEquals(url, savedUrl)
            assertNull(pin)
        }
        assertEquals(url, saved.url)
        assertSame(changed, saved.health)
    }

    @Test fun probeRequiresConfirmationAndSuccessfulHealthBeforeSaving() {
        val url = "https://desk.example:8443"
        val pin = ServerPin(url, "01".repeat(32))
        val request = current.edit(url).probe(true)
        assertEquals(url, request.probing)
        assertNull(request.checkUrl(true))
        assertNull(request.test(url, true).testing)
        val inspected = request.inspected(pin)
        assertEquals(pin, inspected.candidate)
        assertNull(inspected.draftPin)
        assertNull(inspected.test(url, true).testing)
        assertNull(inspected.edit("other.example").resolvePin(pin, accept = true).draftPin)
        val confirmed = inspected.resolvePin(pin, accept = true)
        assertNull(confirmed.edit("other.example").draftPin)
        val testing = confirmed.test(url, true)
        assertNull(testing.checked(null) { _, _ -> error("unexpected persistence") }.pin)
        val rejected = testing.checked(changed) { _, _ -> throw Exception("native validation rejected pin") }
        assertEquals(R.string.pinned_server_failed, rejected.addressError)
        assertNull(rejected.pin)
        val saved = testing.checked(changed) { savedUrl, savedPin ->
            assertEquals(url, savedUrl)
            assertEquals(pin, savedPin)
        }
        assertEquals(pin, saved.pin)
        val strict = saved.edit(url).copy(draftPin = null)
        assertEquals(saved, strict.edit(null))
        val cleared = strict.test(url, true).checked(changed) { _, savedPin -> assertNull(savedPin) }
        assertNull(cleared.pin)
    }

    @Test fun dismissAndStaleDialogActionsNeverChangeSavedTrust() {
        val old = ServerPin(current.url, "cd".repeat(32))
        val saved = current.copy(pin = old)
        val observed = ServerPin("https://new.example", "ab".repeat(32))
        val edit = saved.edit(observed.url)
        val pending = edit.probe(true).inspected(observed)
        val dismissed = pending.resolvePin(observed, accept = false)
        assertEquals(edit, dismissed)
        assertSame(dismissed, dismissed.resolvePin(observed, accept = true))
        assertEquals(saved, dismissed.edit(null))

        val different = observed.copy(sha256 = "ef".repeat(32))
        val refreshed = dismissed.probe(true).inspected(different)
        assertSame(refreshed, refreshed.resolvePin(observed, accept = true))
        assertSame(refreshed, refreshed.resolvePin(observed, accept = false))
        val confirmed = refreshed.resolvePin(different, accept = true)
        assertSame(old, confirmed.pin)
        assertSame(different, confirmed.draftPin)
        val failed = confirmed.test(observed.url, true).checked(null) { _, _ -> error("Unexpected save") }
        assertEquals(saved, failed.edit(null))
    }

    @Test fun discoveryCannotEscapeTheEditedHttpsAddress() {
        assertNull(current.edit("https://desk.local").probe(false).probing)
        assertNull(current.edit("http://desk.example").probe(true).probing)
        val probing = current.edit("other.example").probe(true)
        val wrong = probing.inspected(ServerPin(current.url, "cd".repeat(32)))
        assertEquals(R.string.certificate_read_failed, wrong.addressError)
        assertNull(wrong.candidate)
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
