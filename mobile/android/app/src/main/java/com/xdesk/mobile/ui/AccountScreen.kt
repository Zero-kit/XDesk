package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincButtonVariant
import com.xdesk.mobile.ui.components.ZincIconButton
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.os.Build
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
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
import com.xdesk.mobile.share.ShareVideoProfile
import com.xdesk.mobile.stream.VIDEO_LIMITS_KBPS
import com.xdesk.mobile.ui.components.ZincDialog
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.components.ZincOptionRow
import com.xdesk.mobile.ui.components.ZincSelect
import com.xdesk.mobile.ui.components.ZincSwitchRow
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch
import java.text.SimpleDateFormat
import java.text.NumberFormat
import java.util.Date
import com.xdesk.mobile.messageLocale
import androidx.compose.ui.platform.LocalView
import com.xdesk.mobile.stream.VideoCodecs
import com.xdesk.mobile.stream.hardwareVideoCodecs
import com.xdesk.mobile.stream.supportsHdr10
import com.xdesk.mobile.stream.videoMime
import com.xdesk.mobile.stream.videoName
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AccountScreen(
    session: AuthSession,
    lanAction: LocalNetworkAction?,
    api: XDeskApi,
    health: HealthInfo?,
    themeMode: String,
    onThemeModeChange: (String) -> Unit,
    initialPrefs: StreamPrefs,
    clipboardAvailable: Boolean,
    onSavePrefs: (StreamPrefs, StreamPrefs) -> Unit,
    shareState: ScreenShareState,
    shareQuality: String,
    onShareQualityChange: (String) -> Unit,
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
    val sessionDisplay = remember(messageLocale()) {
        SessionDisplay(
            msgText(R.string.session_desktop),
            msgText(R.string.session_mobile),
            msgText(R.string.unknown_client),
        )
    }

    var prefs by remember(initialPrefs) { mutableStateOf(initialPrefs) }
    val codecs by produceState<VideoCodecs?>(null) {
        value = withContext(Dispatchers.Default) { hardwareVideoCodecs }
    }
    val hdrDisplay = LocalView.current.display.supportsHdr10()
    val hdrAvailable = hdrDisplay && codecs?.main10Decoder != null
    fun codecOptions(share: Boolean) = codecs?.options(share).orEmpty().map {
        it to if (it == "auto") msgText(R.string.auto_label) else videoName(videoMime(it))
    }
    var sessions by remember { mutableStateOf<List<SessionItem>>(emptyList()) }
    var currentSessionId by remember { mutableStateOf("") }
    var loadingSessions by remember { mutableStateOf(true) }
    var sessionsRefresh by remember { mutableIntStateOf(0) }
    var sessionsError by remember { mutableStateOf(false) }
    var revokingId by remember { mutableStateOf<String?>(null) }

    var pwdDialogOpen by remember { mutableStateOf(false) }
    var guideOpen by remember { mutableStateOf(false) }
    if (guideOpen) UsageGuideDialog(session.serverUrl, health) { guideOpen = false }
    var curPwd by remember { mutableStateOf("") }
    var newPwd by remember { mutableStateOf("") }
    var pwdErr by remember { mutableStateOf("") }
    var savingPwd by remember { mutableStateOf(false) }

    var adminRegOpen by remember { mutableStateOf(true) }
    var adminPublicHost by remember { mutableStateOf("") }
    var adminTurnPort by remember { mutableStateOf("") }
    var adminLoaded by remember { mutableStateOf(false) }
    var adminSaving by remember { mutableStateOf(false) }
    var registrationSaving by remember { mutableStateOf(false) }
    var adminErr by remember { mutableStateOf("") }

    fun updatePrefs(next: StreamPrefs) {
        val previous = prefs
        prefs = next
        onSavePrefs(previous, next)
    }

    LaunchedEffect(session.token, sessionsRefresh) {
        loadingSessions = true
        sessionsError = false
        api.listSessions(session)
            .onSuccess { (list, curId) ->
                sessions = list
                currentSessionId = curId
            }
            .onFailure {
                if (it is SecurityException) onLogout() else sessionsError = true
            }
        loadingSessions = false
    }

    fun loadAdminSettings() {
        if (!session.isAdmin) return
        adminErr = ""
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
                    else adminErr = msgText(R.string.admin_load_failed)
                }
        }
    }

    LaunchedEffect(session.token) {
        loadAdminSettings()
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(colors.bg)
            .verticalScroll(rememberScrollState())
            .wrapContentWidth(Alignment.CenterHorizontally)
            .widthIn(max = 680.dp)
            .fillMaxWidth()
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        // Title
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(msgText(R.string.account_settings), Modifier.weight(1f), color = colors.text, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
            LanguageMenu()
        }

        // Account & Server Status Card
        SectionCard {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(6.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(Modifier.align(Alignment.CenterVertically).padding(end = 10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Text(session.username, Modifier.weight(1f, fill = false), color = colors.text,
                            fontSize = 16.sp, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        if (session.isAdmin) {
                            Surface(
                                shape = RoundedCornerShape(999.dp),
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
                    modifier = Modifier.align(Alignment.CenterVertically),
                    shape = RoundedCornerShape(999.dp),
                    color = if (health != null) colors.onlineSurface else colors.surfaceSubtle,
                    border = BorderStroke(1.dp, if (health != null) colors.onlineBorder else colors.borderStrong),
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

            ZincButton(variant = ZincButtonVariant.Outline, onClick = { guideOpen = true }) { Text(msgText(R.string.usage_guide)) }
            AppUpdateSection()
        }

        // Screen Sharing (View-Only) Card
        SectionCard {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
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
            PrefLabel(msgText(R.string.sharing_profile))
            ZincOptionRow(
                options = ShareVideoProfile.entries.map { it.quality to "${it.maxEdge}px · ${it.fps}" },
                selected = if (shareState.sharing) shareState.quality else shareQuality,
                enabled = !shareState.sharing,
                onSelect = onShareQualityChange,
            )
            Text(msgText(R.string.sharing_profile_note), color = colors.muted, fontSize = 11.sp)
            PrefLabel(msgText(R.string.sharing_codec))
            ZincOptionRow(
                options = codecOptions(share = true),
                selected = if (shareState.sharing) shareState.codec else shareCodec.takeIf { it in codecs?.options(true).orEmpty() } ?: "auto",
                enabled = !shareState.sharing && codecs != null,
                onSelect = onShareCodecChange,
            )
            val supportsPlayback = Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q
            ZincSwitchRow(
                msgText(R.string.share_device_audio),
                checked = supportsPlayback && shareState.audioChecked(shareAudio),
                enabled = supportsPlayback && !shareState.sharing,
                onCheckedChange = onShareAudioChange,
            )
            if (supportsPlayback && shareAudio && !shareState.audioActive) {
                val note = if (shareState.sharing) R.string.share_audio_unavailable else R.string.share_audio_permission_note
                Text(msgText(note), color = colors.muted, fontSize = 11.sp)
            }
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
                options = streamQualityOptions(),
                selected = prefs.quality,
                onSelect = { updatePrefs(prefs.copy(quality = it)) },
            )

            PrefLabel(msgText(R.string.frame_rate_limit))
            ZincOptionRow(
                options = streamFrameRateOptions,
                selected = prefs.fpsCap,
                onSelect = { updatePrefs(prefs.copy(fpsCap = it)) },
            )

            PrefLabel(msgText(R.string.video_limit_mbps))
            ZincSelect(
                label = msgText(R.string.video_limit_mbps),
                options = remember(messageLocale()) {
                    val format = NumberFormat.getNumberInstance(messageLocale())
                    listOf(0 to msgText(R.string.follow_quality_preset)) +
                        VIDEO_LIMITS_KBPS.map { it to "${format.format(it / 1000.0)} Mbps" }
                },
                selected = prefs.videoLimitKbps,
                onSelect = { updatePrefs(prefs.copy(videoLimitKbps = it)) },
            )
            Text(msgText(R.string.video_limit_help), color = colors.muted, fontSize = 12.sp)

            PrefLabel(msgText(R.string.video_codec))
            ZincOptionRow(
                options = codecOptions(share = false),
                selected = prefs.codec.takeIf { it in codecs?.options(false).orEmpty() } ?: "auto",
                enabled = codecs != null,
                onSelect = { updatePrefs(prefs.copy(codec = it)) },
            )
            if (prefs.codec == "auto" && "av1" in codecs?.options(false).orEmpty()) {
                Text(msgText(R.string.auto_codec_note), color = colors.muted, fontSize = 12.sp)
            }

            PrefLabel(msgText(R.string.transport))
            ZincOptionRow(
                options = listOf("auto" to msgText(R.string.auto_label), "turn" to "P2P/TURN", "ws-relay" to msgText(R.string.ws_relay)),
                selected = prefs.transportMode,
                onSelect = { updatePrefs(prefs.copy(transportMode = it)) },
            )
            lanAction?.Prompt()

            PrefLabel(msgText(R.string.smart_mouse))
            ZincOptionRow(
                options = smartMouseOptions(),
                selected = prefs.smartMouseMode,
                onSelect = { updatePrefs(prefs.copy(smartMouseMode = it)) },
            )
            Text(msgText(R.string.smart_mouse_hint), color = colors.muted, fontSize = 12.sp)

            PrefLabel(msgText(R.string.default_touch_mode))
            ZincOptionRow(
                options = listOf("trackpad" to msgText(R.string.trackpad), "direct" to msgText(R.string.direct_touch_detail)),
                selected = prefs.touchMode,
                onSelect = { updatePrefs(prefs.copy(touchMode = it)) },
            )

            HorizontalDivider(color = colors.border)
            ZincSwitchRow(msgText(R.string.enable_remote_audio_by_default), prefs.audioEnabled) { updatePrefs(prefs.copy(audioEnabled = it)) }
            ZincSwitchRow(msgText(R.string.stream_chroma_444), prefs.chroma444) { updatePrefs(prefs.copy(chroma444 = it)) }
            Text(msgText(R.string.stream_chroma_444_note), color = colors.muted, fontSize = 12.sp)
            if (codecs != null) {
                val compatible = hdrAvailable && !prefs.chroma444 && prefs.transportMode != "turn" &&
                    (prefs.codec == "auto" || prefs.codec == "h265")
                ZincSwitchRow("HDR10", prefs.hdr10 && compatible, enabled = compatible) { updatePrefs(prefs.copy(hdr10 = it)) }
                val hint = when {
                    !hdrDisplay -> R.string.hdr10_display_required
                    !hdrAvailable -> R.string.hdr10_decoder_required
                    else -> R.string.hdr10_note
                }
                Text(msgText(hint), color = colors.muted, fontSize = 12.sp)
            }
            ZincSwitchRow(msgText(R.string.adaptive_bitrate_abr), prefs.abrEnabled) { updatePrefs(prefs.copy(abrEnabled = it)) }
            ZincSwitchRow(msgText(R.string.clipboard_sync), prefs.clipboardEnabled, enabled = clipboardAvailable) { updatePrefs(prefs.copy(clipboardEnabled = it)) }
        }

        // Admin Server Settings Card (mirrors Web AdminServerSection)
        if (session.isAdmin) {
            SectionCard {
                Text(msgText(R.string.server_administration), color = colors.text, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                if (!adminLoaded) {
                    if (adminErr.isBlank()) {
                        Text(msgText(R.string.loading), color = colors.muted, fontSize = 12.sp)
                    } else {
                        AccountError(adminErr)
                        ZincButton(variant = ZincButtonVariant.Outline, onClick = ::loadAdminSettings) {
                            Text(msgText(R.string.refresh), fontSize = 12.sp)
                        }
                    }
                    return@SectionCard
                }
                ZincSwitchRow(msgText(R.string.allow_public_registration), adminRegOpen, enabled = !registrationSaving) { checked ->
                    registrationSaving = true
                    adminRegOpen = checked
                    scope.launch {
                        api.patchAdminSettings(session, registrationOpen = checked)
                            .onSuccess { Toast.makeText(context, msgText(R.string.registration_setting_updated), Toast.LENGTH_SHORT).show() }
                            .onFailure {
                                adminRegOpen = !checked
                                if (it is SecurityException) onLogout()
                                else Toast.makeText(context, it.message ?: msgText(R.string.save_failed), Toast.LENGTH_SHORT).show()
                            }
                        registrationSaving = false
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
                    AccountError(adminErr)
                }
                ZincButton(
                    enabled = !adminSaving,
                    onClick = {
                        adminSaving = true
                        adminErr = ""
                        val host = adminPublicHost
                        val port = adminTurnPort
                        scope.launch {
                            api.patchAdminSettings(
                                session = session,
                                publicHost = host,
                                turnPublicPort = port,
                            ).onSuccess { cfg ->
                                if (adminPublicHost == host) adminPublicHost = cfg.publicHost
                                if (adminTurnPort == port) adminTurnPort = cfg.turnPublicPort
                                Toast.makeText(context, msgText(R.string.server_settings_saved), Toast.LENGTH_SHORT).show()
                            }.onFailure {
                                if (it is SecurityException) onLogout()
                                else adminErr = it.message ?: msgText(R.string.save_failed)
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
                    ZincIconButton(onClick = { sessionsRefresh++ }, enabled = !loadingSessions, modifier = Modifier.size(40.dp)) {
                        Icon(Icons.Default.Refresh, contentDescription = msgText(R.string.refresh_sessions), tint = colors.muted, modifier = Modifier.size(16.dp))
                    }
                }
            }

            if (sessionsError) AccountError(msgText(R.string.sessions_load_failed))
            if (sessions.isEmpty() && !sessionsError) {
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
                            border = BorderStroke(1.dp, colors.borderStrong),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 10.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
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
                                                shape = RoundedCornerShape(999.dp),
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
                                        variant = ZincButtonVariant.Danger,
                                        enabled = revokingId == null,
                                        onClick = {
                                            revokingId = s.id
                                            scope.launch {
                                                api.revokeSession(session, s.id)
                                                    .onSuccess {
                                                        sessions = sessions.filterNot { it.id == s.id }
                                                        Toast.makeText(context, msgText(R.string.session_revoked), Toast.LENGTH_SHORT).show()
                                                        sessionsRefresh++
                                                    }
                                                    .onFailure {
                                                        if (it is SecurityException) onLogout()
                                                        else Toast.makeText(context, it.message ?: msgText(R.string.operation_failed), Toast.LENGTH_SHORT).show()
                                                    }
                                                revokingId = null
                                            }
                                        },
                                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                                    ) {
                                        Text(msgText(if (revokingId == s.id) R.string.loading else R.string.sign_out_label), fontSize = 12.sp, fontWeight = FontWeight.Medium)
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
            variant = ZincButtonVariant.Danger,
            onClick = onLogout,
            modifier = Modifier.fillMaxWidth().height(44.dp),
            shape = RoundedCornerShape(8.dp),
        ) {
            Icon(Icons.AutoMirrored.Filled.Logout, contentDescription = null, modifier = Modifier.size(16.dp))
            Spacer(Modifier.width(6.dp))
            Text(msgText(R.string.sign_out), fontSize = 13.sp, fontWeight = FontWeight.Medium)
        }

        SectionCard { AboutContent() }

        Spacer(Modifier.height(8.dp))
    }

    if (pwdDialogOpen) {
        ZincDialog(
            title = msgText(R.string.change_account_password),
            onDismiss = {
                pwdDialogOpen = false
                curPwd = ""
                newPwd = ""
                pwdErr = ""
            },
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
                            sessionsRefresh++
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
                AccountError(pwdErr)
            }
        }
    }
}

@Composable
private fun AccountError(text: String) {
    Text(text, color = XDeskColors.danger, fontSize = 12.sp,
        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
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
