package com.xdesk.mobile.ui

import com.xdesk.mobile.data.DeviceUpdatePolicy
import com.xdesk.mobile.data.RemoteUpdateTask
import com.xdesk.mobile.data.compareSemver
import com.xdesk.mobile.data.wireName

// A new task replaces an existing pending one. Quick and batch updates should
// never replace it or bypass the installer-exit confirmation after a timeout.
internal fun canScheduleUpdate(status: String?): Boolean = when (status) {
    null, "", "succeeded", "satisfied", "failed", "canceled" -> true
    else -> false
}

internal fun isFinishedUpdate(status: String): Boolean = when (status) {
    "succeeded", "satisfied", "canceled" -> true
    else -> false
}

internal data class UpdateRetryReview(
    val taskId: String, val revision: Long, val epoch: String,
    val version: String, val buildCode: Int, val satisfied: Boolean,
)

internal fun reviewTimedOutUpdate(
    policy: DeviceUpdatePolicy, taskId: String, current: RemoteUpdateTask?, report: DeviceUpdatePolicy?,
): UpdateRetryReview? {
    if (current == null || current.id != taskId || current.status != "timed_out" || current.deviceId != policy.id ||
        report == null || report.id != policy.id || report.taskStatus != "timed_out" ||
        report.epoch != policy.epoch || report.revision != policy.revision || report.effective != policy.effective ||
        report.reportedRevision != report.revision || report.reportedChannel != report.effective.wireName() ||
        report.reportedVersion.isBlank() || current.version.isBlank() ||
        (current.buildCode > 0 && report.reportedBuildCode <= 0)) return null
    return UpdateRetryReview(
        taskId, report.revision, report.epoch, report.reportedVersion, report.reportedBuildCode,
        (compareSemver(report.reportedVersion, current.version) ?: -1) >= 0 && report.reportedBuildCode >= current.buildCode,
    )
}
