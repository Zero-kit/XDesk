package com.xdesk.mobile.ui

import com.xdesk.mobile.data.parseApiObject
import com.xdesk.mobile.data.string
import com.xdesk.mobile.data.int
import com.xdesk.mobile.data.boolean
import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincCardSurface
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.msgArray
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.Intent
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowForward
import androidx.compose.material.icons.automirrored.filled.Assignment
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.ExpandLess
import androidx.compose.material.icons.filled.ExpandMore
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.FileProvider
import com.xdesk.mobile.data.AuditLogItem
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.ui.components.ZincPullToRefresh
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.components.ZincSelect
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.cardPlacement
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.withContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import com.xdesk.mobile.messageLocale

internal data class AuditMeta(
    val label: String,
    val category: String, // "session" | "device" | "auth"
    val tone: String,     // "online" | "danger" | "warning" | "neutral"
)

internal fun auditMetaFor(action: String, label: (Int) -> String = { msgText(it) }): AuditMeta = when (action) {
    "port_forward.enable" -> AuditMeta(label(R.string.audit_forward_enable), "session", "online")
    "port_forward.update" -> AuditMeta(label(R.string.audit_forward_update), "session", "neutral")
    "port_forward.disable" -> AuditMeta(label(R.string.audit_forward_disable), "session", "neutral")
    "port_forward.denied" -> AuditMeta(label(R.string.audit_forward_denied), "session", "danger")
    "session.host_disconnect" -> AuditMeta(label(R.string.audit_host_disconnect), "session", "neutral")
    "port_forward.template_create" -> AuditMeta(label(R.string.audit_port_forward_template_create), "device", "neutral")
    "port_forward.template_update" -> AuditMeta(label(R.string.audit_port_forward_template_update), "device", "neutral")
    "port_forward.template_delete" -> AuditMeta(label(R.string.audit_port_forward_template_delete), "device", "neutral")
    "touch_layout.create" -> AuditMeta(label(R.string.audit_touch_layout_create), "device", "neutral")
    "touch_layout.update" -> AuditMeta(label(R.string.audit_touch_layout_update), "device", "neutral")
    "touch_layout.delete" -> AuditMeta(label(R.string.audit_touch_layout_delete), "device", "neutral")
    "session.tool" -> AuditMeta(label(R.string.remote_tools), "session", "neutral")
    "session.connect" -> AuditMeta(label(R.string.remote_connection), "session", "online")
    "session.disconnect" -> AuditMeta(label(R.string.disconnect_label), "session", "neutral")
    "auth.login" -> AuditMeta(label(R.string.sign_in), "auth", "neutral")
    "auth.login_failed" -> AuditMeta(label(R.string.sign_in_failed), "auth", "danger")
    "auth.password" -> AuditMeta(label(R.string.change_password_label), "auth", "neutral")
    "admin.settings" -> AuditMeta(label(R.string.server_settings_saved), "auth", "neutral")
    "admin.user_create" -> AuditMeta(label(R.string.audit_admin_create_user), "auth", "success")
    "admin.user_password_reset" -> AuditMeta(label(R.string.audit_admin_reset_password), "auth", "warning")
    "admin.user_delete" -> AuditMeta(label(R.string.audit_admin_delete_user), "auth", "warning")
    "account.update_channel" -> AuditMeta(label(R.string.audit_account_update_channel), "auth", "neutral")
    "auth.session_revoke" -> AuditMeta(label(R.string.revoke_session), "auth", "warning")
    "device.wake" -> AuditMeta(label(R.string.remote_wake), "device", "online")
    "device.account_pair" -> AuditMeta(label(R.string.audit_device_account_pair), "device", "neutral")
    "device.update_channel" -> AuditMeta(label(R.string.audit_device_update_channel), "device", "neutral")
    "device.update_task" -> AuditMeta(label(R.string.audit_device_update_task), "device", "neutral")
    "device.update_agent" -> AuditMeta(label(R.string.remote_update), "device", "online")
    "device.reboot" -> AuditMeta(label(R.string.remote_restart), "device", "warning")
    "device.shutdown" -> AuditMeta(label(R.string.remote_shutdown), "device", "danger")
    "device.update" -> AuditMeta(label(R.string.update_device), "device", "neutral")
    "device.delete" -> AuditMeta(label(R.string.remove_device), "device", "danger")
    else -> AuditMeta(
        label = action,
        category = when {
            action.startsWith("session.") -> "session"
            action.startsWith("auth.") -> "auth"
            else -> "device"
        },
        tone = "neutral",
    )
}

