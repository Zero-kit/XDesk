package com.xdesk.mobile.data

import org.junit.Assert.assertNull
import org.junit.Assert.assertFalse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

class RemoteUpdateTaskTest {
    @Test fun serverTaskKeepsOptionalErrorAndBuildCode() {
        val id = "a".repeat(32)
        val task = requireNotNull(RemoteUpdateTask.parse(parseApiObject("""
            {"id":"$id","device_id":"android","policy_rev":3,"channel":"preview",
             "target_version":"0.6.3-dev.10","target_build_code":6003,"asset_url":"https://example.org/app.apk",
             "asset_sha256":"digest","status":"pending","created_at":123}
        """.trimIndent())))
        assertTrue(task.queuedFor("android"))
        assertEquals(6003, task.buildCode)
        assertEquals(UpdateChannel.Preview, task.channel)
        assertEquals("", task.errorMessage)
        assertNull(RemoteUpdateTask.parse(parseApiObject("{}")))
    }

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
