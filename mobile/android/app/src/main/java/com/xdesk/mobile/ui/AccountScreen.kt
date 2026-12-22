package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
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
import androidx.compose.material.icons.filled.Key
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.StopCircle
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
import com.xdesk.mobile.messageLocale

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
    val sessionDisplay = remember(context, messageLocale()) {
        SessionDisplay(
            context.resources.getStringArray(R.array.generic_session_names).toList(),
            msgText(R.string.session_desktop),
            msgText(R.string.session_mobile),
            msgText(R.string.unknown_client),
        )
    }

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
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
            Text(msgText(R.string.account_settings), color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
            LanguageMenu()
        }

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
                                    msgText(R.string.admin),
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
                            if (health != null) listOfNotNull(health.version.takeIf { it.isNotBlank() }?.let { "v$it" }, "${health.rttMs}ms").joinToString(" · ") else msgText(R.string.offline),
                            color = if (health != null) colors.online else colors.muted,
                            fontSize = 11.sp,
                            fontFamily = FontFamily.Monospace,
                        )
                    }
                }
            }

            HorizontalDivider(color = colors.border)

            AppUpdateSection()
        }

        // Screen Sharing (View-Only) Card
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(msgText(R.string.screen_sharing_view_only), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                    Text(
                        if (shareState.sharing) {
                            if (shareState.viewerCount > 0) msgText(R.string.viewer_count, shareState.viewerCount) else msgText(R.string.sharing_hint)
                        } else {
                            msgText(R.string.screen_sharing_help)
                        },
                        color = if (shareState.sharing) colors.online else colors.muted,
                        fontSize = 11.sp,
                    )
                }
                Spacer(Modifier.width(8.dp))
                if (shareState.sharing) {
                    ZincButton(
                        onClick = onStopScreenShare,
                        variant = ZincButtonVariant.Danger,
                        shape = RoundedCornerShape(8.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Icon(Icons.Default.StopCircle, contentDescription = null, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(4.dp))
                        Text(msgText(R.string.stop), fontSize = 12.sp)
                    }
                } else {
                    ZincButton(
                        onClick = onStartScreenShare,
                        shape = RoundedCornerShape(8.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Icon(Icons.Default.Cast, contentDescription = null, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(4.dp))
                        Text(msgText(R.string.start_sharing), fontSize = 12.sp)
                    }
                }
            }
            if (shareState.error.isNotEmpty()) {
                Text(shareState.error, color = colors.danger, fontSize = 11.sp)
            }
            HorizontalDivider(color = colors.border)
            PrefLabel(msgText(R.string.sharing_codec))
            ZincOptionRow(
                options = listOf("auto" to msgText(R.string.auto_label), "h265" to "H.265", "h264" to "H.264", "av1" to "AV1"),
                selected = shareCodec,
                onSelect = onShareCodecChange,
            )
            ZincSwitchRow(msgText(R.string.share_device_audio), shareAudio, onShareAudioChange)
        }

        // Theme Appearance Card
        SectionCard {
            Text(msgText(R.string.theme), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            ZincOptionRow(
                options = listOf("dark" to msgText(R.string.dark), "light" to msgText(R.string.light), "system" to msgText(R.string.system_theme)),
                selected = themeMode,
                onSelect = onThemeModeChange,
            )
        }

        // Stream & Input Preferences Card
        SectionCard {
            Text(msgText(R.string.streaming_input_defaults), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)

            PrefLabel(msgText(R.string.quality_preset))
            ZincOptionRow(
                options = listOf("eco" to msgText(R.string.data_saver), "balanced" to msgText(R.string.balanced), "original" to msgText(R.string.original)),
                selected = prefs.quality,
                onSelect = { updatePrefs(prefs.copy(quality = it)) },
            )

            PrefLabel(msgText(R.string.frame_rate_limit))
            ZincOptionRow(
                options = listOf("30" to "30", "60" to "60", "120" to "120", "144" to "144"),
                selected = prefs.fpsCap.toString(),
                onSelect = { updatePrefs(prefs.copy(fpsCap = it.toIntOrNull() ?: 60)) },
            )

            PrefLabel(msgText(R.string.video_codec))
            ZincOptionRow(
                options = listOf("auto" to msgText(R.string.auto_label), "h265" to "H.265", "h264" to "H.264"),
                selected = prefs.codec,
                onSelect = { updatePrefs(prefs.copy(codec = it)) },
            )

            PrefLabel(msgText(R.string.transport))
            ZincOptionRow(
                options = listOf("auto" to msgText(R.string.auto_label), "turn" to "P2P/TURN", "ws-relay" to msgText(R.string.ws_relay)),
                selected = prefs.transportMode,
                onSelect = { updatePrefs(prefs.copy(transportMode = it)) },
            )

            PrefLabel(msgText(R.string.default_touch_mode))
            ZincOptionRow(
                options = listOf("trackpad" to msgText(R.string.trackpad), "direct" to msgText(R.string.direct_touch_detail)),
                selected = prefs.touchMode,
                onSelect = { updatePrefs(prefs.copy(touchMode = it)) },
            )

            HorizontalDivider(color = colors.border)
            ZincSwitchRow(msgText(R.string.enable_remote_audio_by_default), prefs.audioEnabled) { updatePrefs(prefs.copy(audioEnabled = it)) }
            ZincSwitchRow(msgText(R.string.adaptive_bitrate_abr), prefs.abrEnabled) { updatePrefs(prefs.copy(abrEnabled = it)) }
            ZincSwitchRow(msgText(R.string.clipboard_sync), prefs.clipboardEnabled) { updatePrefs(prefs.copy(clipboardEnabled = it)) }
        }

        // Admin Server Settings Card (mirrors Web AdminServerSection)
        if (session.isAdmin && adminLoaded) {
            SectionCard {
                Text(msgText(R.string.server_administration), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                ZincSwitchRow(msgText(R.string.allow_public_registration), adminRegOpen) { checked ->
                    adminRegOpen = checked
                    scope.launch {
                        api.patchAdminSettings(session, registrationOpen = checked)
                            .onSuccess { Toast.makeText(context, msgText(R.string.registration_setting_updated), Toast.LENGTH_SHORT).show() }
                            .onFailure {
                                adminRegOpen = !checked
                                Toast.makeText(context, it.message ?: msgText(R.string.save_failed), Toast.LENGTH_SHORT).show()
                            }
                    }
                }
                ZincInput(
                    value = adminPublicHost,
                    onValueChange = { adminPublicHost = it },
                    label = msgText(R.string.public_address_domain),
                    placeholder = msgText(R.string.e_g_desk_example_com),
                )
                ZincInput(
                    value = adminTurnPort,
                    onValueChange = { adminTurnPort = it },
                    label = msgText(R.string.public_stun_turn_port),
                    placeholder = msgText(R.string.leave_blank_to_use_server_port),
                )
                if (adminErr.isNotEmpty()) {
                    Text(adminErr, color = colors.danger, fontSize = 11.sp)
                }
                ZincButton(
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
                                Toast.makeText(context, msgText(R.string.server_settings_saved), Toast.LENGTH_SHORT).show()
                            }.onFailure {
                                adminErr = it.message ?: msgText(R.string.save_failed)
                            }
                            adminSaving = false
                        }
                    },
                    modifier = Modifier.fillMaxWidth().height(38.dp),
                    shape = RoundedCornerShape(8.dp),
                    colors = ButtonDefaults.buttonColors(containerColor = colors.primary, contentColor = colors.onPrimary),
                ) {
                    Text(if (adminSaving) msgText(R.string.saving) else msgText(R.string.save_server_settings), fontSize = 12.sp, fontWeight = FontWeight.Medium)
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
                Text(msgText(R.string.account_security_sessions), modifier = Modifier.weight(1f).padding(end = 8.dp), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    ZincButton(
                        variant = ZincButtonVariant.Outline,
                        onClick = { pwdDialogOpen = true },
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(1.dp, colors.border),
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Icon(Icons.Default.Key, contentDescription = null, tint = colors.text, modifier = Modifier.size(13.dp))
                        Spacer(Modifier.width(4.dp))
                        Text(msgText(R.string.change_password_label), color = colors.text, fontSize = 12.sp)
                    }
                    ZincIconButton(onClick = { if (!loadingSessions) loadSessions() }, modifier = Modifier.size(32.dp)) {
                        Icon(Icons.Default.Refresh, contentDescription = msgText(R.string.refresh_sessions), tint = colors.muted, modifier = Modifier.size(16.dp))
                    }
                }
            }

            if (sessions.isEmpty()) {
                Text(if (loadingSessions) msgText(R.string.loading) else msgText(R.string.no_active_sessions), color = colors.muted, fontSize = 12.sp)
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    sessions.forEach { s ->
                        val isCur = s.id == currentSessionId
                        val identity = remember(sessionDisplay, s.deviceName, s.userAgent) {
                            sessionDisplay.identity(s.deviceName, s.userAgent)
                        }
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
                                            identity.title,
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
                                                    msgText(R.string.current),
                                                    color = colors.online,
                                                    fontSize = 10.sp,
                                                    modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
                                                )
                                            }
                                        }
                                    }
                                    if (identity.client.isNotBlank()) {
                                        Text(
                                            identity.client,
                                            color = colors.muted,
                                            fontSize = 11.sp,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    val fmt = SimpleDateFormat("MM-dd HH:mm", messageLocale())
                                    val lastTs = fmt.format(Date(s.lastSeenAt * 1000L))
                                    val timeMeta = if (s.createdAt > 0L) {
                                        msgText(R.string.session_activity, fmt.format(Date(s.createdAt * 1000L)), lastTs)
                                    } else {
                                        msgText(R.string.last_active_time, lastTs)
                                    }
                                    Text(timeMeta, color = colors.muted, fontSize = 11.sp, fontFamily = FontFamily.Monospace)
                                }
                                if (!isCur) {
                                    ZincButton(
                                        variant = ZincButtonVariant.Text,
                                        onClick = {
                                            scope.launch {
                                                api.revokeSession(session, s.id)
                                                    .onSuccess {
                                                        Toast.makeText(context, msgText(R.string.session_revoked), Toast.LENGTH_SHORT).show()
                                                        loadSessions()
                                                    }
                                                    .onFailure {
                                                        Toast.makeText(context, it.message ?: msgText(R.string.operation_failed), Toast.LENGTH_SHORT).show()
                                                    }
                                            }
                                        },
                                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                                    ) {
                                        Text(msgText(R.string.sign_out_label), color = colors.danger, fontSize = 12.sp, fontWeight = FontWeight.Medium)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        // Logout button
        ZincButton(
            variant = ZincButtonVariant.Outline,
            onClick = onLogout,
            modifier = Modifier.fillMaxWidth().height(44.dp),
            shape = RoundedCornerShape(8.dp),
            border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.45f)),
            colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.danger),
        ) {
            Icon(Icons.AutoMirrored.Filled.Logout, contentDescription = null, modifier = Modifier.size(16.dp))
            Spacer(Modifier.width(6.dp))
            Text(msgText(R.string.sign_out), fontSize = 13.sp, fontWeight = FontWeight.Medium)
        }

        Spacer(Modifier.height(8.dp))
    }

    if (pwdDialogOpen) {
        ZincDialog(
            title = msgText(R.string.change_account_password),
            onDismiss = { pwdDialogOpen = false },
            confirmText = if (savingPwd) msgText(R.string.saving) else msgText(R.string.confirm_change),
            confirmEnabled = !savingPwd,
            dismissEnabled = !savingPwd,
            onConfirm = {
                if (newPwd.length < 6) {
                    pwdErr = msgText(R.string.password_too_short)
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
                            Toast.makeText(context, msgText(R.string.password_changed), Toast.LENGTH_SHORT).show()
                            loadSessions()
                        }
                        .onFailure {
                            savingPwd = false
                            pwdErr = it.message ?: msgText(R.string.change_failed)
                        }
                }
            },
        ) {
            Text(msgText(R.string.password_change_help), color = colors.muted, fontSize = 12.sp)
            ZincInput(
                value = curPwd,
                onValueChange = { curPwd = it },
                label = msgText(R.string.current_password),
                placeholder = msgText(R.string.enter_current_password),
                isPassword = true,
            )
            ZincInput(
                value = newPwd,
                onValueChange = { newPwd = it },
                label = msgText(R.string.new_password_at_least6_characters),
                placeholder = msgText(R.string.enter_new_password),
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
        Text(label, modifier = Modifier.weight(1f).padding(end = 8.dp), color = colors.text, fontSize = 13.sp)
        ZincSwitch(
            checked = checked,
            onCheckedChange = onCheckedChange,
        )
    }
}
