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
import com.xdesk.mobile.ui.theme.XDeskTheme
import kotlin.math.roundToInt

class StreamActivity : ComponentActivity(), SurfaceHolder.Callback {
    companion object {
        const val EXTRA_SERVER_URL = "server_url"
        const val EXTRA_TOKEN = "token"
        const val EXTRA_DEVICE_ID = "device_id"
        const val EXTRA_DEVICE_NAME = "device_name"
        const val EXTRA_DEVICE_OS = "device_os"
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

    private var videoW = 0
    private var videoH = 0
    private var remoteCursorLocked = false
    private var deviceOs = ""

    private var statusText by mutableStateOf(msgText(R.string.connecting_label))
    private var statsText by mutableStateOf("")
    private var showMetrics by mutableStateOf(false)
    private var toolbarVisible by mutableStateOf(false)
    private var touchMode by mutableStateOf("trackpad")
    private var audioOn by mutableStateOf(true)
    private var isPortrait by mutableStateOf(false)
    private var virtualMouseOpen by mutableStateOf(false)
    private var keyboardDialogOpen by mutableStateOf(false)
    private var latchedMods by mutableStateOf(setOf<Int>())
    private var viewport by mutableStateOf(ViewportState())

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        hideSystemBars()

        prefsStore = PrefsStore(this)
        val prefs = prefsStore.loadStreamPrefs()
        touchMode = prefs.touchMode
        audioOn = prefs.audioEnabled
        deviceOs = intent.getStringExtra(EXTRA_DEVICE_OS).orEmpty()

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
            getTouchMode = { touchMode },
            isRemoteLocked = { remoteCursorLocked },
            getStageSize = { stageContainer.width.toFloat() to stageContainer.height.toFloat() },
            screenToVideoNorm = { x, y -> screenToVideoNorm(x, y) },
            getViewport = { viewport },
            onViewportChange = { applyViewportTransform(it) },
            onCursorUpdate = { nx, ny, dragging, show -> cursorOverlay.update(nx, ny, dragging, show) },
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
        cursorOverlay = CursorOverlayView(this)
        stageContainer.addView(surfaceView, FrameLayout.LayoutParams(-1, -1, Gravity.CENTER))
        stageContainer.addView(cursorOverlay, FrameLayout.LayoutParams(-1, -1, Gravity.CENTER))
        root.addView(stageContainer, FrameLayout.LayoutParams(-1, -1))

        val touchLayer = View(this).apply {
            setOnTouchListener { _, ev -> touchController.onTouch(ev) }
        }
        root.addView(touchLayer, FrameLayout.LayoutParams(-1, -1))

        gameKeys = GameKeyOverlay(this, intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty()) { code, down ->
            if (code < 0) session?.sendMouseButtonRel((-code - 1).toLong(), down)
            else session?.sendKey(code.toLong(), down)
        }
        root.addView(gameKeys, FrameLayout.LayoutParams(-1, -1))

        val composeHud = ComposeView(this).apply {
            setContent {
                XDeskTheme(themeMode = prefsStore.getThemeMode()) {
                    StreamHudOverlay(
                        deviceName = intent.getStringExtra(EXTRA_DEVICE_NAME).orEmpty(),
                        deviceOs = deviceOs,
                        statusText = statusText,
                        statsText = statsText,
                        showMetrics = showMetrics,
                        toolbarVisible = toolbarVisible,
                        touchMode = touchMode,
                        zoomScale = viewport.scale,
                        audioOn = audioOn,
                        isPortrait = isPortrait,
                        virtualMouseOpen = virtualMouseOpen,
                        keyboardDialogOpen = keyboardDialogOpen,
                        latchedMods = latchedMods,
                        onToggleTouchMode = {
                            val next = if (touchMode == "trackpad") "direct" else "trackpad"
                            touchMode = next
                            prefsStore.saveStreamPrefs(prefsStore.loadStreamPrefs().copy(touchMode = next))
                            cursorOverlay.visibility = if (next == "trackpad" && !remoteCursorLocked) View.VISIBLE else View.GONE
                            val tip = when {
                                next == "direct" && remoteCursorLocked -> msgText(R.string.direct_touch_locked)
                                next == "direct" -> msgText(R.string.direct_touch_enabled)
                                else -> msgText(R.string.trackpad_enabled)
                            }
                            Toast.makeText(this@StreamActivity, tip, Toast.LENGTH_SHORT).show()
                        },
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
                        onExtend = {
                            toolbarVisible = false
                            session?.sendShortcut("xdesk.extend.${root.width}.${root.height}")
                        },
                        onCycleDisplay = {
                            val ok = session?.cycleDisplay() ?: false
                            if (!ok) Toast.makeText(this@StreamActivity, msgText(R.string.only_one_display_available), Toast.LENGTH_SHORT).show()
                        },
                        onToggleOrientation = {
                            isPortrait = !isPortrait
                            requestedOrientation = if (isPortrait) {
                                ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT
                            } else {
                                ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
                            }
                        },
                        onToggleAudio = {
                            audioOn = !audioOn
                            session?.setAudio(audioOn)
                            if (audioOn) audioPlayer.start() else audioPlayer.write(null)
                        },
                        onToggleMetrics = { showMetrics = !showMetrics },
                        onShowToolbar = { gameKeys.release(); toolbarVisible = true },
                        onHideToolbar = { toolbarVisible = false },
                        onDisconnect = { finish() },
                        onVirtualMouseDrag = { dx, dy ->
                            val w = surfaceView.width.coerceAtLeast(1).toFloat()
                            val h = surfaceView.height.coerceAtLeast(1).toFloat()
                            touchController.cursorNx = (touchController.cursorNx + dx * 1.15f / (w * viewport.scale)).coerceIn(0f, 1f)
                            touchController.cursorNy = (touchController.cursorNy + dy * 1.15f / (h * viewport.scale)).coerceIn(0f, 1f)
                            cursorOverlay.update(touchController.cursorNx, touchController.cursorNy, false, !remoteCursorLocked)
                            if (remoteCursorLocked) {
                                session?.sendMouseRel(dx.roundToInt().toLong(), dy.roundToInt().toLong())
                            } else {
                                session?.sendMouseAbs(touchController.cursorNx.toDouble(), touchController.cursorNy.toDouble())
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
                }
            }
        }
        root.addView(composeHud, FrameLayout.LayoutParams(-1, -1, Gravity.FILL))
        setContentView(root)
    }

    private fun hideSystemBars() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        val ctrl = WindowInsetsControllerCompat(window, window.decorView)
        ctrl.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        ctrl.hide(WindowInsetsCompat.Type.systemBars())
    }

    /**
     * Fit SurfaceView & CursorOverlayView to the exact video aspect ratio inside the stage
     * so 16:9 PC desktops never stretch on 20:9 full-screen phones.
     */
    private fun updateVideoAspectLayout() {
        val sw = stageContainer.width
        val sh = stageContainer.height
        if (sw <= 0 || sh <= 0 || videoW <= 0 || videoH <= 0) return

        val stageRatio = sw.toFloat() / sh.toFloat()
        val videoRatio = videoW.toFloat() / videoH.toFloat()
        val targetW: Int
        val targetH: Int
        if (videoRatio > stageRatio) {
            targetW = sw
            targetH = (sw / videoRatio).roundToInt().coerceIn(1, sh)
        } else {
            targetH = sh
            targetW = (sh * videoRatio).roundToInt().coerceIn(1, sw)
        }
        if (surfaceView.layoutParams.width != targetW || surfaceView.layoutParams.height != targetH) {
            surfaceView.layoutParams = FrameLayout.LayoutParams(targetW, targetH, Gravity.CENTER)
            cursorOverlay.layoutParams = FrameLayout.LayoutParams(targetW, targetH, Gravity.CENTER)
        }
    }

    private fun screenToVideoNorm(x: Float, y: Float): Pair<Float, Float> {
        val ux = (x - viewport.tx) / viewport.scale
        val uy = (y - viewport.ty) / viewport.scale
        val left = surfaceView.left.toFloat()
        val top = surfaceView.top.toFloat()
        val w = surfaceView.width.coerceAtLeast(1).toFloat()
        val h = surfaceView.height.coerceAtLeast(1).toFloat()
        return ((ux - left) / w).coerceIn(0f, 1f) to ((uy - top) / h).coerceIn(0f, 1f)
    }

    override fun surfaceCreated(holder: SurfaceHolder) {
        videoDecoder = HardwareVideoDecoder(
            surface = holder.surface,
            onSizeChanged = { w, h ->
                videoW = w
                videoH = h
                mainHandler.post { updateVideoAspectLayout() }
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
        val prefs = prefsStore.loadStreamPrefs()

        val cfg = Config().apply {
            setServerURL(serverUrl)
            setToken(token)
            setDeviceID(deviceId)
            setDeviceName(deviceName)
            setQuality(prefs.quality)
            setFPSCap(prefs.fpsCap.toLong())
            setCodec(HardwareVideoDecoder.resolveBestCodec(prefs.codec))
            setTransportMode(prefs.transportMode)
            setAudioEnabled(prefs.audioEnabled)
            setClipboardEnabled(prefs.clipboardEnabled)
            setABREnabled(prefs.abrEnabled)
        }

        session = Mobilecore.newSession(cfg, object : Listener {
            override fun onVideoFrame(annexB: ByteArray?, codec: String?) {
                if (annexB != null && annexB.isNotEmpty()) {
                    videoDecoder?.decodeFrame(annexB, codec ?: "h264")
                }
            }

            override fun onAudioPCM(pcm16LE: ByteArray?) {
                if (audioOn) audioPlayer.write(pcm16LE)
            }

            override fun onStatus(status: String?) {
                mainHandler.post { statusText = status.orEmpty() }
            }

            override fun onError(msg: String?) {
                mainHandler.post {
                    statusText = msgText(R.string.connection_error, msg.orEmpty())
                    Toast.makeText(this@StreamActivity, statusText, Toast.LENGTH_SHORT).show()
                }
            }

            override fun onStreamState(quality: String?, fps: Long, bitrateKbps: Long, pipeline: String?) {
                // The stream preferences may arrive before video or be reset
                // on disconnect. Only the presentation callback clears status.
            }

            override fun onCursorState(locked: Boolean, x: Long, y: Long) {
                remoteCursorLocked = locked
                mainHandler.post {
                    cursorOverlay.visibility = if (locked || touchMode != "trackpad") View.GONE else View.VISIBLE
                }
            }

            override fun onCursorShape(shape: String?) {}

            override fun onClipboard(text: String?) {
                if (text.isNullOrEmpty()) return
                mainHandler.post {
                    val cm = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                    cm?.setPrimaryClip(ClipData.newPlainText("XDesk", text))
                }
            }

            override fun onVideoRotation(degrees: Long) {}

            override fun onGamepadRumble(index: Long, large: Long, small: Long) {
                val amp = (large.coerceIn(0, 255) * 0.7f + small.coerceIn(0, 255) * 0.3f).toInt().coerceIn(0, 255)
                if (amp > 8) {
                    vibrator?.vibrate(VibrationEffect.createOneShot(60L, amp))
                }
            }

            override fun onStats(statsLine: String?) {
                mainHandler.post { statsText = statsLine.orEmpty() }
            }

            override fun onDisplay(name: String?) {}
        })
        session?.start()
    }

    override fun onResume() {
        super.onResume()
        hideSystemBars()
        session?.requestKeyframe()
    }

    override fun onPause() {
        gameKeys.release()
        releaseLatchedModifiers()
        super.onPause()
    }

    override fun onDestroy() {
        networkCallback?.let { cb -> runCatching { connectivityManager?.unregisterNetworkCallback(cb) } }
        networkCallback = null
        StreamKeepAliveService.stop(this)
        touchController.cleanup()
        releaseLatchedModifiers()
        session?.close()
        session = null
        videoDecoder?.release()
        videoDecoder = null
        audioPlayer.release()
        super.onDestroy()
    }

    // Activity's public key callback is inherited through AndroidX Core's restricted
    // compatibility class. Preserve the superclass dispatch for non-gamepad keys.
    @android.annotation.SuppressLint("RestrictedApi")
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (gamepadController.handleKeyEvent(event)) return true
        return super.dispatchKeyEvent(event)
    }

    override fun onGenericMotionEvent(event: MotionEvent): Boolean {
        if (gamepadController.handleMotionEvent(event)) return true
        return super.onGenericMotionEvent(event)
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
