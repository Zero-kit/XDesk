package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class MouseModeTest {
    @Test fun explicitModesOverrideHostSignals() {
        for (locked in listOf(false, true)) {
            assertEquals(locked, useRelativeMouse("auto", locked))
            assertTrue(useRelativeMouse("relative", locked))
            assertFalse(useRelativeMouse("absolute", locked))
        }
    }

    @Test fun directTouchCanSeeTheVirtualPointerWithoutDuplicatingRemoteCursors() {
        assertFalse(usesTouchPointer("direct", false, "local"))
        assertTrue(usesTouchPointer("direct", true, "local"))
        assertTrue(usesTouchPointer("trackpad", false, "local"))
        for (mode in listOf("remote", "hidden")) {
            assertFalse(usesTouchPointer("direct", true, mode))
            assertFalse(usesTouchPointer("trackpad", true, mode))
        }
    }

    @Test fun remoteFailureRestoresLocalPointerAndRespectsLateSelection() {
        val restored = cursorModeAfterRemoteFailure("remote")
        assertEquals("local", restored)
        assertTrue(usesTouchPointer("trackpad", false, restored))
        assertTrue(usesTouchPointer("direct", true, restored))
        assertEquals("local", cursorModeAfterRemoteFailure("local"))
        assertEquals("hidden", cursorModeAfterRemoteFailure("hidden"))
    }
}
