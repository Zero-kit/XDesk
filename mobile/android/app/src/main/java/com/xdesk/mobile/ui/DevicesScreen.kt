package com.xdesk.mobile.ui

import android.graphics.BitmapFactory
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Laptop
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.PowerSettingsNew
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.RestartAlt
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Smartphone
import androidx.compose.material.icons.filled.StopCircle
import androidx.compose.material.icons.filled.Tag
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareState
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.theme.PulseOnlineDot
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.staggeredCardEnter
import kotlinx.coroutines.launch

private fun osIconFor(os: String): ImageVector {
    val low = os.lowercase()
    return when {
        low.contains("android") || low.contains("ios") || low.contains("iphone") || low.contains("ipad") -> Icons.Default.Smartphone
        low.contains("mac") || low.contains("darwin") -> Icons.Default.Laptop
        else -> Icons.Default.Computer
    }
}

private fun formatLastSeen(ts: Long): String {
    if (ts <= 0L) return ""
    val diffSec = ((System.currentTimeMillis() / 1000L) - ts).coerceAtLeast(0L)
    return when {
        diffSec < 60 -> "刚刚活跃"
        diffSec < 3600 -> "${diffSec / 60} 分钟前活跃"
        diffSec < 86400 -> "${diffSec / 3600} 小时前活跃"
        else -> "${diffSec / 86400} 天前活跃"
    }
}

private fun compareSemver(a: String, b: String): Int {
    val pa = a.removePrefix("v").split(".").map { it.toIntOrNull() ?: 0 }
    val pb = b.removePrefix("v").split(".").map { it.toIntOrNull() ?: 0 }
    val len = maxOf(pa.size, pb.size)
    for (i in 0 until len) {
        val va = pa.getOrElse(i) { 0 }
        val vb = pb.getOrElse(i) { 0 }
        if (va != vb) return va.compareTo(vb)
    }
    return 0
}

