package com.xdesk.mobile

import com.xdesk.mobile.data.string
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import androidx.core.net.toUri
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.enableEdgeToEdge
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import com.xdesk.mobile.ui.LocalUpdatePolicySession
import com.xdesk.mobile.ui.UpdatePolicySession
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.isActive
import kotlinx.coroutines.ensureActive
import kotlinx.serialization.json.jsonObject
import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.data.MobileDeviceOwnershipConflict
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.data.intentReference
import com.xdesk.mobile.data.isLanServer
import com.xdesk.mobile.data.matchingReference
import com.xdesk.mobile.share.ScreenShareConsent
import com.xdesk.mobile.share.ScreenShareRequest
import com.xdesk.mobile.share.ScreenShareService
import com.xdesk.mobile.stream.StreamActivity
import com.xdesk.mobile.stream.hardwareVideoCodecs
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import com.xdesk.mobile.ui.AccountScreen
import com.xdesk.mobile.ui.AuditLogsScreen
import com.xdesk.mobile.ui.DevicesScreen
import com.xdesk.mobile.ui.LoginScreen
import com.xdesk.mobile.ui.LocalNetworkAction
import com.xdesk.mobile.ui.components.ZincBottomNavBar
import com.xdesk.mobile.ui.theme.MotionTokens
import com.xdesk.mobile.ui.theme.XDeskColors
import com.xdesk.mobile.ui.theme.XDeskTheme

class MainActivity : ComponentActivity() {
    private val shareConsent by viewModels<ScreenShareConsent>()
    private var lanGranted by mutableStateOf(false)
    private var lanNeedsSettings by mutableStateOf(false)

