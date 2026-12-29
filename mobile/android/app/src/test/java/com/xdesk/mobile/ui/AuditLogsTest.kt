package com.xdesk.mobile.ui

import com.xdesk.mobile.data.AuditLogItem
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AuditLogsTest {
    private val item = AuditLogItem(
        42, "office-42", "Office", "Phone", "port_forward.enable", "2001:db8::42",
        """{"target_host":"example.org"}""", 100_000,
    )
    private val row = AuditRow(item, auditMetaFor(item.action) { "Started forwarding" }, "example.org:80", "")

    @Test fun accountPairingHasALocalizedDeviceAuditEntry() {
        val meta = auditMetaFor("device.account_pair") { "Automatic pairing" }
        assertEquals("Automatic pairing", meta.label)
        assertEquals("device", meta.category)
    }

    @Test fun sessionForwardingIsSeparateFromDeviceTemplates() {
        for (operation in listOf("enable", "update", "disable", "denied")) {
            assertEquals("session", auditMetaFor("port_forward.$operation") { "" }.category)
        }
        assertEquals("device", auditMetaFor("port_forward.template_create") { "" }.category)
        assertEquals("neutral", auditMetaFor("session.host_disconnect") { "" }.tone)
    }

    @Test fun searchIncludesDisplayTextRawDetailAndDeviceId() {
        for (text in listOf("office-42", "phone", "2001:db8", "started", "port_forward", "target_host", "example.org:80")) {
            assertTrue(text, row.matches("session", item.deviceId, item.createdAt, text))
        }
        assertFalse(row.matches("device", "", 0, ""))
        assertFalse(row.matches("all", "other", 0, ""))
        assertFalse(row.matches("all", "", item.createdAt + 1, ""))
        assertEquals(0L, auditRangeStart(0, 123456))
        assertEquals(13600L, auditRangeStart(1, 100000))
    }

    @Test fun filterUsesMostRecentNameAndDisambiguatesDevices() {
        val devices = auditDevices(listOf(
            row, row.copy(item = item.copy(deviceName = "Old")),
            row.copy(item = item.copy(deviceId = "second")),
            row.copy(item = item.copy(deviceId = "third", deviceName = "")),
            row.copy(item = item.copy(deviceId = "")),
        ))
        assertEquals(listOf("office-42" to "Office · office-42", "second" to "Office · second", "third" to "third"), devices)
    }

    @Test fun csvPreservesQuotedDetailsAndExportsFormulaLikeNamesAsText() {
        assertEquals("\"x,\"\"y\"\"\"", auditCsvField("x,\"y\""))
        assertEquals("\"' =1+2\"", auditCsvField(" =1+2"))
    }
}
