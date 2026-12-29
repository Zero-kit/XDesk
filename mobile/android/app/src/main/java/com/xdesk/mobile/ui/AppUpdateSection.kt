package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincProgressBar
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Download
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.findViewTreeLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.AppUpdateInfo
import com.xdesk.mobile.data.AppUpdater
import com.xdesk.mobile.data.RemoteApkInstall
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.data.getUpdateChannel
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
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
    var downloadPct by remember { mutableIntStateOf(0) }
    var downloadedBytes by remember { mutableLongStateOf(0L) }
    var totalBytes by remember { mutableLongStateOf(-1L) }
    var updateDialog by remember { mutableStateOf(false) }
    var verifying by remember { mutableStateOf(false) }
    var preparedApk by remember(channel, updateInfo?.downloadUrl, updateInfo?.latestBuildCode, updateInfo?.apkDigest) {
        mutableStateOf<java.io.File?>(null)
    }
    var transferError by remember(channel, updateInfo?.apkDigest) { mutableStateOf<String?>(null) }
    val remoteConfirmation by RemoteApkInstall.confirmation.collectAsState()
    var preparingRemote by remember { mutableStateOf(false) }

    fun prepareUpdate(info: AppUpdateInfo, install: Boolean = false) {
        transferError = null
        downloading = true
        verifying = false
        downloadPct = 0
        downloadedBytes = 0L
        totalBytes = -1L
        scope.launch {
            updater.prepareApk(context, info, channel, onVerifying = { verifying = true }) { pct, dl, total ->
                downloadPct = pct
                downloadedBytes = dl
                totalBytes = total
            }.onSuccess { file ->
                if (getUpdateChannel(context) == channel) {
                    preparedApk = file
                    if (install) runCatching { updater.launchInstaller(context, file) }.onFailure {
                        transferError = msgText(R.string.install_update_failed)
                    }
                }
            }.onFailure { err ->
                preparedApk = null
                transferError = err.message ?: msgText(R.string.download_failed)
            }
            downloading = false
            verifying = false
        }
    }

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
                        updateHint = if (info.hasUpdate) "" else msgText(R.string.up_to_date)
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

    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Column(Modifier.align(Alignment.CenterVertically).padding(end = 8.dp)) {
            Text(msgText(R.string.android_client), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            Text(
                msgText(R.string.current_version, BuildConfig.VERSION_NAME),
                color = colors.muted,
                fontSize = 11.sp,
                fontFamily = FontFamily.Monospace,
            )
        }
        val upd = updateInfo
        if (upd != null && upd.hasUpdate) {
            ZincButton(
                onClick = { updateDialog = true },
                modifier = Modifier.align(Alignment.CenterVertically),
                shape = RoundedCornerShape(8.dp),
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
            ) {
                Icon(Icons.Default.Download, contentDescription = null, modifier = Modifier.size(14.dp))
                Spacer(Modifier.width(4.dp))
                val action = when {
                    downloading -> msgText(R.string.update_view_progress)
                    preparedApk != null -> msgText(R.string.guide_install_update)
                    upd.currentVersion == upd.latestVersion -> msgText(R.string.update_new_build, upd.latestBuildCode)
                    else -> msgText(R.string.update_version, upd.latestVersion)
                }
                Text(action, fontSize = 12.sp)
            }
        } else {
            ZincButton(
                variant = ZincButtonVariant.Outline,
                modifier = Modifier.align(Alignment.CenterVertically),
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
    if (updateHint.isNotEmpty()) {
        Text(updateHint, color = if (updateHintError) colors.danger else colors.muted, fontSize = 12.sp)
    }
    if (downloading && !updateDialog) {
        UpdateTransfer(verifying, downloadPct, downloadedBytes, totalBytes)
    }
    if (!updateDialog) transferError?.let {
        Text(it, color = colors.danger, fontSize = 12.sp, lineHeight = 18.sp)
    }
    policySession?.remoteTask?.let { task ->
        if (task.status in setOf("pending", "downloading", "verifying", "awaiting_confirmation", "installing")) {
            Text(msgText(R.string.remote_update_scheduled, task.version), fontSize = 12.sp)
            if (task.status != "installing" &&
                (remoteConfirmation?.first == task.id || RemoteApkInstall.awaitingUserAction(context, task.id) ||
                    !RemoteApkInstall.submitted(context, task.id))) {
                ZincButton(variant = ZincButtonVariant.Outline, enabled = !preparingRemote, onClick = {
                    preparingRemote = true
                    scope.launch {
                        policySession.prepareRemoteTask(task).onFailure {
                            Toast.makeText(context, msgText(R.string.install_update_failed), Toast.LENGTH_SHORT).show()
                        }
                        policySession.refresh()
                        preparingRemote = false
                    }
                }) { Text(msgText(if (preparingRemote) R.string.checking else R.string.guide_install_update)) }
            }
        }
    }
    if (updateDialog) updateInfo?.let { candidate ->
        val error = transferError
        val footer: (@Composable () -> Unit)? = when {
            downloading -> ({ UpdateTransfer(verifying, downloadPct, downloadedBytes, totalBytes) })
            error != null -> ({
                Text(error, modifier = Modifier.heightIn(max = 96.dp).verticalScroll(rememberScrollState()),
                    color = colors.danger, fontSize = 12.sp, lineHeight = 18.sp)
            })
            preparedApk != null -> ({ PreparedUpdateHint() })
            else -> null
        }
        ZincDialog(
            title = msgText(R.string.guide_update_title),
            titleIcon = Icons.Default.Download,
            onDismiss = { updateDialog = false },
            dismissText = msgText(if (downloading) R.string.update_hide_progress else R.string.close),
            confirmText = when {
                downloading -> null
                preparedApk != null -> msgText(R.string.guide_install_update)
                else -> msgText(R.string.guide_download_update)
            },
            confirmEnabled = candidate.hasUpdate && !downloading,
            footer = footer,
            onConfirm = {
                prepareUpdate(candidate, install = preparedApk != null)
            },
        ) {
            UpdateSummary(candidate, channel)
        }
    }
    LaunchedEffect(channel) {
        updateInfo = null
        updateDialog = false
        updateHint = ""
        updateHintError = false
    }
    LaunchedEffect(channel, policySession?.automaticCheck) {
        policySession?.automaticCheck?.onSuccess { info ->
            updateInfo = info
            updateHintError = false
            updateHint = ""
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
}

@Composable
private fun PreparedUpdateHint() {
    val context = LocalContext.current
    var allowed by remember(context) { mutableStateOf(context.packageManager.canRequestPackageInstalls()) }
    val lifecycle = LocalView.current.findViewTreeLifecycleOwner()?.lifecycle
    // Android may return from the install permission screen without recreating this dialog.
    LaunchedEffect(lifecycle, context) {
        lifecycle?.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            allowed = context.packageManager.canRequestPackageInstalls()
        }
    }
    Text(
        msgText(if (allowed) R.string.update_apk_ready else R.string.guide_install_permission),
        color = XDeskColors.text, fontSize = 12.sp, lineHeight = 18.sp,
    )
}

@Composable
private fun UpdateTransfer(verifying: Boolean, percent: Int, downloaded: Long, total: Long) {
    val knownSize = !verifying && total > 0 && percent >= 0
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        val status = when {
            verifying -> msgText(R.string.guide_verify_update)
            knownSize -> msgText(R.string.download_progress, downloaded / 1048576f, total / 1048576f, percent)
            downloaded > 0 -> msgText(R.string.update_downloaded, downloaded / 1048576f)
            else -> msgText(R.string.downloading)
        }
        Text(status, color = XDeskColors.text, fontSize = 12.sp, lineHeight = 18.sp)
        ZincProgressBar(progress = if (knownSize) percent / 100f else null, trackColor = XDeskColors.borderStrong)
    }
}

@Composable
private fun UpdateChannelOptions(
    channel: UpdateChannel,
    enabled: Boolean,
    modifier: Modifier = Modifier,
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
