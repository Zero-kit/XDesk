package com.xdesk.mobile.ui

import com.xdesk.mobile.data.compareSemver
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.graphics.BitmapFactory
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Apps
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Laptop
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.PowerSettingsNew
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.RestartAlt
import androidx.compose.material.icons.filled.Smartphone
import androidx.compose.material.icons.filled.StopCircle
import androidx.compose.material.icons.filled.Tag
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareState
import com.xdesk.mobile.ui.theme.PulseOnlineDot
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

internal fun osIconFor(os: String): ImageVector {
    val low = os.lowercase()
    return when {
        isMobileOs(os) -> Icons.Default.Smartphone
        low.contains("mac") || low.contains("darwin") -> Icons.Default.Laptop
        else -> Icons.Default.Computer
    }
}

internal fun formatLastSeen(ts: Long): String {
    if (ts <= 0L) return ""
    val diffSec = ((System.currentTimeMillis() / 1000L) - ts).coerceAtLeast(0L)
    return when {
        diffSec < 60 -> msgText(R.string.active_just_now)
        diffSec < 3600 -> msgText(R.string.active_min_ago, diffSec / 60)
        diffSec < 86400 -> msgText(R.string.active_h_ago, diffSec / 3600)
        else -> msgText(R.string.active_d_ago, diffSec / 86400)
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ZincDeviceCard(
    session: AuthSession,
    api: XDeskApi,
    device: DeviceItem,
    isSelf: Boolean,
    serverVersion: String,
    onlineCount: Int,
    shareState: ScreenShareState,
    onConnect: () -> Unit,
    onViewOnly: () -> Unit,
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
    val isMobileDevice = isMobileOs(device.os)
    val isMobileController = isMobileDevice && !device.allowRemoteControl
    val isMobileSharing = isMobileDevice && device.online && device.allowRemoteControl
    val canConnect = device.online && device.allowRemoteControl && !isSelf
    val canRemoteManage = canConnect && !isMobileDevice
    val isOutdated = serverVersion.isNotBlank() && device.version.isNotBlank() && compareSemver(serverVersion, device.version) > 0

    var previewBytes by remember(device.id, device.online) { mutableStateOf<ByteArray?>(null) }
    var refreshingPreview by remember { mutableStateOf(false) }
    var showLauncher by remember(device.id, canRemoteManage) { mutableStateOf(false) }
    if (showLauncher && canRemoteManage) LauncherDialog(session, api, device, { showLauncher = false }, onConnect)
    var connectMenuExpanded by remember(device.id) { mutableStateOf(false) }
    var menuExpanded by remember { mutableStateOf(false) }

    LaunchedEffect(device.id, canRemoteManage) {
        if (canRemoteManage) {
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
                        contentDescription = msgText(R.string.desktop_preview, device.name),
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
                                isMobileSharing -> msgText(R.string.sharing_mobile_screen_view_only)
                                isMobileController -> msgText(R.string.mobile_client_only)
                                isSelf -> msgText(R.string.this_device_label)
                                !device.online -> msgText(R.string.device_offline)
                                !device.allowRemoteControl -> msgText(R.string.privacy_mode_enabled)
                                else -> msgText(R.string.waiting_for_preview)
                            },
                            color = colors.muted,
                            fontSize = 11.sp,
                        )
                    }
                }

                // Top-right refresh preview button
                if (canRemoteManage) {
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
                            contentDescription = msgText(R.string.refresh_preview),
                            tint = Color.White.copy(alpha = 0.9f),
                            modifier = Modifier.padding(5.dp).size(14.dp),
                        )
                    }
                }

                // Bottom-right CPU · MEM pill
                if (device.online && (device.cpuPercent != null || device.memPercent != null)) {
                    val cpu = device.cpuPercent?.let { "${it.toInt()}%" } ?: "—"
                    val mem = device.memPercent?.let { "${it.toInt()}%" } ?: "—"
                    Surface(
                        shape = RoundedCornerShape(4.dp),
                        color = Color.Black.copy(alpha = 0.62f),
                        modifier = Modifier
                            .align(Alignment.BottomEnd)
                            .padding(6.dp),
                    ) {
                        Text(
                            msgText(R.string.resource_usage, cpu, mem),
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
                                MiniTag(msgText(R.string.this_device), colors.surfaceSubtle, colors.border, colors.muted)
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
                            val osGpu = listOf(formatOsName(device.os), device.gpu).filter { it.isNotBlank() }.joinToString(" · ")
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
                        isMobileSharing -> msgText(R.string.sharing) to true
                        isMobileController -> msgText(R.string.client_only) to false
                        device.online && device.allowRemoteControl -> msgText(R.string.online) to true
                        device.online -> msgText(R.string.hosting_disabled) to false
                        else -> msgText(R.string.offline) to false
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
                            Icon(Icons.Default.MoreVert, contentDescription = msgText(R.string.device_actions), tint = colors.muted, modifier = Modifier.size(16.dp))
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
                                text = { Text(msgText(R.string.rename), color = colors.text, fontSize = 13.sp) },
                                leadingIcon = { Icon(Icons.Default.Edit, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; onRename() },
                            )
                            DropdownMenuItem(
                                text = { Text(msgText(R.string.group_notes), color = colors.text, fontSize = 13.sp) },
                                leadingIcon = { Icon(Icons.Default.Tag, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; onEditMeta() },
                            )
                            if (canRemoteManage) {
                                DropdownMenuItem(
                                    text = { Text(msgText(R.string.apps_games), color = colors.text, fontSize = 13.sp) },
                                    leadingIcon = { Icon(Icons.Default.Apps, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; showLauncher = true },
                                )
                                HorizontalDivider(color = colors.border)
                                DropdownMenuItem(
                                    text = { Text(if (isOutdated) msgText(R.string.update_client_new_version) else msgText(R.string.update_remote_client), color = colors.text, fontSize = 13.sp) },
                                    leadingIcon = { Icon(Icons.Default.Download, contentDescription = null, tint = colors.online, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRemoteUpdate() },
                                )
                                DropdownMenuItem(
                                    text = { Text(msgText(R.string.restart_device), color = colors.text, fontSize = 13.sp) },
                                    leadingIcon = { Icon(Icons.Default.RestartAlt, contentDescription = null, tint = colors.warning, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRequestPower("reboot") },
                                )
                                DropdownMenuItem(
                                    text = { Text(msgText(R.string.shut_down), color = colors.danger, fontSize = 13.sp) },
                                    leadingIcon = { Icon(Icons.Default.PowerSettingsNew, contentDescription = null, tint = colors.danger, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRequestPower("shutdown") },
                                )
                            }
                            HorizontalDivider(color = colors.border)
                            DropdownMenuItem(
                                text = { Text(msgText(R.string.remove_device), color = colors.danger, fontSize = 13.sp) },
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
                    Row(Modifier.fillMaxWidth()) {
                        Button(
                            onClick = onConnect,
                            modifier = Modifier.weight(1f).height(38.dp),
                            shape = if (isMobileDevice) RoundedCornerShape(8.dp) else RoundedCornerShape(topStart = 8.dp, bottomStart = 8.dp),
                        ) {
                            Text(if (isMobileSharing) msgText(R.string.watch_screen) else msgText(R.string.connect_label), fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                        }
                        if (!isMobileDevice) Box {
                            Button(
                                onClick = { connectMenuExpanded = true },
                                modifier = Modifier.width(44.dp).height(38.dp),
                                shape = RoundedCornerShape(topEnd = 8.dp, bottomEnd = 8.dp),
                                contentPadding = PaddingValues(0.dp),
                            ) {
                                Text("▾", modifier = Modifier.semantics { contentDescription = msgText(R.string.stream_connection_mode) })
                            }
                            DropdownMenu(
                                expanded = connectMenuExpanded,
                                onDismissRequest = { connectMenuExpanded = false },
                                containerColor = colors.surface,
                                shape = RoundedCornerShape(8.dp),
                                border = BorderStroke(1.dp, colors.border),
                                shadowElevation = 4.dp,
                            ) {
                                DropdownMenuItem(text = { Text(msgText(R.string.stream_control_mode)) },
                                    onClick = { connectMenuExpanded = false; onConnect() })
                                DropdownMenuItem(text = { Text(msgText(R.string.stream_view_only)) },
                                    onClick = { connectMenuExpanded = false; onViewOnly() })
                            }
                        }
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
                            Text(msgText(R.string.stop_sharing_this_screen), fontSize = 13.sp, fontWeight = FontWeight.Medium)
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
                            Text(msgText(R.string.share_this_screen_view_only), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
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
                            if (seen.isNotEmpty()) msgText(R.string.offline_label, seen) else msgText(R.string.device_offline),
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
                            Text(msgText(R.string.wake_up), color = colors.text, fontSize = 12.sp)
                        }
                    }
                }
                else -> {
                    val seen = formatLastSeen(device.lastSeenAt)
                    val label = when {
                        isMobileController -> if (seen.isNotEmpty()) msgText(R.string.client_only_label, seen) else msgText(R.string.mobile_client_only)
                        !device.online -> if (seen.isNotEmpty()) msgText(R.string.offline_label, seen) else msgText(R.string.device_offline)
                        else -> msgText(R.string.device_access_denied)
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
internal fun MiniTag(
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

@Composable
private fun LauncherDialog(
    session: AuthSession, api: XDeskApi, device: DeviceItem, dismiss: () -> Unit, connect: () -> Unit,
) {
    var apps by remember { mutableStateOf(emptyList<Pair<String, String>>()) }
    var message by remember { mutableStateOf(msgText(R.string.loading_apps)) }
    var busy by remember { mutableStateOf(true) }
    var launchAccepted by remember(device.id) { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(device.id) {
        runCatching {
            val list = api.workspace(session, device.id).getJSONArray("apps")
            apps = List(list.length()) { i ->
                val item = list.getJSONObject(i)
                item.getString("id") to item.getString("name")
            }
            message = if (apps.isEmpty()) msgText(R.string.empty_launcher_hint) else msgText(R.string.tap_an_item_to_launch_it)
        }.onFailure { message = msgText(R.string.app_list_error) }
        busy = false
    }
    AlertDialog(
        onDismissRequest = dismiss,
        title = { Text(msgText(R.string.apps_games)) },
        text = {
            Column {
                Text(message)
                androidx.compose.foundation.lazy.LazyColumn(Modifier.heightIn(max = 320.dp)) {
                    items(apps.size) { index ->
                        val (id, name) = apps[index]
                        OutlinedButton(enabled = !busy, modifier = Modifier.fillMaxWidth(), onClick = {
                            busy = true
                            launchAccepted = false
                            message = msgText(R.string.requesting_launch)
                            scope.launch {
                                val result = runCatching { api.workspace(session, device.id, id) }.getOrNull()
                                launchAccepted = result?.optBoolean("ok") == true
                                message = result?.optString("message")?.takeIf { it.isNotBlank() }
                                    ?: msgText(R.string.app_launch_timeout)
                                busy = false
                            }
                        }) { Text(name) }
                    }
                }
            }
        },
        dismissButton = { TextButton(onClick = dismiss) { Text(msgText(R.string.close)) } },
        confirmButton = {
            TextButton(enabled = !busy, onClick = { dismiss(); connect() }) {
                Text(msgText(if (launchAccepted) R.string.connect_now else R.string.open_desktop_label))
            }
        },
    )
}
