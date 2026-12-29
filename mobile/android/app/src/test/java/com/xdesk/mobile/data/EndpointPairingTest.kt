package com.xdesk.mobile.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class EndpointPairingTest {
    private val session = AuthSession("https://desk.test/a", "account.token.signature", "owner", userId = "u1")

    @Test fun usesCanonicalUnpaddedDeviceKey() {
        val fixture = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
        assertTrue(validEndpointKey(fixture))
        val fresh = generateEndpointKey()
        assertTrue(validEndpointKey(fresh))
        assertNotEquals(fresh, generateEndpointKey())
        for (bad in listOf(
            "", session.token, "xdh1.X.Y", fixture + "=", fixture.drop(1),
            fixture.dropLast(1) + "9", fixture.replace("A", "+"), fixture.replace("xdp1", "xdp2"),
        )) assertFalse(validEndpointKey(bad))
    }

    @Test fun scopeIsIndependentOfLoginButBoundToEndpointRole() {
        val slot = pairingSlot(session, "pc", false)
        assertEquals(slot, pairingSlot(session.copy(serverUrl = "https://DESK.test:443/a/", token = "new"), "pc", false))
        assertNotEquals(slot, pairingSlot(session.copy(serverUrl = "https://desk.test/b"), "pc", false))
        assertNotEquals(slot, pairingSlot(session.copy(serverUrl = "http://desk.test/a"), "pc", false))
        assertNotEquals(slot, pairingSlot(session.copy(userId = "u2"), "pc", false))
        assertNotEquals(slot, pairingSlot(session, "phone", false))
        assertNotEquals(slot, pairingSlot(session, "pc", true))
        assertNotEquals(pairingSlot(session.copy(userId = "a:b"), "c", false), pairingSlot(session.copy(userId = "a"), "b:c", false))
        assertFalse(slot.contains(session.token))
        assertFalse(slot.contains(session.serverUrl))
    }
}
