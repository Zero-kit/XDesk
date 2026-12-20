package com.xdesk.mobile.ui

import android.graphics.BitmapFactory
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.PowerSettingsNew
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AppUpdateInfo
import com.xdesk.mobile.data.AppUpdater
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.ui.theme.*
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun DevicesScreen(
    session: AuthSession,
    api: XDeskApi,
    onConnect: (DeviceItem) -> Unit,
    onOpenPrefs: () -> Unit,
    onLogout: () -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val updater = remember { AppUpdater() }

    var devices by remember { mutableStateOf<List<DeviceItem>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var errorMsg by remember { mutableStateOf("") }

    var updateInfo by remember { mutableStateOf<AppUpdateInfo?>(null) }
    var updateDialogOpen by remember { mutableStateOf(false) }
    var downloading by remember { mutableStateOf(false) }
    var downloadPct by remember { mutableStateOf(0) }
    var downloadedBytes by remember { mutableStateOf(0L) }
    var totalBytes by remember { mutableStateOf(-1L) }
    var updateErr by remember { mutableStateOf("") }

    fun refresh() {
        loading = true
        errorMsg = ""
        scope.launch {
            api.listDevices(session)
                .onSuccess { devices = it }
                .onFailure {
                    if (it is SecurityException) {
                        onLogout()
                    } else {
                        errorMsg = it.message ?: "加载失败"
                    }
                }
            loading = false
        }
    }

    LaunchedEffect(Unit) {
        refresh()
        updater.checkForUpdates().onSuccess { info ->
            if (info.hasUpdate) updateInfo = info
        }
    }

    Scaffold(
        containerColor = ZincBg,
        topBar = {
            TopAppBar(
                colors = TopAppBarDefaults.topAppBarColors(containerColor = ZincBg),
                title = {
                    Column {
                        Text("我的设备", color = ZincText, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                        Text(session.username, color = ZincMuted, fontSize = 11.sp)
                    }
                },
                actions = {
                    val upd = updateInfo
                    if (upd != null && upd.hasUpdate) {
                        Surface(
                            onClick = { updateDialogOpen = true },
                            shape = RoundedCornerShape(999.dp),
                            color = OnlineGreen.copy(alpha = 0.16f),
                            border = BorderStroke(1.dp, OnlineGreen.copy(alpha = 0.45f)),
                            modifier = Modifier.padding(end = 4.dp),
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Icon(Icons.Default.Download, contentDescription = null, tint = OnlineGreen, modifier = Modifier.size(13.dp))
                                Text("v${upd.latestVersion}", color = OnlineGreen, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
                            }
                        }
                    }
                    IconButton(onClick = { refresh() }) {
                        Icon(Icons.Default.Refresh, contentDescription = "刷新", tint = ZincText)
                    }
                    IconButton(onClick = onOpenPrefs) {
                        Icon(Icons.Default.Settings, contentDescription = "设置", tint = ZincText)
                    }
                },
            )
        },
    ) { padding ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(padding)
                .padding(horizontal = 16.dp),
        ) {
            if (errorMsg.isNotEmpty()) {
                Text(errorMsg, color = DangerRed, fontSize = 12.sp, modifier = Modifier.padding(bottom = 8.dp))
            }

            if (loading && devices.isEmpty()) {
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(color = OnlineGreen)
                }
            } else if (devices.isEmpty()) {
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    Text("暂无绑定的被控设备", color = ZincMuted, fontSize = 14.sp)
                }
            } else {
                LazyColumn(
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                    contentPadding = PaddingValues(vertical = 8.dp),
                ) {
                    items(devices, key = { it.id }) { dev ->
                        DeviceRowCard(
                            session = session,
                            api = api,
                            device = dev,
                            onConnect = { onConnect(dev) },
                            onWake = {
                                scope.launch {
                                    api.wakeDevice(session, dev.id)
                                        .onSuccess {
                                            Toast.makeText(context, "已发送 WoL 唤醒包", Toast.LENGTH_SHORT).show()
                                        }
                                        .onFailure {
                                            Toast.makeText(context, it.message ?: "唤醒失败", Toast.LENGTH_SHORT).show()
                                        }
                                }
                            },
                        )
                    }
                }
            }
        }
    }

    val upd = updateInfo
    if (updateDialogOpen && upd != null) {
        AlertDialog(
            onDismissRequest = { if (!downloading) updateDialogOpen = false },
            containerColor = ZincSurface,
            title = { Text("发现新版本 v${upd.latestVersion}", color = ZincText, fontSize = 16.sp, fontWeight = FontWeight.SemiBold) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text("当前版本 v${upd.currentVersion}，点击下方按钮将自动下载最新 APK 并拉起系统安装器。", color = ZincMuted, fontSize = 13.sp)
                    if (downloading) {
                        if (totalBytes > 0 && downloadPct >= 0) {
                            LinearProgressIndicator(
                                progress = { downloadPct / 100f },
                                modifier = Modifier.fillMaxWidth().height(6.dp).clip(RoundedCornerShape(999.dp)),
                                color = OnlineGreen,
                                trackColor = ZincSurfaceSubtle,
                            )
                            val dlMb = downloadedBytes / (1024f * 1024f)
                            val totMb = totalBytes / (1024f * 1024f)
                            Text(
                                String.format("正在下载… %.1f / %.1f MB (%d%%)", dlMb, totMb, downloadPct),
                                color = ZincText,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace,
                            )
                        } else {
                            LinearProgressIndicator(
                                modifier = Modifier.fillMaxWidth().height(6.dp).clip(RoundedCornerShape(999.dp)),
                                color = OnlineGreen,
                                trackColor = ZincSurfaceSubtle,
                            )
                            val dlMb = downloadedBytes / (1024f * 1024f)
                            Text(
                                String.format("正在下载… 已接收 %.1f MB", dlMb),
                                color = ZincText,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace,
                            )
                        }
                    }
                    if (updateErr.isNotEmpty()) {
                        Text(updateErr, color = DangerRed, fontSize = 12.sp)
                    }
                }
            },
            confirmButton = {
                Button(
                    enabled = !downloading,
                    onClick = {
                        downloading = true
                        downloadPct = 0
                        downloadedBytes = 0L
                        totalBytes = -1L
                        updateErr = ""
                        scope.launch {
                            updater.downloadApk(context, upd.downloadUrl, upd.latestVersion) { pct, dl, tot ->
                                downloadPct = pct
                                downloadedBytes = dl
                                totalBytes = tot
                            }.onSuccess { file ->
                                downloading = false
                                updateDialogOpen = false
                                updater.launchInstaller(context, file)
                            }.onFailure { err ->
                                downloading = false
                                updateErr = err.message ?: "下载失败"
                            }
                        }
                    },
                ) {
                    Text(if (downloading) "下载中…" else "下载并安装")
                }
            },
            dismissButton = {
                if (!downloading) {
                    TextButton(onClick = { updateDialogOpen = false }) { Text("稍后") }
                }
            },
        )
    }
}