@Composable
fun DevicesScreen(
    session: AuthSession,
    localDeviceId: String,
    api: XDeskApi,
    health: HealthInfo?,
    deviceUpdateTick: Int = 0,
    shareState: ScreenShareState,
    onStartScreenShare: () -> Unit,
    onStopScreenShare: () -> Unit,
    onConnect: (DeviceItem) -> Unit,
    onLogout: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var devices by remember { mutableStateOf<List<DeviceItem>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var errorMsg by remember { mutableStateOf("") }
    var activeGroup by remember { mutableStateOf("ALL") }
    var searchQuery by remember { mutableStateOf("") }

    // Dialog states
    var renameTarget by remember { mutableStateOf<DeviceItem?>(null) }
    var renameText by remember { mutableStateOf("") }
    var metaTarget by remember { mutableStateOf<DeviceItem?>(null) }
    var metaGroup by remember { mutableStateOf("") }
    var metaNotes by remember { mutableStateOf("") }
    var confirmAction by remember { mutableStateOf<Pair<DeviceItem, String>?>(null) } // "reboot" | "shutdown" | "delete"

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

    LaunchedEffect(session.token, shareState.sharing) {
        api.registerMobileDevice(session, localDeviceId, allowRemote = shareState.sharing)
        refresh()
    }

    LaunchedEffect(deviceUpdateTick) {
        if (deviceUpdateTick > 0) refresh()
    }

    val groups = remember(devices) {
        devices.mapNotNull { it.groupName.trim().ifEmpty { null } }.distinct().sorted()
    }

    val filteredDevices = remember(devices, activeGroup, searchQuery, localDeviceId) {
        val q = searchQuery.trim().lowercase()
        devices
            .filter { d ->
                if (activeGroup != "ALL" && d.groupName.trim() != activeGroup) return@filter false
                if (q.isEmpty()) return@filter true
                d.name.lowercase().contains(q) ||
                    d.os.lowercase().contains(q) ||
                    d.groupName.lowercase().contains(q) ||
                    d.notes.lowercase().contains(q)
            }
            .sortedWith(
                compareByDescending<DeviceItem> { it.online && it.allowRemoteControl }
                    .thenByDescending { it.id == localDeviceId }
                    .thenByDescending { it.online }
                    .thenBy { it.name.lowercase() }
            )
    }

    val onlineCount = remember(devices) { devices.count { it.online } }
    val serverVersion = health?.version.orEmpty()
    val outdatedOnlineDesktops = remember(devices, serverVersion, localDeviceId) {
        if (serverVersion.isBlank()) emptyList()
        else devices.filter { d ->
            val isMobile = d.os.contains("android", ignoreCase = true) ||
                d.os.contains("ios", ignoreCase = true) ||
                d.os.contains("iphone", ignoreCase = true) ||
                d.os.contains("ipad", ignoreCase = true)
            d.online && d.allowRemoteControl && d.id != localDeviceId && !isMobile &&
                d.version.isNotBlank() && compareSemver(serverVersion, d.version) > 0
        }
    }
    var batchUpdating by remember { mutableStateOf(false) }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(colors.bg)
            .padding(horizontal = 16.dp),
    ) {
        // Top Header aligned with Desktop AppShell
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = 12.dp, bottom = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Column {
                Text("我的设备", color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        "共 ${devices.size} 台 · $onlineCount 台在线",
                        color = colors.muted,
                        fontSize = 11.sp,
                        fontFamily = FontFamily.Monospace,
                    )
                    if (health != null) {
                        Box(Modifier.size(6.dp).background(colors.online, CircleShape))
                        Text(
                            "${health.rttMs}ms",
                            color = colors.muted,
                            fontSize = 11.sp,
                            fontFamily = FontFamily.Monospace,
                        )
                    }
                }
            }

            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                Surface(
                    onClick = { if (shareState.sharing) onStopScreenShare() else onStartScreenShare() },
                    shape = RoundedCornerShape(8.dp),
                    color = if (shareState.sharing) colors.onlineSurface else colors.surface,
                    border = BorderStroke(1.dp, if (shareState.sharing) colors.onlineBorder else colors.border),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        Icon(
                            if (shareState.sharing) Icons.Default.StopCircle else Icons.Default.Cast,
                            contentDescription = null,
                            tint = if (shareState.sharing) colors.online else colors.text,
                            modifier = Modifier.size(14.dp),
                        )
                        Text(
                            if (shareState.sharing) "共享中" else "共享屏幕",
                            color = if (shareState.sharing) colors.online else colors.text,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
                Surface(
                    onClick = { refresh() },
                    shape = RoundedCornerShape(8.dp),
                    color = colors.surface,
                    border = BorderStroke(1.dp, colors.border),
                ) {
                    Box(modifier = Modifier.padding(7.dp)) {
                        Icon(Icons.Default.Refresh, contentDescription = "刷新", tint = colors.text, modifier = Modifier.size(16.dp))
                    }
                }
            }
        }

        // Active screen share banner
        if (shareState.sharing) {
            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(bottom = 10.dp),
                shape = RoundedCornerShape(8.dp),
                color = colors.onlineSurface,
                border = BorderStroke(1.dp, colors.onlineBorder),
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        modifier = Modifier.weight(1f),
                    ) {
                        Box(Modifier.size(8.dp).background(colors.online, CircleShape))
                        Text(
                            if (shareState.viewerCount > 0)
                                "正在共享本机屏幕（仅观看）· ${shareState.viewerCount} 人观看中"
                            else
                                "正在共享本机屏幕（仅观看）· 等待其他端观看",
                            color = colors.online,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                    TextButton(
                        onClick = onStopScreenShare,
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                    ) {
                        Text("停止", color = colors.danger, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }

        // Batch remote update banner when 2+ outdated online desktop devices exist
        if (outdatedOnlineDesktops.size >= 2) {
            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(bottom = 10.dp),
                shape = RoundedCornerShape(8.dp),
                color = colors.warningSurface,
                border = BorderStroke(1.dp, colors.warning.copy(alpha = 0.35f)),
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        "检测到 ${outdatedOnlineDesktops.size} 台在线设备有新版本",
                        color = colors.warning,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.weight(1f),
                    )
                    Surface(
                        onClick = {
                            if (batchUpdating) return@Surface
                            batchUpdating = true
                            scope.launch {
                                var okCount = 0
                                outdatedOnlineDesktops.forEach { d ->
                                    if (api.sendDeviceCommand(session, d.id, "update").isSuccess) okCount++
                                }
                                batchUpdating = false
                                Toast.makeText(context, "已向 $okCount 台设备下发更新指令", Toast.LENGTH_SHORT).show()
                            }
                        },
                        enabled = !batchUpdating,
                        shape = RoundedCornerShape(6.dp),
                        color = colors.warning,
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Icon(Icons.Default.Download, contentDescription = null, tint = Color.White, modifier = Modifier.size(13.dp))
                            Text(
                                if (batchUpdating) "下发中…" else "一键更新全部 (${outdatedOnlineDesktops.size})",
                                color = Color.White,
                                fontSize = 11.sp,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                    }
                }
            }
        }

        // Search input
        ZincInput(
            value = searchQuery,
            onValueChange = { searchQuery = it },
            placeholder = "搜索设备名、分组或备注…",
            leadingIcon = Icons.Default.Search,
            height = 38.dp,
            trailing = if (searchQuery.isNotEmpty()) {
                {
                    IconButton(onClick = { searchQuery = "" }, modifier = Modifier.size(24.dp)) {
                        Icon(Icons.Default.Close, contentDescription = "清空", tint = colors.muted, modifier = Modifier.size(14.dp))
                    }
                }
            } else null,
            modifier = Modifier
                .fillMaxWidth()
                .padding(bottom = if (groups.isNotEmpty()) 8.dp else 10.dp),
        )

        // Group filter chips
        if (groups.isNotEmpty()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState())
                    .padding(bottom = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                (listOf("ALL" to "全部") + groups.map { it to it }).forEach { (id, label) ->
                    val active = activeGroup == id
                    Surface(
                        onClick = { activeGroup = id },
                        shape = RoundedCornerShape(999.dp),
                        color = if (active) colors.primary else colors.surface,
                        border = BorderStroke(1.dp, if (active) Color.Transparent else colors.border),
                    ) {
                        Text(
                            label,
                            color = if (active) colors.onPrimary else colors.muted,
                            fontSize = 11.sp,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier.padding(horizontal = 11.dp, vertical = 4.dp),
                        )
                    }
                }
            }
        }

        if (errorMsg.isNotEmpty()) {
            Text(errorMsg, color = colors.danger, fontSize = 12.sp, modifier = Modifier.padding(bottom = 8.dp))
        }

        if (loading && devices.isEmpty()) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = colors.online, strokeWidth = 2.5.dp)
            }
        } else if (filteredDevices.isEmpty()) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Icon(Icons.Default.Computer, contentDescription = null, tint = colors.muted, modifier = Modifier.size(32.dp))
                    Text("暂无匹配的设备", color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.Medium)
                    Text("在电脑上安装并登录同账号的 XDesk 即可在此控制", color = colors.muted, fontSize = 12.sp)
                }
            }
        } else {
            LazyColumn(
                verticalArrangement = Arrangement.spacedBy(12.dp),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                itemsIndexed(filteredDevices, key = { _, it -> it.id }) { idx, dev ->
                    Box(modifier = Modifier.staggeredCardEnter(idx)) {
                    ZincDeviceCard(
                        session = session,
                        api = api,
                        device = dev,
                        isSelf = dev.id == localDeviceId,
                        serverVersion = health?.version.orEmpty(),
                        onlineCount = onlineCount,
                        shareState = shareState,
                        onConnect = { onConnect(dev) },
                        onStartScreenShare = onStartScreenShare,
                        onStopScreenShare = onStopScreenShare,
                        onRename = {
                            renameTarget = dev
                            renameText = dev.name
                        },
                        onEditMeta = {
                            metaTarget = dev
                            metaGroup = dev.groupName
                            metaNotes = dev.notes
                        },
                        onRemoteUpdate = {
                            scope.launch {
                                api.sendDeviceCommand(session, dev.id, "update")
                                    .onSuccess { Toast.makeText(context, "已下发远程更新指令", Toast.LENGTH_SHORT).show() }
                                    .onFailure { Toast.makeText(context, it.message ?: "下发失败", Toast.LENGTH_SHORT).show() }
                            }
                        },
                        onRequestPower = { action -> confirmAction = dev to action },
                        onRequestDelete = { confirmAction = dev to "delete" },
                        onWake = {
                            scope.launch {
                                api.wakeDevice(session, dev.id)
                                    .onSuccess { Toast.makeText(context, "已发送 WoL 唤醒包", Toast.LENGTH_SHORT).show() }
                                    .onFailure { Toast.makeText(context, it.message ?: "唤醒失败", Toast.LENGTH_SHORT).show() }
                            }
                        },
                    )
                    }
                }
            }
        }
    }

    // Rename dialog
    renameTarget?.let { target ->
        ZincDialog(
            title = "重命名设备",
            onDismiss = { renameTarget = null },
            confirmText = "保存",
            onConfirm = {
                val nextName = renameText.trim()
                renameTarget = null
                if (nextName.isNotEmpty()) {
                    scope.launch {
                        api.updateDevice(session, target.id, name = nextName)
                            .onSuccess { refresh() }
                            .onFailure { Toast.makeText(context, it.message ?: "重命名失败", Toast.LENGTH_SHORT).show() }
                    }
                }
            },
        ) {
            ZincInput(
                value = renameText,
                onValueChange = { renameText = it },
                label = "设备名称",
                placeholder = "请输入设备名称",
            )
        }
    }

    // Group & Notes dialog
    metaTarget?.let { target ->
        ZincDialog(
            title = "分组与备注",
            onDismiss = { metaTarget = null },
            confirmText = "保存",
            onConfirm = {
                val g = metaGroup.trim()
                val n = metaNotes.trim()
                metaTarget = null
                scope.launch {
                    api.updateDevice(session, target.id, groupName = g, notes = n)
                        .onSuccess { refresh() }
                        .onFailure { Toast.makeText(context, it.message ?: "保存失败", Toast.LENGTH_SHORT).show() }
                }
            },
        ) {
            ZincInput(
                value = metaGroup,
                onValueChange = { metaGroup = it },
                label = "分组",
                placeholder = "如：公司、家里、服务器",
            )
            ZincInput(
                value = metaNotes,
                onValueChange = { metaNotes = it },
                label = "备注说明",
                placeholder = "可选备注",
            )
        }
    }

    // Confirmation dialog for reboot / shutdown / delete
    confirmAction?.let { (target, act) ->
        val (title, body, btnText) = when (act) {
            "reboot" -> Triple("确认重启设备？", "将向「${target.name}」发送远程重启指令。", "确认重启")
            "shutdown" -> Triple("确认关闭设备？", "将向「${target.name}」发送远程关机指令，关机后需通过 WoL 唤醒或现场开机。", "确认关机")
            else -> Triple("确认移除设备？", "将从当前账号移除「${target.name}」。", "确认移除")
        }
        ZincDialog(
            title = title,
            onDismiss = { confirmAction = null },
            confirmText = btnText,
            danger = true,
            onConfirm = {
                confirmAction = null
                scope.launch {
                    if (act == "delete") {
                        api.deleteDevice(session, target.id)
                            .onSuccess { refresh() }
                            .onFailure { Toast.makeText(context, it.message ?: "移除失败", Toast.LENGTH_SHORT).show() }
                    } else {
                        api.sendDeviceCommand(session, target.id, act)
                            .onSuccess {
                                val msg = if (act == "reboot") "已下发重启指令" else "已下发关机指令"
                                Toast.makeText(context, msg, Toast.LENGTH_SHORT).show()
                            }
                            .onFailure { Toast.makeText(context, it.message ?: "指令下发失败", Toast.LENGTH_SHORT).show() }
                    }
                }
            },
        ) {
            Text(body, color = colors.muted, fontSize = 13.sp)
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ZincDeviceCard(
    session: AuthSession,
    api: XDeskApi,
    device: DeviceItem,
    isSelf: Boolean,
    serverVersion: String,
    onlineCount: Int,
    shareState: ScreenShareState,
    onConnect: () -> Unit,
    onStartScreenShare: () -> Unit,
    onStopScreenShare: () -> Unit,
    onRename: () -> Unit,
    onEditMeta: () -> Unit,
    onRemoteUpdate: () -> Unit,
    onRequestPower: (String) -> Unit,
    onRequestDelete: () -> Unit,
    onWake: () -> Unit,
) {
    val colors = XDeskColors
    val scope = rememberCoroutineScope()
    val isMobileDevice = device.os.contains("android", ignoreCase = true) ||
        device.os.contains("ios", ignoreCase = true) ||
        device.os.contains("iphone", ignoreCase = true) ||
        device.os.contains("ipad", ignoreCase = true)
    val isMobileController = isMobileDevice && !device.allowRemoteControl
    val isMobileSharing = isMobileDevice && device.online && device.allowRemoteControl
    val canConnect = device.online && device.allowRemoteControl && !isSelf
    val canRemoteManage = device.online && device.allowRemoteControl && !isSelf && !isMobileDevice
    val isOutdated = serverVersion.isNotBlank() && device.version.isNotBlank() && compareSemver(serverVersion, device.version) > 0

    var previewBytes by remember(device.id, device.online) { mutableStateOf<ByteArray?>(null) }
    var refreshingPreview by remember { mutableStateOf(false) }
    var menuExpanded by remember { mutableStateOf(false) }

    LaunchedEffect(device.id, device.online, device.allowRemoteControl) {
        if (canConnect && !isMobileDevice) {
            previewBytes = api.fetchPreviewJpeg(session, device.id, refresh = false)
        }
    }

    val bmp = remember(previewBytes) {
        previewBytes?.let { runCatching { BitmapFactory.decodeByteArray(it, 0, it.size) }.getOrNull() }
    }

    val hardwareChips = remember(device) {
        buildList {
            if (device.resolution.isNotBlank()) add(device.resolution)
            if (device.refreshRate > 0) add("${device.refreshRate} Hz")
            device.codecs.split(",").map { it.trim() }.filter { it.isNotEmpty() }.forEach { add(it) }
        }
    }

    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(10.dp),
        color = colors.surface,
        border = BorderStroke(1.dp, colors.border),
    ) {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            // 16:9 Preview Area (matching desktop DeviceCard.tsx)
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(132.dp)
                    .clip(RoundedCornerShape(8.dp))
                    .background(colors.surfaceSubtle)
                    .clickable(enabled = canConnect, onClick = onConnect),
                contentAlignment = Alignment.Center,
            ) {
                if (canConnect && bmp != null) {
                    Image(
                        bitmap = bmp.asImageBitmap(),
                        contentDescription = "${device.name} 桌面预览",
                        contentScale = ContentScale.Crop,
                        modifier = Modifier.fillMaxSize(),
                    )
                } else {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(osIconFor(device.os), contentDescription = null, tint = colors.muted, modifier = Modifier.size(24.dp))
                        Text(
                            when {
                                isMobileSharing -> "移动端正在共享屏幕（仅观看）"
                                isMobileController -> "移动端 · 仅控制端"
                                isSelf -> "当前本机"
                                !device.online -> "设备离线"
                                !device.allowRemoteControl -> "已开启隐私隔离"
                                else -> "等待预览画面…"
                            },
                            color = colors.muted,
                            fontSize = 11.sp,
                        )
                    }
                }

                // Top-right refresh preview button
                if (canConnect && !isMobileDevice) {
                    Surface(
                        onClick = {
                            if (!refreshingPreview) {
                                refreshingPreview = true
                                scope.launch {
                                    previewBytes = api.fetchPreviewJpeg(session, device.id, refresh = true)
                                    refreshingPreview = false
                                }
                            }
                        },
                        shape = RoundedCornerShape(6.dp),
                        color = Color.Black.copy(alpha = 0.55f),
                        modifier = Modifier
                            .align(Alignment.TopEnd)
                            .padding(6.dp),
                    ) {
                        Icon(
                            Icons.Default.Refresh,
                            contentDescription = "刷新预览",
                            tint = Color.White.copy(alpha = 0.9f),
                            modifier = Modifier.padding(5.dp).size(14.dp),
                        )
                    }
                }

                // Bottom-right CPU · MEM pill
                if (device.online && ((device.cpuPercent ?: 0.0) > 0.0 || (device.memPercent ?: 0.0) > 0.0)) {
                    val cpu = (device.cpuPercent ?: 0.0).toInt()
                    val mem = (device.memPercent ?: 0.0).toInt()
                    Surface(
                        shape = RoundedCornerShape(4.dp),
                        color = Color.Black.copy(alpha = 0.62f),
                        modifier = Modifier
                            .align(Alignment.BottomEnd)
                            .padding(6.dp),
                    ) {
                        Text(
                            "CPU $cpu% · 内存 $mem%",
                            color = Color.White.copy(alpha = 0.95f),
                            fontSize = 10.sp,
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                }
            }

            // Header: OS icon + Name + Badges + Status Pill + ⋯ Menu
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Row(
                    modifier = Modifier.weight(1f),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.Top,
                ) {
                    Surface(
                        shape = RoundedCornerShape(8.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.border),
                        modifier = Modifier.size(36.dp),
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Icon(osIconFor(device.os), contentDescription = null, tint = colors.text, modifier = Modifier.size(18.dp))
                        }
                    }

                    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        Text(
                            device.name,
                            color = colors.text,
                            fontSize = 15.sp,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                        ) {
                            if (isSelf) {
                                MiniTag("本机", colors.surfaceSubtle, colors.border, colors.muted)
                            }
                            if (device.version.isNotBlank()) {
                                MiniTag(
                                    "v${device.version}",
                                    if (isOutdated) colors.warningSurface else colors.surfaceSubtle,
                                    if (isOutdated) colors.warning.copy(alpha = 0.35f) else colors.border,
                                    if (isOutdated) colors.warning else colors.muted,
                                    mono = true,
                                )
                            }
                            val osGpu = listOf(device.os, device.gpu).filter { it.isNotBlank() }.joinToString(" · ")
                            if (osGpu.isNotBlank()) {
                                Text(
                                    osGpu,
                                    color = colors.muted,
                                    fontSize = 11.sp,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }

                // Right status pill + ⋯ menu
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                    val (pillText, pillOnline) = when {
                        isMobileSharing -> "共享中" to true
                        isMobileController -> "仅控制端" to false
                        device.online && device.allowRemoteControl -> "在线" to true
                        device.online -> "未开启被控" to false
                        else -> "离线" to false
                    }
                    Surface(
                        shape = RoundedCornerShape(999.dp),
                        color = if (pillOnline) colors.onlineSurface else colors.surfaceSubtle,
                        border = BorderStroke(1.dp, if (pillOnline) colors.onlineBorder else colors.border),
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            if (!isMobileController) {
                                PulseOnlineDot(
                                    color = if (pillOnline) colors.online else colors.muted,
                                    active = pillOnline,
                                    dotSize = 6.dp,
                                )
                            }
                            Text(
                                pillText,
                                color = if (pillOnline) colors.online else colors.muted,
                                fontSize = 11.sp,
                                fontWeight = FontWeight.Medium,
                            )
                        }
                    }

                    Box {
                        IconButton(onClick = { menuExpanded = true }, modifier = Modifier.size(28.dp)) {
                            Icon(Icons.Default.MoreVert, contentDescription = "设备操作", tint = colors.muted, modifier = Modifier.size(16.dp))
                        }
                        DropdownMenu(
                            expanded = menuExpanded,
                            onDismissRequest = { menuExpanded = false },
                            containerColor = colors.surface,
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(1.dp, colors.border),
                            shadowElevation = 4.dp,
                        ) {
                            DropdownMenuItem(
                                text = { Text("重命名", color = colors.text, fontSize = 13.sp) },
                                leadingIcon = { Icon(Icons.Default.Edit, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; onRename() },
                            )
                            DropdownMenuItem(
                                text = { Text("分组与备注", color = colors.text, fontSize = 13.sp) },
                                leadingIcon = { Icon(Icons.Default.Tag, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; onEditMeta() },
                            )
                            if (canRemoteManage) {
                                HorizontalDivider(color = colors.border)
                                DropdownMenuItem(
                                    text = { Text(if (isOutdated) "更新客户端 · 新版" else "远程更新客户端", color = colors.text, fontSize = 13.sp) },
                                    leadingIcon = { Icon(Icons.Default.Download, contentDescription = null, tint = colors.online, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRemoteUpdate() },
                                )
                                DropdownMenuItem(
                                    text = { Text("重启设备", color = colors.text, fontSize = 13.sp) },
                                    leadingIcon = { Icon(Icons.Default.RestartAlt, contentDescription = null, tint = colors.warning, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRequestPower("reboot") },
                                )
                                DropdownMenuItem(
                                    text = { Text("关机", color = colors.danger, fontSize = 13.sp) },
                                    leadingIcon = { Icon(Icons.Default.PowerSettingsNew, contentDescription = null, tint = colors.danger, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRequestPower("shutdown") },
                                )
                            }
                            HorizontalDivider(color = colors.border)
                            DropdownMenuItem(
                                text = { Text("移除设备", color = colors.danger, fontSize = 13.sp) },
                                leadingIcon = { Icon(Icons.Default.Delete, contentDescription = null, tint = colors.danger, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; onRequestDelete() },
                            )
                        }
                    }
                }
            }

            // Group & Notes
            if (device.groupName.isNotBlank() || device.notes.isNotBlank()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    if (device.groupName.isNotBlank()) {
                        Box(modifier = Modifier.align(Alignment.CenterVertically)) {
                            MiniTag(device.groupName, colors.onlineSurface, colors.onlineBorder, colors.online)
                        }
                    }
                    if (device.notes.isNotBlank()) {
                        Text(
                            device.notes,
                            color = colors.muted,
                            fontSize = 11.sp,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                }
            }

            // Monospace hardware chips
            if (hardwareChips.isNotEmpty()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    hardwareChips.forEach { chip ->
                        Surface(
                            shape = RoundedCornerShape(4.dp),
                            color = colors.surfaceSubtle,
                        ) {
                            Text(
                                chip,
                                color = colors.muted,
                                fontSize = 11.sp,
                                fontFamily = FontFamily.Monospace,
                                modifier = Modifier.padding(horizontal = 7.dp, vertical = 3.dp),
                            )
                        }
                    }
                }
            }

            // Footer Action Bar (matching desktop DeviceCard.tsx)
            HorizontalDivider(color = colors.border)
            when {
                canConnect -> {
                    Button(
                        onClick = onConnect,
                        modifier = Modifier.fillMaxWidth().height(38.dp),
                        shape = RoundedCornerShape(8.dp),
                    ) {
                        Text(if (isMobileSharing) "观看屏幕" else "连接", fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                    }
                }
                isSelf -> {
                    if (shareState.sharing) {
                        OutlinedButton(
                            onClick = onStopScreenShare,
                            modifier = Modifier.fillMaxWidth().height(38.dp),
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.45f)),
                            colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.danger),
                        ) {
                            Icon(Icons.Default.StopCircle, contentDescription = null, modifier = Modifier.size(15.dp))
                            Spacer(Modifier.width(6.dp))
                            Text("停止共享本机屏幕", fontSize = 13.sp, fontWeight = FontWeight.Medium)
                        }
                    } else {
                        OutlinedButton(
                            onClick = onStartScreenShare,
                            modifier = Modifier.fillMaxWidth().height(38.dp),
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(1.dp, colors.border),
                        ) {
                            Icon(Icons.Default.Cast, contentDescription = null, tint = colors.text, modifier = Modifier.size(15.dp))
                            Spacer(Modifier.width(6.dp))
                            Text("共享本机屏幕（仅观看）", color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
                        }
                    }
                }
                !device.online && !isMobileController && device.macAddress.isNotBlank() && onlineCount > 0 -> {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        val seen = formatLastSeen(device.lastSeenAt)
                        Text(
                            if (seen.isNotEmpty()) "离线 · $seen" else "设备离线",
                            color = colors.muted,
                            fontSize = 12.sp,
                            modifier = Modifier.weight(1f),
                        )
                        OutlinedButton(
                            onClick = onWake,
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(1.dp, colors.border),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        ) {
                            Icon(Icons.Default.PowerSettingsNew, contentDescription = null, tint = colors.text, modifier = Modifier.size(14.dp))
                            Spacer(Modifier.width(4.dp))
                            Text("唤醒开机", color = colors.text, fontSize = 12.sp)
                        }
                    }
                }
                else -> {
                    val seen = formatLastSeen(device.lastSeenAt)
                    val label = when {
                        isMobileController -> if (seen.isNotEmpty()) "仅控制端 · $seen" else "移动端 · 仅控制端"
                        !device.online -> if (seen.isNotEmpty()) "离线 · $seen" else "设备离线"
                        else -> "该设备禁止被控"
                    }
                    Surface(
                        modifier = Modifier.fillMaxWidth().height(36.dp),
                        shape = RoundedCornerShape(8.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.border),
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Text(label, color = colors.muted, fontSize = 12.sp)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun MiniTag(
    text: String,
    bg: Color,
    border: Color,
    fg: Color,
    mono: Boolean = false,
) {
    Surface(
        shape = RoundedCornerShape(4.dp),
        color = bg,
        border = BorderStroke(1.dp, border),
    ) {
        Text(
            text,
            color = fg,
            fontSize = 10.sp,
            fontFamily = if (mono) FontFamily.Monospace else FontFamily.Default,
            fontWeight = FontWeight.Medium,
            modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
        )
    }
}
