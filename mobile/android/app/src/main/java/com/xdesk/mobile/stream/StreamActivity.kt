package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.pm.ActivityInfo
import android.graphics.Color
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.view.Gravity
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.view.View
import android.view.WindowManager
import android.widget.FrameLayout
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.compose.runtime.*
import androidx.compose.ui.platform.ComposeView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import com.xdesk.core.mobilecore.Config
import com.xdesk.core.mobilecore.Listener
import com.xdesk.core.mobilecore.Mobilecore
import com.xdesk.core.mobilecore.Session
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.XDeskApplication
import org.json.JSONObject
import com.xdesk.mobile.data.StreamPrefs
import com.xdesk.mobile.messageLocale
import com.xdesk.mobile.ui.TouchGuideDialog
import com.xdesk.mobile.ui.guidePreferences
import com.xdesk.mobile.ui.isMobileOs
import com.xdesk.mobile.ui.theme.XDeskTheme
import kotlin.math.roundToInt

class StreamActivity : ComponentActivity(), SurfaceHolder.Callback {
    companion object {
        const val EXTRA_SERVER_URL = "server_url"
        const val EXTRA_TOKEN = "token"
        const val EXTRA_DEVICE_ID = "device_id"
        const val EXTRA_DEVICE_NAME = "device_name"
        const val EXTRA_DEVICE_OS = "device_os"
        const val EXTRA_VIEW_ONLY = "view_only"
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private lateinit var prefsStore: PrefsStore
    private lateinit var surfaceView: SurfaceView
    private lateinit var gameKeys: GameKeyOverlay
    private lateinit var cursorOverlay: CursorOverlayView
    private lateinit var stageContainer: FrameLayout
    private lateinit var audioPlayer: LowLatencyAudioPlayer
    private lateinit var touchController: TouchGestureController
    private lateinit var gamepadController: GamepadController

    @Volatile private var videoDecoder: HardwareVideoDecoder? = null
    @Volatile private var session: Session? = null
    private var vibrator: Vibrator? = null
    private var connectivityManager: ConnectivityManager? = null
    private var networkCallback: ConnectivityManager.NetworkCallback? = null

    private var requestedRotation = 0
    private var displayedRotation = 0
    private var videoBounds = VideoBounds(0, 0, 1, 1)
    private var videoW = 0
    private var videoH = 0
    private var remoteCursorLocked = false
    private var deviceOs = ""

    private var statusText by mutableStateOf(msgText(R.string.connecting_label))
    private var statsText by mutableStateOf("")
    private var hudStatsText by mutableStateOf("")
    private var showMetrics by mutableStateOf(false)
    private var hudPrefs by mutableStateOf(StreamPrefs())
    private var canReconnect by mutableStateOf(false)
    private var displayBusy by mutableStateOf(false)
    private var streamQuality by mutableStateOf("balanced")
    @Volatile private var sessionGeneration = 0
    private var toolbarVisible by mutableStateOf(false)
    private var viewOnly by mutableStateOf(false)
    private var fixedViewOnly = false
    private var pendingWirelessDisplay: Set<Long>? = null
    private var touchMode by mutableStateOf("trackpad")
    private var audioOn by mutableStateOf(true)
    private var isPortrait by mutableStateOf(false)
    private var virtualMouseOpen by mutableStateOf(false)
    private var keyboardDialogOpen by mutableStateOf(false)
    private var latchedMods by mutableStateOf(setOf<Int>())
    private var displayTabs by mutableStateOf<List<DisplayTab>>(emptyList())
    private val displayViewports = mutableMapOf<Long, ViewportState>()
    private var viewport by mutableStateOf(ViewportState())

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        hideSystemBars()

        prefsStore = PrefsStore(this)
        val authSession = prefsStore.loadSession()
        if (authSession == null || authSession.token != intent.getStringExtra(EXTRA_TOKEN)) {
            finish()
            return
        }
        (application as XDeskApplication).accountPreferences.bind(authSession)
        val prefs = prefsStore.loadStreamPrefs(intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty())
        hudPrefs = prefs
        touchMode = prefs.touchMode
        deviceOs = intent.getStringExtra(EXTRA_DEVICE_OS).orEmpty()
        fixedViewOnly = isMobileOs(deviceOs)
        viewOnly = fixedViewOnly || intent.getBooleanExtra(EXTRA_VIEW_ONLY, false)
        audioOn = prefs.audioEnabled
        streamQuality = prefs.quality
        applyOrientation(prefs.landscape)
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (keyboardDialogOpen) keyboardDialogOpen = false
                else if (toolbarVisible) toolbarVisible = false
                else showToolbar()
            }
        })
        vibrator = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            (getSystemService(Context.VIBRATOR_MANAGER_SERVICE) as? VibratorManager)?.defaultVibrator
        } else {
            @Suppress("DEPRECATION")
            getSystemService(Context.VIBRATOR_SERVICE) as? Vibrator
        }

        audioPlayer = LowLatencyAudioPlayer().apply {
            if (audioOn) start()
        }

        touchController = TouchGestureController(
            mainHandler = mainHandler,
            density = resources.displayMetrics.density,
            getTouchMode = { if (viewOnly) "view" else touchMode },
            isRemoteLocked = { remoteCursorLocked },
            getStageSize = { stageContainer.width.toFloat() to stageContainer.height.toFloat() },
            getVideoBounds = { videoBounds },
            getViewport = { viewport },
            onViewportChange = { applyViewportTransform(it) },
            onCursorUpdate = { nx, ny, dragging, show ->
                cursorOverlay.update(nx, ny, dragging, show && !viewOnly && touchMode == "trackpad" && !remoteCursorLocked)
            },
            onMouseAbs = { nx, ny -> session?.sendMouseAbs(nx.toDouble(), ny.toDouble()) },
            onMouseRel = { dx, dy -> session?.sendMouseRel(dx.toLong(), dy.toLong()) },
            onMouseButton = { btn, down, nx, ny -> session?.sendMouseButton(btn.toLong(), down, nx.toDouble(), ny.toDouble()) },
            onMouseButtonRel = { btn, down -> session?.sendMouseButtonRel(btn.toLong(), down) },
            onMouseWheel = { dx, dy -> session?.sendMouseWheelXY(dx.toLong(), dy.toLong()) },
            onThreeFingerTap = { toolbarVisible = !toolbarVisible },
            onHaptic = { haptic(it) },
        )

        gamepadController = GamepadController { idx, btn, lt, rt, lx, ly, rx, ry ->
            session?.sendGamepadState(idx.toLong(), btn.toLong(), lt.toLong(), rt.toLong(), lx.toLong(), ly.toLong(), rx.toLong(), ry.toLong())
        }

        val root = FrameLayout(this).apply { setBackgroundColor(Color.BLACK) }

        stageContainer = FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ -> updateVideoAspectLayout() }
        }
        surfaceView = SurfaceView(this).apply {
            holder.addCallback(this@StreamActivity)
        }
        cursorOverlay = CursorOverlayView(this).apply {
            visibility = if (!viewOnly && touchMode == "trackpad") View.VISIBLE else View.GONE
        }
        stageContainer.addView(surfaceView, FrameLayout.LayoutParams(-1, -1, Gravity.CENTER))
        stageContainer.addView(cursorOverlay, FrameLayout.LayoutParams(-1, -1, Gravity.CENTER))
        root.addView(stageContainer, FrameLayout.LayoutParams(-1, -1))

        val touchLayer = View(this).apply {
            setOnTouchListener { _, ev -> touchController.onTouch(ev) }
        }
        root.addView(touchLayer, FrameLayout.LayoutParams(-1, -1))

        gameKeys = GameKeyOverlay(this, intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty(), authSession.token) { code, down ->
            if (code < 0) session?.sendMouseButtonRel((-code - 1).toLong(), down)
            else session?.sendKey(code.toLong(), down)
        }
        gameKeys.visibility = if (viewOnly) View.GONE else View.VISIBLE
        root.addView(gameKeys, FrameLayout.LayoutParams(-1, -1))

        val composeHud = ComposeView(this).apply {
            setContent {
                XDeskTheme(themeMode = "dark") {
                    val guidePrefs = remember { guidePreferences(this@StreamActivity) }
                    val accountSync = (application as XDeskApplication).accountPreferences
                    val preferenceView by accountSync.view.collectAsState()
                    val expiredSession by accountSync.expiredSession.collectAsState()
                    LaunchedEffect(expiredSession) {
                        if (expiredSession == authSession.token) finish()
                    }
                    LaunchedEffect(preferenceView.layouts, preferenceView.revision) { gameKeys.accountChanged(preferenceView) }
                    LaunchedEffect(preferenceView.error) {
                        if (preferenceView.error.isNotEmpty() && accountSync.matches(authSession.token)) {
                            android.widget.Toast.makeText(this@StreamActivity, preferenceView.error, android.widget.Toast.LENGTH_LONG).show()
                        }
                    }
                    val synced = accountSync.matches(intent.getStringExtra(EXTRA_TOKEN))
                    var dismissed by remember { mutableStateOf(false) }
                    val seen = if (synced) !preferenceView.loaded || preferenceView.fields.optBoolean("stream_hint_seen")
                        else guidePrefs.getBoolean("stream_hint_seen", false)
                    if (!dismissed && !seen && statusText.isEmpty() && !viewOnly) {
                        TouchGuideDialog {
                            if (synced) accountSync.patch(JSONObject().put("stream_hint_seen", true))
                            else guidePrefs.edit().putBoolean("stream_hint_seen", true).apply()
                            dismissed = true
                        }
                    }
                    StreamHudOverlay(
                        deviceName = intent.getStringExtra(EXTRA_DEVICE_NAME).orEmpty(),
                        deviceOs = deviceOs,
                        statusText = statusText,
                        statsText = statsText,
                        hudStatsText = hudStatsText,
                        prefs = hudPrefs,
                        canReconnect = canReconnect,
                        onReconnect = ::reconnect,
                        displayBusy = displayBusy,
                        streamQuality = streamQuality,
                        onQuality = { quality ->
                            streamQuality = quality
                            savePrefs { copy(quality = quality) }
                            session?.sendStreamPrefs(quality, hudPrefs.fpsCap.toLong())
                        },
                        fpsCap = hudPrefs.fpsCap,
                        chroma444 = hudPrefs.chroma444,
                        onFpsCap = { fps ->
                            savePrefs { copy(fpsCap = fps) }
                            session?.sendStreamPrefs(hudPrefs.quality, fps.toLong())
                        },
                        onToggleChroma = {
                            savePrefs { copy(chroma444 = !chroma444) }
                            session?.setChroma444(hudPrefs.chroma444)
                        },
                        onFabPosition = { right, ratio -> savePrefs { copy(fabOnRight = right, fabYRatio = ratio) } },
                        onMousePosition = { x, y -> savePrefs { copy(mouseXRatio = x, mouseYRatio = y) } },
                        onDisplayCommand = ::requestDisplayCommand,
                        showMetrics = showMetrics,
                        toolbarVisible = toolbarVisible,
                        touchMode = if (viewOnly) "view" else touchMode,
                        fixedViewOnly = fixedViewOnly,
                        onSelectTouchMode = ::selectTouchMode,
                        zoomScale = viewport.scale,
                        audioOn = audioOn,
                        isPortrait = isPortrait,
                        cursorSizePercent = cursorOverlay.sizePercent,
                        keyLayoutName = gameKeys.layoutName,
                        virtualMouseOpen = virtualMouseOpen,
                        keyboardDialogOpen = keyboardDialogOpen,
                        latchedMods = latchedMods,
                        onResetZoom = { applyViewportTransform(ViewportState()) },
                        onToggleMod = { toggleMod(it) },
                        onTapKey = { tapKey(it) },
                        onTypeClipboard = { typeClipboard() },
                        onOpenKeyboard = { keyboardDialogOpen = true },
                        onCloseKeyboard = { keyboardDialogOpen = false },
                        onSubmitText = { session?.sendTypeText(it) },
                        onToggleVirtualMouse = { virtualMouseOpen = !virtualMouseOpen },
                        onKeyLayout = { toolbarVisible = false; gameKeys.menu() },
                        onCursorSize = { toolbarVisible = false; cursorOverlay.chooseSize() },
                        displayTabs = displayTabs,
                        onSelectDisplay = { id ->
                            if (session?.selectDisplay(id) != true) {
                                Toast.makeText(this@StreamActivity, msgText(R.string.display_switch_failed), Toast.LENGTH_SHORT).show()
                            }
                        },
                        onToggleOrientation = {
                            val landscape = isPortrait
                            applyOrientation(landscape)
                            savePrefs { copy(landscape = landscape) }
                        },
                        onToggleAudio = {
                            audioOn = !audioOn
                            savePrefs { copy(audioEnabled = audioOn) }
                            session?.setAudio(audioOn)
                            if (audioOn) audioPlayer.start() else audioPlayer.write(null)
                        },
                        onToggleMetrics = { showMetrics = !showMetrics },
                        onShowToolbar = ::showToolbar,
                        onHideToolbar = { toolbarVisible = false },
                        onDisconnect = { finish() },
                        onVirtualMouseDrag = { dx, dy ->
                            if (remoteCursorLocked) {
                                session?.sendMouseRel(dx.roundToInt().toLong(), dy.roundToInt().toLong())
                            } else {
                                touchController.moveCursor(dx * 1.15f, dy * 1.15f)
                            }
                        },
                        onVirtualMouseClick = { btn ->
                            if (remoteCursorLocked) {
                                session?.sendMouseButtonRel(btn.toLong(), true)
                                session?.sendMouseButtonRel(btn.toLong(), false)
                            } else {
                                session?.sendMouseButton(btn.toLong(), true, touchController.cursorNx.toDouble(), touchController.cursorNy.toDouble())
                                session?.sendMouseButton(btn.toLong(), false, touchController.cursorNx.toDouble(), touchController.cursorNy.toDouble())
                            }
                            haptic(10L)
                        },
                        onVirtualMouseWheel = { dy -> session?.sendMouseWheelXY(0, dy.toLong()) },
                    )
                    if (!viewOnly) {
                        if (!toolbarVisible && statusText.isEmpty()) gameKeys.EditorBar()
                        gameKeys.Dialogs()
                        cursorOverlay.SizeDialog()
                    }
                }
            }
        }
        root.addView(composeHud, FrameLayout.LayoutParams(-1, -1, Gravity.FILL))
        setContentView(root)
    }

    private fun savePrefs(update: StreamPrefs.() -> StreamPrefs) {
        val deviceId = intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty()
        if (deviceId.isEmpty() || prefsStore.loadSession()?.token != intent.getStringExtra(EXTRA_TOKEN)) return
        val previous = prefsStore.loadStreamPrefs(deviceId)
        hudPrefs = previous.update()
        prefsStore.saveDeviceStreamPrefs(deviceId, previous, hudPrefs)
        val defaults = prefsStore.loadStreamPrefs()
        prefsStore.saveStreamPrefs(defaults, hudPrefs.copy(
            quality = defaults.quality, fpsCap = defaults.fpsCap,
            chroma444 = defaults.chroma444, touchMode = defaults.touchMode,
        ))
    }

    private fun applyOrientation(landscape: Boolean) {
        isPortrait = !landscape
        requestedOrientation = if (landscape) ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
            else ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT
    }

    private fun showToolbar() {
        gameKeys.release()
        toolbarVisible = true
    }

    private fun reconnect() {
        gameKeys.release()
        releaseLatchedModifiers()
        sessionGeneration++
        session?.close()
        session = null
        displayBusy = false
        pendingWirelessDisplay = null
        canReconnect = false
        statusText = msgText(R.string.connecting_label)
        statsText = ""
        hudStatsText = ""
        audioPlayer.write(null)
        if (surfaceView.holder.surface.isValid) {
            videoDecoder?.release()
            surfaceCreated(surfaceView.holder)
        }
    }

    private fun requestDisplayCommand(command: String, id: Long, mode: WirelessDisplayMode?) {
        val current = session ?: return
        if (displayBusy || viewOnly) return
        if (!current.changeWirelessDisplay(command, id, (mode?.width ?: 0).toLong(),
                (mode?.height ?: 0).toLong(), (mode?.hz ?: 0).toLong())) {
            Toast.makeText(this, msgText(R.string.display_command_failed), Toast.LENGTH_SHORT).show()
            return
        }
        if (command == "display.extend") pendingWirelessDisplay = displayTabs.map { it.id }.toSet()
        displayBusy = true
        val check = object : Runnable {
            override fun run() {
                if (session !== current) return
                displayBusy = current.displayOperationPending()
                if (displayBusy) mainHandler.postDelayed(this, 150)
                else pendingWirelessDisplay = null
            }
        }
        mainHandler.postDelayed(check, 150)
    }

    private fun hideSystemBars() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        val ctrl = WindowInsetsControllerCompat(window, window.decorView)
        ctrl.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        ctrl.hide(WindowInsetsCompat.Type.systemBars())
    }

    private fun updateVideoAspectLayout() {
        val bounds = VideoBounds.fit(stageContainer.width, stageContainer.height, videoW, videoH, displayedRotation)
        videoBounds = bounds
        if (surfaceView.layoutParams.width != bounds.width || surfaceView.layoutParams.height != bounds.height) {
            surfaceView.layoutParams = FrameLayout.LayoutParams(bounds.width, bounds.height, Gravity.CENTER)
            cursorOverlay.layoutParams = FrameLayout.LayoutParams(bounds.width, bounds.height, Gravity.CENTER)
        }
    }

    override fun surfaceCreated(holder: SurfaceHolder) {
        videoDecoder = HardwareVideoDecoder(
            surface = holder.surface,
            initialRotation = requestedRotation,
            onSizeChanged = { w, h, rotation ->
                mainHandler.post {
                    videoW = w
                    videoH = h
                    displayedRotation = rotation
                    updateVideoAspectLayout()
                }
            },
            onRequestKeyframe = { session?.requestKeyframe() },
            onPresented = { session?.videoPresented() },
            onPreferH264 = { session?.preferH264() },
        )
        if (session == null) startSessionIfNeeded() else session?.requestKeyframe()
        registerNetworkHandover()
    }

    private fun registerNetworkHandover() {
        if (networkCallback != null) return
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
        connectivityManager = cm
        val cb = object : ConnectivityManager.NetworkCallback() {
            private var previous: Network? = null

            override fun onAvailable(network: Network) {
                val old = previous
                previous = network
                // Registration itself reports the current network. Don't restart
                // capture during the initial handshake.
                if (old != null && old != network) mainHandler.post { session?.requestKeyframe() }
            }
        }
        networkCallback = cb
        runCatching { cm.registerDefaultNetworkCallback(cb) }
    }

    override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {}

    override fun surfaceDestroyed(holder: SurfaceHolder) {
        videoDecoder?.release()
        videoDecoder = null
    }

    private fun startSessionIfNeeded() {
        if (session != null) return
        val serverUrl = intent.getStringExtra(EXTRA_SERVER_URL).orEmpty()
        val token = intent.getStringExtra(EXTRA_TOKEN).orEmpty()
        val deviceId = intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty()
        val deviceName = intent.getStringExtra(EXTRA_DEVICE_NAME).orEmpty()
        StreamKeepAliveService.start(this, deviceName)
        val prefs = prefsStore.loadStreamPrefs(deviceId)

        val cfg = Config().apply {
            setServerURL(serverUrl)
            setToken(token)
            setDeviceID(deviceId)
            setDeviceName(deviceName)
            setQuality(prefs.quality)
            setFPSCap(prefs.fpsCap.toLong())
            setChroma444(prefs.chroma444)
            setCodec(HardwareVideoDecoder.resolveBestCodec(prefs.codec))
            setTransportMode(prefs.transportMode)
            setAudioEnabled(prefs.audioEnabled)
            setViewOnly(viewOnly)
            setClipboardEnabled(prefs.clipboardEnabled)
            setABREnabled(prefs.abrEnabled)
        }

        val generation = ++sessionGeneration
        fun postForSession(update: () -> Unit) {
            mainHandler.post { if (generation == sessionGeneration) update() }
        }
        session = Mobilecore.newSession(cfg, object : Listener {
            override fun onVideoFrame(annexB: ByteArray?, codec: String?) {
                if (generation == sessionGeneration && annexB != null && annexB.isNotEmpty()) {
                    videoDecoder?.decodeFrame(annexB, codec ?: "h264")
                }
            }

            override fun onAudioPCM(pcm16LE: ByteArray?) {
                if (generation == sessionGeneration && audioOn) audioPlayer.write(pcm16LE)
            }

            override fun onStatus(status: String?) {
                postForSession {
                    statusText = status.orEmpty()
                    if (statusText.isEmpty()) canReconnect = false
                }
            }

            override fun onError(msg: String?) {
                postForSession {
                    statusText = msgText(R.string.connection_error, msg.orEmpty())
                    canReconnect = true
                }
            }

            override fun onStreamState(quality: String?, fps: Long, bitrateKbps: Long, pipeline: String?) {
                if (!quality.isNullOrBlank()) postForSession { streamQuality = quality }
            }

            override fun onCursorState(locked: Boolean, x: Long, y: Long) {
                remoteCursorLocked = locked
                postForSession {
                    cursorOverlay.visibility = if (viewOnly || locked || touchMode != "trackpad") View.GONE else View.VISIBLE
                }
            }

            override fun onCursorShape(shape: String?) {}

            override fun onClipboard(text: String?) {
                if (text.isNullOrEmpty()) return
                postForSession {
                    if (viewOnly) return@postForSession
                    val cm = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                    cm?.setPrimaryClip(ClipData.newPlainText("XDesk", text))
                }
            }

            override fun onVideoRotation(degrees: Long) {
                postForSession {
                    requestedRotation = VideoBounds.rotation(degrees)
                    videoDecoder?.setRotation(requestedRotation)
                }
            }

            override fun onGamepadRumble(index: Long, large: Long, small: Long) {
                postForSession {
                    if (viewOnly) return@postForSession
                    val amp = (large.coerceIn(0, 255) * 0.7f + small.coerceIn(0, 255) * 0.3f).toInt().coerceIn(0, 255)
                    if (amp > 8) {
                        vibrator?.vibrate(VibrationEffect.createOneShot(60L, amp))
                    }
                }
            }

            override fun onStats(statsLine: String?) {
                postForSession {
                    statsText = statsLine.orEmpty()
                    hudStatsText = runCatching {
                        val snapshot = org.json.JSONObject(session?.metricsJSON(videoW.toLong(), videoH.toLong()).orEmpty())
                        val path = when (snapshot.optString("mode_id")) {
                            "p2p" -> "P2P"
                            "lan" -> "LAN"
                            "turn" -> "TURN"
                            "ws-relay" -> "WS"
                            else -> snapshot.optString("mode")
                        }
                        val rtt = snapshot.optLong("rtt_ms", -1)
                        listOfNotNull(path.takeIf { it.isNotBlank() }, if (rtt >= 0) "${rtt} ms" else null,
                            "${snapshot.optInt("fps")} fps").joinToString(" · ")
                    }.getOrDefault("")
                }
            }

            override fun onDisplay(name: String?) {}

            override fun onDisplays(tabsJSON: String?) {
                val tabs = runCatching {
                    decodeDisplayTabs(tabsJSON, english = messageLocale().language != "zh")
                }.getOrNull() ?: return
                postForSession {
                    val old = displayTabs.find { it.active }?.id
                    val next = tabs.find { it.active }?.id
                    if (old != next) {
                        if (old != null) displayViewports[old] = viewport
                        applyViewportTransform(displayViewports[next] ?: ViewportState())
                    }
                    displayViewports.keys.retainAll(tabs.map { it.id }.toSet())
                    displayTabs = tabs
                    val beforeExtension = pendingWirelessDisplay
                    if (beforeExtension != null && tabs.any { it.active && it.virtual && it.id !in beforeExtension }) {
                        pendingWirelessDisplay = null
                        selectTouchMode("view")
                    }
                }
            }
        })
        session?.start()
    }

    override fun onResume() {
        super.onResume()
        hideSystemBars()
        session?.setHidden(false)
        session?.requestKeyframe()
    }

    override fun onPause() {
        if (::gameKeys.isInitialized) gameKeys.release()
        if (::touchController.isInitialized) touchController.cancelGesture()
        if (::gamepadController.isInitialized) gamepadController.reset()
        releaseLatchedModifiers()
        session?.setHidden(true)
        super.onPause()
    }

    override fun onDestroy() {
        sessionGeneration++
        mainHandler.removeCallbacksAndMessages(null)
        networkCallback?.let { cb -> runCatching { connectivityManager?.unregisterNetworkCallback(cb) } }
        networkCallback = null
        StreamKeepAliveService.stop(this)
        if (::touchController.isInitialized) touchController.cleanup()
        releaseLatchedModifiers()
        session?.close()
        session = null
        videoDecoder?.release()
        videoDecoder = null
        if (::audioPlayer.isInitialized) audioPlayer.release()
        super.onDestroy()
    }

    // Activity's public key callback is inherited through AndroidX Core's restricted
    // compatibility class. Preserve the superclass dispatch for non-gamepad keys.
    @android.annotation.SuppressLint("RestrictedApi")
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (::gamepadController.isInitialized && !viewOnly && gamepadController.handleKeyEvent(event)) return true
        return super.dispatchKeyEvent(event)
    }

    override fun onGenericMotionEvent(event: MotionEvent): Boolean {
        if (::gamepadController.isInitialized && !viewOnly && gamepadController.handleMotionEvent(event)) return true
        return super.onGenericMotionEvent(event)
    }

    private fun selectTouchMode(next: String) {
        if (fixedViewOnly && next != "view") return
        pendingWirelessDisplay = null
        val watching = next == "view"
        if (watching) {
            releaseLatchedModifiers()
            gameKeys.release()
            gameKeys.dismissDialogs()
            cursorOverlay.dismissSizePicker()
            keyboardDialogOpen = false
            virtualMouseOpen = false
        } else if (next != touchMode) {
            touchMode = next
            savePrefs { copy(touchMode = next) }
        }
        if (viewOnly != watching) {
            touchController.cancelGesture()
            gamepadController.reset()
            viewOnly = watching
            gameKeys.visibility = if (viewOnly) View.GONE else View.VISIBLE
            session?.setViewOnly(watching)
        }
        cursorOverlay.visibility = if (!viewOnly && touchMode == "trackpad" && !remoteCursorLocked) View.VISIBLE else View.GONE
    }

    private fun releaseLatchedModifiers() {
        for (vk in latchedMods) {
            session?.sendKey(vk.toLong(), false)
        }
        latchedMods = emptySet()
    }

    private fun haptic(ms: Long) {
        vibrator?.vibrate(VibrationEffect.createOneShot(ms, VibrationEffect.DEFAULT_AMPLITUDE))
    }

    private fun applyViewportTransform(next: ViewportState) {
        cursorOverlay.zoom = next.scale
        viewport = next
        stageContainer.pivotX = 0f
        stageContainer.pivotY = 0f
        stageContainer.scaleX = next.scale
        stageContainer.scaleY = next.scale
        stageContainer.translationX = next.tx
        stageContainer.translationY = next.ty
    }

    private fun tapKey(vk: Int) {
        session?.sendKey(vk.toLong(), true)
        session?.sendKey(vk.toLong(), false)
        if (latchedMods.isNotEmpty()) releaseLatchedModifiers()
    }

    private fun toggleMod(vk: Int) {
        if (latchedMods.contains(vk)) {
            session?.sendKey(vk.toLong(), false)
            latchedMods = latchedMods - vk
        } else {
            session?.sendKey(vk.toLong(), true)
            latchedMods = latchedMods + vk
        }
    }

    private fun typeClipboard() {
        val cm = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        val text = cm?.primaryClip?.getItemAt(0)?.coerceToText(this)?.toString().orEmpty()
        if (text.isEmpty()) {
            Toast.makeText(this, msgText(R.string.phone_clipboard_empty), Toast.LENGTH_SHORT).show()
            return
        }
        session?.sendTypeText(text)
        Toast.makeText(this, msgText(R.string.typing_clipboard_contents), Toast.LENGTH_SHORT).show()
    }
}