@Composable
private fun DeviceRowCard(
    session: AuthSession,
    api: XDeskApi,
    device: DeviceItem,
    onConnect: () -> Unit,
    onWake: () -> Unit,
) {
    var previewBytes by remember(device.id, device.online) { mutableStateOf<ByteArray?>(null) }

    LaunchedEffect(device.id, device.online) {
        if (device.online && device.allowRemoteControl) {
            previewBytes = api.fetchPreviewJpeg(session, device.id)
        }
    }

    val bmp = remember(previewBytes) {
        previewBytes?.let { runCatching { BitmapFactory.decodeByteArray(it, 0, it.size) }.getOrNull() }
    }

    Surface(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(enabled = device.online && device.allowRemoteControl, onClick = onConnect),
        shape = RoundedCornerShape(12.dp),
        color = ZincSurface,
        border = BorderStroke(1.dp, ZincBorder),
    ) {
        Column {
            if (device.online && bmp != null) {
                Image(
                    bitmap = bmp.asImageBitmap(),
                    contentDescription = device.name,
                    contentScale = ContentScale.Crop,
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(140.dp)
                        .clip(RoundedCornerShape(topStart = 12.dp, topEnd = 12.dp)),
                )
            }
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(14.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Box(
                            modifier = Modifier
                                .size(8.dp)
                                .background(if (device.online) OnlineGreen else ZincBorder, CircleShape),
                        )
                        Text(device.name, color = ZincText, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
                    }
                    val meta = buildString {
                        if (device.os.isNotBlank()) append(device.os)
                        if (device.resolution.isNotBlank()) append(" · ${device.resolution}")
                        if (device.refreshRate > 0) append("@${device.refreshRate}")
                    }
                    if (meta.isNotBlank()) {
                        Text(meta, color = ZincMuted, fontSize = 12.sp)
                    }
                    if (device.online && (device.cpuPercent != null || device.memPercent != null)) {
                        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            device.cpuPercent?.let { cpu ->
                                Text(
                                    "CPU ${cpu.toInt()}%",
                                    color = if (cpu >= 85) WarnAmber else ZincMuted,
                                    fontSize = 11.sp,
                                    fontFamily = FontFamily.Monospace,
                                )
                            }
                            device.memPercent?.let { mem ->
                                Text(
                                    "MEM ${mem.toInt()}%",
                                    color = if (mem >= 85) WarnAmber else ZincMuted,
                                    fontSize = 11.sp,
                                    fontFamily = FontFamily.Monospace,
                                )
                            }
                        }
                    }
                }

                if (device.online && device.allowRemoteControl) {
                    Button(
                        onClick = onConnect,
                        shape = RoundedCornerShape(8.dp),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                    ) {
                        Text("连接", fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                    }
                } else if (!device.online) {
                    OutlinedButton(
                        onClick = onWake,
                        shape = RoundedCornerShape(8.dp),
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                    ) {
                        Icon(Icons.Default.PowerSettingsNew, contentDescription = null, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(4.dp))
                        Text("唤醒", fontSize = 12.sp)
                    }
                }
            }
        }
    }
}
