package com.xdesk.mobile.ui

import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Logout
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Key
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.StopCircle
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.AppUpdateInfo
import com.xdesk.mobile.data.AppUpdater
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.SessionItem
import com.xdesk.mobile.data.StreamPrefs
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareState
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.components.ZincSwitch
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

@Composable
fun AccountScreen(
    session: AuthSession,
    api: XDeskApi,
    health: HealthInfo?,
    themeMode: String,
    onThemeModeChange: (String) -> Unit,
    initialPrefs: StreamPrefs,
    onSavePrefs: (StreamPrefs) -> Unit,
    shareState: ScreenShareState,
    shareCodec: String,
    onShareCodecChange: (String) -> Unit,
    shareAudio: Boolean,
    onShareAudioChange: (Boolean) -> Unit,
    onStartScreenShare: () -> Unit,
    onStopScreenShare: () -> Unit,
    onLogout: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val updater = remember { AppUpdater() }

    var prefs by remember { mutableStateOf(initialPrefs) }
    var sessions by remember { mutableStateOf<List<SessionItem>>(emptyList()) }
    var currentSessionId by remember { mutableStateOf("") }
    var loadingSessions by remember { mutableStateOf(false) }

    var pwdDialogOpen by remember { mutableStateOf(false) }
    var curPwd by remember { mutableStateOf("") }
    var newPwd by remember { mutableStateOf("") }
    var pwdErr by remember { mutableStateOf("") }
    var savingPwd by remember { mutableStateOf(false) }

    var adminRegOpen by remember { mutableStateOf(true) }
    var adminPublicHost by remember { mutableStateOf("") }
    var adminTurnPort by remember { mutableStateOf("") }
    var adminLoaded by remember { mutableStateOf(false) }
    var adminSaving by remember { mutableStateOf(false) }
    var adminErr by remember { mutableStateOf("") }

    var checkingUpdate by remember { mutableStateOf(false) }
    var updateInfo by remember { mutableStateOf<AppUpdateInfo?>(null) }
    var updateHint by remember { mutableStateOf("") }
    var downloading by remember { mutableStateOf(false) }
    var downloadPct by remember { mutableStateOf(0) }
    var downloadedBytes by remember { mutableStateOf(0L) }
    var totalBytes by remember { mutableStateOf(-1L) }

    fun updatePrefs(next: StreamPrefs) {
        prefs = next
        onSavePrefs(next)
    }

    fun loadSessions() {
        loadingSessions = true
        scope.launch {
            api.listSessions(session)
                .onSuccess { (list, curId) ->
                    sessions = list
                    currentSessionId = curId
                }
                .onFailure {
                    if (it is SecurityException) onLogout()
                }
            loadingSessions = false
        }
    }

    fun loadAdminSettings() {
        if (!session.isAdmin) return
        scope.launch {
            api.fetchAdminSettings(session)
                .onSuccess { cfg ->
                    adminRegOpen = cfg.registrationOpen
                    adminPublicHost = cfg.publicHost
                    adminTurnPort = cfg.turnPublicPort
                    adminLoaded = true
                }
                .onFailure {
                    if (it is SecurityException) onLogout()
                }
        }
    }

    LaunchedEffect(session.token) {
        loadSessions()
        loadAdminSettings()
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(colors.bg)
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        // Title
        Text("我的与设置", color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)

        // Account & Server Status Card
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Text(session.username, color = colors.text, fontSize = 16.sp, fontWeight = FontWeight.SemiBold)
                        if (session.isAdmin) {
                            Surface(
                                shape = RoundedCornerShape(4.dp),
                                color = colors.onlineSurface,
                                border = BorderStroke(1.dp, colors.onlineBorder),
                            ) {
                                Text(
                                    "管理员",
                                    color = colors.online,
                                    fontSize = 10.sp,
                                    fontWeight = FontWeight.Medium,
                                    modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
                                )
                            }
                        }
                    }
                    Text(
                        session.serverUrl,
                        color = colors.muted,
                        fontSize = 11.sp,
                        fontFamily = FontFamily.Monospace,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Surface(
                    shape = RoundedCornerShape(999.dp),
                    color = if (health != null) colors.onlineSurface else colors.surfaceSubtle,
                    border = BorderStroke(1.dp, if (health != null) colors.onlineBorder else colors.border),
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(6.dp)
                                .background(if (health != null) colors.online else colors.muted, CircleShape),
                        )
                        Text(
                            if (health != null) "v${health.version} · ${health.rttMs}ms" else "离线",
                            color = if (health != null) colors.online else colors.muted,
                            fontSize = 11.sp,
                            fontFamily = FontFamily.Monospace,
                        )
                    }
                }
            }

            HorizontalDivider(color = colors.border)

            // App version & update check
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column {
                    Text("Android 客户端", color = colors.text, fontSize = 13.sp, fontWeight = FontWeight.Medium)
                    Text(
                        "当前版本 v${BuildConfig.VERSION_NAME}" + if (updateHint.isNotEmpty()) " · $updateHint" else "",
                        color = colors.muted,
                        fontSize = 11.sp,
                        fontFamily = FontFamily.Monospace,
                    )
                }
                val upd = updateInfo
                if (upd != null && upd.hasUpdate) {
                    Button(
                        enabled = !downloading,
                        onClick = {
                            downloading = true
                            downloadPct = 0
                            downloadedBytes = 0L
                            totalBytes = -1L
                            scope.launch {
                                updater.downloadApk(context, upd.downloadUrl, upd.latestVersion) { pct, dl, tot ->
                                    downloadPct = pct
                                    downloadedBytes = dl
                                    totalBytes = tot
                                }.onSuccess { file ->
                                    downloading = false
                                    updater.launchInstaller(context, file)
                                }.onFailure { err ->
                                    downloading = false
                                    Toast.makeText(context, err.message ?: "下载失败", Toast.LENGTH_SHORT).show()
                                }
                            }
                        },
                        shape = RoundedCornerShape(8.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Icon(Icons.Default.Download, contentDescription = null, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(4.dp))
                        Text(if (downloading) "下载中…" else "更新 v${upd.latestVersion}", fontSize = 12.sp)
                    }
                } else {
                    OutlinedButton(
                        enabled = !checkingUpdate,
                        onClick = {
                            checkingUpdate = true
                            updateHint = ""
                            scope.launch {
                                updater.checkForUpdates()
                                    .onSuccess { info ->
                                        updateInfo = info
                                        if (!info.hasUpdate) updateHint = "已是最新"
                                    }
                                    .onFailure { updateHint = "检查失败" }
                                checkingUpdate = false
                            }
                        },
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(1.dp, colors.border),
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                    ) {
                        Text(if (checkingUpdate) "检查中…" else "检查更新", color = colors.text, fontSize = 12.sp)
                    }
                }
            }
            if (downloading) {
                if (totalBytes > 0 && downloadPct >= 0) {
                    LinearProgressIndicator(
                        progress = { downloadPct / 100f },
                        modifier = Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(999.dp)),
                        color = colors.online,
                        trackColor = colors.surfaceSubtle,
                    )
                    Text(
                        String.format("正在下载… %.1f / %.1f MB (%d%%)", downloadedBytes / 1048576f, totalBytes / 1048576f, downloadPct),
                        color = colors.muted,
                        fontSize = 11.sp,
                        fontFamily = FontFamily.Monospace,
                    )
                } else {
                    LinearProgressIndicator(
                        modifier = Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(999.dp)),
                        color = colors.online,
                        trackColor = colors.surfaceSubtle,
                    )
                }
            }
        }

        // Screen Sharing (View-Only) Card
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text("本机屏幕共享（仅观看）", color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                    Text(
                        if (shareState.sharing) {
                            if (shareState.viewerCount > 0) "共享中 · 当前 ${shareState.viewerCount} 位观看者" else "共享中 · 其他端可在设备列表点击「观看屏幕」"
                        } else {
                            "免无障碍权限，其他电脑或网页端可直接观看此手机画面"
                        },
                        color = if (shareState.sharing) colors.online else colors.muted,
                        fontSize = 11.sp,
                    )
                }
                Spacer(Modifier.width(8.dp))
                if (shareState.sharing) {
                    Button(
                        onClick = onStopScreenShare,
                        colors = ButtonDefaults.buttonColors(containerColor = colors.danger, contentColor = Color.White),
                        shape = RoundedCornerShape(8.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Icon(Icons.Default.StopCircle, contentDescription = null, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(4.dp))
                        Text("停止", fontSize = 12.sp)
                    }
                } else {
                    Button(
                        onClick = onStartScreenShare,
                        shape = RoundedCornerShape(8.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Icon(Icons.Default.Cast, contentDescription = null, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(4.dp))
                        Text("开始共享", fontSize = 12.sp)
                    }
                }
            }
            if (shareState.error.isNotEmpty()) {
                Text(shareState.error, color = colors.danger, fontSize = 11.sp)
            }
            HorizontalDivider(color = colors.border)
            PrefLabel("共享视频编码（自动探测硬编）")
            ZincOptionRow(
                options = listOf("auto" to "自动", "h265" to "H.265", "h264" to "H.264", "av1" to "AV1"),
                selected = shareCodec,
                onSelect = onShareCodecChange,
            )
            ZincSwitchRow("同时共享手机声音（Android 10+）", shareAudio, onShareAudioChange)
        }

        // Theme Appearance Card
        SectionCard {
            Text("外观主题", color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            ZincOptionRow(
                options = listOf("dark" to "深色", "light" to "浅色", "system" to "跟随系统"),
                selected = themeMode,
                onSelect = onThemeModeChange,
            )
        }

        // Stream & Input Preferences Card
        SectionCard {
            Text("串流与输入默认偏好", color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)

            PrefLabel("画质预设")
            ZincOptionRow(
                options = listOf("low" to "省流", "balanced" to "均衡", "high" to "原画"),
                selected = prefs.quality,
                onSelect = { updatePrefs(prefs.copy(quality = it)) },
            )

            PrefLabel("帧率上限")
            ZincOptionRow(
                options = listOf("30" to "30", "60" to "60", "120" to "120", "144" to "144"),
                selected = prefs.fpsCap.toString(),
                onSelect = { updatePrefs(prefs.copy(fpsCap = it.toIntOrNull() ?: 60)) },
            )

            PrefLabel("视频编码")
            ZincOptionRow(
                options = listOf("auto" to "自动", "h265" to "H.265", "h264" to "H.264"),
                selected = prefs.codec,
                onSelect = { updatePrefs(prefs.copy(codec = it)) },
            )

            PrefLabel("传输通道")
            ZincOptionRow(
                options = listOf("auto" to "自动", "turn" to "P2P/TURN", "ws-relay" to "WS 中转"),
                selected = prefs.transportMode,
                onSelect = { updatePrefs(prefs.copy(transportMode = it)) },
            )

            PrefLabel("默认触控模式")
            ZincOptionRow(
                options = listOf("trackpad" to "触控板", "direct" to "直接触控"),
                selected = prefs.touchMode,
                onSelect = { updatePrefs(prefs.copy(touchMode = it)) },
            )

            HorizontalDivider(color = colors.border)
            ZincSwitchRow("默认开启远端声音", prefs.audioEnabled) { updatePrefs(prefs.copy(audioEnabled = it)) }
            ZincSwitchRow("自适应码率 (ABR)", prefs.abrEnabled) { updatePrefs(prefs.copy(abrEnabled = it)) }
            ZincSwitchRow("剪贴板同步", prefs.clipboardEnabled) { updatePrefs(prefs.copy(clipboardEnabled = it)) }
        }

        // Admin Server Settings Card (mirrors Web AdminServerSection)
        if (session.isAdmin && adminLoaded) {
            SectionCard {
                Text("服务端管理", color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                ZincSwitchRow("开放新用户注册", adminRegOpen) { checked ->
                    adminRegOpen = checked
                    scope.launch {
                        api.patchAdminSettings(session, registrationOpen = checked)
                            .onSuccess { Toast.makeText(context, "已更新注册开关", Toast.LENGTH_SHORT).show() }
                            .onFailure {
                                adminRegOpen = !checked
                                Toast.makeText(context, it.message ?: "保存失败", Toast.LENGTH_SHORT).show()
                            }
                    }
                }
                ZincInput(
                    value = adminPublicHost,
                    onValueChange = { adminPublicHost = it },
                    label = "公网地址 / 域名",
                    placeholder = "如 desk.example.com",
                )
                ZincInput(
                    value = adminTurnPort,
                    onValueChange = { adminTurnPort = it },
                    label = "对外 STUN / TURN 端口",
                    placeholder = "留空则默认使用服务端口",
                )
                if (adminErr.isNotEmpty()) {
                    Text(adminErr, color = colors.danger, fontSize = 11.sp)
                }
                Button(
                    enabled = !adminSaving,
                    onClick = {
                        adminSaving = true
                        adminErr = ""
                        scope.launch {
                            api.patchAdminSettings(
                                session = session,
                                publicHost = adminPublicHost,
                                turnPublicPort = adminTurnPort,
                            ).onSuccess { cfg ->
                                adminPublicHost = cfg.publicHost
                                adminTurnPort = cfg.turnPublicPort
                                Toast.makeText(context, "服务端配置已保存", Toast.LENGTH_SHORT).show()
                            }.onFailure {
                                adminErr = it.message ?: "保存失败"
                            }
                            adminSaving = false
                        }
                    },
                    modifier = Modifier.fillMaxWidth().height(38.dp),
                    shape = RoundedCornerShape(8.dp),
                    colors = ButtonDefaults.buttonColors(containerColor = colors.primary, contentColor = colors.onPrimary),
                ) {
                    Text(if (adminSaving) "保存中…" else "保存服务端配置", fontSize = 12.sp, fontWeight = FontWeight.Medium)
                }
            }
        }

        // Security & Active Sessions Card
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text("账号安全与登录会话", color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    OutlinedButton(
                        onClick = { pwdDialogOpen = true },
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(1.dp, colors.border),
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Icon(Icons.Default.Key, contentDescription = null, tint = colors.text, modifier = Modifier.size(13.dp))
                        Spacer(Modifier.width(4.dp))
                        Text("改密", color = colors.text, fontSize = 12.sp)
                    }
                    IconButton(onClick = { if (!loadingSessions) loadSessions() }, modifier = Modifier.size(32.dp)) {
                        Icon(Icons.Default.Refresh, contentDescription = "刷新会话", tint = colors.muted, modifier = Modifier.size(16.dp))
                    }
                }
            }

            if (sessions.isEmpty()) {
                Text(if (loadingSessions) "加载中…" else "暂无活跃会话", color = colors.muted, fontSize = 12.sp)
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    sessions.forEach { s ->
                        val isCur = s.id == currentSessionId
                        Surface(
                            shape = RoundedCornerShape(8.dp),
                            color = colors.surfaceSubtle,
                            border = BorderStroke(1.dp, colors.border),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 10.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                        Text(
                                            s.deviceName,
                                            color = colors.text,
                                            fontSize = 13.sp,
                                            fontWeight = FontWeight.Medium,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f, fill = false),
                                        )
                                        if (isCur) {
                                            Surface(
                                                shape = RoundedCornerShape(4.dp),
                                                color = colors.onlineSurface,
                                                border = BorderStroke(1.dp, colors.onlineBorder),
                                            ) {
                                                Text(
                                                    "当前",
                                                    color = colors.online,
                                                    fontSize = 10.sp,
                                                    modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
                                                )
                                            }
                                        }
                                    }
                                    if (s.userAgent.isNotBlank()) {
                                        Text(
                                            s.userAgent,
                                            color = colors.muted,
                                            fontSize = 11.sp,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    val fmt = SimpleDateFormat("MM-dd HH:mm", Locale.getDefault())
                                    val lastTs = fmt.format(Date(s.lastSeenAt * 1000L))
                                    val timeMeta = if (s.createdAt > 0L) {
                                        "登录 ${fmt.format(Date(s.createdAt * 1000L))} · 活跃 $lastTs"
                                    } else {
                                        "最近活跃 $lastTs"
                                    }
                                    Text(timeMeta, color = colors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
                                }
                                if (!isCur) {
                                    TextButton(
                                        onClick = {
                                            scope.launch {
                                                api.revokeSession(session, s.id)
                                                    .onSuccess {
                                                        Toast.makeText(context, "已下线该会话", Toast.LENGTH_SHORT).show()
                                                        loadSessions()
                                                    }
                                                    .onFailure {
                                                        Toast.makeText(context, it.message ?: "操作失败", Toast.LENGTH_SHORT).show()
                                                    }
                                            }
                                        },
                                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                                    ) {
                                        Text("下线", color = colors.danger, fontSize = 12.sp, fontWeight = FontWeight.Medium)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        // Logout button
        OutlinedButton(
            onClick = onLogout,
            modifier = Modifier.fillMaxWidth().height(44.dp),
            shape = RoundedCornerShape(8.dp),
            border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.45f)),
            colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.danger),
        ) {
            Icon(Icons.AutoMirrored.Filled.Logout, contentDescription = null, modifier = Modifier.size(16.dp))
            Spacer(Modifier.width(6.dp))
            Text("退出当前账号", fontSize = 13.sp, fontWeight = FontWeight.Medium)
        }

        Spacer(Modifier.height(8.dp))
    }

    if (pwdDialogOpen) {
        ZincDialog(
            title = "修改账号密码",
            onDismiss = { pwdDialogOpen = false },
            confirmText = if (savingPwd) "保存中…" else "确认修改",
            confirmEnabled = !savingPwd,
            dismissEnabled = !savingPwd,
            onConfirm = {
                if (newPwd.length < 6) {
                    pwdErr = "新密码长度至少 6 位"
                    return@ZincDialog
                }
                savingPwd = true
                pwdErr = ""
                scope.launch {
                    api.changePassword(session, curPwd, newPwd)
                        .onSuccess {
                            savingPwd = false
                            pwdDialogOpen = false
                            curPwd = ""
                            newPwd = ""
                            Toast.makeText(context, "密码已修改", Toast.LENGTH_SHORT).show()
                            loadSessions()
                        }
                        .onFailure {
                            savingPwd = false
                            pwdErr = it.message ?: "修改失败"
                        }
                }
            },
        ) {
            Text("修改密码后将自动注销其他设备会话。", color = colors.muted, fontSize = 12.sp)
            ZincInput(
                value = curPwd,
                onValueChange = { curPwd = it },
                label = "当前密码",
                placeholder = "请输入当前密码",
                isPassword = true,
            )
            ZincInput(
                value = newPwd,
                onValueChange = { newPwd = it },
                label = "新密码（至少 6 位）",
                placeholder = "请输入新密码",
                isPassword = true,
            )
            if (pwdErr.isNotEmpty()) {
                Text(pwdErr, color = colors.danger, fontSize = 12.sp)
            }
        }
    }
}

@Composable
private fun SectionCard(content: @Composable ColumnScope.() -> Unit) {
    val colors = XDeskColors
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(10.dp),
        color = colors.surface,
        border = BorderStroke(1.dp, colors.border),
    ) {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            content = content,
        )
    }
}

