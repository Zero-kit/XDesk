package com.xdesk.mobile.stream

import com.xdesk.mobile.data.AccountPairingHttpError
import com.xdesk.mobile.data.EndpointPairing
import com.xdesk.mobile.data.accountPairingErrorMessage
import com.xdesk.mobile.data.parseApiObject
import com.xdesk.mobile.data.int
import com.xdesk.mobile.data.long
import com.xdesk.mobile.data.string
import com.xdesk.mobile.data.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import androidx.core.content.edit
import androidx.core.view.isVisible
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.content.ClipboardManager
import android.content.Context
import android.content.pm.ActivityInfo
import android.graphics.Color
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.view.Gravity
import android.view.InputDevice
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
import androidx.compose.ui.platform.LocalConfiguration
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import com.xdesk.core.mobilecore.Config
import com.xdesk.core.mobilecore.Listener
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.XDeskApplication
import com.xdesk.mobile.data.StreamPrefs
import com.xdesk.mobile.data.matchingReference
import com.xdesk.mobile.messageLocale
import com.xdesk.mobile.ui.TouchGuideDialog
import com.xdesk.mobile.ui.guidePreferences
import com.xdesk.mobile.ui.isMobileOs
import com.xdesk.mobile.ui.theme.XDeskHudTheme
import kotlinx.coroutines.launch

// Android 16+ ignores app orientation requests on large screens. Multi-window
// orientation always follows the containing window.
internal fun canSetOrientation(api: Int, smallestWidthDp: Int, multiWindow: Boolean): Boolean =
    !multiWindow && (api < 36 || smallestWidthDp < 600)

