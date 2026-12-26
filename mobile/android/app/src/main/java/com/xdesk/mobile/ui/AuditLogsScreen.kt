package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.Intent
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowForward
import androidx.compose.material.icons.automirrored.filled.Assignment
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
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
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.cardPlacement
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.withContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.io.File
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import com.xdesk.mobile.messageLocale

private data class AuditMeta(
    val label: String,
    val category: String, // "session" | "device" | "auth"
    val tone: String,     // "online" | "danger" | "warning" | "neutral"
)

private fun auditMetaFor(action: String): AuditMeta = when (action) {
    "port_forward.enable" -> AuditMeta(msgText(R.string.audit_forward_enable), "device", "online")
    "port_forward.update" -> AuditMeta(msgText(R.string.audit_forward_update), "device", "neutral")
    "port_forward.disable" -> AuditMeta(msgText(R.string.audit_forward_disable), "device", "neutral")
    "port_forward.denied" -> AuditMeta(msgText(R.string.audit_forward_denied), "device", "danger")
    "session.host_disconnect" -> AuditMeta(msgText(R.string.audit_host_disconnect), "session", "warning")
    "port_forward.template_create" -> AuditMeta(msgText(R.string.audit_port_forward_template_create), "device", "neutral")
    "port_forward.template_update" -> AuditMeta(msgText(R.string.audit_port_forward_template_update), "device", "neutral")
    "port_forward.template_delete" -> AuditMeta(msgText(R.string.audit_port_forward_template_delete), "device", "neutral")
    "touch_layout.create" -> AuditMeta(msgText(R.string.audit_touch_layout_create), "device", "neutral")
    "touch_layout.update" -> AuditMeta(msgText(R.string.audit_touch_layout_update), "device", "neutral")
    "touch_layout.delete" -> AuditMeta(msgText(R.string.audit_touch_layout_delete), "device", "neutral")
    "session.tool" -> AuditMeta(msgText(R.string.remote_tools), "session", "neutral")
    "session.connect" -> AuditMeta(msgText(R.string.remote_connection), "session", "online")
    "session.disconnect" -> AuditMeta(msgText(R.string.disconnect_label), "session", "neutral")
    "auth.login" -> AuditMeta(msgText(R.string.sign_in), "auth", "neutral")
    "auth.login_failed" -> AuditMeta(msgText(R.string.sign_in_failed), "auth", "danger")
    "auth.password" -> AuditMeta(msgText(R.string.change_password_label), "auth", "neutral")
    "account.update_channel" -> AuditMeta(msgText(R.string.audit_account_update_channel), "auth", "neutral")
    "auth.session_revoke" -> AuditMeta(msgText(R.string.revoke_session), "auth", "warning")
    "device.wake" -> AuditMeta(msgText(R.string.remote_wake), "device", "online")
    "device.update_channel" -> AuditMeta(msgText(R.string.audit_device_update_channel), "device", "neutral")
    "device.update_task" -> AuditMeta(msgText(R.string.audit_device_update_task), "device", "neutral")
    "device.update_agent" -> AuditMeta(msgText(R.string.remote_update), "device", "online")
    "device.reboot" -> AuditMeta(msgText(R.string.remote_restart), "device", "warning")
    "device.shutdown" -> AuditMeta(msgText(R.string.remote_shutdown), "device", "danger")
    "device.update" -> AuditMeta(msgText(R.string.update_device), "device", "neutral")
    "device.delete" -> AuditMeta(msgText(R.string.remove_device), "device", "danger")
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
    val details = runCatching { JSONObject(item.detail) }.getOrNull() ?: return item.detail
    fun endpoint(host: String, port: Int): String? {
        if (host.isBlank() || port !in 1..65535) return null
        return if (host.contains(':') && !host.startsWith('[')) "[$host]:$port" else "$host:$port"
    }
    val target = endpoint(details.optString("target_host"), details.optInt("target_port")) ?: return item.detail
    val previous = endpoint(details.optString("old_target_host"), details.optInt("old_target_port"))
    val resolvedIp = details.optString("resolved_ip")
    val reason = when (details.optString("reason")) {
        "manual", "deleted" -> msgText(R.string.audit_forward_stopped)
        "permission_revoked", "policy_changed", "remote_control_disabled", "target_port_denied",
        "target_address_denied" -> msgText(R.string.audit_forward_denied)
        "logged_out", "logout", "session_expired", "account_changed", "client_exit",
        "disconnected" -> msgText(R.string.audit_forward_disconnected)
        "port_forward_local_options_changed" -> msgText(R.string.audit_forward_local_changed)
        "port_forward_template_changed" -> msgText(R.string.audit_port_forward_template_update)
        else -> details.optString("reason")
    }
    return listOfNotNull(previous?.let { "$it → $target" } ?: target,
        resolvedIp.takeIf(String::isNotBlank), reason.takeIf(String::isNotBlank)).joinToString(" · ")
}

