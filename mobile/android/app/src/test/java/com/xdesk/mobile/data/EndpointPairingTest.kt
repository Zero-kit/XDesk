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

    @Test fun controllerSlotIsIndependentOfLoginAndBoundToTheTarget() {
        val slot = accountControllerSlot(session, "pc")
        assertEquals(slot, accountControllerSlot(session.copy(serverUrl = "https://DESK.test:443/a/", token = "new"), "pc"))
        assertNotEquals(slot, accountControllerSlot(session.copy(serverUrl = "https://desk.test/b"), "pc"))
        assertNotEquals(slot, accountControllerSlot(session.copy(serverUrl = "http://desk.test/a"), "pc"))
        assertNotEquals(slot, accountControllerSlot(session.copy(userId = "u2"), "pc"))
        assertNotEquals(slot, accountControllerSlot(session, "phone"))
        assertNotEquals(accountControllerSlot(session.copy(userId = "a:b"), "c"), accountControllerSlot(session.copy(userId = "a"), "b:c"))
        assertFalse(slot.contains(session.token))
        assertFalse(slot.contains(session.serverUrl))
    }

    @Test fun onlyUsesTheAccountSlotAcrossUpgrades() {
        val slot = accountControllerSlot(session, "pc")
        // Previous builds used the unsuffixed digest for manually entered keys.
        assertEquals("xdesk.pairing.v1.61t4heDz_Ru4Kig3M-Akx5m-V4g9xp3v6LCJuL8AjR4.account", slot)
        for (invalid in listOf("", " ")) {
            assertTrue(runCatching { accountControllerSlot(session, invalid) }.isFailure)
            assertTrue(runCatching { accountControllerSlot(session.copy(userId = invalid), "pc") }.isFailure)
        }
    }
}
