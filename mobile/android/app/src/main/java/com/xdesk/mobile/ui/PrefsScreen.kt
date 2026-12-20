package com.xdesk.mobile.ui

import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.AppUpdateInfo
import com.xdesk.mobile.data.AppUpdater
import com.xdesk.mobile.data.StreamPrefs
import com.xdesk.mobile.ui.theme.*
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PrefsScreen(
    initialPrefs: StreamPrefs,
    onSave: (StreamPrefs) -> Unit,
    onBack: () -> Unit,
    onLogout: () -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val updater = remember { AppUpdater() }

    var prefs by remember { mutableStateOf(initialPrefs) }
    var checking by remember { mutableStateOf(false) }
    var downloading by remember { mutableStateOf(false) }
    var downloadPct by remember { mutableStateOf(0) }
    var downloadedBytes by remember { mutableStateOf(0L) }
    var totalBytes by remember { mutableStateOf(-1L) }
    var updateInfo by remember { mutableStateOf<AppUpdateInfo?>(null) }
    var updateStatus by remember { mutableStateOf("") }

    fun update(next: StreamPrefs) {
        prefs = next
        onSave(next)
    }

    Scaffold(
        containerColor = ZincBg,
        topBar = {
            TopAppBar(
                colors = TopAppBarDefaults.topAppBarColors(containerColor = ZincBg),
                title = { Text("串流与输入偏好", color = ZincText, fontSize = 17.sp, fontWeight = FontWeight.SemiBold) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = "返回", tint = ZincText)
                    }
                },
            )
        },
    ) { padding ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(padding)
                .verticalScroll(rememberScrollState())
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            OptionGroup(
                title = "画质预设",
                options = listOf("low" to "省流", "balanced" to "均衡", "high" to "原画"),
                selected = prefs.quality,
                onSelect = { update(prefs.copy(quality = it)) },
            )
            OptionGroup(
                title = "帧率上限",
                options = listOf("30" to "30 FPS", "60" to "60 FPS", "120" to "120 FPS"),
                selected = prefs.fpsCap.toString(),
                onSelect = { update(prefs.copy(fpsCap = it.toInt())) },
            )
            OptionGroup(
                title = "视频编码偏好",
                options = listOf("auto" to "自动", "h265" to "H.265", "h264" to "H.264"),
                selected = prefs.codec,
                onSelect = { update(prefs.copy(codec = it)) },
            )
            OptionGroup(
                title = "传输模式",
                options = listOf("auto" to "自动优选", "turn" to "TURN 中继", "ws-relay" to "WS 中转"),
                selected = prefs.transportMode,
                onSelect = { update(prefs.copy(transportMode = it)) },
            )
            OptionGroup(
                title = "默认触控模式",
                options = listOf("trackpad" to "触控板（推荐）", "direct" to "直触屏幕"),
                selected = prefs.touchMode,
                onSelect = { update(prefs.copy(touchMode = it)) },
            )

            SwitchRow("默认开启声音", prefs.audioEnabled) { update(prefs.copy(audioEnabled = it)) }
            SwitchRow("启用自适应码率 (ABR)", prefs.abrEnabled) { update(prefs.copy(abrEnabled = it)) }
            SwitchRow("启用剪贴板同步", prefs.clipboardEnabled) { update(prefs.copy(clipboardEnabled = it)) }

            // App Version & Update Card
            Surface(
                shape = RoundedCornerShape(10.dp),
                color = ZincSurface,
                border = BorderStroke(1.dp, ZincBorder),
            ) {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Column {
                            Text("客户端版本", color = ZincText, fontSize = 14.sp, fontWeight = FontWeight.Medium)
                            Text(
                                "v${BuildConfig.VERSION_NAME}",
                                color = ZincMuted,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace,
                            )
                        }
                        val upd = updateInfo
                        if (upd != null && upd.hasUpdate) {
                            Button(
                                enabled = !downloading,
                                shape = RoundedCornerShape(8.dp),
                                onClick = {
                                    downloading = true
                                    downloadPct = 0
                                    downloadedBytes = 0L
                                    totalBytes = -1L
                                    updateStatus = ""
                                    scope.launch {
                                        updater.downloadApk(context, upd.downloadUrl, upd.latestVersion) { pct, dl, tot ->
                                            downloadPct = pct
                                            downloadedBytes = dl
                                            totalBytes = tot
                                        }.onSuccess { file ->
                                            downloading = false
                                            updateStatus = "下载完成，正在拉起系统安装器…"
                                            updater.launchInstaller(context, file)
                                        }.onFailure { err ->
                                            downloading = false
                                            updateStatus = err.message ?: "下载失败"
                                        }
                                    }
                                },
                            ) {
                                Text(if (downloading) "下载中 $downloadPct%" else "更新到 v${upd.latestVersion}", fontSize = 12.sp)
                            }
                        } else {
                            OutlinedButton(
                                enabled = !checking && !downloading,
                                shape = RoundedCornerShape(8.dp),
                                onClick = {
                                    checking = true
                                    updateStatus = ""
                                    scope.launch {
                                        updater.checkForUpdates()
                                            .onSuccess { info ->
                                                updateInfo = info
                                                updateStatus = when {
                                                    info.hasUpdate -> "发现新版本 v${info.latestVersion}"
                                                    info.isBuilding -> "v${info.latestVersion} Android 安装包仍在构建中"
                                                    else -> "当前已是最新版本"
                                                }
                                            }
                                            .onFailure { err ->
                                                updateStatus = err.message ?: "检查更新失败"
                                                Toast.makeText(context, updateStatus, Toast.LENGTH_SHORT).show()
                                            }
                                        checking = false
                                    }
                                },
                            ) {
                                Text(if (checking) "检查中…" else "检查更新", fontSize = 12.sp)
                            }
                        }
                    }

                    if (downloading) {
                        if (totalBytes > 0 && downloadPct >= 0) {
                            LinearProgressIndicator(
                                progress = { downloadPct / 100f },
                                modifier = Modifier.fillMaxWidth().height(6.dp),
                                color = OnlineGreen,
                                trackColor = ZincSurfaceSubtle,
                            )
                            val dlMb = downloadedBytes / (1024f * 1024f)
                            val totMb = totalBytes / (1024f * 1024f)
                            Text(
                                String.format("正在下载… %.1f / %.1f MB (%d%%)", dlMb, totMb, downloadPct),
                                color = ZincText,
                                fontSize = 11.sp,
                                fontFamily = FontFamily.Monospace,
                            )
                        } else {
                            LinearProgressIndicator(
                                modifier = Modifier.fillMaxWidth().height(6.dp),
                                color = OnlineGreen,
                                trackColor = ZincSurfaceSubtle,
                            )
                            val dlMb = downloadedBytes / (1024f * 1024f)
                            Text(
                                String.format("正在下载… 已接收 %.1f MB", dlMb),
                                color = ZincText,
                                fontSize = 11.sp,
                                fontFamily = FontFamily.Monospace,
                            )
                        }
                    }
                    if (updateStatus.isNotEmpty()) {
                        Text(updateStatus, color = ZincMuted, fontSize = 12.sp)
                    }
                }
            }

            Spacer(Modifier.height(4.dp))
            OutlinedButton(
                onClick = onLogout,
                colors = ButtonDefaults.outlinedButtonColors(contentColor = DangerRed),
                border = BorderStroke(1.dp, DangerRed.copy(alpha = 0.5f)),
                modifier = Modifier.fillMaxWidth().height(44.dp),
                shape = RoundedCornerShape(10.dp),
            ) {
                Text("退出当前账号")
            }
        }
    }
}

