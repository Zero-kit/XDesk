package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.ui.components.ZincDropdownMenu
import com.xdesk.mobile.data.compareSemver
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.graphics.BitmapFactory
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.filled.Apps
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.Laptop
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.PowerSettingsNew
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.RestartAlt
import androidx.compose.material.icons.filled.Smartphone
import androidx.compose.material.icons.filled.StopCircle
import androidx.compose.material.icons.filled.Tag
import androidx.compose.material.icons.filled.Tune
import androidx.compose.material.icons.filled.Visibility
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.findViewTreeLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.previewSampleSize
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareState
import com.xdesk.mobile.ui.theme.PulseOnlineDot
import com.xdesk.mobile.ui.theme.HudPalette
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.isActive
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.withContext
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

private const val previewAspectRatio = 16f / 9f
private val cardActionSize = 48.dp

private fun decodePreview(jpeg: ByteArray): ImageBitmap? {
    val opts = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(jpeg, 0, jpeg.size, opts)
    val sample = previewSampleSize(opts.outWidth, opts.outHeight)
    if (sample == 0 || opts.outMimeType != "image/jpeg") return null
    opts.inJustDecodeBounds = false
    opts.inSampleSize = sample
    return BitmapFactory.decodeByteArray(jpeg, 0, jpeg.size, opts)?.apply { prepareToDraw() }?.asImageBitmap()
}

