package com.xdesk.mobile.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import kotlinx.coroutines.launch
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.DeviceUpdatePolicy
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.data.UpdatePolicyHttpException
import com.xdesk.mobile.data.RemoteUpdateTask
import com.xdesk.mobile.data.channelFromWire
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.components.ZincSwitchRow
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive

internal fun remoteTaskStatusLabel(status: String): Int = when (status) {
    "pending" -> R.string.remote_update_pending
    "downloading" -> R.string.downloading
    "verifying" -> R.string.remote_update_verifying
    "awaiting_confirmation" -> R.string.remote_update_waiting
    "installing" -> R.string.remote_update_installing
    "succeeded" -> R.string.remote_update_succeeded
    "satisfied" -> R.string.remote_update_satisfied
    "failed" -> R.string.remote_update_failed
    "timed_out" -> R.string.remote_update_timed_out
    "canceled" -> R.string.remote_update_canceled
    else -> R.string.operation_failed
}

internal fun remoteTaskDescription(version: String, status: String): String =
    listOf(deviceVersionLabel(version), msgText(remoteTaskStatusLabel(status)))
        .filter { it.isNotEmpty() }.joinToString(" · ")

private fun versionWithBuild(version: String, build: Int): String =
    deviceVersionLabel(version) + if (build > 0) " ($build)" else ""