@Composable
private fun OptionGroup(
    title: String,
    options: List<Pair<String, String>>,
    selected: String,
    onSelect: (String) -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(title, color = ZincMuted, fontSize = 12.sp, fontWeight = FontWeight.Medium)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
            options.forEach { (value, label) ->
                val active = value == selected
                Surface(
                    onClick = { onSelect(value) },
                    modifier = Modifier.weight(1f),
                    shape = RoundedCornerShape(8.dp),
                    color = if (active) OnlineGreen.copy(alpha = 0.18f) else ZincSurface,
                    border = BorderStroke(1.dp, if (active) OnlineGreen else ZincBorder),
                ) {
                    Box(Modifier.padding(vertical = 10.dp), contentAlignment = Alignment.Center) {
                        Text(label, color = if (active) OnlineGreen else ZincText, fontSize = 13.sp)
                    }
                }
            }
        }
    }
}

@Composable
private fun SwitchRow(label: String, checked: Boolean, onChange: (Boolean) -> Unit) {
    Surface(
        shape = RoundedCornerShape(10.dp),
        color = ZincSurface,
        border = BorderStroke(1.dp, ZincBorder),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(label, color = ZincText, fontSize = 14.sp)
            Switch(
                checked = checked,
                onCheckedChange = onChange,
                colors = SwitchDefaults.colors(checkedThumbColor = Color.White, checkedTrackColor = OnlineGreen),
            )
        }
    }
}