@Composable
private fun DeviceMenuHeading(label: String) {
    Text(
        text = label,
        modifier = Modifier.padding(start = 12.dp, end = 12.dp, top = 6.dp),
        color = XDeskColors.muted,
        fontSize = 11.sp,
    )
}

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
    visible: Boolean,
    favorite: Boolean = false,
    onToggleFavorite: () -> Unit = {},
    serverVersion: String,
    hasWakeRelay: Boolean,
    pendingAction: String?,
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
    val isMobileDevice = isMobileOs(device.os)
    val isMobileSharing = isMobileDevice && device.online && device.allowRemoteControl
    val isMobileController = isMobileDevice && !isMobileSharing
    val controllerOnline = isMobileController && device.controllerOnline
    val canConnect = device.online && device.allowRemoteControl && !isSelf
    val connect = if (isMobileSharing) onViewOnly else onConnect
    val canRemoteManage = canConnect && !isMobileDevice
    val canPreview = visible && canRemoteManage && !device.privacyActive
    val isOutdated = remember(serverVersion, device.version) {
        serverVersion.isNotBlank() && device.version.isNotBlank() && compareSemver(serverVersion, device.version) > 0
    }

    var showLauncher by remember(device.id, canRemoteManage) { mutableStateOf(false) }
    if (showLauncher && canRemoteManage) LauncherDialog(session, api, device, { showLauncher = false }, onConnect)
    var menuExpanded by remember(device.id) { mutableStateOf(false) }
    var detailsOpen by remember(device.id) { mutableStateOf(false) }
    if (detailsOpen) DeviceDetailsDialog(device) { detailsOpen = false }
    var updatePolicyOpen by remember(device.id) { mutableStateOf(false) }
    val policies = LocalUpdatePolicySession.current
    val snapshot = policies?.snapshot
    val updatePolicy = remember(snapshot, policies?.loadError, device.id) {
        if (policies?.loadError == null) snapshot?.devices?.firstOrNull { it.id == device.id } else null
    }
    if (updatePolicyOpen) {
        if (updatePolicy != null) {
            DeviceUpdatePolicyDialog(device, updatePolicy, onClose = { updatePolicyOpen = false })
        } else {
            val reason = policies?.loadError ?: if (policies?.snapshot == null) R.string.update_policy_loading
                else R.string.update_policy_missing
            ZincDialog(
                title = msgText(R.string.update_channel),
                dismissText = msgText(R.string.close),
                onDismiss = { updatePolicyOpen = false },
            ) {
                Text(msgText(reason), color = colors.muted, fontSize = 13.sp)
            }
        }
    }

    // A change of account, access or device invalidates both the photo and
    // its in-flight request. Manual refresh uses the same cancellation path.
    var preview by remember(session, device.id, canPreview) { mutableStateOf<ImageBitmap?>(null) }
    var refreshingPreview by remember(session, device.id, canPreview) { mutableStateOf(canPreview) }
    val refreshPreview = remember(session, device.id, canPreview) { Channel<Unit>(Channel.CONFLATED) }
    val lifecycle = LocalView.current.findViewTreeLifecycleOwner()?.lifecycle
    LaunchedEffect(session, device.id, canPreview, lifecycle) {
        if (!canPreview || lifecycle == null) return@LaunchedEffect
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            var force = false
            var previous: ByteArray? = null
            try {
                while (isActive) {
                    val jpeg = api.fetchPreviewJpeg(session, device.id, refresh = force)
                    // Identical JPEGs reuse the existing texture. An empty or failed
                    // response clears it, including after privacy mode is enabled.
                    if (jpeg == null) {
                        preview = null
                    } else if (previous?.contentEquals(jpeg) != true) {
                        preview = withContext(Dispatchers.Default) { decodePreview(jpeg) }
                    }
                    previous = jpeg
                    refreshingPreview = false
                    // Same cadence as the Web wall, just beyond the host cache TTL.
                    force = withTimeoutOrNull(22_000L) { refreshPreview.receive() } != null
                }
            } finally {
                preview = null
                refreshingPreview = true
            }
        }
    }

    val hardwareChips = remember(device.resolution, device.refreshRate, device.codecs) {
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
                    .aspectRatio(previewAspectRatio)
                    .clip(RoundedCornerShape(8.dp))
                    .border(1.dp, colors.borderStrong, RoundedCornerShape(8.dp))
                    .background(colors.surfaceSubtle)
                    .clickable(enabled = canConnect, onClick = connect),
                contentAlignment = Alignment.Center,
            ) {
                val bitmap = preview
                if (canPreview && bitmap != null) {
                    Image(
                        bitmap = bitmap,
                        contentDescription = msgText(R.string.desktop_preview, device.name),
                        contentScale = ContentScale.Fit,
                        modifier = Modifier.fillMaxSize(),
                    )
                } else {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(osIconFor(device.os), contentDescription = null, tint = colors.muted, modifier = Modifier.size(24.dp))
                        if (!isMobileController || isSelf) {
                            Text(
                                when {
                                    isMobileSharing -> msgText(R.string.sharing_mobile_screen_view_only)
                                    isMobileController -> msgText(R.string.mobile_client_only)
                                    isSelf -> msgText(R.string.this_device_label)
                                    !device.online -> msgText(R.string.device_offline)
                                    !device.allowRemoteControl -> msgText(R.string.hosting_disabled)
                                    device.privacyActive -> msgText(R.string.preview_hidden_for_privacy)
                                    !visible || refreshingPreview -> msgText(R.string.waiting_for_preview)
                                    else -> msgText(R.string.preview_unavailable)
                                },
                                color = colors.muted,
                                fontSize = 11.sp,
                            )
                        }
                    }
                }

                // Top-right refresh preview button
                if (canPreview) {
                    ZincIconButton(
                        onClick = { refreshingPreview = true; refreshPreview.trySend(Unit) },
                        enabled = !refreshingPreview,
                        modifier = Modifier.align(Alignment.TopEnd).padding(6.dp).size(36.dp)
                            .background(HudPalette.bg.copy(alpha = .72f), RoundedCornerShape(6.dp)),
                    ) {
                        if (refreshingPreview) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(16.dp), color = HudPalette.text, strokeWidth = 2.dp,
                            )
                        } else {
                            Icon(Icons.Default.Refresh, contentDescription = msgText(R.string.refresh_preview),
                                tint = HudPalette.text, modifier = Modifier.size(16.dp))
                        }
                    }
                }

                // Bottom-right CPU · MEM pill
                if (device.online && (device.cpuPercent != null || device.memPercent != null)) {
                    val cpu = device.cpuPercent?.let { "${it.toInt()}%" } ?: "—"
                    val mem = device.memPercent?.let { "${it.toInt()}%" } ?: "—"
                    Surface(
                        shape = RoundedCornerShape(999.dp),
                        color = HudPalette.bg.copy(alpha = .72f),
                        modifier = Modifier
                            .align(Alignment.BottomEnd)
                            .padding(6.dp),
                    ) {
                        Text(
                            msgText(R.string.resource_usage, cpu, mem),
                            color = HudPalette.text,
                            fontSize = 10.sp,
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                        )
                    }
                }
            }

            // Header: OS icon + Name + Badges + Status Pill + ⋯ Menu
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    modifier = Modifier.weight(1f).clickable(
                        role = Role.Button,
                        onClickLabel = msgText(R.string.device_details),
                        onClick = { detailsOpen = true },
                    ).heightIn(min = cardActionSize),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Surface(
                        shape = RoundedCornerShape(8.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.borderStrong),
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
                            if (favorite) Icon(Icons.Default.Star, contentDescription = msgText(R.string.starred_device),
                                tint = colors.text, modifier = Modifier.size(13.dp))
                            if (isSelf) {
                                MiniTag(msgText(R.string.this_device), colors.surfaceSubtle, colors.borderStrong, colors.muted)
                            }
                            val osGpu = listOf(formatOsName(device.os), device.gpu).filter { it.isNotBlank() }.joinToString(" · ")
                            if (osGpu.isNotBlank()) {
                                Text(
                                    osGpu,
                                    modifier = Modifier.weight(1f, fill = false),
                                    color = colors.muted,
                                    fontSize = 11.sp,
                                    maxLines = 1,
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
                        isMobileController -> msgText(if (controllerOnline) R.string.online else R.string.offline) to controllerOnline
                        device.online && device.allowRemoteControl -> msgText(R.string.online) to true
                        device.online -> msgText(R.string.hosting_disabled) to false
                        else -> msgText(R.string.offline) to false
                    }
                    Surface(
                        modifier = Modifier.widthIn(max = 120.dp),
                        shape = RoundedCornerShape(999.dp),
                        color = if (pillOnline) colors.onlineSurface else colors.surfaceSubtle,
                        border = BorderStroke(1.dp, if (pillOnline) colors.onlineBorder else colors.borderStrong),
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            PulseOnlineDot(
                                color = if (pillOnline) colors.online else colors.muted,
                                active = pillOnline,
                                dotSize = 6.dp,
                            )
                            Text(
                                pillText,
                                color = if (pillOnline) colors.online else colors.muted,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                fontSize = 11.sp,
                                fontWeight = FontWeight.Medium,
                            )
                        }
                    }

                    Box {
                        ZincIconButton(onClick = { menuExpanded = true }, modifier = Modifier.size(cardActionSize)) {
                            Icon(Icons.Default.MoreVert, contentDescription = msgText(R.string.device_actions), tint = colors.muted, modifier = Modifier.size(16.dp))
                        }
                        ZincDropdownMenu(
                            expanded = menuExpanded,
                            onDismissRequest = { menuExpanded = false },
                        ) {
                            DeviceMenuHeading(msgText(R.string.device))
                            DropdownMenuItem(
                                text = { Text(msgText(R.string.device_details), color = colors.text, fontSize = 13.sp) },
                                leadingIcon = { Icon(Icons.Default.Info, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; detailsOpen = true },
                            )
                            if (!isSelf) DropdownMenuItem(
                                text = { Text(msgText(if (favorite) R.string.unstar_device else R.string.star_device), color = colors.text, fontSize = 13.sp) },
                                leadingIcon = { Icon(Icons.Default.Star, contentDescription = null, tint = if (favorite) colors.text else colors.muted, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; onToggleFavorite() },
                            )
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
                            }
                            HorizontalDivider(color = colors.border)
                            DeviceMenuHeading(msgText(R.string.maintenance))
                            DropdownMenuItem(
                                text = { Text(msgText(R.string.update_channel), color = colors.text, fontSize = 13.sp) },
                                enabled = pendingAction == null,
                                leadingIcon = { Icon(Icons.Default.Tune, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
                                onClick = { menuExpanded = false; updatePolicyOpen = true },
                            )
                            if (canRemoteManage) {
                                DropdownMenuItem(
                                    text = { Text(msgText(R.string.remote_update), color = colors.text, fontSize = 13.sp) },
                                    enabled = pendingAction == null,
                                    leadingIcon = { Icon(Icons.Default.Download, contentDescription = null, tint = colors.online, modifier = Modifier.size(16.dp)) },
                                    onClick = {
                                        menuExpanded = false
                                        if (canScheduleUpdate(updatePolicy?.taskStatus)) onRemoteUpdate()
                                        else updatePolicyOpen = true
                                    },
                                )
                            }
                            HorizontalDivider(color = colors.border)
                            DeviceMenuHeading(msgText(R.string.danger_zone))
                            if (canRemoteManage) {
                                DropdownMenuItem(
                                    text = { Text(msgText(R.string.restart_device), color = colors.text, fontSize = 13.sp) },
                                    enabled = pendingAction == null,
                                    leadingIcon = { Icon(Icons.Default.RestartAlt, contentDescription = null, tint = colors.warning, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRequestPower("reboot") },
                                )
                                DropdownMenuItem(
                                    text = { Text(msgText(R.string.shut_down), color = colors.danger, fontSize = 13.sp) },
                                    enabled = pendingAction == null,
                                    leadingIcon = { Icon(Icons.Default.PowerSettingsNew, contentDescription = null, tint = colors.danger, modifier = Modifier.size(16.dp)) },
                                    onClick = { menuExpanded = false; onRequestPower("shutdown") },
                                )
                            }
                            DropdownMenuItem(
                                text = { Text(msgText(R.string.remove_device), color = colors.danger, fontSize = 13.sp) },
                                enabled = pendingAction == null,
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
            if (hardwareChips.isNotEmpty() || device.version.isNotBlank()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (device.version.isNotBlank()) {
                        MiniTag(
                            deviceVersionLabel(device.version),
                            if (isOutdated) colors.warningSurface else colors.surfaceSubtle,
                            if (isOutdated) colors.warning.copy(alpha = 0.35f) else colors.borderStrong,
                            if (isOutdated) colors.warning else colors.muted,
                            mono = true,
                        )
                    }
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

            if (updatePolicy != null && updatePolicy.taskStatus.isNotEmpty()) {
                Text(
                    remoteTaskDescription(updatePolicy.taskVersion, updatePolicy.taskStatus),
                    color = remoteTaskStatusColor(updatePolicy.taskStatus),
                    fontSize = 12.sp,
                    modifier = Modifier.clickable(
                        role = Role.Button,
                        enabled = pendingAction == null,
                        onClickLabel = msgText(R.string.update_channel),
                        onClick = { updatePolicyOpen = true },
                    ).padding(vertical = 4.dp),
                )
            }

            // Footer Action Bar (matching desktop DeviceCard.tsx)
            HorizontalDivider(color = colors.border)
            when {
                canConnect -> {
                    // Both halves follow the label height when the system font grows.
                    Row(Modifier.fillMaxWidth().heightIn(min = cardActionSize).height(IntrinsicSize.Min)) {
                        ZincButton(
                            onClick = connect,
                            modifier = Modifier.weight(1f).fillMaxHeight(),
                            shape = if (isMobileDevice) RoundedCornerShape(8.dp) else RoundedCornerShape(topStart = 8.dp, bottomStart = 8.dp),
                        ) {
                            Text(if (isMobileSharing) msgText(R.string.watch_screen) else msgText(R.string.connect_label), fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                        }
                        if (!isMobileDevice) Box(Modifier.width(cardActionSize).fillMaxHeight()) {
                            var connectMenuExpanded by remember(device.id) { mutableStateOf(false) }
                            ZincButton(
                                onClick = { connectMenuExpanded = true },
                                modifier = Modifier.fillMaxSize(),
                                shape = RoundedCornerShape(topEnd = 8.dp, bottomEnd = 8.dp),
                                contentPadding = PaddingValues(0.dp),
                            ) {
                                Icon(
                                    Icons.Default.KeyboardArrowDown,
                                    contentDescription = msgText(R.string.stream_connection_mode),
                                    modifier = Modifier.size(18.dp),
                                )
                            }
                            VerticalDivider(
                                Modifier.align(Alignment.CenterStart).fillMaxHeight(),
                                color = colors.onPrimary.copy(alpha = 0.2f),
                            )
                            ZincDropdownMenu(
                                expanded = connectMenuExpanded,
                                onDismissRequest = { connectMenuExpanded = false },
                                modifier = Modifier.widthIn(min = 220.dp),
                            ) {
                                ConnectionMenuItem(
                                    R.string.stream_control_mode,
                                    R.string.connect_control_description,
                                    Icons.Default.Computer,
                                    colors.muted,
                                ) { connectMenuExpanded = false; onConnect() }
                                ConnectionMenuItem(
                                    R.string.stream_view_only,
                                    R.string.connect_view_description,
                                    Icons.Default.Visibility,
                                    colors.online,
                                ) { connectMenuExpanded = false; onViewOnly() }
                            }
                        }
                    }
                }
                isSelf -> {
                    if (shareState.sharing) {
                        ZincButton(
                            variant = ZincButtonVariant.Outline,
                            onClick = onStopScreenShare,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 38.dp),
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.45f)),
                            colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.danger),
                        ) {
                            Icon(Icons.Default.StopCircle, contentDescription = null, modifier = Modifier.size(15.dp))
                            Spacer(Modifier.width(6.dp))
                            Text(msgText(R.string.stop_sharing_this_screen), fontSize = 13.sp, fontWeight = FontWeight.Medium)
                        }
                    } else {
                        ZincButton(
                            variant = ZincButtonVariant.Outline,
                            onClick = onStartScreenShare,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 38.dp),
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(1.dp, colors.border),
                        ) {
                            Icon(Icons.Default.Cast, contentDescription = null, tint = colors.text, modifier = Modifier.size(15.dp))
                            Spacer(Modifier.width(6.dp))
                            Text(msgText(R.string.share_this_screen_view_only), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
                        }
                    }
                }
                !device.online && !isMobileController && device.macAddress.isNotBlank() && hasWakeRelay -> {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        val seen = formatLastSeen(device.lastSeenAt)
                        Text(
                            if (seen.isNotEmpty()) msgText(R.string.offline_label, seen) else msgText(R.string.device_offline),
                            color = colors.muted,
                            fontSize = 12.sp,
                            modifier = Modifier.weight(1f),
                        )
                        ZincButton(
                            variant = ZincButtonVariant.Outline,
                            onClick = onWake,
                            enabled = pendingAction == null,
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(1.dp, colors.border),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        ) {
                            Icon(Icons.Default.PowerSettingsNew, contentDescription = null, tint = colors.text, modifier = Modifier.size(14.dp))
                            Spacer(Modifier.width(4.dp))
                            Text(msgText(if (pendingAction == "wake") R.string.waking else R.string.wake_up), fontSize = 12.sp)
                        }
                    }
                }
                else -> {
                    val seen = formatLastSeen(device.lastSeenAt)
                    val label = when {
                        isMobileController -> if (!controllerOnline && seen.isNotEmpty()) {
                            msgText(R.string.client_only_label, seen)
                        } else msgText(R.string.mobile_client_only)
                        !device.online -> if (seen.isNotEmpty()) msgText(R.string.offline_label, seen) else msgText(R.string.device_offline)
                        else -> msgText(R.string.device_access_denied)
                    }
                    Surface(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 36.dp),
                        shape = RoundedCornerShape(8.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.borderStrong),
                    ) {
                        Box(Modifier.padding(horizontal = 8.dp, vertical = 4.dp), contentAlignment = Alignment.Center) {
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
    var failed by remember(device.id) { mutableStateOf(false) }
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
        }.onFailure { failed = true; message = msgText(R.string.app_list_error) }
        busy = false
    }
    ZincDialog(
        title = msgText(R.string.apps_games),
        onDismiss = dismiss,
        dismissText = msgText(R.string.close),
        confirmText = msgText(if (launchAccepted) R.string.connect_now else R.string.open_desktop_label),
        onConfirm = { dismiss(); connect() },
        confirmEnabled = !busy,
    ) {
        Text(message, color = if (failed) XDeskColors.danger else XDeskColors.muted, fontSize = 13.sp)
        androidx.compose.foundation.lazy.LazyColumn(Modifier.heightIn(max = 220.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            items(apps.size) { index ->
                val (id, name) = apps[index]
                ZincButton(
                    variant = ZincButtonVariant.Outline,
                    enabled = !busy,
                    modifier = Modifier.fillMaxWidth(),
                    onClick = {
                        busy = true
                        launchAccepted = false
                        failed = false
                        message = msgText(R.string.requesting_launch)
                        scope.launch {
                            val result = runCatching { api.workspace(session, device.id, id) }.getOrNull()
                            launchAccepted = result?.optBoolean("ok") == true
                            failed = !launchAccepted
                            message = result?.optString("message")?.takeIf { it.isNotBlank() }
                                ?: msgText(R.string.app_launch_timeout)
                            busy = false
                        }
                    },
                ) { Text(name) }
            }
        }
    }
}


@Composable
private fun ConnectionMenuItem(title: Int, description: Int, icon: ImageVector, iconTint: Color, onClick: () -> Unit) {
    val colors = XDeskColors
    DropdownMenuItem(
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(msgText(title), color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                Text(msgText(description), color = colors.muted, fontSize = 11.sp)
            }
        },
        leadingIcon = { Icon(icon, contentDescription = null, tint = iconTint, modifier = Modifier.size(18.dp)) },
        onClick = onClick,
    )
}

@Composable
internal fun DeviceCardSkeleton(announceLoading: Boolean) {
    val colors = XDeskColors
    val loadingLabel = msgText(R.string.loading_devices)
    val alpha by rememberInfiniteTransition(label = "device skeleton").animateFloat(
        initialValue = 1f,
        targetValue = 0.6f,
        animationSpec = infiniteRepeatable(tween(850), RepeatMode.Reverse),
        label = "skeleton opacity",
    )
    val shape = RoundedCornerShape(10.dp)
    Surface(
        modifier = Modifier.fillMaxWidth().clearAndSetSemantics {
            if (announceLoading) contentDescription = loadingLabel
        },
        shape = shape, color = colors.surface, border = BorderStroke(1.dp, colors.border),
    ) {
        Column(Modifier.padding(12.dp).graphicsLayer { this.alpha = alpha }, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(Modifier.fillMaxWidth().aspectRatio(previewAspectRatio).background(colors.surfaceSubtle, shape))
            Box(Modifier.fillMaxWidth(0.6f).height(cardActionSize).background(colors.surfaceSubtle, shape))
            Box(Modifier.fillMaxWidth().height(cardActionSize).background(colors.surfaceSubtle, shape))
        }
    }
}
