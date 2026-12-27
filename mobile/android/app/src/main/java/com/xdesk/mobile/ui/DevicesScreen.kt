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
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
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
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.DeviceItem
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.RemoteUpdateTask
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

internal object DeviceGrid {
    val pagePadding = 16.dp
    val spacing = 12.dp
    // Keep two usable columns at 600 dp after page padding and the gutter.
    val columns = GridCells.Adaptive(minSize = 276.dp)
}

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
    var activeGroup by rememberSaveable(session.token) { mutableStateOf<String?>(null) }
    var onlineOnly by rememberSaveable(session.token) { mutableStateOf(false) }
    var searchQuery by rememberSaveable(session.token) { mutableStateOf("") }
    val gridState = rememberLazyGridState()
    var guideOpen by remember { mutableStateOf(false) }
    if (guideOpen) UsageGuideDialog(session.serverUrl, health) { guideOpen = false }

    // Dialog states
    var renameTarget by remember { mutableStateOf<DeviceItem?>(null) }
    var renameText by remember { mutableStateOf("") }
    var metaTarget by remember { mutableStateOf<DeviceItem?>(null) }
    var metaGroup by remember { mutableStateOf("") }
    var metaNotes by remember { mutableStateOf("") }
    var confirmAction by remember(session.token) { mutableStateOf<Pair<String, String>?>(null) }
    val pendingActions = remember(session.token) { mutableStateMapOf<String, String>() }

    // Track requests at screen level so scrolling a card out of the visible list
    // and back cannot submit a second wake or power command for the same device.
    fun launchAction(id: String, action: String, request: suspend () -> Unit) {
        if (id in pendingActions) return
        pendingActions[id] = action
        scope.launch {
            try {
                request()
            } finally {
                pendingActions.remove(id)
            }
        }
    }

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
                    confirmAction = confirmAction?.takeIf { (id, action) ->
                        it.any { d -> d.id == id && (action == "delete" || d.canManageDesktop(localDeviceId)) }
                    }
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
        devices.sortedWith(deviceOrder(
            localDeviceId,
            favorite = { devicePreferences[it]?.optBoolean("favorite") == true },
            lastConnectedAt = { devicePreferences[it]?.optLong("last_connected_at") ?: 0L },
        ))
    }
    val (mobile, computers) = remember(orderedDevices, activeGroup, onlineOnly, searchQuery) {
        filterDeviceSections(orderedDevices, activeGroup, onlineOnly, searchQuery)
    }

    val onlineCount = remember(devices) { devices.count { it.isOnline } }
    val hasWakeRelay = remember(devices) { devices.any { it.online && !isMobileOs(it.os) } }
    val serverVersion = health?.version.orEmpty()
    val policies = LocalUpdatePolicySession.current
    val snapshot = policies?.snapshot?.takeIf { policies.loadError == null }
    val outdatedOnlineDesktops = remember(devices, serverVersion, localDeviceId, snapshot) {
        val eligible = snapshot?.devices.orEmpty().filter { canScheduleUpdate(it.taskStatus) }.map { it.id }.toSet()
        if (serverVersion.isBlank()) emptyList()
        else devices.filter { d ->
            d.canManageDesktop(localDeviceId) && d.id in eligible &&
                d.version.isNotBlank() && compareSemver(serverVersion, d.version) > 0
        }
    }
    suspend fun scheduleQuickUpdate(id: String): RemoteUpdateTask? {
        val result = api.deviceUpdateTask(session, id)
        val current = result.getOrNull()
        if (result.isFailure || current != null && (current.deviceId != id || !canScheduleUpdate(current.status))) {
            return null
        }
        return api.scheduleDeviceUpdate(session, id).getOrNull()
    }
    var batchUpdating by remember(session.token) { mutableStateOf(false) }
    var batchTargetIds by remember(session.token) { mutableStateOf<Set<String>>(emptySet()) }
    if (batchTargetIds.isNotEmpty()) {
        // A refresh may remove targets while confirmation is open. Never add
        // devices that came online after the user chose Update all.
        val ids = outdatedOnlineDesktops.map { it.id }.filter { it in batchTargetIds }
        if (ids.isEmpty()) {
            LaunchedEffect(Unit) { batchTargetIds = emptySet() }
        } else ZincDialog(
            title = msgText(R.string.update_all, ids.size),
            onDismiss = { batchTargetIds = emptySet() },
            confirmText = msgText(R.string.remote_update_schedule),
            confirmEnabled = ids.none { it in pendingActions },
            onConfirm = {
                if (batchUpdating || ids.any { it in pendingActions }) return@ZincDialog
                batchTargetIds = emptySet()
                batchUpdating = true
                ids.forEach { pendingActions[it] = "update" }
                scope.launch {
                    try {
                        var queued = 0
                        // Bound parallel catalog lookups on the self-hosted server.
                        for (pair in ids.chunked(2)) {
                            queued += pair.map { id ->
                                async { scheduleQuickUpdate(id) != null }
                            }.awaitAll().count { it }
                        }
                        Toast.makeText(context, msgText(R.string.updates_sent, queued, ids.size), Toast.LENGTH_LONG).show()
                    } finally {
                        ids.forEach { pendingActions.remove(it) }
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
            .padding(horizontal = DeviceGrid.pagePadding),
    ) {
        // Top Header aligned with Desktop AppShell
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = 12.dp, bottom = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column(Modifier.weight(1f)) {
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
                        Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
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
            }

            // This group is measured first, before the weighted title and counts.
            BoxWithConstraints {
                val showShareLabel = with(LocalDensity.current) { maxWidth >= 152.dp + 12.sp.toDp() * 18 }
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    DeviceHeaderAction(Icons.AutoMirrored.Filled.HelpOutline, msgText(R.string.usage_guide)) {
                        guideOpen = true
                    }
                    DeviceHeaderAction(
                        icon = if (shareState.sharing) Icons.Default.StopCircle else Icons.Default.Cast,
                        label = msgText(if (shareState.sharing) R.string.stop_sharing else R.string.share_screen),
                        active = shareState.sharing,
                        showLabel = showShareLabel,
                    ) {
                        if (shareState.sharing) onStopScreenShare() else onStartScreenShare()
                    }
                    DeviceHeaderAction(Icons.Default.Refresh, msgText(R.string.refresh)) { refresh() }
                }
            }
        }

        ZincPullToRefresh(
            isRefreshing = loading && devices.isNotEmpty(),
            onRefresh = { if (!loading) refresh() },
            modifier = Modifier.fillMaxSize(),
        ) {
            LazyVerticalGrid(
                columns = DeviceGrid.columns,
                state = gridState,
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(DeviceGrid.spacing),
                horizontalArrangement = Arrangement.spacedBy(DeviceGrid.spacing),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                item(key = R.string.search_devices, span = { GridItemSpan(maxLineSpan) }) {
                    Column(Modifier.fillMaxWidth()) {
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
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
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
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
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
                                            if (!batchUpdating) batchTargetIds = outdatedOnlineDesktops.mapTo(mutableSetOf()) { it.id }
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
                            placeholder = msgText(R.string.search_devices),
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
                            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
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
                                modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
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
                    }
                }
                if (loading && devices.isEmpty()) {
                    items(3) { DeviceCardSkeleton(announceLoading = it == 0) }
                } else if (errorMsg.isEmpty() && mobile.isEmpty() && computers.isEmpty()) {
                    item(key = R.string.no_matching_devices, span = { GridItemSpan(maxLineSpan) }) {
                        Box(Modifier.fillMaxWidth().padding(vertical = 32.dp), contentAlignment = Alignment.Center) {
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
                        item(key = title, span = { GridItemSpan(maxLineSpan) }) {
                            Text(msgText(title), color = colors.text, fontSize = 13.sp,
                                fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(top = 6.dp))
                        }
                        items(sectionDevices, key = { it.id }) { dev ->
                            // Prefetch can compose an entire extra row. Only visible
                            // devices should occupy the shared preview request slots.
                            val visible by remember(gridState, dev.id) {
                                derivedStateOf { gridState.layoutInfo.visibleItemsInfo.any { it.key == dev.id } }
                            }
                            Box(modifier = Modifier.cardPlacement(this)) {
                                ZincDeviceCard(
                                    session = session,
                                    api = api,
                                    device = dev.withPendingPrivacy(pendingPrivacy),
                                    isSelf = dev.id == localDeviceId,
                                    visible = visible,
                                    favorite = devicePreferences[dev.id]?.optBoolean("favorite") == true,
                                    onToggleFavorite = { onToggleFavorite(dev.id, devicePreferences[dev.id]?.optBoolean("favorite") != true) },
                                    serverVersion = health?.version.orEmpty(),
                                    hasWakeRelay = hasWakeRelay,
                                    pendingAction = pendingActions[dev.id],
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
                                    onRemoteUpdate = { confirmAction = dev.id to "update" },
                                    onRequestPower = { action -> confirmAction = dev.id to action },
                                    onRequestDelete = { confirmAction = dev.id to "delete" },
                                    onWake = {
                                        launchAction(dev.id, "wake") {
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
            confirmEnabled = renameText.isNotBlank(),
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

    // Resolve the latest name and permissions while the dialog is open.
    confirmAction?.let { (id, act) ->
        val target = devices.firstOrNull { it.id == id } ?: return@let
        val (title, body, btnText) = when (act) {
            "update" -> {
                val policy = snapshot?.devices?.firstOrNull { it.id == target.id }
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
            confirmEnabled = id !in pendingActions && (act == "delete" || target.canManageDesktop(localDeviceId)),
            danger = act != "update",
            onConfirm = {
                confirmAction = null
                launchAction(id, act) {
                    if (act == "delete") {
                        api.deleteDevice(session, target.id)
                            .onSuccess { refresh() }
                            .onFailure { Toast.makeText(context, it.message ?: msgText(R.string.removal_failed), Toast.LENGTH_SHORT).show() }
                    } else if (act == "update") {
                        val task = scheduleQuickUpdate(target.id)
                        if (task == null) {
                            Toast.makeText(context, msgText(R.string.remote_update_not_queued), Toast.LENGTH_LONG).show()
                        } else {
                            Toast.makeText(context, msgText(R.string.remote_update_scheduled, task.version.removePrefix("v")), Toast.LENGTH_SHORT).show()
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

@Composable
private fun DeviceHeaderAction(
    icon: ImageVector, label: String, active: Boolean = false, showLabel: Boolean = false, onClick: () -> Unit,
) {
    val colors = XDeskColors
    val tint = if (active) colors.online else colors.text
    Surface(
        onClick = onClick,
        shape = RoundedCornerShape(8.dp),
        color = if (active) colors.onlineSurface else colors.surface,
        border = BorderStroke(1.dp, if (active) colors.onlineBorder else colors.border),
    ) {
        // Material reserves a 48 dp touch target around the compact surface.
        Row(
            modifier = Modifier.sizeIn(minWidth = 40.dp, minHeight = 40.dp).padding(horizontal = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
        ) {
            Icon(icon, contentDescription = if (showLabel) null else label, tint = tint, modifier = Modifier.size(16.dp))
            if (showLabel) Text(label, color = tint, fontSize = 12.sp, fontWeight = FontWeight.Medium)
        }
    }
}

internal fun DeviceItem.canManageDesktop(localDeviceId: String): Boolean =
    id != localDeviceId && online && allowRemoteControl && !isMobileOs(os)

// Keep the local sharing control first in the mobile section. Order remote
// devices like the Web and desktop lists, including favorites that are offline.
internal fun deviceOrder(
    localDeviceId: String, favorite: (String) -> Boolean, lastConnectedAt: (String) -> Long,
): Comparator<DeviceItem> = compareByDescending<DeviceItem> { it.id == localDeviceId }
    .thenByDescending { favorite(it.id) }
    .thenByDescending { lastConnectedAt(it.id) }
    .thenByDescending { it.isOnline }
    .thenBy(String.CASE_INSENSITIVE_ORDER) { it.name }
    .thenBy { it.id }

internal fun filterDeviceSections(
    devices: List<DeviceItem>, group: String?, onlineOnly: Boolean, query: String,
): Pair<List<DeviceItem>, List<DeviceItem>> {
    val q = query.trim()
    return devices.asSequence().filter { d ->
        (!onlineOnly || d.isOnline) && (group == null || d.groupName.trim() == group) &&
            (q.isEmpty() || d.name.contains(q, ignoreCase = true) || d.id.contains(q, ignoreCase = true) ||
                d.groupName.contains(q, ignoreCase = true) || d.notes.contains(q, ignoreCase = true) ||
                d.os.contains(q, ignoreCase = true) || d.gpu.contains(q, ignoreCase = true) ||
                formatOsName(d.os).contains(q, ignoreCase = true))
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
