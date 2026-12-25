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
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.HelpOutline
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
import com.xdesk.mobile.data.channelFromWire
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareState
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincPullToRefresh
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.staggeredCardEnter
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DevicesScreen(
    session: AuthSession,
    localDeviceId: String,
    api: XDeskApi,
    health: HealthInfo?,
    deviceUpdateTick: Int = 0,
    devicePreferences: Map<String, org.json.JSONObject> = emptyMap(),
    onToggleFavorite: (String, Boolean) -> Unit = { _, _ -> },
    shareState: ScreenShareState,
    onStartScreenShare: () -> Unit,
    onStopScreenShare: () -> Unit,
    onConnect: (DeviceItem, Boolean) -> Unit,
    onLogout: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var devices by remember(session.token) { mutableStateOf<List<DeviceItem>>(emptyList()) }
    var loading by remember(session.token) { mutableStateOf(true) }
    var loaded by remember(session.token) { mutableStateOf(false) }
    var loadJob by remember(session.token) { mutableStateOf<Job?>(null) }
    var errorMsg by remember { mutableStateOf("") }
    var activeGroup by remember { mutableStateOf("ALL") }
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
                .onSuccess { devices = it }
                .onFailure {
                    if (it is SecurityException) {
                        onLogout()
                    } else {
                        errorMsg = it.message ?: msgText(R.string.could_not_load)
                    }
                }
            loading = false
            loaded = true
        }
    }

    LaunchedEffect(session.token) {
        refresh()
    }

    LaunchedEffect(deviceUpdateTick) {
        if (deviceUpdateTick > 0) refresh()
    }

    val groups = remember(devices) {
        devices.mapNotNull { it.groupName.trim().ifEmpty { null } }.distinct().sorted()
    }

    val filteredDevices = remember(devices, activeGroup, searchQuery, localDeviceId, devicePreferences) {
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
                    .thenByDescending { devicePreferences[it.id]?.optBoolean("favorite") == true }
                    .thenByDescending { devicePreferences[it.id]?.optLong("last_connected_at") ?: 0L }
                    .thenByDescending { it.isOnline }
                    .thenBy { it.name.lowercase() }
            )
    }

    val onlineCount = remember(devices) { devices.count { it.isOnline } }
    val onlineHostCount = remember(devices) { devices.count { it.online } }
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
                        Icon(Icons.Default.HelpOutline, contentDescription = msgText(R.string.usage_guide), tint = colors.text, modifier = Modifier.size(16.dp))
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
                            if (batchUpdating) return@Surface
                            batchUpdating = true
                            scope.launch {
                                var okCount = 0
                                outdatedOnlineDesktops.forEach { d ->
                                    if (api.sendDeviceCommand(session, d.id, "update").isSuccess) okCount++
                                }
                                batchUpdating = false
                                Toast.makeText(context, msgText(R.string.updates_sent, okCount), Toast.LENGTH_SHORT).show()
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
                                if (batchUpdating) msgText(R.string.sending) else msgText(R.string.update_all, outdatedOnlineDesktops.size),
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

        if (groups.isNotEmpty()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState())
                    .padding(bottom = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                (listOf("ALL" to msgText(R.string.all)) + groups.map { it to it }).forEach { (id, label) ->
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
            Surface(
                modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp),
                shape = RoundedCornerShape(8.dp),
                color = colors.dangerSurface,
                border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.35f)),
            ) {
                Text(errorMsg, color = colors.danger, fontSize = 12.sp, modifier = Modifier.padding(10.dp))
            }
        }

        ZincPullToRefresh(
            isRefreshing = loading && loaded,
            onRefresh = { if (!loading) refresh() },
            modifier = Modifier.fillMaxSize(),
        ) {
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(12.dp),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                if (!loaded && devices.isEmpty()) {
                    items(3) { DeviceCardSkeleton(announceLoading = it == 0) }
                } else if (filteredDevices.isEmpty()) {
                    item {
                        Box(Modifier.fillParentMaxSize(), contentAlignment = Alignment.Center) {
                            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Icon(if (devices.isEmpty()) Icons.Default.Computer else Icons.Default.Search, contentDescription = null, tint = colors.muted, modifier = Modifier.size(32.dp))
                                Text(msgText(R.string.no_matching_devices), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.Medium)
                                if (devices.isEmpty()) {
                                    Text(msgText(R.string.no_devices_hint), color = colors.muted, fontSize = 12.sp)
                                } else {
                                    ZincButton(
                                        variant = ZincButtonVariant.Outline,
                                        onClick = { activeGroup = "ALL"; searchQuery = "" },
                                    ) { Text(msgText(R.string.clear_device_filters), fontSize = 12.sp) }
                                }
                            }
                        }
                    }
                } else {
                    val (mobile, computers) = filteredDevices.partition { isMobileOs(it.os) }
                    for ((title, sectionDevices) in listOf(R.string.computer_devices to computers, R.string.mobile_devices to mobile)) {
                        if (sectionDevices.isEmpty()) continue
                        item(key = title) {
                            Text(msgText(title), color = colors.text, fontSize = 13.sp,
                                fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(top = 6.dp))
                        }
                        itemsIndexed(sectionDevices, key = { _, it -> it.id }) { idx, dev ->
                            Box(modifier = Modifier.staggeredCardEnter(idx)) {
                                ZincDeviceCard(
                                    session = session,
                                    api = api,
                                    device = dev,
                                    isSelf = dev.id == localDeviceId,
                                    favorite = devicePreferences[dev.id]?.optBoolean("favorite") == true,
                                    onToggleFavorite = { onToggleFavorite(dev.id, devicePreferences[dev.id]?.optBoolean("favorite") != true) },
                                    serverVersion = health?.version.orEmpty(),
                                    onlineCount = onlineHostCount,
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
                val reported = policy?.reportedChannel?.takeIf { it.isNotEmpty() }?.let {
                    msgText(if (channelFromWire(it) == UpdateChannel.Preview) R.string.preview_channel else R.string.stable_channel)
                }
                val reportedRevision = policy?.reportedRevision
                val pending = policy != null && reportedRevision != null && reportedRevision < policy.revision
                val description = listOfNotNull(
                    msgText(R.string.remote_update_warning),
                    if (reported == null) msgText(R.string.remote_update_channel_unknown) else msgText(R.string.device_reported_channel, reported),
                    msgText(R.string.remote_update_channel_pending).takeIf { pending },
                ).joinToString(" ")
                Triple(msgText(R.string.confirm_remote_update, target.name), description, msgText(R.string.remote_update))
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
                    } else {
                        api.sendDeviceCommand(session, target.id, act)
                            .onSuccess {
                                val message = when (act) {
                                    "update" -> R.string.remote_update_requested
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