@Composable
internal fun remoteTaskStatusColor(status: String): Color {
    val colors = XDeskColors
    return when (status) {
        "succeeded", "satisfied" -> colors.online
        "failed", "timed_out" -> colors.danger
        "canceled" -> colors.muted
        else -> colors.warning
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun DeviceUpdatePolicyDialog(device: DeviceItem, policy: DeviceUpdatePolicy, onClose: () -> Unit) {
    val session = LocalUpdatePolicySession.current ?: return
    val colors = XDeskColors
    val scope = rememberCoroutineScope()
    var channel by remember { mutableStateOf(policy.overrideChannel) }
    var locked by remember { mutableStateOf(policy.locked) }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var task by remember { mutableStateOf<RemoteUpdateTask?>(null) }
    var taskBusy by remember { mutableStateOf(false) }
    var endWaitingFor by remember { mutableStateOf<RemoteUpdateTask?>(null) }
    var confirmRetry by remember { mutableStateOf<String?>(null) }
    var review by remember { mutableStateOf<UpdateRetryReview?>(null) }
    var taskLoaded by remember(device.id) { mutableStateOf(false) }
    val taskStatus = if (taskLoaded) task?.status.orEmpty() else policy.taskStatus
    val timedOut = taskStatus == "timed_out"
    val reviewed = review?.takeIf {
        timedOut && it.taskId == task?.id && it.epoch == policy.epoch && it.revision == policy.revision
    }
    // Cancel the in-flight read before changing a task. A late poll must not
    // replace the schedule/cancel result with an older snapshot.
    LaunchedEffect(device.id, taskBusy, policy.taskStatus, policy.taskVersion) {
        if (taskBusy) return@LaunchedEffect
        while (isActive) {
            val result = session.deviceUpdateTask(device.id)
            ensureActive()
            if (!taskBusy) result.onSuccess { current ->
                task = current?.takeIf { it.deviceId == device.id }
                taskLoaded = true
                if (task?.id != endWaitingFor?.id || task?.status != "awaiting_confirmation") endWaitingFor = null
                if (task?.id != confirmRetry || task?.status != "timed_out") confirmRetry = null
            }
            delay(3000)
        }
    }
    fun cancelTask(current: RemoteUpdateTask, endWaiting: Boolean) {
        if (taskBusy || current.deviceId != device.id || current.id != task?.id) return
        taskBusy = true
        error = ""
        scope.launch {
            session.cancelDeviceUpdate(device.id, current, endWaiting)
                .onSuccess { task = current.copy(status = "canceled") }
                .onFailure { error = msgText(R.string.operation_failed) }
            taskBusy = false
        }
    }

    val status = when {
        policy.reportedRevision == null -> R.string.update_policy_unreported
        policy.reportedRevision < policy.revision -> R.string.update_policy_pending
        channelFromWire(policy.reportedChannel) == policy.effective -> R.string.update_policy_applied
        else -> R.string.update_policy_modified
    }
    val changed = channel != policy.overrideChannel || locked != policy.locked
    // Confirming installer exit only refreshes the report. The user must
    // schedule separately, and a newer report requires another review.
    fun scheduleOrReview(retryId: String?) {
        if (taskBusy || saving || changed) return
        taskBusy = true
        error = ""
        scope.launch {
            try {
                val result = session.deviceUpdateTask(device.id)
                val current = result.getOrNull()
                if (result.isFailure || current != null && current.deviceId != device.id) {
                    review = null
                    error = msgText(R.string.remote_update_review_required)
                    return@launch
                }
                task = current
                taskLoaded = true
                if (retryId != null) {
                    val report = session.fetchDevicePolicy(device.id).getOrNull()
                    val next = reviewTimedOutUpdate(policy, retryId, current, report)
                    review = next
                    if (next == null) {
                        error = msgText(R.string.remote_update_review_required)
                        return@launch
                    }
                    if (next != reviewed) return@launch
                } else if (!canScheduleUpdate(current?.status)) {
                    error = msgText(R.string.remote_update_review_required)
                    return@launch
                }
                ensureActive()
                review = null
                session.scheduleDeviceUpdate(device.id).onSuccess { task = it }
                    .onFailure {
                        error = if ((it as? UpdatePolicyHttpException)?.code == "update_task_channel_mismatch") {
                            msgText(R.string.remote_update_channel_mismatch)
                        } else msgText(R.string.remote_update_not_queued)
                    }
            } finally {
                taskBusy = false
            }
        }
    }
    val canSave = changed || status == R.string.update_policy_modified
    val statusBackground = when (status) {
        R.string.update_policy_applied -> colors.onlineSurface
        R.string.update_policy_pending -> colors.warningSurface
        else -> colors.surface
    }
    val statusText = when (status) {
        R.string.update_policy_applied -> colors.online
        R.string.update_policy_pending -> colors.warning
        else -> colors.muted
    }
    ZincDialog(
        title = msgText(R.string.update_channel),
        onDismiss = onClose,
        confirmText = msgText(if (!changed && status == R.string.update_policy_modified) R.string.resend_update_policy else R.string.save),
        confirmEnabled = canSave && !saving && !taskBusy,
        dismissEnabled = !saving && !taskBusy,
        onConfirm = confirm@{
            if (!canSave || saving || taskBusy) return@confirm
            saving = true
            error = ""
            scope.launch {
                try {
                    session.saveOverride(device.id, channel, locked)
                        .onSuccess { onClose() }
                        .onFailure { error = it.message ?: msgText(R.string.operation_failed) }
                } finally {
                    saving = false
                }
            }
        },
    ) {
        val reported = policy.reportedChannel.takeIf { it.isNotEmpty() }?.let {
            msgText(if (channelFromWire(it) == UpdateChannel.Preview) R.string.preview_channel else R.string.stable_channel)
        }
        Surface(shape = RoundedCornerShape(8.dp), color = colors.surfaceSubtle, border = BorderStroke(1.dp, colors.borderStrong)) {
            Row(
                modifier = Modifier.fillMaxWidth().padding(12.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f)) {
                    Text(device.name, color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
                    val version = reviewed?.version ?: policy.reportedVersion.ifEmpty { device.version }
                    if (version.isNotEmpty()) Text(deviceVersionLabel(version), color = colors.muted, fontFamily = FontFamily.Monospace, fontSize = 11.sp)
                }
                Surface(shape = RoundedCornerShape(999.dp), color = statusBackground, border = BorderStroke(1.dp, statusText.copy(alpha = 0.25f))) {
                    Text(msgText(status), modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                        color = statusText, fontSize = 11.sp)
                }
            }
        }
        Text(
            if (reported == null) msgText(R.string.remote_update_channel_unknown) else msgText(R.string.device_reported_channel, reported),
            color = colors.muted,
            fontSize = 12.sp,
        )
        ZincOptionRow(
            options = listOf("" to msgText(R.string.follow_account_channel),
                "stable" to msgText(R.string.stable_channel), "preview" to msgText(R.string.preview_channel)),
            selected = channel,
            enabled = !saving && !taskBusy,
            onSelect = { channel = it; if (it.isEmpty()) locked = false },
        )
        val accountDefault = session.snapshot?.default
        if (channel.isEmpty() && accountDefault != null) {
            val channelName = msgText(if (accountDefault == UpdateChannel.Preview) R.string.preview_channel else R.string.stable_channel)
            Text(msgText(R.string.account_default_channel_preview, channelName), color = colors.muted, fontSize = 12.sp)
        }
        if (channel.isNotEmpty()) {
            ZincSwitchRow(msgText(R.string.lock_update_channel), locked, enabled = !saving && !taskBusy) { locked = it }
        }
        HorizontalDivider(color = colors.border)
        if (taskStatus.isNotBlank()) {
            if (isFinishedUpdate(taskStatus)) {
                Text(msgText(R.string.remote_update_previous), color = colors.muted, fontSize = 12.sp)
            }
            Text(remoteTaskDescription(task?.version ?: policy.taskVersion, taskStatus),
                color = remoteTaskStatusColor(taskStatus), fontSize = 12.sp)
        }
        task?.errorMessage?.takeIf { it.isNotBlank() }?.let {
            val message = when (it) {
                "update_task_channel_mismatch" -> msgText(R.string.remote_update_channel_mismatch)
                "update_task_server_connection_failed" -> msgText(R.string.remote_update_server_connection_failed)
                else -> it
            }
            Text(message, color = colors.danger, fontSize = 12.sp)
        }
        if (reviewed != null) task?.let { current ->
            VersionPair(
                firstLabel = msgText(R.string.remote_update_reported),
                firstValue = versionWithBuild(reviewed.version, reviewed.buildCode).ifBlank { msgText(R.string.about_unavailable) },
                secondLabel = msgText(R.string.remote_update_previous_target),
                secondValue = versionWithBuild(current.version, current.buildCode).ifBlank { msgText(R.string.about_unavailable) },
            )
            Text(msgText(R.string.remote_update_review_version), color = colors.muted, fontSize = 12.sp, lineHeight = 18.sp)
            if (reviewed.satisfied) {
                Text(msgText(R.string.remote_update_target_met), color = colors.online, fontSize = 12.sp)
            }
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            ZincButton(variant = ZincButtonVariant.Outline, enabled = !taskBusy && !saving && !changed &&
                (if (timedOut) task != null else canScheduleUpdate(taskStatus)),
                onClick = {
                    if (timedOut && reviewed == null) confirmRetry = task?.id
                    else scheduleOrReview(reviewed?.taskId)
                }) {
                Text(msgText(if (timedOut && reviewed == null) R.string.remote_update_retry else R.string.remote_update_schedule),
                    fontSize = 12.sp)
            }
            task?.takeIf { it.status in listOf("pending", "downloading", "verifying", "awaiting_confirmation") }?.let { current ->
                val waiting = current.status == "awaiting_confirmation"
                ZincButton(variant = ZincButtonVariant.Danger, enabled = !taskBusy && !saving, onClick = {
                    if (waiting) endWaitingFor = current else cancelTask(current, false)
                }) { Text(msgText(if (waiting) R.string.remote_update_end_waiting else R.string.cancel), fontSize = 12.sp) }
            }
        }
        if (error.isNotEmpty()) Text(error, color = colors.danger, fontSize = 12.sp)
    }
    confirmRetry?.takeIf { it == task?.id && timedOut }?.let { id ->
        ZincDialog(
            title = msgText(R.string.remote_update_retry),
            onDismiss = { confirmRetry = null },
            confirmText = msgText(R.string.remote_update_refresh_version),
            onConfirm = {
                confirmRetry = null
                scheduleOrReview(id)
            },
        ) {
            Text(msgText(R.string.remote_update_confirm_exit, device.name), color = colors.text, fontSize = 13.sp)
        }
    }
    endWaitingFor?.let { current ->
        ZincDialog(
            title = msgText(R.string.remote_update_end_waiting),
            danger = true,
            onDismiss = { endWaitingFor = null },
            confirmText = msgText(R.string.remote_update_end_waiting),
            onConfirm = {
                endWaitingFor = null
                cancelTask(current, true)
            },
        ) {
            Text(msgText(R.string.remote_update_end_waiting_warning), color = colors.text, fontSize = 13.sp)
        }
    }
}
