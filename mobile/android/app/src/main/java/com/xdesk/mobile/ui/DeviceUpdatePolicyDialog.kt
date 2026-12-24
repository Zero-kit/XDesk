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
import com.xdesk.mobile.data.RemoteUpdateTask
import com.xdesk.mobile.data.channelFromWire
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.components.ZincSwitch
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive

internal fun remoteTaskStatusLabel(status: String): Int = when (status) {
    "pending" -> R.string.update_policy_pending
    "downloading" -> R.string.downloading
    "verifying" -> R.string.guide_verify_update
    "awaiting_confirmation" -> R.string.remote_update_waiting
    "installing" -> R.string.guide_install_update
    "succeeded", "satisfied" -> R.string.up_to_date
    "timed_out" -> R.string.remote_update_timed_out
    "canceled" -> R.string.remote_update_canceled
    else -> R.string.operation_failed
}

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
    LaunchedEffect(device.id) {
        while (isActive) {
            if (!taskBusy) session.deviceUpdateTask(device.id).onSuccess { task = it }
            delay(3000)
        }
    }
    fun cancelTask(current: RemoteUpdateTask, endWaiting: Boolean) {
        taskBusy = true
        error = ""
        scope.launch {
            session.cancelDeviceUpdate(device.id, current, endWaiting)
                .onSuccess { session.deviceUpdateTask(device.id).onSuccess { task = it } }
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
        confirmEnabled = canSave && !saving,
        dismissEnabled = !saving,
        onConfirm = confirm@{
            if (!canSave || saving) return@confirm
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
        Surface(shape = RoundedCornerShape(8.dp), color = colors.surfaceSubtle, border = BorderStroke(1.dp, colors.border)) {
            Row(
                modifier = Modifier.fillMaxWidth().padding(12.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f)) {
                    Text(device.name, color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
                    val version = policy.reportedVersion.ifEmpty { device.version }
                    if (version.isNotEmpty()) Text("v${version.removePrefix("v")}", color = colors.muted, fontFamily = FontFamily.Monospace, fontSize = 11.sp)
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
            enabled = !saving,
            onSelect = { channel = it; if (it.isEmpty()) locked = false },
        )
        val accountDefault = session.snapshot?.default
        if (channel.isEmpty() && accountDefault != null) {
            val channelName = msgText(if (accountDefault == UpdateChannel.Preview) R.string.preview_channel else R.string.stable_channel)
            Text(msgText(R.string.account_default_channel_preview, channelName), color = colors.muted, fontSize = 12.sp)
        }
        if (channel.isNotEmpty()) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text(msgText(R.string.lock_update_channel), color = colors.text, fontSize = 13.sp)
                ZincSwitch(checked = locked, onCheckedChange = { if (!saving) locked = it })
            }
        }
        HorizontalDivider(color = colors.border)
        task?.let { current ->
            Text("v${current.version} · ${msgText(remoteTaskStatusLabel(current.status))}", color = remoteTaskStatusColor(current.status), fontSize = 12.sp)
            if (current.errorMessage.isNotBlank()) {
                Text(current.errorMessage, color = colors.danger, fontSize = 12.sp)
            }
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            ZincButton(variant = ZincButtonVariant.Outline, enabled = !taskBusy && !saving && !changed &&
                task?.status !in listOf("downloading", "verifying", "awaiting_confirmation", "installing", "timed_out"),
                onClick = {
                    taskBusy = true
                    error = ""
                    scope.launch {
                        session.scheduleDeviceUpdate(device.id).onSuccess { task = it }
                            .onFailure { error = msgText(R.string.operation_failed) }
                        taskBusy = false
                    }
                }) { Text(msgText(R.string.remote_update_schedule), fontSize = 12.sp) }
            task?.takeIf { it.status in listOf("pending", "downloading", "verifying", "awaiting_confirmation") }?.let { current ->
                val waiting = current.status == "awaiting_confirmation"
                ZincButton(variant = ZincButtonVariant.Danger, enabled = !taskBusy, onClick = {
                    if (waiting) endWaitingFor = current else cancelTask(current, false)
                }) { Text(msgText(if (waiting) R.string.remote_update_end_waiting else R.string.cancel), fontSize = 12.sp) }
            }
        }
        if (error.isNotEmpty()) Text(error, color = colors.danger, fontSize = 12.sp)
    }
    endWaitingFor?.let { current ->
        ZincDialog(
            title = msgText(R.string.remote_update_end_waiting),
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
