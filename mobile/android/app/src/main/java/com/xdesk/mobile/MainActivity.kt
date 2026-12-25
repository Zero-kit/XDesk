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
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import com.xdesk.mobile.ui.LocalUpdatePolicySession
import com.xdesk.mobile.ui.UpdatePolicySession
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.ensureActive
import org.json.JSONObject
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.MobileDeviceOwnershipConflict
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.data.XDeskApi
import com.xdesk.mobile.share.ScreenShareService
import com.xdesk.mobile.stream.StreamActivity
import com.xdesk.mobile.ui.AccountScreen
import com.xdesk.mobile.ui.AuditLogsScreen
import com.xdesk.mobile.ui.DevicesScreen
import com.xdesk.mobile.ui.LoginScreen
import com.xdesk.mobile.ui.components.ZincBottomNavBar
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.XDeskTheme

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
                Toast.makeText(this, msgText(R.string.share_cancelled), Toast.LENGTH_SHORT).show()
            }
        }

    private fun requestScreenShare(
        session: AuthSession,
        deviceId: String,
        codec: String,
        shareAudio: Boolean,
    ) {
        if (deviceId.isBlank()) return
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
        val app = application as XDeskApplication
        val accountSync = app.accountPreferences

        setContent {
            val preferenceView by accountSync.view.collectAsState()
            val expiredSession by accountSync.expiredSession.collectAsState()
            var themeMode by remember { mutableStateOf(prefsStore.getThemeMode()) }
            var shareCodec by remember { mutableStateOf(prefsStore.getShareCodec()) }
            var shareAudio by remember { mutableStateOf(prefsStore.getShareAudio()) }

            XDeskTheme(themeMode = themeMode) {
                var session by remember { mutableStateOf<AuthSession?>(prefsStore.loadSession()) }
                var activeTab by androidx.compose.runtime.saveable.rememberSaveable { mutableStateOf("devices") }
                var health by remember { mutableStateOf<HealthInfo?>(null) }
                var deviceUpdateTick by remember { mutableStateOf(0) }
                val shareState by ScreenShareService.state.collectAsState()

                val current = session
                var localDeviceId by remember(current?.serverUrl, current?.userId) {
                    mutableStateOf(current?.takeIf { it.userId.isNotBlank() }?.let { prefsStore.getOrCreateDeviceId(it) }.orEmpty())
                }
                LaunchedEffect(current) {
                    if (current != null && current.userId.isBlank()) {
                        try {
                            val result = api.accountPreferenceRequest(current, "/api/auth/me")
                            val identified = current.copy(userId = result.getJSONObject("user").getString("id"))
                            ensureActive()
                            prefsStore.saveSession(identified)
                            session = identified
                        } catch (cancelled: kotlinx.coroutines.CancellationException) {
                            throw cancelled
                        } catch (_: Exception) {
                            // Existing sessions can still reconnect while the server is offline.
                        }
                    } else {
                        accountSync.bind(current)
                    }
                }
                LaunchedEffect(current?.userId, preferenceView) {
                    if (current == null) {
                        themeMode = prefsStore.getThemeMode()
                        app.applyLanguage(app.localLanguage())
                    } else if (accountSync.matches(current.token)) {
                        themeMode = preferenceView.fields.optString("theme").takeIf { it == "dark" || it == "light" } ?: "system"
                        if (preferenceView.revision >= 0) {
                            val tag = when (preferenceView.fields.optString("language")) {
                                "zh" -> "zh-CN"
                                "en" -> "en-US"
                                else -> ""
                            }
                            if (app.language != tag) {
                                app.applyLanguage(tag)
                                if (Build.VERSION.SDK_INT < 33) recreate()
                            }
                        }
                    }
                }
                LaunchedEffect(current?.serverUrl, current?.token) {
                    health = if (current != null) api.fetchHealth(current.serverUrl).getOrNull() else null
                }

                LaunchedEffect(current?.serverUrl, current?.token, localDeviceId) {
                    if (current == null || localDeviceId.isBlank()) return@LaunchedEffect
                    val deviceId = localDeviceId
                    ProcessLifecycleOwner.get().lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
                        var registered = false
                        while (isActive) {
                            if (!registered) {
                                val registration = api.registerMobileDevice(current, deviceId, allowRemote = shareState.sharing)
                                ensureActive()
                                if (registration.exceptionOrNull() is MobileDeviceOwnershipConflict) {
                                    val replacement = prefsStore.getOrCreateDeviceId(current, replaceConflicting = true)
                                    if (replacement != deviceId) {
                                        localDeviceId = replacement
                                        return@repeatOnLifecycle
                                    }
                                }
                                registered = registration.isSuccess
                            }
                            if (registered) {
                                api.watchDeviceStatus(current, deviceId, onAccountSync = { revision, devicesChanged ->
                                    runOnUiThread {
                                        if (accountSync.matches(current.token)) {
                                            accountSync.refresh(revision)
                                            if (devicesChanged) deviceUpdateTick++
                                        }
                                    }
                                }) {
                                    runOnUiThread { deviceUpdateTick++ }
                                }
                            }
                            delay(3_000)
                        }
                    }
                }

                val updatePolicy = remember(current?.token, current?.serverUrl, localDeviceId) {
                    current?.takeIf { localDeviceId.isNotBlank() }?.let { UpdatePolicySession(this@MainActivity, it, api, localDeviceId) }
                }
                LaunchedEffect(updatePolicy, shareState.sharing) {
                    if (updatePolicy == null) return@LaunchedEffect
                    lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
                        while (isActive) {
                            accountSync.refresh()
                            updatePolicy.refresh()
                            delay(15_000)
                        }
                    }
                }
                LaunchedEffect(updatePolicy, deviceUpdateTick) {
                    if (deviceUpdateTick > 0) updatePolicy?.refresh()
                }
                LaunchedEffect(updatePolicy, updatePolicy?.channel, updatePolicy?.local != null) {
                    if (updatePolicy?.local != null) updatePolicy.checkCurrentChannel()
                }
                CompositionLocalProvider(LocalUpdatePolicySession provides updatePolicy) {
                    if (current == null) {
                        LoginScreen(
                            initialServerUrl = prefsStore.getServerUrl(),
                            themeMode = themeMode,
                            onThemeModeChange = { next ->
                                themeMode = next
                                prefsStore.setThemeMode(next)
                            },
                            api = api,
                            onServerUrlChange = { prefsStore.setServerUrl(it) },
                            onLoginSuccess = { s ->
                                prefsStore.saveSession(s)
                                accountSync.bind(s)
                                session = s
                                activeTab = "devices"
                            },
                        )
                    } else {
                        val colors = XDeskColors
                        Scaffold(
                            containerColor = colors.bg,
                            bottomBar = {
                                ZincBottomNavBar(
                                    activeTab = activeTab,
                                    onSelectTab = { activeTab = it },
                                )
                            },
                        ) { innerPadding ->
                            val handleLogout = {
                                if (shareState.sharing) ScreenShareService.stop(this@MainActivity)
                                accountSync.bind(null)
                                prefsStore.clearSession()
                                session = null
                            }
                            LaunchedEffect(expiredSession, current.token) {
                                if (expiredSession == current.token) {
                                    handleLogout()
                                    Toast.makeText(this@MainActivity, msgText(R.string.account_sync_session_expired), Toast.LENGTH_LONG).show()
                                }
                            }
                            if (preferenceView.error.isNotEmpty()) {
                                LaunchedEffect(preferenceView.error) {
                                    Toast.makeText(this@MainActivity, preferenceView.error, Toast.LENGTH_LONG).show()
                                }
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
                                            accountSync.patch(JSONObject().put("theme", next))
                                        },
                                        initialPrefs = prefsStore.loadStreamPrefs(),
                                        clipboardAvailable = preferenceView.fields.optString("desktop_clipboard_mode") != "off",
                                        onSavePrefs = prefsStore::saveStreamPrefs,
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
                                        devicePreferences = preferenceView.devices,
                                        onToggleFavorite = { id, next -> accountSync.patch(JSONObject().put("favorite", next), id) },
                                        shareState = shareState,
                                        onStartScreenShare = {
                                            requestScreenShare(current, localDeviceId, shareCodec, shareAudio)
                                        },
                                        onStopScreenShare = { ScreenShareService.stop(this@MainActivity) },
                                        onConnect = { dev, viewOnly ->
                                            accountSync.patch(JSONObject().put("last_connected_at", System.currentTimeMillis()), dev.id)
                                            startActivity(
                                                Intent(this@MainActivity, StreamActivity::class.java).apply {
                                                    putExtra(StreamActivity.EXTRA_SERVER_URL, current.serverUrl)
                                                    putExtra(StreamActivity.EXTRA_TOKEN, current.token)
                                                    putExtra(StreamActivity.EXTRA_DEVICE_ID, dev.id)
                                                    putExtra(StreamActivity.EXTRA_DEVICE_NAME, dev.name)
                                                    putExtra(StreamActivity.EXTRA_DEVICE_OS, dev.os)
                                                    putExtra(StreamActivity.EXTRA_VIEW_ONLY, viewOnly)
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
}
