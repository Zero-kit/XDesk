package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.data.compareSemver
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.automirrored.filled.HelpOutline
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.StopCircle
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
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.UpdateChannel
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareState
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincPullToRefresh
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.cardPlacement
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DevicesScreen(
    session: AuthSession,
    localDeviceId: String,
    api: XDeskApi,
    health: HealthInfo?,
    shareState: ScreenShareState,
    onStartScreenShare: () -> Unit,
    onStopScreenShare: () -> Unit,
    onConnect: (DeviceItem, Boolean) -> Unit,
    onLogout: () -> Unit,
    modifier: Modifier = Modifier,
    deviceUpdateTick: Int = 0,
    pendingPrivacy: Set<String> = emptySet(),
    onDevicesLoaded: (Int) -> Unit = {},
    devicePreferences: Map<String, org.json.JSONObject> = emptyMap(),
    onToggleFavorite: (String, Boolean) -> Unit = { _, _ -> },
) {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var devices by remember(session.token) { mutableStateOf<List<DeviceItem>>(emptyList()) }
    var loading by remember(session.token) { mutableStateOf(true) }
    var loadJob by remember(session.token) { mutableStateOf<Job?>(null) }
    var errorMsg by remember(session.token) { mutableStateOf("") }
    var activeGroup by remember(session.token) { mutableStateOf<String?>(null) }
    var onlineOnly by remember(session.token) { mutableStateOf(false) }
    var searchQuery by remember { mutableStateOf("") }
    var guideOpen by remember { mutableStateOf(false) }
    if (guideOpen) UsageGuideDialog(session.serverUrl, health) { guideOpen = false }

    // Dialog states
    var renameTarget by remember { mutableStateOf<DeviceItem?>(null) }
    var renameText by remember { mutableStateOf("") }
    var metaTarget by remember { mutableStateOf<DeviceItem?>(null) }
    var metaGroup by remember { mutableStateOf("") }
    var metaNotes by remember { mutableStateOf("") }
    var confirmAction by remember { mutableStateOf<Pair<DeviceItem, String>?>(null) } // "update" | "reboot" | "shutdown" | "delete"

    fun refresh() {
        loadJob?.cancel()
        loading = true
        errorMsg = ""
        loadJob = scope.launch {
            val result = api.listDevices(session)
            ensureActive()
            result
                .onSuccess {
                    devices = it
                    activeGroup = activeGroup?.takeIf { group -> it.any { d -> d.groupName.trim() == group } }
                    // Only a successful, current list may release status-event
                    // overrides. Failed or superseded requests leave them intact.
                    onDevicesLoaded(deviceUpdateTick)
                }
                .onFailure {
                    if (it is SecurityException) {
                        onLogout()
                    } else {
                        errorMsg = if (it is IllegalStateException) it.message.orEmpty().ifEmpty { msgText(R.string.devices_load_failed) }
                            else msgText(R.string.devices_load_failed)
                    }
                }
            loading = false
        }
    }

    LaunchedEffect(session.token, deviceUpdateTick) { refresh() }

    val groups = remember(devices) {
        devices.mapNotNull { it.groupName.trim().ifEmpty { null } }.distinct().sorted()
    }

    val orderedDevices = remember(devices, localDeviceId, devicePreferences) {
        devices.sortedWith(
            compareByDescending<DeviceItem> { it.online && it.allowRemoteControl }
                .thenByDescending { it.id == localDeviceId }
                .thenByDescending { devicePreferences[it.id]?.optBoolean("favorite") == true }
                .thenByDescending { devicePreferences[it.id]?.optLong("last_connected_at") ?: 0L }
                .thenByDescending { it.isOnline }
                .thenBy(String.CASE_INSENSITIVE_ORDER) { it.name }
        )
    }
    val (mobile, computers) = remember(orderedDevices, activeGroup, onlineOnly, searchQuery) {
        filterDeviceSections(orderedDevices, activeGroup, onlineOnly, searchQuery)
    }

    val onlineCount = remember(devices) { devices.count { it.isOnline } }
    val hasWakeRelay = remember(devices) { devices.any { it.online && !isMobileOs(it.os) } }
    val serverVersion = health?.version.orEmpty()
    val outdatedOnlineDesktops = remember(devices, serverVersion, localDeviceId) {
        if (serverVersion.isBlank()) emptyList()
        else devices.filter { d ->
            d.online && d.allowRemoteControl && d.id != localDeviceId && !isMobileOs(d.os) &&
                d.version.isNotBlank() && compareSemver(serverVersion, d.version) > 0
        }
    }
    var batchUpdating by remember { mutableStateOf(false) }
    var batchTargetIds by remember { mutableStateOf<List<String>>(emptyList()) }
    if (batchTargetIds.isNotEmpty()) {
        val ids = batchTargetIds
        ZincDialog(
            title = msgText(R.string.update_all, ids.size),
            onDismiss = { batchTargetIds = emptyList() },
            confirmText = msgText(R.string.remote_update_schedule),
            onConfirm = {
                batchTargetIds = emptyList()
                batchUpdating = true
                scope.launch {
                    try {
                        var queued = 0
                        // Bound parallel catalog lookups on the self-hosted server.
                        for (pair in ids.chunked(2)) {
                            queued += pair.map { id ->
                                async { api.scheduleDeviceUpdate(session, id).isSuccess }
                            }.awaitAll().count { it }
                        }
                        Toast.makeText(context, msgText(R.string.updates_sent, queued, ids.size), Toast.LENGTH_LONG).show()
                    } finally {
                        batchUpdating = false
                    }
                }
            },
        ) {
            Text(msgText(R.string.remote_update_warning), color = colors.muted, fontSize = 13.sp)
        }
    }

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
            Column(Modifier.weight(1f).padding(end = 8.dp)) {
                Text(msgText(R.string.my_devices), color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        msgText(R.string.device_counts, devices.size, onlineCount),
                        color = colors.muted,
                        fontSize = 11.sp,
                        fontFamily = FontFamily.Monospace,
                    )
                    if (health != null) {
                        Box(Modifier.align(Alignment.CenterVertically).size(6.dp).background(colors.online, CircleShape))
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
                    onClick = { guideOpen = true },
                    modifier = Modifier.size(32.dp),
                    shape = RoundedCornerShape(8.dp),
                    color = colors.surface,
                    border = BorderStroke(1.dp, colors.border),
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        Icon(Icons.AutoMirrored.Filled.HelpOutline, contentDescription = msgText(R.string.usage_guide), tint = colors.text, modifier = Modifier.size(16.dp))
                    }
                }
                Surface(
                    onClick = { if (shareState.sharing) onStopScreenShare() else onStartScreenShare() },
                    modifier = Modifier.height(32.dp),
                    shape = RoundedCornerShape(8.dp),
                    color = if (shareState.sharing) colors.onlineSurface else colors.surface,
                    border = BorderStroke(1.dp, if (shareState.sharing) colors.onlineBorder else colors.border),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 10.dp),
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
                            if (shareState.sharing) msgText(R.string.sharing) else msgText(R.string.share_screen),
                            color = if (shareState.sharing) colors.online else colors.text,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
                Surface(
                    onClick = { refresh() },
                    modifier = Modifier.size(32.dp),
                    shape = RoundedCornerShape(8.dp),
                    color = colors.surface,
                    border = BorderStroke(1.dp, colors.border),
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        Icon(Icons.Default.Refresh, contentDescription = msgText(R.string.refresh), tint = colors.text, modifier = Modifier.size(16.dp))
                    }
                }
            }
        }

        if (shareState.error.isNotBlank()) {
            Text(shareState.error, color = colors.danger, fontSize = 12.sp,
                modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp))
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
                                msgText(R.string.sharing_screen_viewers, shareState.viewerCount)
                            else
                                msgText(R.string.waiting_for_viewers),
                            color = colors.online,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                    ZincButton(
                        variant = ZincButtonVariant.Text,
                        onClick = onStopScreenShare,
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                    ) {
                        Text(msgText(R.string.stop), color = colors.danger, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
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
                        msgText(R.string.updates_available, outdatedOnlineDesktops.size),
                        color = colors.warning,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.weight(1f),
                    )
                    Surface(
                        onClick = {
                            if (!batchUpdating) batchTargetIds = outdatedOnlineDesktops.map { it.id }
                        },
                        enabled = !batchUpdating,
                        shape = RoundedCornerShape(6.dp),
                        color = colors.primary,
                        contentColor = colors.onPrimary,
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Icon(Icons.Default.Download, contentDescription = null, modifier = Modifier.size(13.dp))
                            Text(
                                if (batchUpdating) msgText(R.string.sending) else msgText(R.string.update_all, outdatedOnlineDesktops.size),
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
            placeholder = msgText(R.string.search_devices_groups_or_notes),
            leadingIcon = Icons.Default.Search,
            height = 38.dp,
            trailing = if (searchQuery.isNotEmpty()) {
                {
                    ZincIconButton(onClick = { searchQuery = "" }, modifier = Modifier.size(24.dp)) {
                        Icon(Icons.Default.Close, contentDescription = msgText(R.string.clear), tint = colors.muted, modifier = Modifier.size(14.dp))
                    }
                }
            } else null,
            modifier = Modifier
                .fillMaxWidth()
                .padding(bottom = 8.dp),
        )

        Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(bottom = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            DeviceFilterChip(msgText(R.string.online_only), onlineOnly) { onlineOnly = !onlineOnly }
            if (groups.isNotEmpty()) {
                VerticalDivider(Modifier.height(16.dp), color = colors.border)
                DeviceFilterChip(msgText(R.string.all), activeGroup == null) { activeGroup = null }
                groups.forEach { group ->
                    DeviceFilterChip(group, activeGroup == group) { activeGroup = group }
                }
            }
        }

        if (errorMsg.isNotEmpty()) {
            Surface(
                modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp),
                shape = RoundedCornerShape(8.dp),
                color = colors.dangerSurface,
                border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.35f)),
            ) {
                Row(Modifier.fillMaxWidth().padding(10.dp), verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(errorMsg, color = colors.danger, fontSize = 12.sp, modifier = Modifier.weight(1f))
                    ZincButton(variant = ZincButtonVariant.Outline, onClick = { refresh() }, enabled = !loading) {
                        Text(msgText(R.string.retry), fontSize = 12.sp)
                    }
                }
            }
        }

        ZincPullToRefresh(
            isRefreshing = loading && devices.isNotEmpty(),
            onRefresh = { if (!loading) refresh() },
            modifier = Modifier.fillMaxSize(),
        ) {
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(12.dp),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                if (loading && devices.isEmpty()) {
                    items(3) { DeviceCardSkeleton(announceLoading = it == 0) }
                } else if (errorMsg.isEmpty() && mobile.isEmpty() && computers.isEmpty()) {
                    item {
                        Box(Modifier.fillParentMaxSize(), contentAlignment = Alignment.Center) {
                            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Icon(if (devices.isEmpty()) Icons.Default.Computer else Icons.Default.Search, contentDescription = null, tint = colors.muted, modifier = Modifier.size(32.dp))
                                Text(msgText(if (devices.isEmpty()) R.string.no_registered_devices else R.string.no_matching_devices), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.Medium)
                                if (devices.isEmpty()) {
                                    Text(msgText(R.string.no_devices_hint), color = colors.muted, fontSize = 12.sp)
                                } else {
                                    ZincButton(
                                        variant = ZincButtonVariant.Outline,
                                        onClick = { activeGroup = null; onlineOnly = false; searchQuery = "" },
                                    ) { Text(msgText(R.string.clear_device_filters), fontSize = 12.sp) }
                                }
                            }
                        }
                    }
                } else {
                    for ((title, sectionDevices) in listOf(R.string.computer_devices to computers, R.string.mobile_devices to mobile)) {
                        if (sectionDevices.isEmpty()) continue
                        item(key = title) {
                            Text(msgText(title), color = colors.text, fontSize = 13.sp,
                                fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(top = 6.dp))
                        }
                        items(sectionDevices, key = { it.id }) { dev ->
                            Box(modifier = Modifier.cardPlacement(this)) {
                                ZincDeviceCard(
                                    session = session,
                                    api = api,
                                    device = dev.withPendingPrivacy(pendingPrivacy),
                                    isSelf = dev.id == localDeviceId,
                                    favorite = devicePreferences[dev.id]?.optBoolean("favorite") == true,
                                    onToggleFavorite = { onToggleFavorite(dev.id, devicePreferences[dev.id]?.optBoolean("favorite") != true) },
                                    serverVersion = health?.version.orEmpty(),
                                    hasWakeRelay = hasWakeRelay,
                                    shareState = shareState,
                                    onConnect = { onConnect(dev, false) },
                                    onViewOnly = { onConnect(dev, true) },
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
                                    onRemoteUpdate = { confirmAction = dev to "update" },
                                    onRequestPower = { action -> confirmAction = dev to action },
                                    onRequestDelete = { confirmAction = dev to "delete" },
                                    onWake = {
                                        scope.launch {
                                            api.wakeDevice(session, dev.id)
                                                .onSuccess { Toast.makeText(context, msgText(R.string.wake_on_lan_packet_sent), Toast.LENGTH_SHORT).show() }
                                                .onFailure { Toast.makeText(context, it.message ?: msgText(R.string.wake_failed), Toast.LENGTH_SHORT).show() }
                                        }
                                    },
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    // Rename dialog
    renameTarget?.let { target ->
        ZincDialog(
            title = msgText(R.string.rename_device),
            onDismiss = { renameTarget = null },
            confirmText = msgText(R.string.save),
            onConfirm = {
                val nextName = renameText.trim()
                renameTarget = null
                if (nextName.isNotEmpty()) {
                    scope.launch {
                        api.updateDevice(session, target.id, name = nextName)
                            .onSuccess { refresh() }
                            .onFailure { Toast.makeText(context, it.message ?: msgText(R.string.rename_failed), Toast.LENGTH_SHORT).show() }
                    }
                }
            },
        ) {
            ZincInput(
                value = renameText,
                onValueChange = { renameText = it },
                label = msgText(R.string.device_name),
                placeholder = msgText(R.string.enter_device_name),
            )
        }
    }

    // Group & Notes dialog
    metaTarget?.let { target ->
        ZincDialog(
            title = msgText(R.string.group_notes),
            onDismiss = { metaTarget = null },
            confirmText = msgText(R.string.save),
            onConfirm = {
                val g = metaGroup.trim()
                val n = metaNotes.trim()
                metaTarget = null
                scope.launch {
                    api.updateDevice(session, target.id, groupName = g, notes = n)
                        .onSuccess { refresh() }
                        .onFailure { Toast.makeText(context, it.message ?: msgText(R.string.save_failed), Toast.LENGTH_SHORT).show() }
                }
            },
        ) {
            ZincInput(
                value = metaGroup,
                onValueChange = { metaGroup = it },
                label = msgText(R.string.group),
                placeholder = msgText(R.string.e_g_office_home_servers),
            )
            ZincInput(
                value = metaNotes,
                onValueChange = { metaNotes = it },
                label = msgText(R.string.notes),
                placeholder = msgText(R.string.optional_notes),
            )
        }
    }

    // Confirmation dialog for reboot / shutdown / delete
    confirmAction?.let { (target, act) ->
        val policies = LocalUpdatePolicySession.current
        val (title, body, btnText) = when (act) {
            "update" -> {
                val policy = if (policies?.loadError == null) policies?.snapshot?.devices?.firstOrNull { it.id == target.id } else null
                val channel = policy?.effective?.let {
                    msgText(if (it == UpdateChannel.Preview) R.string.preview_channel else R.string.stable_channel)
                }
                val description = listOfNotNull(msgText(R.string.remote_update_warning), channel).joinToString(" · ")
                Triple(msgText(R.string.confirm_remote_update, target.name), description, msgText(R.string.remote_update_schedule))
            }
            "reboot" -> Triple(msgText(R.string.restart_device_detail), msgText(R.string.restart_prompt, target.name), msgText(R.string.restart))
            "shutdown" -> Triple(msgText(R.string.shut_down_device), msgText(R.string.shutdown_prompt, target.name), msgText(R.string.shut_down_detail))
            else -> Triple(msgText(R.string.remove_device_detail), msgText(R.string.remove_device_prompt, target.name), msgText(R.string.remove))
        }
        ZincDialog(
            title = title,
            onDismiss = { confirmAction = null },
            confirmText = btnText,
            danger = act != "update",
            onConfirm = {
                confirmAction = null
                scope.launch {
                    if (act == "delete") {
                        api.deleteDevice(session, target.id)
                            .onSuccess { refresh() }
                            .onFailure { Toast.makeText(context, it.message ?: msgText(R.string.removal_failed), Toast.LENGTH_SHORT).show() }
                    } else if (act == "update") {
                        api.scheduleDeviceUpdate(session, target.id)
                            .onSuccess { task ->
                                Toast.makeText(context, msgText(R.string.remote_update_scheduled, task.version), Toast.LENGTH_SHORT).show()
                            }
                            .onFailure {
                                Toast.makeText(context, msgText(R.string.remote_update_not_queued), Toast.LENGTH_LONG).show()
                            }
                    } else {
                        api.sendDeviceCommand(session, target.id, act)
                            .onSuccess {
                                val message = when (act) {
                                    "reboot" -> R.string.restart_requested
                                    else -> R.string.shutdown_requested
                                }
                                Toast.makeText(context, msgText(message), Toast.LENGTH_SHORT).show()
                            }
                            .onFailure { Toast.makeText(context, it.message ?: msgText(R.string.command_failed_mobile), Toast.LENGTH_SHORT).show() }
                    }
                }
            },
        ) {
            Text(body, color = colors.muted, fontSize = 13.sp)
        }
    }
}


internal fun filterDeviceSections(
    devices: List<DeviceItem>, group: String?, onlineOnly: Boolean, query: String,
): Pair<List<DeviceItem>, List<DeviceItem>> {
    val q = query.trim()
    return devices.asSequence().filter { d ->
        (!onlineOnly || d.isOnline) && (group == null || d.groupName.trim() == group) &&
            (q.isEmpty() || d.name.contains(q, ignoreCase = true) || d.os.contains(q, ignoreCase = true) ||
                d.groupName.contains(q, ignoreCase = true) || d.notes.contains(q, ignoreCase = true))
    }.partition { isMobileOs(it.os) }
}

@Composable
private fun DeviceFilterChip(label: String, active: Boolean, onClick: () -> Unit) {
    val colors = XDeskColors
    Surface(
        selected = active,
        onClick = onClick,
        shape = CircleShape,
        color = if (active) colors.primary else colors.surface,
        border = BorderStroke(1.dp, if (active) Color.Transparent else colors.border),
    ) {
        Text(label, color = if (active) colors.onPrimary else colors.muted, fontSize = 12.sp,
            fontWeight = FontWeight.Medium, modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp))
    }
}
