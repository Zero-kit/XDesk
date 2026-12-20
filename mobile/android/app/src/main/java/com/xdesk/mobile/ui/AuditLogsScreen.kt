package com.xdesk.mobile.ui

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
import androidx.compose.material.icons.filled.Assignment
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.data.AuditLogItem
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.staggeredCardEnter
import kotlinx.coroutines.launch
import java.text.SimpleDateFormat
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

@Composable
fun AuditLogsScreen(
    session: AuthSession,
    api: XDeskApi,
    onLogout: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = XDeskColors
    val scope = rememberCoroutineScope()

    var logs by remember { mutableStateOf<List<AuditLogItem>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var filter by remember { mutableStateOf("all") }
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

    val filtered = remember(logs, filter, query) {
        val q = query.trim().lowercase()
        logs.filter { item ->
            val meta = auditMetaFor(item.action)
            if (filter != "all" && meta.category != filter) return@filter false
            if (q.isEmpty()) return@filter true
            meta.label.lowercase().contains(q) ||
                item.sourceDevice.lowercase().contains(q) ||
                item.deviceName.lowercase().contains(q) ||
                item.detail.lowercase().contains(q) ||
                item.remoteIp.lowercase().contains(q)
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
            Column {
                Text("审计日志", color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Text("最近 100 条安全与远程连接记录 · 共 ${filtered.size} 条", color = colors.muted, fontSize = 11.sp)
            }
            Surface(
                onClick = { if (!loading) load() },
                shape = RoundedCornerShape(8.dp),
                color = colors.surface,
                border = BorderStroke(1.dp, colors.border),
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Icon(Icons.Default.Refresh, contentDescription = "刷新", tint = colors.text, modifier = Modifier.size(14.dp))
                    Text("刷新", color = colors.text, fontSize = 12.sp, fontWeight = FontWeight.Medium)
                }
            }
        }

        // Filter pills
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(bottom = 10.dp),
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

        // Search input
        OutlinedTextField(
            value = query,
            onValueChange = { query = it },
            placeholder = { Text("搜索设备名、来源端、IP 或详情…", color = colors.muted, fontSize = 12.sp) },
            leadingIcon = { Icon(Icons.Default.Search, contentDescription = null, tint = colors.muted, modifier = Modifier.size(16.dp)) },
            trailingIcon = if (query.isNotEmpty()) {
                {
                    IconButton(onClick = { query = "" }, modifier = Modifier.size(28.dp)) {
                        Icon(Icons.Default.Close, contentDescription = "清空", tint = colors.muted, modifier = Modifier.size(14.dp))
                    }
                }
            } else null,
            singleLine = true,
            shape = RoundedCornerShape(8.dp),
            textStyle = LocalTextStyle.current.copy(color = colors.text, fontSize = 13.sp),
            colors = OutlinedTextFieldDefaults.colors(
                focusedBorderColor = colors.text.copy(alpha = 0.5f),
                unfocusedBorderColor = colors.border,
                focusedContainerColor = colors.surface,
                unfocusedContainerColor = colors.surface,
            ),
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
                    Icon(Icons.Default.Assignment, contentDescription = null, tint = colors.muted, modifier = Modifier.size(32.dp))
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
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Surface(
                        shape = RoundedCornerShape(4.dp),
                        color = colors.surfaceSubtle,
                        border = BorderStroke(1.dp, colors.border),
                    ) {
                        Text(
                            item.sourceDevice,
                            color = colors.text,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                    Icon(
                        Icons.AutoMirrored.Filled.ArrowForward,
                        contentDescription = null,
                        tint = colors.muted,
                        modifier = Modifier.size(14.dp),
                    )
                    Text(
                        item.deviceName,
                        color = colors.text,
                        fontSize = 13.sp,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                }
            } else if (item.sourceDevice.isNotBlank() || item.deviceName.isNotBlank()) {
                Text(
                    item.sourceDevice.ifBlank { item.deviceName },
                    color = colors.text,
                    fontSize = 13.sp,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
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