@Composable
private fun PrefLabel(text: String) {
    Text(text, color = XDeskColors.muted, fontSize = 12.sp, fontWeight = FontWeight.Medium)
}

@Composable
private fun ZincOptionRow(
    options: List<Pair<String, String>>,
    selected: String,
    onSelect: (String) -> Unit,
) {
    val colors = XDeskColors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .background(colors.surfaceSubtle, RoundedCornerShape(8.dp))
            .padding(3.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        options.forEach { (value, label) ->
            val active = value == selected
            Surface(
                onClick = { onSelect(value) },
                modifier = Modifier.weight(1f),
                shape = RoundedCornerShape(6.dp),
                color = if (active) colors.surface else Color.Transparent,
                border = if (active) BorderStroke(1.dp, colors.border) else null,
            ) {
                Box(
                    modifier = Modifier.padding(vertical = 7.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        label,
                        color = if (active) colors.text else colors.muted,
                        fontSize = 12.sp,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                    )
                }
            }
        }
    }
}

@Composable
private fun ZincSwitchRow(label: String, checked: Boolean, onCheckedChange: (Boolean) -> Unit) {
    val colors = XDeskColors
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(label, color = colors.text, fontSize = 13.sp)
        ZincSwitch(
            checked = checked,
            onCheckedChange = onCheckedChange,
        )
    }
}