private data class AuditRow(val item: AuditLogItem, val meta: AuditMeta, val detail: String, val time: String)

private fun auditRows(logs: List<AuditLogItem>): List<AuditRow> {
    val format = SimpleDateFormat("MM-dd HH:mm:ss", messageLocale())
    return logs.map { item ->
        val time = if (item.createdAt > 0L) format.format(Date(item.createdAt * 1000L)) else "—"
        AuditRow(item, auditMetaFor(item.action), auditDetail(item), time)
    }
}

private fun csvEscape(raw: String): String =
    "\"" + raw.replace("\"", "\"\"") + "\""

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
    var filter by remember { mutableStateOf("all") }
    var dateRange by remember { mutableStateOf("all") } // "all" | "today" | "7d" | "30d"
    var query by remember { mutableStateOf("") }

    fun load() {
        loadJob?.cancel()
        loading = true
        loadJob = scope.launch {
            val result = api.listAuditLogs(session)
            ensureActive()
            result
                .onSuccess { items ->
                    logs = withContext(Dispatchers.Default) { auditRows(items) }
                    loadError = null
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

    val filtered = remember(logs, filter, dateRange, query) {
        val q = query.trim()
        val nowSec = System.currentTimeMillis() / 1000L
        val minCreatedAt = when (dateRange) {
            "today" -> {
                val cal = Calendar.getInstance()
                cal.set(Calendar.HOUR_OF_DAY, 0)
                cal.set(Calendar.MINUTE, 0)
                cal.set(Calendar.SECOND, 0)
                cal.set(Calendar.MILLISECOND, 0)
                cal.timeInMillis / 1000L
            }
            "7d" -> nowSec - 7L * 86400L
            "30d" -> nowSec - 30L * 86400L
            else -> 0L
        }
        logs.filter { (item, meta, detail) ->
            if (filter != "all" && meta.category != filter) return@filter false
            if (minCreatedAt > 0L && item.createdAt < minCreatedAt) return@filter false
            if (q.isEmpty()) return@filter true
            meta.label.contains(q, ignoreCase = true) ||
                item.sourceDevice.contains(q, ignoreCase = true) ||
                item.deviceName.contains(q, ignoreCase = true) ||
                detail.contains(q, ignoreCase = true) ||
                item.remoteIp.contains(q, ignoreCase = true)
        }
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
                        writer.write("\uFEFF" + msgText(R.string.audit_csv_header))
                        for ((item, meta, detail) in filtered) {
                            ensureActive()
                            val time = if (item.createdAt > 0L) format.format(Date(item.createdAt * 1000L)) else ""
                            writer.write("\r\n")
                            writer.write(listOf(time, meta.label, item.sourceDevice, item.deviceName, detail, item.remoteIp)
                                .joinToString(",", transform = ::csvEscape))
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
            .padding(horizontal = 16.dp),
    ) {
        // Header row
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(top = 12.dp, bottom = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(msgText(R.string.audit_log), color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Text(msgText(R.string.audit_summary, filtered.size), color = colors.muted, fontSize = 11.sp)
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

        // Category filter pills
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(bottom = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            listOf(
                "all" to msgText(R.string.all),
                "session" to msgText(R.string.remote_connection),
                "device" to msgText(R.string.device_management),
                "auth" to msgText(R.string.account_security_label),
            ).forEach { (id, label) ->
                val active = filter == id
                Surface(
                    onClick = { filter = id },
                    shape = RoundedCornerShape(999.dp),
                    color = if (active) colors.primary else colors.surface,
                    border = BorderStroke(1.dp, if (active) Color.Transparent else colors.border),
                ) {
                    Text(
                        label,
                        color = if (active) colors.onPrimary else colors.muted,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 5.dp),
                    )
                }
            }
        }

        // Date-range filter pills matching Web AuditLogsPage.tsx
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(bottom = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            listOf(
                "all" to msgText(R.string.all_time),
                "today" to msgText(R.string.today),
                "7d" to msgText(R.string.last_7_days),
                "30d" to msgText(R.string.last_30_days),
            ).forEach { (id, label) ->
                val active = dateRange == id
                Surface(
                    onClick = { dateRange = id },
                    shape = RoundedCornerShape(999.dp),
                    color = if (active) colors.primary else colors.surface,
                    border = BorderStroke(1.dp, if (active) Color.Transparent else colors.border),
                ) {
                    Text(
                        label,
                        color = if (active) colors.onPrimary else colors.muted,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 5.dp),
                    )
                }
            }
        }

        // Search input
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
                .fillMaxWidth()
                .padding(bottom = 10.dp),
        )

        loadError?.let { message ->
            Surface(
                modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp),
                shape = RoundedCornerShape(8.dp),
                color = colors.dangerSurface,
                border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.35f)),
            ) {
                Text(message, modifier = Modifier.padding(10.dp), color = colors.danger, fontSize = 12.sp)
            }
        }

        ZincPullToRefresh(
            isRefreshing = loading && loaded,
            onRefresh = { if (!loading) load() },
            modifier = Modifier.fillMaxSize(),
        ) {
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                if (!loaded && logs.isEmpty()) {
                    item {
                        Box(Modifier.fillParentMaxSize(), contentAlignment = Alignment.Center) {
                            CircularProgressIndicator(color = colors.muted, strokeWidth = 2.5.dp)
                        }
                    }
                } else if (filtered.isEmpty() && loadError == null) {
                    item {
                        Box(Modifier.fillParentMaxSize(), contentAlignment = Alignment.Center) {
                            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Icon(Icons.AutoMirrored.Filled.Assignment, contentDescription = null, tint = colors.muted, modifier = Modifier.size(32.dp))
                                Text(msgText(R.string.no_matching_events), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.Medium)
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
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun AuditRowCard(row: AuditRow) {
    val colors = XDeskColors
    val (item, meta, detail, time) = row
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
        else -> colors.border
    }
    val badgeText = when (meta.tone) {
        "online" -> colors.online
        "danger" -> colors.danger
        "warning" -> colors.warning
        else -> colors.text
    }

    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(10.dp),
        color = colors.surface,
        border = BorderStroke(1.dp, colors.border),
    ) {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Surface(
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
                    color = colors.muted,
                    fontSize = 11.sp,
                    fontFamily = FontFamily.Monospace,
                )
            }

            if (item.sourceDevice.isNotBlank() && item.deviceName.isNotBlank()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Surface(
                        shape = RoundedCornerShape(4.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.border),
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
                        item.deviceName,
                        color = colors.text,
                        fontSize = 13.sp,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.align(Alignment.CenterVertically),
                    )
                }
            } else if (item.sourceDevice.isNotBlank() || item.deviceName.isNotBlank()) {
                Text(
                    item.sourceDevice.ifBlank { item.deviceName },
                    color = colors.text,
                    fontSize = 13.sp,
                    fontWeight = FontWeight.Medium,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    detail,
                    color = colors.muted,
                    fontSize = 12.sp,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (item.remoteIp.isNotBlank()) {
                    Spacer(Modifier.width(8.dp))
                    Surface(
                        shape = RoundedCornerShape(4.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.border),
                    ) {
                        Text(
                            item.remoteIp,
                            color = colors.muted,
                            fontSize = 10.sp,
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.padding(horizontal = 5.dp, vertical = 2.dp),
                        )
                    }
                }
            }
        }
    }
}
