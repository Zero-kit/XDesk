package com.xdesk.mobile.ui

import com.xdesk.mobile.data.DeviceUpdatePolicy
import com.xdesk.mobile.data.RemoteUpdateTask
import com.xdesk.mobile.data.UpdateChannel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DeviceUpdateActionsTest {
    private val policy = DeviceUpdatePolicy(
        "phone", "epoch", "", false, 3L, UpdateChannel.Stable,
        "stable", 3L, "1.2.3", 41, "timed_out", "1.2.3",
    )
    private val task = RemoteUpdateTask(
        "old", "phone", 3L, UpdateChannel.Stable, "1.2.3", 42, "", "", "timed_out", "",
    )

    @Test fun quickAndBatchUpdatesSkipPendingActiveAndTimedOutTasks() {
        for (status in listOf("pending", "downloading", "verifying", "awaiting_confirmation", "installing", "timed_out", "unknown")) {
            assertFalse(status, canScheduleUpdate(status))
        }
        for (status in listOf("", "satisfied", "succeeded", "failed", "canceled")) assertTrue(status, canScheduleUpdate(status))
    }

    @Test fun retryReviewRequiresSameTimeoutAndCurrentPolicyReceipt() {
        for (current in listOf(null, task.copy(id = "new"), task.copy(deviceId = "other"), task.copy(status = "pending"))) {
            assertNull(reviewTimedOutUpdate(policy, task.id, current, policy))
        }
        for (report in listOf(null, policy.copy(id = "other"), policy.copy(epoch = "new"), policy.copy(revision = 4),
            policy.copy(reportedRevision = null), policy.copy(reportedChannel = "preview"), policy.copy(reportedBuildCode = 0),
            policy.copy(reportedVersion = ""), policy.copy(taskStatus = "installing"))) {
            assertNull(reviewTimedOutUpdate(policy, task.id, task, report))
        }
    }

    @Test fun reviewChecksReportedVersionAndAndroidBuildNumber() {
        val old = checkNotNull(reviewTimedOutUpdate(policy, task.id, task, policy))
        assertFalse(old.satisfied)
        val installed = checkNotNull(reviewTimedOutUpdate(policy, task.id, task, policy.copy(reportedBuildCode = 42)))
        assertTrue(installed.satisfied)
        assertNotEquals(old, installed)
        val desktop = checkNotNull(reviewTimedOutUpdate(policy, task.id, task.copy(buildCode = 0),
            policy.copy(reportedBuildCode = 0, reportedVersion = "1.3.0")))
        assertTrue(desktop.satisfied)
        assertEquals("1.3.0", desktop.version)
    }
}
