package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Download
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.AppUpdateInfo
import com.xdesk.mobile.data.AppUpdater
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.data.getUpdateChannel
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

@Composable
internal fun AppUpdateSection() {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val updater = remember(context) { AppUpdater(context) }
    val policySession = LocalUpdatePolicySession.current
    val channel = policySession?.channel ?: getUpdateChannel(context)
    val policy = policySession?.local
    var checkingUpdate by remember { mutableStateOf(false) }
    var updateInfo by remember { mutableStateOf<AppUpdateInfo?>(null) }
    var updateHint by remember { mutableStateOf("") }
    var updateHintError by remember { mutableStateOf(false) }
    var downloading by remember { mutableStateOf(false) }
    var downloadPct by remember { mutableStateOf(0) }
    var downloadedBytes by remember { mutableStateOf(0L) }
    var totalBytes by remember { mutableStateOf(-1L) }

    fun checkForUpdates(selected: UpdateChannel) {
        if (checkingUpdate || downloading) return
        checkingUpdate = true
        updateHint = ""
        updateHintError = false
        scope.launch {
            try {
                updater.checkForUpdates(selected)
                    .onSuccess { info ->
                        if (policySession != null && policySession.channel != selected) return@onSuccess
                        updateInfo = info
                        updateHintError = false
                        updateHint = when {
                            info.isBuilding -> msgText(R.string.update_building, info.latestVersion)
                            !info.hasUpdate -> msgText(R.string.up_to_date)
                            else -> ""
                        }
                    }
                    .onFailure { error ->
                        if (policySession != null && policySession.channel != selected) return@onFailure
                        updateInfo = null
                        updateHint = error.message ?: msgText(R.string.check_failed)
                        updateHintError = true
                    }
            } finally {
                checkingUpdate = false
            }
        }
    }

    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Column(Modifier.weight(1f)) {
            Text(msgText(R.string.android_client), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            Text(
                msgText(R.string.current_version, BuildConfig.VERSION_NAME),
                color = colors.muted,
                fontSize = 11.sp,
                fontFamily = FontFamily.Monospace,
            )
            if (updateHint.isNotEmpty()) {
                Text(updateHint, color = if (updateHintError) colors.danger else colors.muted, fontSize = 11.sp)
            }
        }
        val upd = updateInfo
        if (upd != null && upd.hasUpdate) {
            ZincButton(
                enabled = !downloading,
                onClick = {
                    downloading = true
                    downloadPct = 0
                    downloadedBytes = 0L
                    totalBytes = -1L
                    scope.launch {
                        updater.prepareApk(context, upd, channel) { pct, dl, tot ->
                            downloadPct = pct
                            downloadedBytes = dl
                            totalBytes = tot
                        }.onSuccess { file ->
                            downloading = false
                            updater.launchInstaller(context, file)
                        }.onFailure { err ->
                            downloading = false
                            Toast.makeText(context, err.message ?: msgText(R.string.download_failed), Toast.LENGTH_SHORT).show()
                        }
                    }
                },
                shape = RoundedCornerShape(8.dp),
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
            ) {
                Icon(Icons.Default.Download, contentDescription = null, modifier = Modifier.size(14.dp))
                Spacer(Modifier.width(4.dp))
                Text(if (downloading) msgText(R.string.downloading) else msgText(R.string.update_version, upd.updateVersionLabel), fontSize = 12.sp)
            }
        } else {
            ZincButton(
                variant = ZincButtonVariant.Outline,
                enabled = !checkingUpdate,
                onClick = { checkForUpdates(channel) },
                shape = RoundedCornerShape(8.dp),
                border = BorderStroke(1.dp, colors.border),
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
            ) {
                Text(if (checkingUpdate) msgText(R.string.checking) else msgText(R.string.check_for_updates), color = colors.text, fontSize = 12.sp)
            }
        }
    }
    LaunchedEffect(channel) {
        updateInfo = null
        updateHint = ""
        updateHintError = false
    }
    LaunchedEffect(channel, policySession?.automaticCheck) {
        policySession?.automaticCheck?.onSuccess { info ->
            updateInfo = info
            updateHintError = false
            updateHint = if (info.isBuilding) msgText(R.string.update_building, info.latestVersion) else ""
        }?.onFailure {
            updateInfo = null
            updateHint = it.message ?: msgText(R.string.check_failed)
            updateHintError = true
        }
    }

    policySession?.snapshot?.let { snapshot ->
        var saving by remember { mutableStateOf(false) }
        HorizontalDivider(color = colors.border)
        Text(msgText(R.string.account_update_channel), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
        Text(msgText(R.string.account_update_channel_help), color = colors.muted, fontSize = 11.sp)
        UpdateChannelOptions(snapshot.default, !saving) { next ->
            saving = true
            scope.launch {
                try {
                    policySession.saveDefault(next).onFailure {
                        Toast.makeText(context, it.message ?: msgText(R.string.operation_failed), Toast.LENGTH_SHORT).show()
                    }
                } finally {
                    saving = false
                }
            }
        }
        if (policy != null) {
            HorizontalDivider(color = colors.border)
            val temporary = !policy.locked && channel != policy.effective
            Text(msgText(R.string.local_update_channel), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            val description = when {
                policy.locked -> R.string.update_channel_locked
                temporary -> R.string.temporary_update_channel
                policy.overrideChannel.isNotEmpty() -> R.string.device_update_channel_override
                else -> R.string.local_channel_follows_account
            }
            Text(msgText(description), color = colors.muted, fontSize = 11.sp)
            UpdateChannelOptions(channel, !policy.locked && !downloading) { next ->
                scope.launch { policySession.selectLocal(next) }
            }
            if (temporary) {
                ZincButton(variant = ZincButtonVariant.Outline, enabled = !downloading,
                    border = BorderStroke(1.dp, colors.border),
                    onClick = { scope.launch { policySession.selectLocal(policy.effective) } },
                ) {
                    Text(msgText(if (policy.overrideChannel.isEmpty()) R.string.follow_account_channel else R.string.restore_update_channel))
                }
            }
        }
    }
    if (downloading) {
        if (totalBytes > 0 && downloadPct >= 0) {
            LinearProgressIndicator(
                progress = { downloadPct / 100f },
                modifier = Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(999.dp)),
                color = colors.online,
                trackColor = colors.surfaceSubtle,
            )
            Text(
                msgText(R.string.download_progress, downloadedBytes / 1048576f, totalBytes / 1048576f, downloadPct),
                color = colors.muted,
                fontSize = 11.sp,
                fontFamily = FontFamily.Monospace,
            )
        } else {
            LinearProgressIndicator(
                modifier = Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(999.dp)),
                color = colors.online,
                trackColor = colors.surfaceSubtle,
            )
        }
    }
}

@Composable
private fun UpdateChannelOptions(
    channel: UpdateChannel,
    enabled: Boolean,
    modifier: Modifier = Modifier.fillMaxWidth(),
    onSelect: (UpdateChannel) -> Unit,
) {
    ZincOptionRow(
        options = listOf(
            UpdateChannel.Stable to msgText(R.string.stable_channel),
            UpdateChannel.Preview to msgText(R.string.preview_channel),
        ),
        selected = channel,
        modifier = modifier,
        enabled = enabled,
        onSelect = onSelect,
    )
}