private fun auditDetail(item: AuditLogItem): String {
    if (!item.action.startsWith("port_forward.")) return item.detail
    val details = runCatching { parseApiObject(item.detail) }.getOrNull() ?: return item.detail
    fun endpoint(host: String, port: Int): String? {
        if (host.isBlank() || port !in 1..65535) return null
        return if (host.contains(':') && !host.startsWith('[')) "[$host]:$port" else "$host:$port"
    }
    val target = endpoint(details.string("target_host"), details.int("target_port")) ?: return item.detail
    val previous = endpoint(details.string("old_target_host"), details.int("old_target_port"))
    val reason = when (details.string("reason")) {
        "manual" -> msgText(R.string.audit_forward_stopped)
        "deleted" -> msgText(R.string.audit_forward_deleted)
        "permission_revoked" -> msgText(R.string.audit_forward_revoked)
        "policy_changed" -> msgText(R.string.audit_forward_policy)
        "remote_control_disabled" -> msgText(R.string.audit_forward_disabled)
        "target_port_denied", "target_address_denied" -> msgText(R.string.audit_forward_target_denied)
        "logged_out", "logout", "session_expired", "account_changed" -> msgText(R.string.audit_forward_logout)
        "client_exit" -> msgText(R.string.audit_forward_exit)
        "disconnected" -> msgText(R.string.audit_forward_disconnected)
        "port_forward_local_options_changed" -> msgText(R.string.audit_forward_local_changed)
        "port_forward_template_changed" -> msgText(R.string.audit_forward_template_changed)
        else -> details.string("reason")
    }
    return listOfNotNull(
        previous?.let { "$it → $target" } ?: target,
        details.string("resolved_ip").takeIf(String::isNotBlank)?.let { msgText(R.string.audit_forward_ip, it) },
        if (details.boolean("existing_connections_continue")) msgText(R.string.audit_forward_existing) else null,
        reason.takeIf(String::isNotBlank),
    ).joinToString(" · ")
}

internal data class AuditRow(val item: AuditLogItem, val meta: AuditMeta, val detail: String, val time: String) {
    private val searchText = listOf(
        meta.label, item.action, item.sourceDevice, item.deviceId, item.deviceName, item.remoteIp,
        detail, if (detail != item.detail) item.detail else "",
    ).joinToString("\n").lowercase()

    fun matches(category: String, device: String, since: Long, query: String): Boolean =
        (category == "all" || category == meta.category) &&
            (device.isEmpty() || device == item.deviceId) && item.createdAt >= since &&
            (query.isEmpty() || searchText.contains(query))
}

internal fun auditRangeStart(days: Int, nowSec: Long): Long =
    if (days == 0) 0L else nowSec - days * 86400L

internal fun auditDevices(rows: List<AuditRow>): List<Pair<String, String>> {
    val names = linkedMapOf<String, String>()
    for ((item) in rows) {
        if (item.deviceId.isNotBlank()) names.putIfAbsent(item.deviceId, item.deviceName.ifBlank { item.deviceId })
    }
    val counts = names.values.groupingBy { it }.eachCount()
    return names.map { (id, name) -> id to if (counts[name] == 1) name else "$name · $id" }
}

private fun auditRows(logs: List<AuditLogItem>): List<AuditRow> {
    val format = SimpleDateFormat("MM-dd HH:mm:ss", messageLocale())
    return logs.map { item ->
        val time = if (item.createdAt > 0L) format.format(Date(item.createdAt * 1000L)) else "—"
        AuditRow(item, auditMetaFor(item.action), auditDetail(item), time)
    }
}

internal fun auditCsvField(raw: String): String {
    val text = if (raw.trimStart().firstOrNull()?.let { it in "=+-@" } == true) "'$raw" else raw
    return "\"" + text.replace("\"", "\"\"") + "\""
}

