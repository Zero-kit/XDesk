package com.xdesk.mobile.stream

import android.os.Handler
import android.os.SystemClock
import android.view.MotionEvent
import kotlin.math.abs
import kotlin.math.hypot
import kotlin.math.roundToInt
import kotlin.math.truncate

/**
 * Decoupled mobile touch gesture state machine supporting:
 * - Trackpad mode with non-linear acceleration, double-tap-drag, 2-finger scroll & 1x-4x pinch zoom
 * - Direct touch mode mapped accurately to the aspect-fitted video rect
 * - Automatic 3D camera handoff when remote enters CURSOR_LOCKED
 * - 3-finger tap to toggle HUD bar
 */
class TouchGestureController(
    private val mainHandler: Handler,
    private val density: Float = 1f,
    private val getTouchMode: () -> String,
    private val isRemoteLocked: () -> Boolean,
    private val getStageSize: () -> Pair<Float, Float>,
    private val getVideoBounds: () -> VideoBounds,
    private val getViewport: () -> ViewportState,
    private val onViewportChange: (ViewportState) -> Unit,
    private val onCursorUpdate: (nx: Float, ny: Float, dragging: Boolean, show: Boolean) -> Unit,
    private val onMouseAbs: (nx: Float, ny: Float) -> Unit,
    private val onMouseRel: (dx: Int, dy: Int) -> Unit,
    private val onMouseButton: (btn: Int, down: Boolean, nx: Float, ny: Float) -> Unit,
    private val onMouseButtonRel: (btn: Int, down: Boolean) -> Unit,
    private val onMouseWheel: (dx: Int, dy: Int) -> Unit,
    private val onThreeFingerTap: () -> Unit,
    private val onHaptic: (ms: Long) -> Unit,
) {
    private fun screenToVideoNorm(x: Float, y: Float) = getVideoBounds().normalize(x, y, getViewport())

    fun moveCursor(dx: Float, dy: Float) {
        val vp = getViewport()
        val bounds = getVideoBounds()
        cursorNx = (cursorNx + dx / (bounds.width * vp.scale)).coerceIn(0f, 1f)
        cursorNy = (cursorNy + dy / (bounds.height * vp.scale)).coerceIn(0f, 1f)
        onCursorUpdate(cursorNx, cursorNy, cursorDragging, true)
        onMouseAbs(cursorNx, cursorNy)

        if (vp.scale > 1.01f) {
            val (stageW, stageH) = getStageSize()
            val panned = TouchMath.computeAutoPan(
                vp, bounds.left + cursorNx * bounds.width, bounds.top + cursorNy * bounds.height,
                stageW, stageH,
            )
            if (panned != vp) onViewportChange(panned)
        }
    }

    private val directDragSlop = (10f * density).coerceAtLeast(10f)
    private val trackpadMoveSlop = (5f * density).coerceAtLeast(5f)
    private val lockedMoveSlop = (4f * density).coerceAtLeast(4f)
    private enum class Mode { NONE, PENDING, MOVE, DRAG, SCROLL, PINCH, LONG_PRESS, THREE_FINGER }

    var cursorNx = 0.5f
    var cursorNy = 0.5f
    private var cursorDragging = false

    private var mode = Mode.NONE
    private var startX = 0f
    private var startY = 0f
    private var lastX = 0f
    private var lastY = 0f
    private var lastMoveAt = 0L
    private var startAt = 0L
    private var maxFingers = 0
    private var scrollAccumX = 0f
    private var scrollAccumY = 0f
    private var pinchStartDist = 0f
    private var pinchStartScale = 1f
    private var lastTapAt = 0L
    private var tapDragArmed = false

    private val longPressRunnable = Runnable {
        if (mode == Mode.PENDING && !isRemoteLocked()) {
            mode = Mode.LONG_PRESS
            val (nx, ny) = if (getTouchMode() == "trackpad") cursorNx to cursorNy else screenToVideoNorm(startX, startY)
            onMouseButton(2, true, nx, ny)
            onMouseButton(2, false, nx, ny)
            onHaptic(15L)
        }
    }

    fun cleanup() {
        mainHandler.removeCallbacks(longPressRunnable)
    }

    fun cancelGesture() {
        cleanup()
        cursorDragging = false
        tapDragArmed = false
        lastTapAt = 0L
        pinchStartDist = 0f
        mode = Mode.NONE
    }

    fun onTouch(ev: MotionEvent): Boolean {
        val now = SystemClock.uptimeMillis()
        val viewOnly = getTouchMode() == "view"
        when (ev.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                mainHandler.removeCallbacks(longPressRunnable)
                mode = Mode.PENDING
                startX = ev.x
                startY = ev.y
                lastX = ev.x
                lastY = ev.y
                lastMoveAt = now
                startAt = now
                maxFingers = 1
                scrollAccumX = 0f
                scrollAccumY = 0f
                tapDragArmed = getTouchMode() == "trackpad" && !isRemoteLocked() && (now - lastTapAt) <= 300L

                if (getTouchMode() == "direct" && !isRemoteLocked()) {
                    val (nx, ny) = screenToVideoNorm(ev.x, ev.y)
                    onMouseAbs(nx, ny)
                }
                if (!viewOnly) mainHandler.postDelayed(longPressRunnable, 420L)
                return true
            }

            MotionEvent.ACTION_POINTER_DOWN -> {
                mainHandler.removeCallbacks(longPressRunnable)
                maxFingers = maxOf(maxFingers, ev.pointerCount)
                if (ev.pointerCount >= 3) {
                    if (mode == Mode.DRAG) {
                        onMouseButton(0, false, cursorNx, cursorNy)
                        cursorDragging = false
                        onCursorUpdate(cursorNx, cursorNy, false, false)
                    }
                    mode = Mode.THREE_FINGER
                } else if (ev.pointerCount == 2) {
                    val mx = (ev.getX(0) + ev.getX(1)) / 2f
                    val my = (ev.getY(0) + ev.getY(1)) / 2f
                    startX = mx
                    startY = my
                    lastX = mx
                    lastY = my
                    pinchStartDist = hypot((ev.getX(0) - ev.getX(1)).toDouble(), (ev.getY(0) - ev.getY(1)).toDouble()).toFloat()
                    pinchStartScale = getViewport().scale
                    mode = if (viewOnly) Mode.PINCH else Mode.PENDING
                }
                return true
            }

            MotionEvent.ACTION_MOVE -> {
                if (ev.pointerCount >= 3 || mode == Mode.THREE_FINGER) return true
                val dt = (now - lastMoveAt).coerceAtLeast(4L).toFloat()
                val (stageW, stageH) = getStageSize()

                if (ev.pointerCount == 2) {
                    mainHandler.removeCallbacks(longPressRunnable)
                    val mx = (ev.getX(0) + ev.getX(1)) / 2f
                    val my = (ev.getY(0) + ev.getY(1)) / 2f
                    val dx = mx - lastX
                    val dy = my - lastY
                    lastX = mx
                    lastY = my
                    lastMoveAt = now
                    val curDist = hypot((ev.getX(0) - ev.getX(1)).toDouble(), (ev.getY(0) - ev.getY(1)).toDouble()).toFloat()

                    if (mode == Mode.PENDING) {
                        if (abs(curDist - pinchStartDist) >= 18f) mode = Mode.PINCH
                        else if (hypot((mx - startX).toDouble(), (my - startY).toDouble()) >= 12.0) mode = Mode.SCROLL
                    }
                    if (mode == Mode.PINCH && pinchStartDist > 0f) {
                        val next = TouchMath.zoomAround(
                            getViewport(),
                            pinchStartScale * (curDist / pinchStartDist),
                            mx, my, dx, dy,
                            stageW, stageH,
                        )
                        onViewportChange(next)
                    } else if (mode == Mode.SCROLL) {
                        scrollAccumX += dx
                        scrollAccumY += dy
                        val step = 12f
                        var wy = 0
                        var wx = 0
                        if (abs(scrollAccumY) >= step) {
                            val s = truncate(scrollAccumY / step).toInt()
                            scrollAccumY -= s * step
                            wy = s * 80
                        }
                        if (abs(scrollAccumX) >= step) {
                            val s = truncate(scrollAccumX / step).toInt()
                            scrollAccumX -= s * step
                            wx = -s * 80
                        }
                        if (wx != 0 || wy != 0) onMouseWheel(wx, wy)
                    }
                    return true
                }

                if (viewOnly) return true
                val rawDx = ev.x - lastX
                val rawDy = ev.y - lastY
                lastX = ev.x
                lastY = ev.y
                lastMoveAt = now

                if (isRemoteLocked()) {
                    if (mode == Mode.PENDING && hypot((ev.x - startX).toDouble(), (ev.y - startY).toDouble()) >= lockedMoveSlop) {
                        mainHandler.removeCallbacks(longPressRunnable)
                        mode = Mode.MOVE
                    }
                    if (mode == Mode.MOVE) {
                        val (adx, ady) = TouchMath.applyTrackpadAcceleration(rawDx, rawDy, dt, 1.15f)
                        onMouseRel(adx.roundToInt(), ady.roundToInt())
                    }
                    return true
                }

                if (getTouchMode() == "direct") {
                    if (mode == Mode.PENDING && hypot((ev.x - startX).toDouble(), (ev.y - startY).toDouble()) >= directDragSlop) {
                        mainHandler.removeCallbacks(longPressRunnable)
                        mode = Mode.DRAG
                        val (snx, sny) = screenToVideoNorm(startX, startY)
                        onMouseButton(0, true, snx, sny)
                    }
                    if (mode == Mode.DRAG) {
                        val (nx, ny) = screenToVideoNorm(ev.x, ev.y)
                        onMouseAbs(nx, ny)
                    }
                    return true
                }

                // Trackpad mode
                if (mode == Mode.PENDING && hypot((ev.x - startX).toDouble(), (ev.y - startY).toDouble()) >= trackpadMoveSlop) {
                    mainHandler.removeCallbacks(longPressRunnable)
                    if (tapDragArmed) {
                        mode = Mode.DRAG
                        cursorDragging = true
                        onMouseButton(0, true, cursorNx, cursorNy)
                        onHaptic(10L)
                    } else {
                        mode = Mode.MOVE
                    }
                }
                if (mode == Mode.MOVE || mode == Mode.DRAG) {
                    val (adx, ady) = TouchMath.applyTrackpadAcceleration(rawDx, rawDy, dt, 1f)
                    moveCursor(adx, ady)
                }
                return true
            }

            MotionEvent.ACTION_POINTER_UP -> {
                if (mode == Mode.PINCH && ev.pointerCount <= 2) {
                    mode = Mode.LONG_PRESS
                }
                return true
            }

            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                mainHandler.removeCallbacks(longPressRunnable)
                val elapsed = now - startAt
                if (mode == Mode.THREE_FINGER && elapsed <= 350L) {
                    onThreeFingerTap()
                    onHaptic(10L)
                } else if (mode == Mode.DRAG) {
                    val (nx, ny) = if (getTouchMode() == "trackpad") cursorNx to cursorNy else screenToVideoNorm(lastX, lastY)
                    onMouseButton(0, false, nx, ny)
                    cursorDragging = false
                    if (getTouchMode() == "trackpad") onCursorUpdate(cursorNx, cursorNy, false, true)
                } else if (!viewOnly && mode == Mode.PENDING && ev.actionMasked == MotionEvent.ACTION_UP) {
                    val btn = if (maxFingers >= 2) 2 else 0
                    if (isRemoteLocked()) {
                        onMouseButtonRel(btn, true)
                        onMouseButtonRel(btn, false)
                    } else {
                        val (nx, ny) = if (getTouchMode() == "trackpad") cursorNx to cursorNy else screenToVideoNorm(startX, startY)
                        onMouseButton(btn, true, nx, ny)
                        onMouseButton(btn, false, nx, ny)
                        if (btn == 0 && getTouchMode() == "trackpad") lastTapAt = now
                    }
                    if (btn == 2) onHaptic(12L)
                }
                mode = Mode.NONE
                maxFingers = 0
                tapDragArmed = false
                return true
            }
        }
        return false
    }
}
