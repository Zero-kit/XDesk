package com.xdesk.mobile.data

import org.junit.Assert.assertFalse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

class RemoteUpdateTaskTest {
    @Test fun installProgressRequiresSuccessfulDiskWrite() {
        var attempts = 0
        persistInstallState({ ++attempts }) { this == 1 }
        assertEquals(1, attempts)
        attempts = 0
        persistInstallState({ ++attempts }) { this == 2 }
        assertEquals(2, attempts)
        attempts = 0
        assertThrows(IOException::class.java) {
            persistInstallState({ ++attempts }) { false }
        }
        assertEquals(2, attempts)
    }

    @Test fun onlyPendingTaskForTheRequestedDeviceConfirmsScheduling() {
        val task = RemoteUpdateTask(
            "a".repeat(32), "desktop", 2, UpdateChannel.Stable,
            "1.2.3", 0, "", "", "pending", "",
        )
        assertTrue(task.queuedFor("desktop"))
        assertFalse(task.queuedFor("another"))
        assertFalse(task.copy(id = "").queuedFor("desktop"))
        assertFalse(task.copy(status = "failed").queuedFor("desktop"))
        assertFalse(task.copy(version = "").queuedFor("desktop"))
    }
}
