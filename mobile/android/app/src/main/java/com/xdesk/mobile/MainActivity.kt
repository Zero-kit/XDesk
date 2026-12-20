package com.xdesk.mobile

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Assignment
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Person
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.lifecycleScope
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareService
import com.xdesk.mobile.stream.StreamActivity
import com.xdesk.mobile.ui.AccountScreen
import com.xdesk.mobile.ui.AuditLogsScreen
import com.xdesk.mobile.ui.DevicesScreen
import com.xdesk.mobile.ui.LoginScreen
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.XDeskTheme
import kotlinx.coroutines.launch
import okhttp3.WebSocket

class MainActivity : ComponentActivity() {
    private var pendingShareSession: AuthSession? = null
    private var pendingShareDeviceId: String = ""
    private var pendingShareCodec: String = "auto"
    private var pendingShareAudio: Boolean = false

    private val screenCaptureLauncher =
        registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
            val sess = pendingShareSession
            val devId = pendingShareDeviceId
            if (result.resultCode == Activity.RESULT_OK && result.data != null && sess != null && devId.isNotBlank()) {
                ScreenShareService.start(
                    context = this,
                    resultCode = result.resultCode,
                    resultData = result.data!!,
                    serverUrl = sess.serverUrl,
                    token = sess.token,
                    deviceId = devId,
                    deviceName = "Android (${Build.MODEL})",
                    codec = pendingShareCodec,
                    shareAudio = pendingShareAudio,
                )
            } else if (result.resultCode != Activity.RESULT_OK) {
                Toast.makeText(this, "已取消屏幕共享授权", Toast.LENGTH_SHORT).show()
            }
        }

    private fun requestScreenShare(
        session: AuthSession,
        deviceId: String,
        codec: String,
        shareAudio: Boolean,
    ) {
        pendingShareSession = session
        pendingShareDeviceId = deviceId
        pendingShareCodec = codec
        pendingShareAudio = shareAudio
        val mgr = getSystemService(Context.MEDIA_PROJECTION_SERVICE) as MediaProjectionManager
        screenCaptureLauncher.launch(mgr.createScreenCaptureIntent())
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val prefsStore = PrefsStore(this)
        val api = XDeskApi()
        val localDeviceId = prefsStore.getOrCreateDeviceId()

        setContent {
            var themeMode by remember { mutableStateOf(prefsStore.getThemeMode()) }
            var shareCodec by remember { mutableStateOf(prefsStore.getShareCodec()) }
            var shareAudio by remember { mutableStateOf(prefsStore.getShareAudio()) }

            XDeskTheme(themeMode = themeMode) {
                var session by remember { mutableStateOf<AuthSession?>(prefsStore.loadSession()) }
                var activeTab by remember { mutableStateOf("devices") }
                var health by remember { mutableStateOf<HealthInfo?>(null) }
                var deviceUpdateTick by remember { mutableStateOf(0) }
                val shareState by ScreenShareService.state.collectAsState()

                val current = session
                LaunchedEffect(current?.serverUrl, current?.token) {
                    health = if (current != null) api.fetchHealth(current.serverUrl).getOrNull() else null
                }

                DisposableEffect(current?.serverUrl, current?.token) {
                    var ws: WebSocket? = null
                    val job = if (current != null) {
                        lifecycleScope.launch {
                            api.fetchWSTicket(current).onSuccess { ticket ->
                                if (ticket.isNotBlank()) {
                                    ws = api.openDeviceStatusSocket(current, ticket) {
                                        runOnUiThread { deviceUpdateTick++ }
                                    }
                                }
                            }
                        }
                    } else {
                        null
                    }
                    onDispose {
                        job?.cancel()
                        ws?.cancel()
                    }
                }

                if (current == null) {
                    LoginScreen(
                        initialServerUrl = prefsStore.getServerUrl(),
                        api = api,
                        onLoginSuccess = { s ->
                            prefsStore.saveSession(s)
                            session = s
                            activeTab = "devices"
                        },
                    )
                } else {
                    val colors = XDeskColors
                    Scaffold(
                        containerColor = colors.bg,
                        bottomBar = {
                            Column {
                                HorizontalDivider(color = colors.border)
                                NavigationBar(
                                    containerColor = colors.surface,
                                    tonalElevation = 0.dp,
                                ) {
                                    NavigationBarItem(
                                        selected = activeTab == "devices",
                                        onClick = { activeTab = "devices" },
                                        icon = { Icon(Icons.Default.Computer, contentDescription = "设备") },
                                        label = { Text("设备", fontSize = 11.sp) },
                                        colors = NavigationBarItemDefaults.colors(
                                            selectedIconColor = colors.text,
                                            selectedTextColor = colors.text,
                                            unselectedIconColor = colors.muted,
                                            unselectedTextColor = colors.muted,
                                            indicatorColor = colors.surfaceSubtle,
                                        ),
                                    )
                                    NavigationBarItem(
                                        selected = activeTab == "audit",
                                        onClick = { activeTab = "audit" },
                                        icon = { Icon(Icons.Default.Assignment, contentDescription = "审计") },
                                        label = { Text("审计", fontSize = 11.sp) },
                                        colors = NavigationBarItemDefaults.colors(
                                            selectedIconColor = colors.text,
                                            selectedTextColor = colors.text,
                                            unselectedIconColor = colors.muted,
                                            unselectedTextColor = colors.muted,
                                            indicatorColor = colors.surfaceSubtle,
                                        ),
                                    )
                                    NavigationBarItem(
                                        selected = activeTab == "account",
                                        onClick = { activeTab = "account" },
                                        icon = { Icon(Icons.Default.Person, contentDescription = "我的") },
                                        label = { Text("我的", fontSize = 11.sp) },
                                        colors = NavigationBarItemDefaults.colors(
                                            selectedIconColor = colors.text,
                                            selectedTextColor = colors.text,
                                            unselectedIconColor = colors.muted,
                                            unselectedTextColor = colors.muted,
                                            indicatorColor = colors.surfaceSubtle,
                                        ),
                                    )
                                }
                            }
                        },
                    ) { innerPadding ->
                        val handleLogout = {
                            if (shareState.sharing) ScreenShareService.stop(this@MainActivity)
                            prefsStore.clearSession()
                            session = null
                        }
                        AnimatedContent(
                            targetState = activeTab,
                            transitionSpec = {
                                (fadeIn(tween(200)) + slideInVertically(tween(220)) { it / 28 }) togetherWith
                                    fadeOut(tween(120))
                            },
                            label = "tabTransition",
                        ) { tab ->
                            when (tab) {
                                "audit" -> AuditLogsScreen(
                                    session = current,
                                    api = api,
                                    onLogout = handleLogout,
                                    modifier = Modifier.padding(innerPadding),
                                )
                                "account" -> AccountScreen(
                                    session = current,
                                    api = api,
                                    health = health,
                                    themeMode = themeMode,
                                    onThemeModeChange = { next ->
                                        themeMode = next
                                        prefsStore.setThemeMode(next)
                                    },
                                    initialPrefs = prefsStore.loadStreamPrefs(),
                                    onSavePrefs = { prefsStore.saveStreamPrefs(it) },
                                    shareState = shareState,
                                    shareCodec = shareCodec,
                                    onShareCodecChange = { next ->
                                        shareCodec = next
                                        prefsStore.setShareCodec(next)
                                    },
                                    shareAudio = shareAudio,
                                    onShareAudioChange = { next ->
                                        shareAudio = next
                                        prefsStore.setShareAudio(next)
                                    },
                                    onStartScreenShare = {
                                        requestScreenShare(current, localDeviceId, shareCodec, shareAudio)
                                    },
                                    onStopScreenShare = { ScreenShareService.stop(this@MainActivity) },
                                    onLogout = handleLogout,
                                    modifier = Modifier.padding(innerPadding),
                                )
                                else -> DevicesScreen(
                                    session = current,
                                    localDeviceId = localDeviceId,
                                    api = api,
                                    health = health,
                                    deviceUpdateTick = deviceUpdateTick,
                                    shareState = shareState,
                                    onStartScreenShare = {
                                        requestScreenShare(current, localDeviceId, shareCodec, shareAudio)
                                    },
                                    onStopScreenShare = { ScreenShareService.stop(this@MainActivity) },
                                    onConnect = { dev ->
                                        startActivity(
                                            Intent(this@MainActivity, StreamActivity::class.java).apply {
                                                putExtra(StreamActivity.EXTRA_SERVER_URL, current.serverUrl)
                                                putExtra(StreamActivity.EXTRA_TOKEN, current.token)
                                                putExtra(StreamActivity.EXTRA_DEVICE_ID, dev.id)
                                                putExtra(StreamActivity.EXTRA_DEVICE_NAME, dev.name)
                                                putExtra(StreamActivity.EXTRA_DEVICE_OS, dev.os)
                                            }
                                        )
                                    },
                                    onLogout = handleLogout,
                                    modifier = Modifier.padding(innerPadding),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
