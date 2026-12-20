package com.xdesk.mobile.ui

import android.content.Intent
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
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
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.staggeredCardEnter
import kotlinx.coroutines.launch
import java.io.File
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale

private data class AuditMeta(
    val label: String,
    val category: String, // "session" | "device" | "auth"
    val tone: String,     // "online" | "danger" | "warning" | "neutral"
)

private fun auditMetaFor(action: String): AuditMeta = when (action) {
    "session.connect" -> AuditMeta("远程连接", "session", "online")
    "session.disconnect" -> AuditMeta("断开连接", "session", "neutral")
    "auth.login" -> AuditMeta("账号登录", "auth", "neutral")
    "auth.login_failed" -> AuditMeta("登录失败", "auth", "danger")
    "auth.password" -> AuditMeta("修改密码", "auth", "neutral")
    "auth.session_revoke" -> AuditMeta("踢出设备", "auth", "warning")
    "device.wake" -> AuditMeta("远程唤醒", "device", "online")
    "device.update_agent" -> AuditMeta("远程更新", "device", "online")
    "device.reboot" -> AuditMeta("远程重启", "device", "warning")
    "device.shutdown" -> AuditMeta("远程关机", "device", "danger")
    "device.update" -> AuditMeta("更新设备", "device", "neutral")
    "device.delete" -> AuditMeta("移除设备", "device", "danger")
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

private fun formatAuditTime(unixSec: Long): String {
    if (unixSec <= 0L) return "—"
    return SimpleDateFormat("MM-dd HH:mm:ss", Locale.getDefault()).format(Date(unixSec * 1000L))
}

private fun formatCsvTime(unixSec: Long): String {
    if (unixSec <= 0L) return ""
    return SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.getDefault()).format(Date(unixSec * 1000L))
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

    var logs by remember { mutableStateOf<List<AuditLogItem>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var filter by remember { mutableStateOf("all") }
    var dateRange by remember { mutableStateOf("all") } // "all" | "today" | "7d" | "30d"
    var query by remember { mutableStateOf("") }

    fun load() {
        loading = true
        scope.launch {
            api.listAuditLogs(session)
                .onSuccess { logs = it }
                .onFailure {
                    if (it is SecurityException) onLogout()
                }
            loading = false
        }
    }

    LaunchedEffect(session.token) { load() }

    val filtered = remember(logs, filter, dateRange, query) {
        val q = query.trim().lowercase()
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
        logs.filter { item ->
            val meta = auditMetaFor(item.action)
            if (filter != "all" && meta.category != filter) return@filter false
            if (minCreatedAt > 0L && item.createdAt < minCreatedAt) return@filter false
            if (q.isEmpty()) return@filter true
            meta.label.lowercase().contains(q) ||
                item.sourceDevice.lowercase().contains(q) ||
                item.deviceName.lowercase().contains(q) ||
                item.detail.lowercase().contains(q) ||
                item.remoteIp.lowercase().contains(q)
        }
    }

    fun exportCsv() {
        if (filtered.isEmpty()) return
        runCatching {
            val header = "时间,操作,来源设备,目标设备,详情,来源IP"
            val rows = filtered.map { item ->
                listOf(
                    csvEscape(formatCsvTime(item.createdAt)),
                    csvEscape(auditMetaFor(item.action).label),
                    csvEscape(item.sourceDevice),
                    csvEscape(item.deviceName),
                    csvEscape(item.detail),
                    csvEscape(item.remoteIp),
                ).joinToString(",")
            }
            val csv = "\uFEFF" + (listOf(header) + rows).joinToString("\r\n")
            val dir = File(context.cacheDir, "exports").apply { mkdirs() }
            val dateStr = SimpleDateFormat("yyyy-MM-dd", Locale.getDefault()).format(Date())
            val outFile = File(dir, "xdesk-audit-$dateStr.csv")
            outFile.writeText(csv, Charsets.UTF_8)

            val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", outFile)
            val intent = Intent(Intent.ACTION_SEND).apply {
                type = "text/csv"
                putExtra(Intent.EXTRA_STREAM, uri)
                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
            context.startActivity(Intent.createChooser(intent, "导出审计日志 CSV"))
        }.onFailure {
            Toast.makeText(context, it.message ?: "导出失败", Toast.LENGTH_SHORT).show()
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
                Text("审计日志", color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Text("最近 100 条安全与远程连接记录 · 共 ${filtered.size} 条", color = colors.muted, fontSize = 11.sp)
            }
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                Surface(
                    onClick = { exportCsv() },
                    enabled = filtered.isNotEmpty(),
                    shape = RoundedCornerShape(8.dp),
                    color = colors.surface,
                    border = BorderStroke(1.dp, colors.border),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 9.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Icon(Icons.Default.Download, contentDescription = "导出 CSV", tint = if (filtered.isNotEmpty()) colors.text else colors.muted, modifier = Modifier.size(14.dp))
                        Text("CSV", color = if (filtered.isNotEmpty()) colors.text else colors.muted, fontSize = 12.sp, fontWeight = FontWeight.Medium)
                    }
                }
                Surface(
                    onClick = { if (!loading) load() },
                    shape = RoundedCornerShape(8.dp),
                    color = colors.surface,
                    border = BorderStroke(1.dp, colors.border),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 9.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Icon(Icons.Default.Refresh, contentDescription = "刷新", tint = colors.text, modifier = Modifier.size(14.dp))
                        Text("刷新", color = colors.text, fontSize = 12.sp, fontWeight = FontWeight.Medium)
                    }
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
                "all" to "全部",
                "session" to "远程连接",
                "device" to "设备管理",
                "auth" to "账号安全",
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
                "all" to "全部时间",
                "today" to "今天",
                "7d" to "近 7 天",
                "30d" to "近 30 天",
            ).forEach { (id, label) ->
                val active = dateRange == id
                Surface(
                    onClick = { dateRange = id },
                    shape = RoundedCornerShape(6.dp),
                    color = if (active) colors.surfaceSubtle else Color.Transparent,
                    border = BorderStroke(1.dp, if (active) colors.text.copy(alpha = 0.25f) else colors.border),
                ) {
                    Text(
                        label,
                        color = if (active) colors.text else colors.muted,
                        fontSize = 11.sp,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                        modifier = Modifier.padding(horizontal = 9.dp, vertical = 4.dp),
                    )
                }
            }
        }

        // Search input
        ZincInput(
            value = query,
            onValueChange = { query = it },
            placeholder = "搜索设备名、来源端、IP 或详情…",
            leadingIcon = Icons.Default.Search,
            height = 38.dp,
            trailing = if (query.isNotEmpty()) {
                {
                    IconButton(onClick = { query = "" }, modifier = Modifier.size(24.dp)) {
                        Icon(Icons.Default.Close, contentDescription = "清空", tint = colors.muted, modifier = Modifier.size(14.dp))
                    }
                }
            } else null,
            modifier = Modifier
                .fillMaxWidth()
                .padding(bottom = 10.dp),
        )

        if (loading && logs.isEmpty()) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = colors.online, strokeWidth = 2.5.dp)
            }
        } else if (filtered.isEmpty()) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Icon(Icons.AutoMirrored.Filled.Assignment, contentDescription = null, tint = colors.muted, modifier = Modifier.size(32.dp))
                    Text("暂无匹配的审计记录", color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.Medium)
                    Text("远程连接、登录与设备操作均会自动记录在此", color = colors.muted, fontSize = 12.sp)
                }
            }
        } else {
            LazyColumn(
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                itemsIndexed(filtered, key = { _, it -> it.id }) { idx, item ->
                    Box(modifier = Modifier.staggeredCardEnter(idx)) {
                        AuditRowCard(item)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun AuditRowCard(item: AuditLogItem) {
    val colors = XDeskColors
    val meta = auditMetaFor(item.action)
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
                    formatAuditTime(item.createdAt),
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
                    item.detail,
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