class StreamActivity : ComponentActivity(), SurfaceHolder.Callback {
    companion object {
        const val EXTRA_SESSION_REF = "session_ref"
        const val EXTRA_DEVICE_ID = "device_id"
        const val EXTRA_DEVICE_NAME = "device_name"
        const val EXTRA_DEVICE_OS = "device_os"
        const val EXTRA_DEVICE_RESOLUTION = "device_resolution"
        const val EXTRA_DEVICE_REFRESH = "device_refresh"
        const val EXTRA_VIEW_ONLY = "view_only"
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private val streamSession = StreamSessionController(mainHandler)
    private lateinit var prefsStore: PrefsStore
    private lateinit var surfaceView: SurfaceView
    private val screenshot = StreamScreenshot(this)
    private lateinit var gameKeys: GameKeyOverlay
    private lateinit var cursorOverlay: CursorOverlayView
    private lateinit var stageContainer: FrameLayout
    private lateinit var touchController: TouchGestureController
    private lateinit var gamepadController: GamepadController
    private lateinit var externalInput: ExternalInput
    private lateinit var streamClipboard: StreamClipboard
    @Volatile private var resumed = false
    private var clipboardAvailable by mutableStateOf(false)

    private val session get() = streamSession.session
    private val videoDecoder get() = streamSession.decoder
    private var vibrator: Vibrator? = null

    private var requestedRotation = 0
    private var displayedRotation = 0
    private var videoBounds = VideoBounds(0, 0, 1, 1)
    private var videoW = 0
    private var videoH = 0
    private var hostCursorLocked = false
    // Effective mode used by touch, physical mice and the virtual mouse.
    private var remoteCursorLocked = false
    private var cursorMode by mutableStateOf("local")
    private var confirmedChroma by mutableStateOf<Boolean?>(null)
    private var deviceOs = ""
    private lateinit var sourceDisplay: SourceDisplay
    private var av1Decoder: Av1Decoder? = null

    private var statusText by mutableStateOf(msgText(R.string.connecting_label))
    private var statsText by mutableStateOf("")
    private var hudStatsText by mutableStateOf("")
    private var shortcutsJSON by mutableStateOf("[]")
    private var showMetrics by mutableStateOf(false)
    private var hudPrefs by mutableStateOf(StreamPrefs())
    private var canReconnect by mutableStateOf(false)
    private var refreshingAccess = false
    private var displayBusy by mutableStateOf(false)
    private var streamQuality by mutableStateOf("balanced")
    private var sourceVideoSpec by mutableStateOf("")
    private var decodedVideoSpec by mutableStateOf("")
    private var fallbackReason by mutableStateOf("")
    private var decodedSize by mutableStateOf("")
    private var toolbarVisible by mutableStateOf(false)
    private var viewOnly by mutableStateOf(false)
    private val canSendInput: Boolean
        get() = !viewOnly && !fixedViewOnly && session != null && !canReconnect && statusText.isEmpty()
    private var fixedViewOnly = false
    private var pendingWirelessDisplay: Set<Long>? = null
    private var touchMode by mutableStateOf("trackpad")
    private var audioOn by mutableStateOf(true)
    private var virtualMouseOpen by mutableStateOf(false)
    private var keyboardDialogOpen by mutableStateOf(false)
    private var latchedMods by mutableStateOf(setOf<Int>())
    private var displayTabs by mutableStateOf<List<DisplayTab>>(emptyList())
    private val displayViewports = mutableMapOf<Long, ViewportState>()
    // Pan the native SurfaceView directly. Only the zoom label in the open
    // drawer needs Compose state, never the high-frequency translation.
    private var viewport = ViewportState()
    private var zoomScale by mutableFloatStateOf(1f)

    private fun activeLogin() =
        prefsStore.loadSession().matchingReference(intent.getStringExtra(EXTRA_SESSION_REF))

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        hideSystemBars()

        prefsStore = PrefsStore(this)
        val authSession = activeLogin()
        if (authSession == null || intent.getStringExtra(EXTRA_DEVICE_ID).isNullOrBlank()) {
            finish()
            return
        }
        (application as XDeskApplication).accountPreferences.bind(authSession)
        // Observe while backgrounded so a keep-alive timeout also releases the
        // session, decoder and audio player through the normal onDestroy path.
        lifecycleScope.launch {
            StreamKeepAliveService.timeouts.collect { finish() }
        }
        val prefs = prefsStore.loadStreamPrefs(intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty())
        hudPrefs = prefs
        touchMode = prefs.touchMode
        deviceOs = intent.getStringExtra(EXTRA_DEVICE_OS).orEmpty()
        sourceDisplay = parseSourceDisplay(
            intent.getStringExtra(EXTRA_DEVICE_RESOLUTION), intent.getIntExtra(EXTRA_DEVICE_REFRESH, 0),
        )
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


        touchController = TouchGestureController(
            postAtTime = { task, at -> mainHandler.postAtTime(task, at) },
            removeCallbacks = { task -> mainHandler.removeCallbacks(task) },
            density = resources.displayMetrics.density,
            getTouchMode = { if (canSendInput) touchMode else "view" },
            isRemoteLocked = { remoteCursorLocked },
            getStageSize = { stageContainer.width.toFloat() to stageContainer.height.toFloat() },
            getVideoBounds = { videoBounds },
            getViewport = { viewport },
            onViewportChange = { applyViewportTransform(it) },
            onCursorUpdate = { nx, ny, dragging, show ->
                cursorOverlay.update(nx, ny, dragging, show && showTouchPointer())
            },
            onMouseAbs = { nx, ny ->
                if (touchMode == "direct") {
                    // A direct tap is also the origin of the next virtual mouse drag.
                    touchController.alignWithMouse(nx, ny)
                    if (virtualMouseOpen) cursorOverlay.update(nx, ny, false, showTouchPointer())
                }
                session?.sendMouseAbs(nx.toDouble(), ny.toDouble())
            },
            onMouseRel = { dx, dy -> session?.sendMouseRel(dx.toLong(), dy.toLong()) },
            onMouseButton = { btn, down, nx, ny -> session?.sendMouseButton(btn.toLong(), down, nx.toDouble(), ny.toDouble()) },
            onMouseButtonRel = { btn, down -> session?.sendMouseButtonRel(btn.toLong(), down) },
            onMouseWheel = { dx, dy -> session?.sendMouseWheelXY(dx.toLong(), dy.toLong()) },
            onThreeFingerTap = { if (toolbarVisible) toolbarVisible = false else showToolbar() },
            onHaptic = { haptic(it) },
        )

        gamepadController = GamepadController(vibrator) { idx, btn, lt, rt, lx, ly, rx, ry ->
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
        cursorOverlay = CursorOverlayView(this).apply { visibility = View.GONE }
        stageContainer.addView(surfaceView, FrameLayout.LayoutParams(-1, -1, Gravity.CENTER))
        stageContainer.addView(cursorOverlay, FrameLayout.LayoutParams(-1, -1, Gravity.CENTER))
        root.addView(stageContainer, FrameLayout.LayoutParams(-1, -1))

        val touchLayer = object : View(this) {
            override fun onPointerCaptureChange(hasCapture: Boolean) {
                super.onPointerCaptureChange(hasCapture)
                externalInput.captureChanged(hasCapture)
            }
        }.apply {
            contentDescription = msgText(R.string.remote_desktop)
            isSoundEffectsEnabled = false
            setOnClickListener { touchController.performPrimaryClick() }
            setOnTouchListener { view, ev ->
                if (ev.isFromSource(InputDevice.SOURCE_MOUSE)) {
                    // Consume even when disabled. Falling through to View's click
                    // handler would turn a suppressed physical click into a tap.
                    externalInput.mouse(ev)
                    true
                } else {
                    if (ev.actionMasked == MotionEvent.ACTION_DOWN && canSendInput) {
                        view.requestUnbufferedDispatch(ev)
                    }
                    touchController.onTouch(ev) { view.performClick() }
                }
            }
        }
        externalInput = ExternalInput(touchLayer, { session }, { videoBounds }, { viewport }, gamepadController::remove) { x, y ->
            touchController.alignWithMouse(x, y)
            if (cursorOverlay.isVisible) cursorOverlay.isVisible = false
        }
        streamClipboard = StreamClipboard(this) { text ->
            if (canSendInput) session?.sendClipboard(text)
        }
        root.addView(touchLayer, FrameLayout.LayoutParams(-1, -1))

        gameKeys = GameKeyOverlay(this, intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty(), authSession.token) { code, down ->
            if (code < 0) session?.sendMouseButtonRel((-code - 1).toLong(), down)
            else session?.sendKey(code.toLong(), down)
        }
        gameKeys.isVisible = false
        root.addView(gameKeys, FrameLayout.LayoutParams(-1, -1))

        val composeHud = ComposeView(this).apply {
            setContent {
                XDeskHudTheme {
                    val controlling = !viewOnly && !toolbarVisible && !keyboardDialogOpen &&
                        statusText.isEmpty() && !gameKeys.editing
                    LaunchedEffect(controlling) { refreshInputAccess() }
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
                    val synced = accountSync.matches(authSession.token)
                    val allowClipboard = synced && preferenceView.loaded &&
                        preferenceView.fields.string("desktop_clipboard_mode") != "off"
                    LaunchedEffect(allowClipboard) {
                        clipboardAvailable = allowClipboard
                        hudPrefs = hudPrefs.copy(clipboardEnabled = prefsStore.loadStreamPrefs().clipboardEnabled)
                        refreshInputAccess()
                    }
                    var dismissed by remember { mutableStateOf(false) }
                    val seen = if (synced) !preferenceView.loaded || preferenceView.fields.boolean("stream_hint_seen")
                        else guidePrefs.getBoolean("stream_hint_seen", false)
                    if (!dismissed && !seen && statusText.isEmpty() && !viewOnly) {
                        TouchGuideDialog {
                            if (synced) accountSync.patch(buildJsonObject { put("stream_hint_seen", true) })
                            else guidePrefs.edit { putBoolean("stream_hint_seen", true) }
                            dismissed = true
                        }
                    }
                    StreamHudOverlay(
                        state = StreamHudState(
                            deviceName = intent.getStringExtra(EXTRA_DEVICE_NAME).orEmpty(),
                            deviceOs = deviceOs,
                            statusText = statusText,
                            statsText = if (!showMetrics || statsText.isBlank()) "" else
                                listOf(statsText, fallbackReason).filter(String::isNotBlank).joinToString("\n"),
                            hudStatsText = if (toolbarVisible) hudStatsText else "",
                            prefs = hudPrefs,
                            canReconnect = canReconnect,
                            capturing = screenshot.busy,
                            displayBusy = displayBusy,
                            streamQuality = streamQuality,
                            sourceVideoSpec = if (!toolbarVisible) "" else {
                                val format = listOfNotNull(
                                    decodedVideoSpec, confirmedChroma?.let { if (it) "4:4:4" else "4:2:0" },
                                    decodedSize, sourceVideoSpec,
                                ).filter(String::isNotEmpty).joinToString(" · ")
                                listOf(format, fallbackReason).filter(String::isNotBlank).joinToString("\n")
                            },
                            chromaChecked = chromaSwitchValue(hudPrefs.chroma444, confirmedChroma),
                            showMetrics = showMetrics,
                            toolbarVisible = toolbarVisible,
                            touchMode = if (viewOnly) "view" else touchMode,
                            fixedViewOnly = fixedViewOnly,
                            zoomScale = if (toolbarVisible) zoomScale else 1f,
                            audioOn = audioOn,
                            canSetOrientation = canSetOrientation(
                                Build.VERSION.SDK_INT, LocalConfiguration.current.smallestScreenWidthDp, isInMultiWindowMode,
                            ),
                            cursorSizePercent = cursorOverlay.sizePercent,
                            keyLayoutName = gameKeys.layoutName,
                            virtualMouseOpen = virtualMouseOpen,
                            keyboardDialogOpen = keyboardDialogOpen,
                            latchedMods = latchedMods,
                            shortcutsJSON = shortcutsJSON,
                            clipboardAvailable = clipboardAvailable,
                            cursorMode = cursorMode,
                            displayTabs = displayTabs,
                        ),
                        actions = StreamHudActions(
                            onReconnect = ::reconnect,
                            onRefreshStream = {
                                val active = session
                                if (active != null && statusText.isEmpty() && !canReconnect) {
                                    toolbarVisible = false
                                    lifecycleScope.launch(Dispatchers.IO) { active.refreshStream() }
                                }
                            },
                            onScreenshot = {
                                val generation = streamSession.decoderGeneration
                                toolbarVisible = false
                                screenshot.capture(surfaceView, videoW, videoH, displayedRotation) {
                                    resumed && !isFinishing && !isDestroyed && streamSession.isDecoderCurrent(generation) &&
                                        statusText.isEmpty() && !canReconnect
                                }
                            },
                            onQuality = { quality ->
                                streamQuality = quality
                                savePrefs { copy(quality = quality) }
                                session?.sendStreamPrefs(quality, 0)
                            },
                            onFpsCap = { fps ->
                                savePrefs { copy(fpsCap = fps) }
                                videoDecoder?.setFrameRate(sourceDisplay.targetFps(fps))
                                // Leave the active ABR quality and its recovery ceiling unchanged.
                                session?.sendStreamPrefs("", fps.toLong())
                            },
                            onToggleChroma = {
                                val next = !hudPrefs.chroma444
                                savePrefs { copy(chroma444 = next) }
                                confirmedChroma = null
                                session?.setChroma444(next)
                            },
                            onFabPosition = { right, ratio -> savePrefs { copy(fabOnRight = right, fabYRatio = ratio) } },
                            onMousePosition = { x, y -> savePrefs { copy(mouseXRatio = x, mouseYRatio = y) } },
                            onDisplayCommand = ::requestDisplayCommand,
                            onSelectTouchMode = ::selectTouchMode,
                            onResetZoom = { applyViewportTransform(ViewportState()) },
                            onToggleMod = { toggleMod(it) },
                            onTapKey = { tapKey(it) },
                            onShortcut = { combo ->
                                val active = session
                                if (active != null && canSendInput) {
                                    releaseLatchedModifiers()
                                    toolbarVisible = false
                                    lifecycleScope.launch(Dispatchers.IO) { active.sendShortcut(combo) }
                                }
                            },
                            onTypeClipboard = { typeClipboard() },
                            onToggleClipboard = {
                                savePrefs { copy(clipboardEnabled = !clipboardEnabled) }
                                refreshInputAccess()
                            },
                            onOpenKeyboard = { if (canSendInput) keyboardDialogOpen = true },
                            onCloseKeyboard = { keyboardDialogOpen = false },
                            onSubmitText = { if (canSendInput) session?.sendTypeText(it) },
                            onToggleVirtualMouse = {
                                virtualMouseOpen = canSendInput && !virtualMouseOpen
                                updateTouchPointer()
                            },
                            onSmartMouseMode = { mode ->
                                if (mode != hudPrefs.smartMouseMode) {
                                    touchController.cancelGesture()
                                    savePrefs { copy(smartMouseMode = mode) }
                                    applyMouseMode()
                                }
                            },
                            onCursorMode = { mode ->
                                val changedRemote = (mode == "remote") != (cursorMode == "remote")
                                applyCursorMode(mode)
                                if (changedRemote) session?.setRemoteCursor(mode == "remote")
                            },
                            onKeyLayout = { toolbarVisible = false; gameKeys.menu() },
                            onCursorSize = { toolbarVisible = false; cursorOverlay.chooseSize() },
                            onSelectDisplay = { id ->
                                if (session?.selectDisplay(id) != true) {
                                    Toast.makeText(this@StreamActivity, msgText(R.string.display_switch_failed), Toast.LENGTH_SHORT).show()
                                }
                            },
                            onToggleOrientation = { landscape ->
                                if (applyOrientation(landscape)) savePrefs { copy(landscape = landscape) }
                            },
                            onToggleAudio = {
                                audioOn = !audioOn
                                savePrefs { copy(audioEnabled = audioOn) }
                                session?.setAudio(audioOn)
                                if (audioOn) streamSession.startAudio() else streamSession.writeAudio(null)
                            },
                            onToggleMetrics = { showMetrics = !showMetrics },
                            onShowToolbar = ::showToolbar,
                            onHideToolbar = { toolbarVisible = false },
                            onDisconnect = { finish() },
                            onVirtualMouseDrag = { dx, dy ->
                                if (remoteCursorLocked) {
                                    touchController.moveRelative(dx, dy)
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
                        ),
                    )
                    if (canSendInput) {
                        if (!toolbarVisible) gameKeys.EditorBar()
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
        if (deviceId.isEmpty() || activeLogin() == null) return
        val previous = prefsStore.loadStreamPrefs(deviceId)
        // Keep the session snapshot stable when other devices update account defaults.
        hudPrefs = hudPrefs.update()
        val next = previous.update()
        prefsStore.saveDeviceStreamPrefs(deviceId, previous, next)
        val defaults = prefsStore.loadStreamPrefs()
        prefsStore.saveStreamPrefs(defaults, next.copy(
            quality = defaults.quality, fpsCap = defaults.fpsCap,
            chroma444 = defaults.chroma444, touchMode = defaults.touchMode,
            smartMouseMode = defaults.smartMouseMode,
        ))
    }

    private fun applyOrientation(landscape: Boolean): Boolean {
        if (!canSetOrientation(Build.VERSION.SDK_INT, resources.configuration.smallestScreenWidthDp, isInMultiWindowMode)) return false
        requestedOrientation = if (landscape) ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
            else ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT
        return true
    }

    private fun refreshHudStats(includeToolbar: Boolean = true) {
        val snapshot = runCatching {
            parseApiObject(session?.metricsJSON(videoW.toLong(), videoH.toLong()).orEmpty())
        }.getOrNull()
        fallbackReason = snapshot?.string("fallback_reason").orEmpty()
        if (!includeToolbar) return
        shortcutsJSON = if (viewOnly) "[]" else session?.shortcutsJSON() ?: "[]"
        hudStatsText = if (snapshot == null) "" else {
            val path = when (snapshot.string("mode_id")) {
                "p2p" -> "P2P"
                "lan" -> "LAN"
                "turn" -> "TURN"
                "ws-relay" -> "WS"
                else -> snapshot.string("mode")
            }
            val rtt = snapshot.long("rtt_ms") ?: -1
            listOfNotNull(path.takeIf { it.isNotBlank() }, if (rtt >= 0) "${rtt} ms" else null,
                "${snapshot.int("fps")} fps").joinToString(" · ")
        }
    }

    private fun showToolbar() {
        externalInput.enabled = false
        gamepadController.reset()
        gameKeys.release()
        touchController.cancelGesture()
        refreshHudStats()
        toolbarVisible = true
    }

    private fun reconnect() {
        if (refreshingAccess) return
        val login = activeLogin() ?: return finish()
        val deviceId = intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty()
        externalInput.enabled = false
        externalInput.locked = false
        externalInput.cursorShape(null)
        streamClipboard.enabled = false
        gameKeys.release()
        touchController.cancelGesture()
        gamepadController.reset()
        releaseLatchedModifiers()
        streamSession.closeSession()
        streamSession.releaseDecoder()
        displayBusy = false
        displayTabs = emptyList()
        displayViewports.clear()
        applyViewportTransform(ViewportState())
        hostCursorLocked = false
        remoteCursorLocked = false
        confirmedChroma = null
        pendingWirelessDisplay = null
        canReconnect = false
        statusText = msgText(R.string.connecting_label)
        statsText = ""
        sourceVideoSpec = ""
        decodedVideoSpec = ""
        fallbackReason = ""
        decodedSize = ""
        hudStatsText = ""
        shortcutsJSON = "[]"
        streamSession.writeAudio(null)
        // A restarted screen share uses a new key. Surface recreation must
        // not reopen the previous session while we're waiting for approval.
        refreshingAccess = true
        lifecycleScope.launch {
            try {
                EndpointPairing.authorize(this@StreamActivity, (application as XDeskApplication).api, login, deviceId)
            } catch (cancelled: CancellationException) {
                if (activeLogin() == null) finish()
                throw cancelled
            } catch (error: Exception) {
                ensureActive()
                if (activeLogin() != login) return@launch finish()
                statusText = msgText(accountPairingErrorMessage(error))
                canReconnect = true
                if (error is AccountPairingHttpError && error.status == 401) {
                    Toast.makeText(this@StreamActivity, statusText, Toast.LENGTH_LONG).show()
                    finish()
                }
                return@launch
            } finally {
                refreshingAccess = false
            }
            if (isFinishing || !surfaceView.holder.surface.isValid) return@launch
            if (videoDecoder == null) surfaceCreated(surfaceView.holder) else startSessionIfNeeded()
        }
    }

    private fun requestDisplayCommand(command: String, id: Long, mode: WirelessDisplayMode?) {
        val current = session ?: return
        if (displayBusy || viewOnly || statusText.isNotEmpty() || canReconnect) return
        if (!DisplayAccess(deviceOs, !fixedViewOnly, displayTabs).allows(command, id)) return
        if (!current.changeWirelessDisplay(command, id, (mode?.width ?: 0).toLong(),
                (mode?.height ?: 0).toLong(), (mode?.hz ?: 0).toLong())) {
            Toast.makeText(this, msgText(R.string.display_command_failed), Toast.LENGTH_SHORT).show()
            return
        }
        if (command == "display.extend") pendingWirelessDisplay = displayTabs.map { it.id }.toSet()
        displayBusy = true
        val deadline = android.os.SystemClock.uptimeMillis() + 16_000L
        val check = object : Runnable {
            override fun run() {
                if (session !== current) return
                displayBusy = current.displayOperationPending()
                if (displayBusy && android.os.SystemClock.uptimeMillis() < deadline) {
                    mainHandler.postDelayed(this, 150)
                    return
                }
                if (displayBusy) {
                    displayBusy = false
                    Toast.makeText(this@StreamActivity, msgText(R.string.display_command_failed), Toast.LENGTH_SHORT).show()
                }
                pendingWirelessDisplay = null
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
        val generation = streamSession.beginDecoder()
        decodedVideoSpec = ""
        decodedSize = ""
        av1Decoder = hardwareVideoCodecs.av1Decoder(sourceDisplay)
        streamSession.decoder = HardwareVideoDecoder(
            surface = holder.surface,
            initialRotation = requestedRotation,
            onSizeChanged = { w, h, rotation ->
                mainHandler.post {
                    if (!streamSession.isDecoderCurrent(generation)) return@post
                    videoW = w
                    videoH = h
                    decodedSize = "${w}×$h"
                    displayedRotation = rotation
                    updateVideoAspectLayout()
                }
            },
            onRequestKeyframe = { if (resumed) session?.requestKeyframe() },
            onPresented = { routeId, dropped, lateAv1 -> session?.videoPresented(routeId, dropped, lateAv1) },
            onDecoderFailed = { routeId -> session?.videoDecoderFailed(routeId) ?: true },
            fixedSource = fixedViewOnly,
            onOutputChanged = { output ->
                mainHandler.post { if (streamSession.isDecoderCurrent(generation)) decodedVideoSpec = output }
            },
            onIncompatibleSource = { codec ->
                mainHandler.post {
                    if (!streamSession.isDecoderCurrent(generation)) return@post
                    // A shared screen uses one encoder for all viewers. Do not
                    // keep receiving a format this device cannot play.
                    streamSession.closeSession()
                    statusText = msgText(R.string.shared_codec_unsupported, codec)
                    canReconnect = true
                    refreshInputAccess()
                }
            },
        )
        videoDecoder?.setSource(sourceDisplay, av1Decoder, hudPrefs.fpsCap)
        if (session == null) startSessionIfNeeded() else if (resumed) session?.requestKeyframe()
        streamSession.watchNetwork(this) { resumed }
    }

    override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {}

    override fun surfaceDestroyed(holder: SurfaceHolder) {
        streamSession.releaseDecoder()
    }

    private fun startSessionIfNeeded() {
        if (session != null || refreshingAccess || canReconnect) return
        val login = activeLogin() ?: return finish()
        val deviceId = intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty()
        val deviceName = intent.getStringExtra(EXTRA_DEVICE_NAME).orEmpty()
        // Resolve against the current login on every reconnect. Activity intents
        // and saved state only identify the device and session.
        val pairing = runCatching { EndpointPairing.remote(this, login, deviceId) }.getOrNull()
        if (pairing == null) {
            Toast.makeText(this, msgText(R.string.pairing_required), Toast.LENGTH_LONG).show()
            return finish()
        }
        StreamKeepAliveService.start(this, deviceName)
        val prefs = prefsStore.loadStreamPrefs(deviceId)
        hudPrefs = prefs
        streamQuality = prefs.quality
        touchMode = prefs.touchMode
        applyMouseMode()
        audioOn = prefs.audioEnabled
        if (audioOn) streamSession.startAudio()

        val video = hardwareVideoCodecs.request(
            prefs.codec, prefs.hdr10, surfaceView.display.supportsHdr10(),
            fixedViewOnly,
        )
        val cfg = Config().apply {
            setServerURL(login.serverUrl)
            setToken(login.token)
            setEndpointKey(pairing)
            setDeviceID(deviceId)
            setDeviceName(deviceName)
            setDeviceOS(deviceOs)
            setQuality(prefs.quality)
            setFPSCap(prefs.fpsCap.toLong())
            setChroma444(prefs.chroma444)
            setCodec(video.codec)
            setAV1(video.av1)
            setDisableHEVC(video.disableHevc)
            setAV1MaxFPS((av1Decoder?.maxFps ?: 0).toLong())
            setDeviceRefresh(sourceDisplay.refresh.toLong())
            setAV1Unavailable(!fixedViewOnly && prefs.codec == "av1" && !video.av1)
            setHDR10Unavailable(!fixedViewOnly && prefs.hdr10 && !video.hdr10 &&
                (prefs.codec == "auto" || prefs.codec == "h265"))
            setHDR10(video.hdr10)
            setTransportMode(prefs.transportMode)
            setAudioEnabled(prefs.audioEnabled)
            setViewOnly(viewOnly)
            setClipboardEnabled(clipboardAvailable && prefs.clipboardEnabled &&
                resumed && hasWindowFocus() && !viewOnly)
            setABREnabled(prefs.abrEnabled)
            setVideoLimitKbps(prefs.videoLimitKbps.toLong())
        }

        val generation = streamSession.beginSession()
        fun postForSession(update: () -> Unit) {
            mainHandler.post { if (streamSession.isSessionCurrent(generation)) update() }
        }
        streamSession.open(cfg, object : Listener {
            override fun onVideoFrame(data: ByteArray?, codec: String?, av1Key: Boolean, hdr10: Boolean, routeId: Long) {
                if (streamSession.isSessionCurrent(generation) && data != null && data.isNotEmpty()) {
                    streamSession.decode(data, codec ?: "h264", av1Key, hdr10, routeId)
                }
            }

            override fun onAudioPCM(pcm16LE: ByteArray?) {
                if (streamSession.isSessionCurrent(generation) && resumed && audioOn) streamSession.writeAudio(pcm16LE)
            }

            override fun onStatus(status: String?) {
                postForSession {
                    statusText = status.orEmpty()
                    if (statusText.isEmpty()) canReconnect = false
                    refreshInputAccess()
                    if (toolbarVisible && canSendInput) refreshHudStats()
                }
            }

            override fun onNotice(message: String?) {
                if (message.isNullOrBlank()) return
                postForSession {
                    if (resumed && !isFinishing) Toast.makeText(this@StreamActivity, message, Toast.LENGTH_SHORT).show()
                }
            }

            override fun onError(msg: String?) {
                postForSession {
                    statusText = msgText(R.string.connection_error, msg.orEmpty())
                    canReconnect = true
                    refreshInputAccess()
                }
            }

            override fun onStreamState(quality: String?, fps: Long, bitrateKbps: Long, pipeline: String?) {
                postForSession {
                    if (!quality.isNullOrBlank()) streamQuality = quality
                    if (pipeline.isNullOrBlank()) confirmedChroma = null
                    if (fps in 2L..144L) videoDecoder?.setFrameRate(sourceDisplay.targetFps(fps.toInt()))
                    sourceVideoSpec = if (fixedViewOnly && fps > 0 && bitrateKbps > 0)
                        "$fps FPS · $bitrateKbps kbps" else ""
                }
            }

            override fun onChroma444(requested: Boolean, active: Boolean) {
                postForSession {
                    if (requested == hudPrefs.chroma444 && !fixedViewOnly) {
                        confirmedChroma = active
                        // Downgrade this session only. Other hosts may support 4:4:4.
                        if (active != requested) hudPrefs = hudPrefs.copy(chroma444 = active)
                    }
                }
            }

            override fun onRemoteCursorUnavailable() {
                // The viewer already stopped requesting cursor composition.
                postForSession { applyCursorMode(cursorModeAfterRemoteFailure(cursorMode)) }
            }

            override fun onCursorState(locked: Boolean, x: Long, y: Long) {
                postForSession {
                    hostCursorLocked = locked
                    if (hudPrefs.smartMouseMode == "auto" && !viewOnly) applyMouseMode(x, y)
                }
            }

            override fun onCursorShape(shape: String?) {
                postForSession { externalInput.cursorShape(shape) }
            }

            override fun onClipboard(text: String?) {
                if (text.isNullOrEmpty()) return
                postForSession { streamClipboard.receive(text) }
            }

            override fun onVideoRotation(degrees: Long) {
                postForSession {
                    requestedRotation = VideoBounds.rotation(degrees)
                    videoDecoder?.setRotation(requestedRotation)
                }
            }

            override fun onGamepadRumble(index: Long, large: Long, small: Long) {
                postForSession {
                    if (index in 0L..3L && externalInput.enabled && !viewOnly) {
                        gamepadController.rumble(index.toInt(), large.toInt(), small.toInt())
                    }
                }
            }

            override fun onStats(statsLine: String?) {
                postForSession {
                    statsText = statsLine.orEmpty()
                    if (toolbarVisible || showMetrics) refreshHudStats(includeToolbar = toolbarVisible)
                }
            }

            override fun onDisplays(tabsJSON: String?) {
                val tabs = runCatching {
                    decodeDisplayTabs(tabsJSON, english = messageLocale().language != "zh")
                }.getOrNull() ?: return
                postForSession {
                    val old = displayTabs.find { it.active }?.id
                    val active = tabs.find { it.active }
                    val next = active?.id
                    if (active != null && active.width > 0 && active.height > 0) {
                        updateSourceDisplay(SourceDisplay(active.width, active.height, active.hz))
                    }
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
        if (cursorMode == "remote" && !fixedViewOnly) session?.setRemoteCursor(true)
        session?.start()
        if (!resumed) session?.setHidden(true)
        refreshInputAccess()
    }

    private fun updateSourceDisplay(display: SourceDisplay) {
        if (display == sourceDisplay) return
        sourceDisplay = display
        av1Decoder = hardwareVideoCodecs.av1Decoder(display)
        videoDecoder?.setSource(display, av1Decoder, hudPrefs.fpsCap)
        if (fixedViewOnly || hudPrefs.codec != "auto") return
        val current = session ?: return
        val maxFps = av1Decoder?.maxFps ?: return
        current.setAV1Display(maxFps.toLong(), display.refresh.toLong())
    }

    private fun refreshInputAccess() {
        if (!::externalInput.isInitialized || !::gameKeys.isInitialized) return
        val controlling = canSendInput
        if (!controlling) {
            // Reconnect resets the host's keyboard state. Drop local latches and pending IME edits too.
            releaseLatchedModifiers()
            keyboardDialogOpen = false
            virtualMouseOpen = false
            shortcutsJSON = "[]"
            if (gameKeys.isVisible) {
                gameKeys.release()
                touchController.cancelGesture()
                gameKeys.dismissDialogs()
                cursorOverlay.dismissSizePicker()
            }
        }
        gameKeys.isVisible = controlling
        val active = resumed && hasWindowFocus() && controlling
        externalInput.enabled = active && !toolbarVisible && !keyboardDialogOpen && !gameKeys.editing
        if (!externalInput.enabled) gamepadController.reset()
        val syncing = active && clipboardAvailable && hudPrefs.clipboardEnabled
        if (syncing != streamClipboard.enabled) {
            streamClipboard.enabled = syncing
            session?.setClipboardEnabled(syncing)
        }
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        refreshInputAccess()
    }

    override fun onResume() {
        super.onResume()
        if (activeLogin() == null) return finish()
        hideSystemBars()
        resumed = true
        hudPrefs = hudPrefs.copy(clipboardEnabled = prefsStore.loadStreamPrefs().clipboardEnabled)
        refreshInputAccess()
        session?.setHidden(false)
        session?.requestKeyframe()
    }

    override fun onPause() {
        resumed = false
        refreshInputAccess()
        if (::gameKeys.isInitialized) gameKeys.release()
        if (::touchController.isInitialized) touchController.cancelGesture()
        if (::gamepadController.isInitialized) gamepadController.reset()
        releaseLatchedModifiers()
        session?.setHidden(true)
        streamSession.writeAudio(null)
        super.onPause()
    }

    override fun onDestroy() {
        StreamKeepAliveService.stop(this)
        if (::gamepadController.isInitialized) gamepadController.reset()
        if (::externalInput.isInitialized) externalInput.close()
        if (::streamClipboard.isInitialized) streamClipboard.enabled = false
        if (::touchController.isInitialized) touchController.cleanup()
        releaseLatchedModifiers()
        streamSession.close()
        mainHandler.removeCallbacksAndMessages(null)
        super.onDestroy()
    }

    // Activity's public key callback is inherited through AndroidX Core's restricted
    // compatibility class. Preserve the superclass dispatch for non-gamepad keys.
    @android.annotation.SuppressLint("RestrictedApi")
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (::externalInput.isInitialized && externalInput.enabled && gamepadController.handleKeyEvent(event)) return true
        if (::externalInput.isInitialized && !viewOnly && externalInput.key(event)) return true
        return super.dispatchKeyEvent(event)
    }

    override fun onGenericMotionEvent(event: MotionEvent): Boolean {
        if (::externalInput.isInitialized && externalInput.enabled && gamepadController.handleMotionEvent(event)) return true
        return super.onGenericMotionEvent(event)
    }

    private fun selectTouchMode(next: String) {
        if (fixedViewOnly && next != "view") return
        pendingWirelessDisplay = null
        val watching = next == "view"
        if (!watching && next != touchMode) {
            touchController.cancelGesture()
            touchMode = next
            savePrefs { copy(touchMode = next) }
        }
        if (viewOnly != watching) {
            touchController.cancelGesture()
            gamepadController.reset()
            viewOnly = watching
            refreshInputAccess()
            session?.setViewOnly(watching)
            if (toolbarVisible) refreshHudStats()
        }
        applyMouseMode()
    }

    private fun showTouchPointer() = !viewOnly && !remoteCursorLocked &&
        usesTouchPointer(touchMode, virtualMouseOpen, cursorMode)

    private fun applyCursorMode(mode: String) {
        if (mode == cursorMode) return
        cursorMode = mode
        externalInput.localCursor = mode == "local"
        updateTouchPointer()
    }

    private fun updateTouchPointer() {
        cursorOverlay.update(touchController.cursorNx, touchController.cursorNy, false, showTouchPointer())
    }

    private fun applyMouseMode(x: Long = -1L, y: Long = -1L) {
        remoteCursorLocked = !viewOnly && useRelativeMouse(hudPrefs.smartMouseMode, hostCursorLocked)
        externalInput.locked = remoteCursorLocked
        touchController.onRemoteCursorState(remoteCursorLocked, x, y)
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
        if (viewport == next) return
        if (viewport.scale != next.scale) {
            cursorOverlay.zoom = next.scale
            zoomScale = next.scale
        }
        viewport = next
        stageContainer.pivotX = 0f
        stageContainer.pivotY = 0f
        stageContainer.scaleX = next.scale
        stageContainer.scaleY = next.scale
        stageContainer.translationX = next.tx
        stageContainer.translationY = next.ty
    }

    private fun tapKey(vk: Int) {
        if (!canSendInput) return
        session?.sendKey(vk.toLong(), true)
        session?.sendKey(vk.toLong(), false)
        if (latchedMods.isNotEmpty()) releaseLatchedModifiers()
    }

    private fun toggleMod(vk: Int) {
        if (!canSendInput) return
        if (latchedMods.contains(vk)) {
            session?.sendKey(vk.toLong(), false)
            latchedMods = latchedMods - vk
        } else {
            session?.sendKey(vk.toLong(), true)
            latchedMods = latchedMods + vk
        }
    }

    private fun typeClipboard() {
        if (!canSendInput) return
        val cm = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        val text = cm?.primaryClip?.getItemAt(0)?.coerceToText(this)?.toString().orEmpty()
        if (text.isEmpty()) {
            Toast.makeText(this, msgText(R.string.phone_clipboard_empty), Toast.LENGTH_SHORT).show()
            return
        }
        val sent = session?.sendTypeText(text) == true
        Toast.makeText(this, msgText(if (sent) R.string.typing_clipboard_contents else R.string.paste_failed), Toast.LENGTH_SHORT).show()
    }
}