@Composable
fun AuditLogsScreen(
    session: AuthSession,
    api: XDeskApi,
    onLogout: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var logs by remember(session.token) { mutableStateOf<List<AuditRow>>(emptyList()) }
    var loading by remember(session.token) { mutableStateOf(true) }
    var loaded by remember(session.token) { mutableStateOf(false) }
    var loadError by remember(session.token) { mutableStateOf<String?>(null) }
    var loadJob by remember(session.token) { mutableStateOf<Job?>(null) }
    var more by remember(session.token) { mutableStateOf(false) }
    var appending by remember(session.token) { mutableStateOf(false) }
    var filter by remember(session.token) { mutableStateOf("all") }
    var days by remember(session.token) { mutableIntStateOf(0) }
    var device by remember(session.token) { mutableStateOf("") }
    var query by remember(session.token) { mutableStateOf("") }

    fun load(append: Boolean = false) {
        loadJob?.cancel()
        loading = true
        appending = append
        loadError = null
        val previous = if (append) logs else emptyList()
        loadJob = scope.launch {
            val result = api.listAuditLogs(session, previous.lastOrNull()?.item)
            ensureActive()
            result
                .onSuccess { page ->
                    logs = withContext(Dispatchers.Default) { previous + auditRows(page.logs) }
                    more = page.more
                    if (!append && page.logs.none { it.deviceId == device }) device = ""
                }
                .onFailure {
                    if (it is SecurityException) onLogout()
                    else loadError = it.message ?: msgText(R.string.could_not_load)
                }
            loading = false
            loaded = true
        }
    }

    LaunchedEffect(session.token) { load() }
    DisposableEffect(session.token) { onDispose { loadJob?.cancel() } }

    val devices = remember(logs) { listOf("" to msgText(R.string.audit_all_devices)) + auditDevices(logs) }
    val filtered = remember(logs, filter, days, device, query) {
        val q = query.trim().lowercase()
        val since = auditRangeStart(days, System.currentTimeMillis() / 1000L)
        logs.filter { it.matches(filter, device, since, q) }
    }

    var exporting by remember(session.token) { mutableStateOf(false) }
    fun exportCsv() {
        if (filtered.isEmpty() || exporting) return
        exporting = true
        scope.launch {
            try {
                val uri = withContext(Dispatchers.IO) {
                    val locale = messageLocale()
                    val format = SimpleDateFormat("yyyy-MM-dd HH:mm:ss", locale)
                    val dir = File(context.cacheDir, "exports").apply { mkdirs() }
                    val date = SimpleDateFormat("yyyy-MM-dd", locale).format(Date())
                    val file = File.createTempFile("xdesk-audit-$date-", ".csv", dir)
                    file.bufferedWriter(Charsets.UTF_8).use { writer ->
                        writer.write("\uFEFF" + msgArray(R.array.audit_csv_header).joinToString(",", transform = ::auditCsvField))
                        for ((item, meta, detail) in filtered) {
                            ensureActive()
                            val time = if (item.createdAt > 0L) format.format(Date(item.createdAt * 1000L)) else ""
                            writer.write("\r\n")
                            writer.write(listOf(time, meta.label, item.sourceDevice, item.deviceName.ifBlank { item.deviceId }, detail, item.remoteIp)
                                .joinToString(",", transform = ::auditCsvField))
                        }
                    }
                    FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", file)
                }
                val intent = Intent(Intent.ACTION_SEND).apply {
                    type = "text/csv"
                    putExtra(Intent.EXTRA_STREAM, uri)
                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                context.startActivity(Intent.createChooser(intent, msgText(R.string.export_audit_log_as_csv)))
            } catch (cancel: CancellationException) {
                throw cancel
            } catch (_: Exception) {
                Toast.makeText(context, msgText(R.string.export_failed), Toast.LENGTH_SHORT).show()
            } finally {
                exporting = false
            }
        }
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(colors.bg)
            .wrapContentWidth(Alignment.CenterHorizontally)
            .widthIn(max = 680.dp)
            .fillMaxWidth()
            .padding(horizontal = 16.dp),
    ) {
        // Header row
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = 12.dp, bottom = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(msgText(R.string.audit_log), color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                if (loaded) Text(
                    msgText(R.string.audit_loaded_count, logs.size) + " · " + msgText(R.string.audit_matching_count, filtered.size),
                    color = colors.muted, fontSize = 11.sp,
                )
            }
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                ZincButton(
                    onClick = { exportCsv() },
                    enabled = !exporting && filtered.isNotEmpty(),
                    variant = ZincButtonVariant.Outline,
                    contentPadding = PaddingValues(horizontal = 9.dp, vertical = 6.dp),
                ) {
                    if (exporting) CircularProgressIndicator(Modifier.size(14.dp), color = colors.muted, strokeWidth = 2.dp)
                    else Icon(Icons.Default.Download, contentDescription = msgText(R.string.export_csv), modifier = Modifier.size(14.dp))
                    Spacer(Modifier.width(4.dp))
                    Text("CSV", fontSize = 12.sp, fontWeight = FontWeight.Medium)
                }
                ZincButton(
                    onClick = { load() },
                    enabled = !loading,
                    variant = ZincButtonVariant.Outline,
                    contentPadding = PaddingValues(horizontal = 9.dp, vertical = 6.dp),
                ) {
                    Icon(Icons.Default.Refresh, contentDescription = null, modifier = Modifier.size(14.dp))
                    Spacer(Modifier.width(4.dp))
                    Text(msgText(R.string.refresh), fontSize = 12.sp, fontWeight = FontWeight.Medium)
                }
            }
        }

        ZincPullToRefresh(
            isRefreshing = loading && loaded && !appending,
            onRefresh = { if (!loading) load() },
            modifier = Modifier.fillMaxSize(),
        ) {
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                item(key = "filters") {
                    Column {
                        ZincOptionRow(
                            options = listOf(
                                "all" to msgText(R.string.all),
                                "session" to msgText(R.string.audit_sessions),
                                "device" to msgText(R.string.device_management),
                                "auth" to msgText(R.string.account_security_label),
                            ),
                            selected = filter,
                            onSelect = { filter = it },
                            modifier = Modifier.padding(bottom = 8.dp),
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ZincSelect(
                                label = msgText(R.string.audit_time_range),
                                options = listOf(
                                    0 to msgText(R.string.all_time), 1 to msgText(R.string.audit_last_day),
                                    7 to msgText(R.string.last_7_days), 30 to msgText(R.string.last_30_days),
                                ),
                                selected = days,
                                onSelect = { days = it },
                                modifier = Modifier.weight(1f),
                            )
                            ZincSelect(
                                label = msgText(R.string.audit_filter_device),
                                options = devices,
                                selected = device,
                                onSelect = { device = it },
                                modifier = Modifier.weight(1.2f),
                            )
                        }

                        ZincInput(
                            value = query,
                            onValueChange = { query = it },
                            placeholder = msgText(R.string.audit_search),
                            leadingIcon = Icons.Default.Search,
                            height = 38.dp,
                            trailing = if (query.isNotEmpty()) {
                                {
                                    ZincIconButton(onClick = { query = "" }, modifier = Modifier.size(24.dp)) {
                                        Icon(Icons.Default.Close, contentDescription = msgText(R.string.clear), tint = colors.muted, modifier = Modifier.size(14.dp))
                                    }
                                }
                            } else null,
                            modifier = Modifier
                                .fillMaxWidth(),
                        )
                    }
                }
                if (!loaded && logs.isEmpty()) {
                    item {
                        Box(Modifier.fillMaxWidth().padding(vertical = 32.dp), contentAlignment = Alignment.Center) {
                            CircularProgressIndicator(color = colors.muted, strokeWidth = 2.5.dp)
                        }
                    }
                } else if (filtered.isEmpty() && loadError == null) {
                    item {
                        Box(Modifier.fillMaxWidth().padding(vertical = 32.dp), contentAlignment = Alignment.Center) {
                            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Icon(Icons.AutoMirrored.Filled.Assignment, contentDescription = null, tint = colors.muted, modifier = Modifier.size(32.dp))
                                Text(
                                    if (more) msgText(R.string.audit_no_loaded_matches, logs.size) else msgText(R.string.no_matching_events),
                                    color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.Medium,
                                )
                                Text(msgText(R.string.audit_empty_hint), color = colors.muted, fontSize = 12.sp)
                            }
                        }
                    }
                } else {
                    items(filtered, key = { it.item.id }) { row ->
                        Box(modifier = Modifier.cardPlacement(this)) {
                            AuditRowCard(row)
                        }
                    }
                }
                loadError?.let { message ->
                    item(key = "error") {
                        Surface(
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(8.dp),
                            color = colors.dangerSurface,
                            border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.35f)),
                        ) {
                            Text(message, modifier = Modifier.padding(10.dp), color = colors.danger, fontSize = 12.sp)
                        }
                    }
                }
                if (more) {
                    item(key = "more") {
                        Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                            ZincButton(
                                onClick = { load(append = true) },
                                enabled = !loading,
                                variant = ZincButtonVariant.Outline,
                            ) {
                                if (loading && appending) {
                                    CircularProgressIndicator(Modifier.size(14.dp), color = colors.muted, strokeWidth = 2.dp)
                                    Spacer(Modifier.width(6.dp))
                                }
                                Text(msgText(R.string.load_more), fontSize = 13.sp)
                            }
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun AuditRowCard(row: AuditRow) {
    val colors = XDeskColors
    val (item, meta, detail, time) = row
    val target = item.deviceName.ifBlank { item.deviceId }
    var expanded by remember(item.id) { mutableStateOf(false) }
    val badgeBg = when (meta.tone) {
        "online" -> colors.onlineSurface
        "danger" -> colors.dangerSurface
        "warning" -> colors.warningSurface
        else -> colors.surfaceSubtle
    }
    val badgeBorder = when (meta.tone) {
        "online" -> colors.onlineBorder
        "danger" -> colors.danger.copy(alpha = 0.35f)
        "warning" -> colors.warning.copy(alpha = 0.35f)
        else -> colors.borderStrong
    }
    val badgeText = when (meta.tone) {
        "online" -> colors.online
        "danger" -> colors.danger
        "warning" -> colors.warning
        else -> colors.text
    }

    ZincCardSurface {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(4.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Surface(
                    modifier = Modifier.align(Alignment.CenterVertically).padding(end = 8.dp),
                    shape = RoundedCornerShape(999.dp),
                    color = badgeBg,
                    border = BorderStroke(1.dp, badgeBorder),
                ) {
                    Text(
                        meta.label,
                        color = badgeText,
                        fontSize = 11.sp,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                    )
                }
                Text(
                    time,
                    modifier = Modifier.align(Alignment.CenterVertically),
                    color = colors.muted,
                    fontSize = 11.sp,
                    fontFamily = FontFamily.Monospace,
                )
            }

            if (item.sourceDevice.isNotBlank() && target.isNotBlank()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Surface(
                        shape = RoundedCornerShape(4.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.borderStrong),
                        modifier = Modifier.align(Alignment.CenterVertically),
                    ) {
                        Text(
                            item.sourceDevice,
                            color = colors.text,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Medium,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                    Icon(
                        Icons.AutoMirrored.Filled.ArrowForward,
                        contentDescription = null,
                        tint = colors.muted,
                        modifier = Modifier
                            .size(14.dp)
                            .align(Alignment.CenterVertically),
                    )
                    Text(
                        target,
                        color = colors.text,
                        fontSize = 13.sp,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.align(Alignment.CenterVertically),
                    )
                }
            } else if (item.sourceDevice.isNotBlank() || target.isNotBlank()) {
                Text(
                    item.sourceDevice.ifBlank { target },
                    color = colors.text,
                    fontSize = 13.sp,
                    fontWeight = FontWeight.Medium,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            if (detail.isNotBlank()) {
                Row(
                    modifier = Modifier.fillMaxWidth().clickable { expanded = !expanded },
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Icon(
                        if (expanded) Icons.Default.ExpandLess else Icons.Default.ExpandMore,
                        contentDescription = msgText(if (expanded) R.string.collapse else R.string.audit_expand),
                        tint = colors.muted,
                        modifier = Modifier.size(16.dp),
                    )
                    Text(
                        if (expanded) msgText(R.string.collapse) else detail,
                        color = colors.muted,
                        fontSize = 12.sp,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (expanded) {
                    SelectionContainer { Text(detail, color = colors.text, fontSize = 12.sp) }
                }
            }
            if (item.remoteIp.isNotBlank()) {
                SelectionContainer {
                    Text(item.remoteIp, color = colors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
                }
            }
        }
    }
}
