package com.xdesk.mobile.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import kotlinx.coroutines.launch
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.R
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.DeviceUpdatePolicy
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.data.channelFromWire
import com.xdesk.mobile.msgText
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.components.ZincSwitch
import com.xdesk.mobile.ui.theme.XDeskColors

@Composable
internal fun DeviceUpdatePolicyDialog(device: DeviceItem, policy: DeviceUpdatePolicy, onClose: () -> Unit) {
    val session = LocalUpdatePolicySession.current ?: return
    val colors = XDeskColors
    val scope = rememberCoroutineScope()
    var channel by remember { mutableStateOf(policy.overrideChannel) }
    var locked by remember { mutableStateOf(policy.locked) }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    val status = when {
        policy.reportedRevision == null -> R.string.update_policy_unreported
        policy.reportedRevision < policy.revision -> R.string.update_policy_pending
        channelFromWire(policy.reportedChannel) == policy.effective -> R.string.update_policy_applied
        else -> R.string.update_policy_modified
    }
    ZincDialog(
        title = msgText(R.string.update_management),
        onDismiss = onClose,
        confirmText = msgText(R.string.save),
        confirmEnabled = !saving,
        dismissEnabled = !saving,
        onConfirm = {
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
        Text(listOfNotNull(device.name, policy.reportedVersion.ifEmpty { device.version }.takeIf { it.isNotEmpty() },
            reported, msgText(status)).joinToString(" · "), color = colors.muted, fontSize = 12.sp)
        ZincOptionRow(
            options = listOf("" to msgText(R.string.follow_account_channel),
                "stable" to msgText(R.string.stable_channel), "preview" to msgText(R.string.preview_channel)),
            selected = channel,
            enabled = !saving,
            onSelect = { channel = it; if (it.isEmpty()) locked = false },
        )
        if (channel.isNotEmpty()) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text(msgText(R.string.lock_update_channel), color = colors.text, fontSize = 13.sp)
                ZincSwitch(checked = locked, onCheckedChange = { if (!saving) locked = it })
            }
        }
        if (error.isNotEmpty()) Text(error, color = colors.danger, fontSize = 12.sp)
    }
}
