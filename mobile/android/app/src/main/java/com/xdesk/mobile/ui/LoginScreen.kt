package com.xdesk.mobile.ui

import com.xdesk.mobile.ui.components.ZincButton
import com.xdesk.mobile.ui.components.ZincProgressBar
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Contrast
import androidx.compose.material.icons.filled.DarkMode
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.LightMode
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.AppUpdateInfo
import com.xdesk.mobile.data.AppUpdater
import com.xdesk.mobile.data.getUpdateChannel
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.ui.components.XDeskBrandMark
import com.xdesk.mobile.ui.components.ZincInput
import com.xdesk.mobile.ui.theme.XDeskColors
import kotlinx.coroutines.launch

@Composable
fun LoginScreen(
    initialServerUrl: String,
    themeMode: String,
    onThemeModeChange: (String) -> Unit,
    api: XDeskApi,
    onServerUrlChange: (String) -> Unit = {},
    onLoginSuccess: (AuthSession) -> Unit,
) {
    val colors = XDeskColors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val updater = remember(context) { AppUpdater(context) }

    var serverUrl by remember { mutableStateOf(initialServerUrl.trim().trimEnd('/')) }
    var serverDraft by remember { mutableStateOf(serverUrl) }
    var editingServer by remember { mutableStateOf(serverUrl.isBlank()) }
    var health by remember { mutableStateOf<HealthInfo?>(null) }
    var checkingHealth by remember { mutableStateOf(false) }

    var isRegister by remember(serverUrl) { mutableStateOf(false) }
    var username by remember { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var loading by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf("") }

    var checkingUpdate by remember { mutableStateOf(false) }
    var updateInfo by remember { mutableStateOf<AppUpdateInfo?>(null) }
    var updateHint by remember { mutableStateOf("") }
    var updateCheckFailed by remember { mutableStateOf(false) }
    var downloading by remember { mutableStateOf(false) }
    var downloadPct by remember { mutableStateOf(0) }
    var downloadedBytes by remember { mutableStateOf(0L) }
    var totalBytes by remember { mutableStateOf(-1L) }

    fun probeHealth(url: String) {
        if (url.isBlank()) {
            health = null
            return
        }
        checkingHealth = true
        scope.launch {
            health = api.fetchHealth(url).getOrNull()
            checkingHealth = false
        }
    }

    LaunchedEffect(serverUrl) {
        probeHealth(serverUrl)
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.bg)
            .statusBarsPadding()
            .navigationBarsPadding(),
    ) {
        Row(
            modifier = Modifier
                .align(Alignment.TopCenter)
                .fillMaxWidth()
                .padding(top = 6.dp, start = 8.dp, end = 16.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            LanguageMenu()
            Row(
                modifier = Modifier
                    .border(1.dp, colors.border, RoundedCornerShape(6.dp))
                    .clip(RoundedCornerShape(6.dp))
                    .background(colors.surfaceSubtle)
                    .padding(2.dp),
                horizontalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                listOf(
                    Triple("light", msgText(R.string.light_mobile), Icons.Default.LightMode),
                    Triple("dark", msgText(R.string.dark_mobile), Icons.Default.DarkMode),
                    Triple("system", msgText(R.string.system_theme), Icons.Default.Contrast),
                ).forEach { (id, desc, icon) ->
                    val active = themeMode == id
                    Surface(
                        onClick = { onThemeModeChange(id) },
                        shape = RoundedCornerShape(4.dp),
                        color = if (active) colors.surface else Color.Transparent,
                        shadowElevation = if (active) 1.dp else 0.dp,
                    ) {
                        Box(
                            modifier = Modifier.size(28.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                imageVector = icon,
                                contentDescription = desc,
                                tint = if (active) colors.text else colors.muted,
                                modifier = Modifier.size(15.dp),
                            )
                        }
                    }
                }
            }
        }

        // Centered crisp Zinc card matching LoginPage.tsx
        Box(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 24.dp, vertical = 64.dp),
            contentAlignment = Alignment.Center,
        ) {
            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .widthIn(max = 400.dp),
                shape = RoundedCornerShape(12.dp),
                color = colors.surface,
                border = BorderStroke(1.dp, colors.border),
            ) {
                Column(
                    modifier = Modifier.padding(28.dp),
                    verticalArrangement = Arrangement.spacedBy(18.dp),
                ) {
                    // Centered header: Logo + title + subtitle
                    Column(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        XDeskBrandMark(size = 44.dp)
                        Column(
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Text(
                                msgText(R.string.xdesk_mobile),
                                color = colors.text,
                                fontSize = 22.sp,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                msgText(R.string.desktop_login_subtitle),
                                color = colors.muted,
                                fontSize = 12.sp,
                                textAlign = TextAlign.Center,
                            )
                        }

                        // Server status pill with inline edit toggle
                        Surface(
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(6.dp),
                            color = colors.surfaceSubtle,
                            border = BorderStroke(1.dp, colors.border),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Row(
                                    modifier = Modifier.weight(1f),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Icon(
                                        Icons.Default.Lock,
                                        contentDescription = null,
                                        tint = colors.muted,
                                        modifier = Modifier.size(13.dp),
                                    )
                                    Text(
                                        serverUrl.ifBlank { msgText(R.string.server_address_not_set) },
                                        color = colors.muted,
                                        fontSize = 11.sp,
                                        fontFamily = FontFamily.Monospace,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    val h = health
                                    val online = h != null
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                                    ) {
                                        Box(
                                            modifier = Modifier
                                                .size(7.dp)
                                                .background(
                                                    when {
                                                        checkingHealth -> colors.warning
                                                        online -> colors.online
                                                        else -> colors.danger
                                                    },
                                                    CircleShape,
                                                ),
                                        )
                                        Text(
                                            when {
                                                checkingHealth -> msgText(R.string.checking)
                                                online -> msgText(R.string.online_ms, h.rttMs)
                                                else -> msgText(R.string.offline)
                                            },
                                            color = when {
                                                checkingHealth -> colors.muted
                                                online -> colors.online
                                                else -> colors.danger
                                            },
                                            fontSize = 11.sp,
                                            fontFamily = FontFamily.Monospace,
                                        )
                                    }
                                    Box(
                                        modifier = Modifier
                                            .size(32.dp)
                                            .clip(RoundedCornerShape(8.dp))
                                            .clickable {
                                                serverDraft = serverUrl
                                                editingServer = !editingServer
                                            },
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Icon(
                                            Icons.Default.Edit,
                                            contentDescription = msgText(R.string.custom_server_address),
                                            tint = colors.muted,
                                            modifier = Modifier.size(12.dp),
                                        )
                                    }
                                }
                            }
                        }

                        // Collapsible server URL editor
                        if (editingServer) {
                            Surface(
                                modifier = Modifier.fillMaxWidth(),
                                shape = RoundedCornerShape(6.dp),
                                color = colors.bg,
                                border = BorderStroke(1.dp, colors.border),
                            ) {
                                Column(
                                    modifier = Modifier.padding(12.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        msgText(R.string.server_address_hint),
                                        color = colors.muted,
                                        fontSize = 11.sp,
                                    )
                                    ZincInput(
                                        value = serverDraft,
                                        onValueChange = { serverDraft = it },
                                        placeholder = "https://desk.myserver.io",
                                        height = 34.dp,
                                    )
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                                    ) {
                                        if (BuildConfig.DEFAULT_SERVER_URL.isNotBlank()) {
                                            Surface(
                                                onClick = {
                                                    val def = BuildConfig.DEFAULT_SERVER_URL.trim().trimEnd('/')
                                                    serverDraft = def
                                                    serverUrl = def
                                                    onServerUrlChange(def)
                                                    editingServer = false
                                                },
                                                shape = RoundedCornerShape(6.dp),
                                                color = colors.surfaceSubtle,
                                                border = BorderStroke(1.dp, colors.border),
                                            ) {
                                                Text(
                                                    msgText(R.string.reset),
                                                    color = colors.text,
                                                    fontSize = 11.sp,
                                                    fontWeight = FontWeight.Medium,
                                                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                                                )
                                            }
                                        }
                                        Surface(
                                            onClick = {
                                                val clean = serverDraft.trim().trimEnd('/')
                                                serverUrl = clean
                                                onServerUrlChange(clean)
                                                editingServer = false
                                            },
                                            shape = RoundedCornerShape(6.dp),
                                            color = colors.primary,
                                        ) {
                                            Text(
                                                msgText(R.string.save_and_test),
                                                color = colors.onPrimary,
                                                fontSize = 11.sp,
                                                fontWeight = FontWeight.Medium,
                                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // Form fields matching LoginPage.tsx labels & placeholders
                    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        ZincInput(
                            value = username,
                            onValueChange = { username = it },
                            label = msgText(R.string.username),
                            placeholder = msgText(R.string.username_at_least2_characters),
                        )
                        ZincInput(
                            value = password,
                            onValueChange = { password = it },
                            label = msgText(R.string.password),
                            placeholder = msgText(R.string.password_at_least6_characters),
                            isPassword = true,
                        )

                        if (errorMsg.isNotEmpty()) {
                            Surface(
                                modifier = Modifier.fillMaxWidth(),
                                shape = RoundedCornerShape(6.dp),
                                color = colors.dangerSurface,
                                border = BorderStroke(1.dp, colors.danger.copy(alpha = 0.35f)),
                            ) {
                                Text(
                                    errorMsg,
                                    color = colors.danger,
                                    fontSize = 12.sp,
                                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                                )
                            }
                        }

                        ZincButton(
                            onClick = {
                                if (serverUrl.isBlank()) {
                                    editingServer = true
                                    errorMsg = msgText(R.string.enter_server_address_first)
                                    return@ZincButton
                                }
                                if (username.trim().length < 2 || password.length < 6) {
                                    errorMsg = msgText(R.string.invalid_credentials_length)
                                    return@ZincButton
                                }
                                loading = true
                                errorMsg = ""
                                scope.launch {
                                    val res = if (isRegister) {
                                        api.register(serverUrl, username, password)
                                    } else {
                                        api.login(serverUrl, username, password)
                                    }
                                    loading = false
                                    res.onSuccess(onLoginSuccess)
                                        .onFailure { errorMsg = it.message ?: msgText(R.string.request_failed) }
                                }
                            },
                            enabled = !loading,
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(top = 2.dp)
                                .height(42.dp),
                            shape = RoundedCornerShape(8.dp),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = colors.primary,
                                contentColor = colors.onPrimary,
                            ),
                        ) {
                            Text(
                                when {
                                    loading -> msgText(R.string.processing)
                                    isRegister -> msgText(R.string.register_and_sign_in)
                                    else -> msgText(R.string.sign_in_label)
                                },
                                fontSize = 14.sp,
                                fontWeight = FontWeight.Medium,
                            )
                        }
                    }

                    // Register / Login toggle
                    if (health?.registrationOpen != false) {
                        Box(
                            modifier = Modifier.fillMaxWidth(),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                if (isRegister) msgText(R.string.already_registered_sign_in) else msgText(R.string.need_an_account_register),
                                color = colors.muted,
                                fontSize = 12.sp,
                                textDecoration = TextDecoration.Underline,
                                modifier = Modifier
                                    .clickable {
                                        errorMsg = ""
                                        isRegister = !isRegister
                                    }
                                    .padding(vertical = 2.dp),
                            )
                        }
                    }

                    // Footer: version & check update matching LoginPage.tsx
                    HorizontalDivider(color = colors.border)
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Text(
                                "v${BuildConfig.VERSION_NAME}",
                                color = colors.muted,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace,
                            )
                            val upd = updateInfo
                            if (upd != null && upd.hasUpdate) {
                                Surface(
                                    onClick = {
                                        if (downloading) return@Surface
                                        downloading = true
                                        downloadPct = 0
                                        downloadedBytes = 0L
                                        totalBytes = -1L
                                        scope.launch {
                                            updater.prepareApk(context, upd, getUpdateChannel(context)) { pct, dl, tot ->
                                                downloadPct = pct
                                                downloadedBytes = dl
                                                totalBytes = tot
                                            }.onSuccess { file ->
                                                downloading = false
                                                updater.launchInstaller(context, file)
                                            }.onFailure { err ->
                                                downloading = false
                                                Toast.makeText(context, err.message ?: msgText(R.string.download_failed), Toast.LENGTH_SHORT).show()
                                            }
                                        }
                                    },
                                    shape = RoundedCornerShape(6.dp),
                                    color = colors.onlineSurface,
                                    border = BorderStroke(1.dp, colors.onlineBorder),
                                ) {
                                    Row(
                                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                                    ) {
                                        Icon(
                                            Icons.Default.Download,
                                            contentDescription = null,
                                            tint = colors.online,
                                            modifier = Modifier.size(12.dp),
                                        )
                                        Text(
                                            if (downloading && downloadPct >= 0) msgText(R.string.download_percent, downloadPct) else if (downloading) msgText(R.string.download_busy) else msgText(R.string.update_to, upd.updateVersionLabel),
                                            color = colors.online,
                                            fontSize = 11.sp,
                                            fontWeight = FontWeight.Medium,
                                        )
                                    }
                                }
                            } else {
                                Row(
                                    modifier = Modifier
                                        .clickable(enabled = !checkingUpdate && !downloading) {
                                            checkingUpdate = true
                                            updateHint = ""
                                            updateCheckFailed = false
                                            scope.launch {
                                                updater.checkForUpdates(getUpdateChannel(context))
                                                    .onSuccess { info ->
                                                        updateInfo = info
                                                        if (!info.hasUpdate) updateHint = msgText(R.string.up_to_date)
                                                    }
                                                    .onFailure {
                                                        updateCheckFailed = true
                                                        updateHint = it.message ?: msgText(R.string.check_failed)
                                                    }
                                                checkingUpdate = false
                                            }
                                        }
                                        .padding(vertical = 2.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    Icon(
                                        Icons.Default.Refresh,
                                        contentDescription = null,
                                        tint = colors.muted,
                                        modifier = Modifier.size(12.dp),
                                    )
                                    Text(
                                        when {
                                            checkingUpdate -> msgText(R.string.checking_label)
                                            updateHint.isNotEmpty() -> updateHint
                                            else -> msgText(R.string.check_for_updates)
                                        },
                                        color = if (updateCheckFailed) colors.danger else colors.muted,
                                        fontSize = 12.sp,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }

                        if (downloading) {
                            if (totalBytes > 0 && downloadPct >= 0) {
                                ZincProgressBar(progress = downloadPct / 100f, trackColor = colors.border)
                                Text(
                                    String.format("%.1f / %.1f MB", downloadedBytes / 1048576f, totalBytes / 1048576f),
                                    color = colors.muted,
                                    fontSize = 10.sp,
                                    fontFamily = FontFamily.Monospace,
                                    textAlign = TextAlign.End,
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            } else {
                                ZincProgressBar(trackColor = colors.border)
                            }
                        }
                    }
                }
            }
        }
    }
}
