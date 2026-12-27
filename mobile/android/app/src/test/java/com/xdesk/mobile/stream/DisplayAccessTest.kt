package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DisplayAccessTest {
    private val main = DisplayTab(0, "Main", true, true, false, 1920, 1080, 60)
    private val extra = main.copy(id = 1, main = false, virtual = true, managed = true, removable = true)
    private val tabs = listOf(main, extra)

    @Test fun windowsNeedsControlAndOnlyManagesVirtualOutputs() {
        val access = DisplayAccess("Windows 11", true, tabs)
        assertTrue(access.allows("display.extend", 0))
        assertTrue(access.allows("display.mode", extra.id))
        assertTrue(access.allows("display.remove", extra.id))
        assertFalse(access.allows("display.remove", main.id))
        assertFalse(DisplayAccess("windows", true, listOf(extra)).allows("display.remove", extra.id))
        assertFalse(DisplayAccess("windows", true, listOf(main, extra.copy(removable = false))).removable(extra.copy(removable = false)))
        assertFalse(DisplayAccess("windows", true, List(4) { extra.copy(id = it.toLong()) }).canCreate)
    }

    @Test fun macExtensionRequiresAPhysicalPrimaryDisplay() {
        val access = DisplayAccess("darwin arm64", true, tabs)
        assertEquals("⌘", access.metaKey)
        assertTrue(access.allows("display.extend", 0))
        assertFalse(access.allows("display.mode", extra.id))
        assertFalse(access.allows("display.remove", extra.id))
        assertFalse(DisplayAccess("Mac OS X", true, listOf(main.copy(virtual = true))).canExtendMac)
    }

    @Test fun viewingAndUnsupportedHostsHaveNoDisplayManagement() {
        for (access in listOf(
            DisplayAccess("windows", false, tabs), DisplayAccess("macOS", false, tabs),
            DisplayAccess("linux amd64", true, tabs), DisplayAccess("", true, tabs),
        )) {
            for (action in listOf("display.extend", "display.mode", "display.remove")) {
                assertFalse(access.allows(action, extra.id))
            }
        }
        assertEquals("Super", DisplayAccess("Linux", true, tabs).metaKey)
        assertEquals("Meta", DisplayAccess("", true, tabs).metaKey)
    }
}