    private val localNetworkLauncher =
        registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
            lanGranted = granted
            lanNeedsSettings = !granted && Build.VERSION.SDK_INT >= 37 &&
                !shouldShowRequestPermissionRationale(Manifest.permission.ACCESS_LOCAL_NETWORK)
        }

    private fun checkLocalNetwork() {
        lanGranted = Build.VERSION.SDK_INT < 37 ||
            checkSelfPermission(Manifest.permission.ACCESS_LOCAL_NETWORK) == PackageManager.PERMISSION_GRANTED
        if (lanGranted) lanNeedsSettings = false
    }

    override fun onResume() {
        super.onResume()
        checkLocalNetwork()
    }

    private fun requestLocalNetwork() {
        if (Build.VERSION.SDK_INT < 37 || lanGranted) return
        if (lanNeedsSettings) {
            startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, "package:$packageName".toUri()))
        } else {
            localNetworkLauncher.launch(Manifest.permission.ACCESS_LOCAL_NETWORK)
        }
    }

    private val screenCaptureLauncher =
        registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
            val request = shareConsent.pending ?: return@registerForActivityResult
            shareConsent.pending = null
            val data = result.data
            if (PrefsStore(this).loadSession().matchingReference(request.sessionRef) == null) return@registerForActivityResult
            if (result.resultCode == Activity.RESULT_OK && data != null) {
                ScreenShareService.start(
                    context = this,
                    resultCode = result.resultCode,
                    resultData = data,
                    sessionRef = request.sessionRef,
                    deviceId = request.deviceId,
                    deviceName = "Android (${Build.MODEL})",
                    codec = request.codec,
                    shareAudio = request.shareAudio,
                    quality = request.quality,
                )
            } else if (result.resultCode != Activity.RESULT_OK) {
                Toast.makeText(this, msgText(R.string.share_cancelled), Toast.LENGTH_SHORT).show()
            }
        }

    private val audioPermissionLauncher =
        registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
            launchScreenConsent(granted)
        }

    private fun requestScreenShare(
        session: AuthSession,
        deviceId: String,
        codec: String,
        shareAudio: Boolean,
        quality: String,
    ) {
        if (deviceId.isBlank() || shareConsent.pending != null) return
        val request = ScreenShareRequest(session.intentReference(), deviceId, codec, shareAudio, quality)
        shareConsent.pending = request
        val granted = checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
        if (request.needsAudioPermission(Build.VERSION.SDK_INT, granted)) {
            audioPermissionLauncher.launch(Manifest.permission.RECORD_AUDIO)
        } else {
            launchScreenConsent(granted)
        }
    }

    private fun launchScreenConsent(audioGranted: Boolean) {
        val request = shareConsent.pending ?: return
        if (PrefsStore(this).loadSession().matchingReference(request.sessionRef) == null) {
            shareConsent.pending = null
            return
        }
        val authorized = request.authorized(Build.VERSION.SDK_INT, audioGranted)
        if (request.shareAudio && !authorized.shareAudio) {
            Toast.makeText(this, msgText(R.string.share_audio_unavailable), Toast.LENGTH_LONG).show()
        }
        shareConsent.pending = authorized
        val mgr = getSystemService(Context.MEDIA_PROJECTION_SERVICE) as MediaProjectionManager
        screenCaptureLauncher.launch(mgr.createScreenCaptureIntent())
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        checkLocalNetwork()
        val prefsStore = PrefsStore(this)
        val app = application as XDeskApplication
        val api = app.api
        val accountSync = app.accountPreferences

        setContent {
            val preferenceView by accountSync.view.collectAsState()
            val expiredSession by accountSync.expiredSession.collectAsState()
            var themeMode by remember { mutableStateOf(prefsStore.getThemeMode()) }
            var shareQuality by remember { mutableStateOf(prefsStore.getShareQuality()) }
            var shareCodec by remember { mutableStateOf(prefsStore.getShareCodec()) }
            var shareAudio by remember { mutableStateOf(prefsStore.getShareAudio()) }

            XDeskTheme(themeMode = themeMode) {
                val dark = XDeskColors.isDark
                LaunchedEffect(dark) {
                    // Android 15 makes system bars transparent. Keep their icons
                    // legible even when app and system themes are different.
                    val clear = android.graphics.Color.TRANSPARENT
                    val style = if (dark) SystemBarStyle.dark(clear) else SystemBarStyle.light(clear, clear)
                    enableEdgeToEdge(statusBarStyle = style, navigationBarStyle = style)
                }
                var session by remember { mutableStateOf<AuthSession?>(prefsStore.loadSession()) }
                var activeTab by androidx.compose.runtime.saveable.rememberSaveable { mutableStateOf("devices") }
                var health by remember { mutableStateOf<HealthInfo?>(null) }
                var deviceUpdateTick by remember { mutableIntStateOf(0) }
                val shareState by ScreenShareService.state.collectAsState()

                val lanAction = remember(lanGranted, lanNeedsSettings) {
                    if (lanGranted) null else LocalNetworkAction(lanNeedsSettings, ::requestLocalNetwork)
                }
                // Keep a saved LAN session while permission is pending. Granting
                // access resumes that session without sending credentials again.
                val current = remember(session, lanGranted) {
                    session?.takeUnless { !lanGranted && isLanServer(it.serverUrl) }
                }
                LaunchedEffect(current != null) {
                    if (current != null) withContext(Dispatchers.Default) { hardwareVideoCodecs }
                }
                var pendingPrivacy by remember(current?.serverUrl, current?.token) { mutableStateOf(emptySet<String>()) }
                var localDeviceId by remember(current?.serverUrl, current?.userId) {
                    mutableStateOf(current?.takeIf { it.userId.isNotBlank() }?.let { prefsStore.getOrCreateDeviceId(it) }.orEmpty())
                }
                var sessionRejected by remember(current?.token) { mutableStateOf(false) }
                LaunchedEffect(current) {
                    if (current != null && current.userId.isBlank()) {
                        try {
                            val result = api.accountPreferenceRequest(current, "/api/auth/me")
                            val identified = current.copy(userId = result.getValue("user").jsonObject.string("id"))
                            ensureActive()
                            prefsStore.saveSession(identified)
                            session = identified
                        } catch (cancelled: kotlinx.coroutines.CancellationException) {
                            throw cancelled
                        } catch (_: SecurityException) {
                            sessionRejected = true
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
                        themeMode = preferenceView.fields.string("theme").takeIf { it == "dark" || it == "light" } ?: "system"
                        if (preferenceView.revision >= 0) {
                            val tag = when (preferenceView.fields.string("language")) {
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

                LaunchedEffect(current?.serverUrl, current?.token, localDeviceId, shareState.sharing) {
                    if (current == null || localDeviceId.isBlank()) return@LaunchedEffect
                    val deviceId = localDeviceId
                    ProcessLifecycleOwner.get().lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
                        var registered = false
                        while (isActive) {
                            if (!registered) {
                                val registration = api.registerMobileDevice(current, deviceId, allowRemote = shareState.sharing)
                                ensureActive()
                                if (registration.exceptionOrNull() is SecurityException) {
                                    sessionRejected = true
                                    return@repeatOnLifecycle
                                }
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
                                val retry = try {
                                    api.watchDeviceStatus(current, deviceId, onAccountSync = { revision, devicesChanged ->
                                        runOnUiThread {
                                            if (accountSync.matches(current.token)) {
                                                accountSync.refresh(revision)
                                                if (devicesChanged) deviceUpdateTick++
                                            }
                                        }
                                    }) { privateDeviceId ->
                                        runOnUiThread {
                                            if (session?.token == current.token) {
                                                if (privateDeviceId != null) pendingPrivacy = pendingPrivacy + privateDeviceId
                                                deviceUpdateTick++
                                            }
                                        }
                                    }
                                } catch (_: SecurityException) {
                                    sessionRejected = true
                                    return@repeatOnLifecycle
                                }
                                if (!retry) return@repeatOnLifecycle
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
                            initialInsecureTlsUrl = prefsStore.getInsecureTlsServer(),
                            themeMode = themeMode,
                            onThemeModeChange = { next ->
                                themeMode = next
                                prefsStore.setThemeMode(next)
                            },
                            api = api,
                            lanAction = lanAction,
                            onServerUrlChange = { next, insecureTls ->
                                val prevInsecure = prefsStore.getInsecureTlsServer()
                                val nextInsecure = next.takeIf { insecureTls && it.startsWith("https://") }.orEmpty()
                                if (session?.serverUrl != next || prevInsecure != nextInsecure) session = null
                                prefsStore.setServerUrl(next, insecureTls)
                                com.xdesk.core.mobilecore.Mobilecore.setInsecureServerTLS(
                                    nextInsecure,
                                    nextInsecure.isNotEmpty(),
                                )
                            },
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
                            modifier = Modifier.imePadding(),
                            contentWindowInsets = WindowInsets.safeDrawing,
                            containerColor = colors.bg,
                            bottomBar = {
                                ZincBottomNavBar(
                                    activeTab = activeTab,
                                    onSelectTab = { activeTab = it },
                                )
                            },
                        ) { innerPadding ->
                            val handleLogout = {
                                if (session?.token == current.token) {
                                    shareConsent.pending = null
                                    ScreenShareService.stop(this@MainActivity)
                                    accountSync.bind(null)
                                    prefsStore.clearSession()
                                    session = null
                                }
                            }
                            LaunchedEffect(expiredSession, sessionRejected, current.token) {
                                if (expiredSession == current.token || sessionRejected) {
                                    handleLogout()
                                    Toast.makeText(this@MainActivity, msgText(R.string.account_sync_session_expired), Toast.LENGTH_LONG).show()
                                }
                            }
                            if (preferenceView.error.isNotEmpty()) {
                                LaunchedEffect(preferenceView.error) {
                                    Toast.makeText(this@MainActivity, preferenceView.error, Toast.LENGTH_LONG).show()
                                }
                            }
                            val offset = with(LocalDensity.current) { MotionTokens.offset.dp.roundToPx() }
                            AnimatedContent(
                                targetState = activeTab,
                                transitionSpec = {
                                    (fadeIn(tween(MotionTokens.panelMs, easing = MotionTokens.ease)) +
                                        slideInVertically(tween(MotionTokens.panelMs, easing = MotionTokens.ease)) { offset }) togetherWith
                                        fadeOut(tween(MotionTokens.controlMs, easing = MotionTokens.ease))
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
                                        lanAction = lanAction,
                                        api = api,
                                        health = health,
                                        themeMode = themeMode,
                                        onThemeModeChange = { next ->
                                            accountSync.patch(buildJsonObject { put("theme", next) })
                                        },
                                        initialPrefs = prefsStore.loadStreamPrefs(),
                                        clipboardAvailable = preferenceView.fields.string("desktop_clipboard_mode") != "off",
                                        onSavePrefs = prefsStore::saveStreamPrefs,
                                        shareState = shareState,
                                        shareQuality = shareQuality,
                                        onShareQualityChange = { next ->
                                            shareQuality = next
                                            prefsStore.setShareQuality(next)
                                        },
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
                                            requestScreenShare(current, localDeviceId, shareCodec, shareAudio, shareQuality)
                                        },
                                        onStopScreenShare = { ScreenShareService.stop(this@MainActivity) },
                                        onLogout = handleLogout,
                                        onSignOut = {
                                            handleLogout()
                                            app.appScope.launch {
                                                api.revokeCurrentSession(current).onFailure {
                                                    Toast.makeText(app, app.getString(R.string.sign_out_revoke_failed), Toast.LENGTH_LONG).show()
                                                }
                                            }
                                        },
                                        modifier = Modifier.padding(innerPadding),
                                    )
                                    else -> DevicesScreen(
                                        session = current,
                                        localDeviceId = localDeviceId,
                                        api = api,
                                        health = health,
                                        deviceUpdateTick = deviceUpdateTick,
                                        pendingPrivacy = pendingPrivacy,
                                        onDevicesLoaded = { tick ->
                                            if (tick == deviceUpdateTick) pendingPrivacy = emptySet()
                                        },
                                        devicePreferences = preferenceView.devices,
                                        onToggleFavorite = { id, next -> accountSync.patch(buildJsonObject { put("favorite", next) }, id) },
                                        shareState = shareState,
                                        onStartScreenShare = {
                                            requestScreenShare(current, localDeviceId, shareCodec, shareAudio, shareQuality)
                                        },
                                        onStopScreenShare = { ScreenShareService.stop(this@MainActivity) },
                                        onConnect = { dev, viewOnly ->
                                            accountSync.patch(buildJsonObject { put("last_connected_at", System.currentTimeMillis()) }, dev.id)
                                            startActivity(
                                                Intent(this@MainActivity, StreamActivity::class.java).apply {
                                                    putExtra(StreamActivity.EXTRA_SESSION_REF, current.intentReference())
                                                    putExtra(StreamActivity.EXTRA_DEVICE_ID, dev.id)
                                                    putExtra(StreamActivity.EXTRA_DEVICE_NAME, dev.name)
                                                    putExtra(StreamActivity.EXTRA_DEVICE_OS, dev.os)
                                                    putExtra(StreamActivity.EXTRA_DEVICE_RESOLUTION, dev.resolution)
                                                    putExtra(StreamActivity.EXTRA_DEVICE_REFRESH, dev.refreshRate)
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
