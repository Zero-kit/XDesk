package com.xdesk.mobile.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SignalingProtocolTest {
    @Test fun requiresTheControllerGreetingAndANonemptyPeerId() {
        assertEquals("/ws?role=controller", CONTROLLER_PATH)
        assertTrue(isSignalingGreeting("ws.ready", "peer_abc"))
        assertFalse(isSignalingGreeting("device.status", "peer_abc"))
        assertFalse(isSignalingGreeting(null, "peer_abc"))
        for (id in listOf(null, 3, true, "", "   ")) {
            assertFalse(isSignalingGreeting("ws.ready", id))
        }
    }
}
