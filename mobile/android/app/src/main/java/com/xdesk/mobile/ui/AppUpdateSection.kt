package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincDropdownMenu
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
import com.xdesk.mobile.data.setUpdateChannel
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

@Composable
internal fun AppUpdateSection() {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val updater = remember { AppUpdater() }
    var channel by remember { mutableStateOf(getUpdateChannel(context)) }
    var choosingChannel by remember { mutableStateOf(false) }
    var checkingUpdate by remember { mutableStateOf(false) }
    var updateInfo by remember { mutableStateOf<AppUpdateInfo?>(null) }
    var updateHint by remember { mutableStateOf("") }
    var downloading by remember { mutableStateOf(false) }
    var downloadPct by remember { mutableStateOf(0) }
    var downloadedBytes by remember { mutableStateOf(0L) }
    var totalBytes by remember { mutableStateOf(-1L) }

    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Column {
            Text(msgText(R.string.android_client), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            Text(
                msgText(R.string.current_version, BuildConfig.VERSION_NAME) + if (updateHint.isNotEmpty()) " · $updateHint" else "",
                color = colors.muted,
                fontSize = 11.sp,
                fontFamily = FontFamily.Monospace,
            )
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
                        updater.downloadApk(context, upd.downloadUrl, upd.latestVersion, upd.apkDigest) { pct, dl, tot ->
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
                onClick = {
                    checkingUpdate = true
                    updateHint = ""
                    scope.launch {
                        updater.checkForUpdates(channel)
                            .onSuccess { info ->
                                updateInfo = info
                                if (info.isBuilding) {
                                    updateHint = msgText(R.string.update_building, info.latestVersion)
                                } else if (!info.hasUpdate) {
                                    updateHint = msgText(R.string.up_to_date)
                                }
                            }
                            .onFailure { updateHint = msgText(R.string.check_failed) }
                        checkingUpdate = false
                    }
                },
                shape = RoundedCornerShape(8.dp),
                border = BorderStroke(1.dp, colors.border),
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
            ) {
                Text(if (checkingUpdate) msgText(R.string.checking) else msgText(R.string.check_for_updates), color = colors.text, fontSize = 12.sp)
            }
        }
    }
    Box {
        ZincButton(
            variant = ZincButtonVariant.Outline,
            enabled = !checkingUpdate && !downloading,
            onClick = { choosingChannel = true },
        ) {
            val label = if (channel == UpdateChannel.Preview) R.string.preview_channel else R.string.stable_channel
            Text("${msgText(R.string.update_channel)} · ${msgText(label)}", fontSize = 12.sp)
        }
        ZincDropdownMenu(expanded = choosingChannel, onDismissRequest = { choosingChannel = false }) {
            listOf(UpdateChannel.Stable to R.string.stable_channel, UpdateChannel.Preview to R.string.preview_channel)
                .forEach { (choice, label) ->
                    DropdownMenuItem(
                        text = { Text(msgText(label)) },
                        onClick = {
                            setUpdateChannel(context, choice)
                            channel = choice
                            choosingChannel = false
                            updateInfo = null
                            updateHint = ""
                        },
                    )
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
