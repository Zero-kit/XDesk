package com.xdesk.mobile.stream

import android.view.MotionEvent
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TouchGestureControllerTest {
    private var locked = false
    private var mode = "trackpad"
    private var clicks = 0
    private var longPress: Runnable? = null
    private val buttons = mutableListOf<Triple<Int, Boolean, Float>>()
    private val relative = mutableListOf<Pair<Int, Int>>()
    private val wheel = mutableListOf<Pair<Int, Int>>()
    private val positions = mutableListOf<Float>()
    private val controller = TouchGestureController(
        postAtTime = { task, _ -> longPress = task },
        removeCallbacks = { longPress = null },
        getTouchMode = { mode },
        isRemoteLocked = { locked },
        getStageSize = { 1000f to 500f },
        getVideoBounds = { VideoBounds(0, 0, 1000, 500) },
        getViewport = { ViewportState() },
        onViewportChange = {},
        onCursorUpdate = { _, _, _, _ -> },
        onMouseAbs = { x, _ -> positions += x },
        onMouseRel = { x, y -> relative += x to y },
        onMouseButton = { button, down, x, _ -> buttons += Triple(button, down, x) },
        onMouseButtonRel = { button, down -> buttons += Triple(button, down, -1f) },
        onMouseWheel = { x, y -> wheel += x to y },
        onThreeFingerTap = {},
        onHaptic = {},
    )

    private fun send(action: Int, ms: Long, x: Float, fingers: Int = 1) {
        controller.dispatch(action, ms, fingers, x, 100f, x + 100f, 100f) {
            clicks++
            controller.performPrimaryClick()
        }
    }

    @Test fun underSlopSamplesRetainDistanceAndTimeUntilThreshold() {
        send(MotionEvent.ACTION_DOWN, 1000, 100f)
        send(MotionEvent.ACTION_MOVE, 1012, 104f)
        assertTrue(positions.isEmpty())
        send(MotionEvent.ACTION_MOVE, 1020, 106f)
        send(MotionEvent.ACTION_UP, 1021, 106f)
        assertEquals(1, positions.size)
        assertEquals(.5f + 6f * TouchMath.trackpadGain(6f, 0f, 20f) / 1000f, positions.single(), .000001f)
        assertEquals(0, clicks)
    }

    @Test fun fastLockedFlickWithoutMoveDoesNotFireAButton() {
        locked = true
        send(MotionEvent.ACTION_DOWN, 1000, 100f)
        send(MotionEvent.ACTION_UP, 1010, 110f)
        assertEquals(listOf((10 * TouchMath.trackpadGain(10f, 0f, 10f, 1.15f)).toInt() to 0), relative)
        assertEquals(0, clicks)
        assertTrue(buttons.isEmpty())
    }

    @Test fun dragUsesLiftPositionAndCancelNeverAppliesExtraMotion() {
        mode = "direct"
        send(MotionEvent.ACTION_DOWN, 1000, 100f)
        send(MotionEvent.ACTION_MOVE, 1010, 120f)
        send(MotionEvent.ACTION_UP, 1020, 130f)
        assertEquals(listOf(.1f, .12f, .13f), positions)
        assertEquals(listOf(Triple(0, true, .1f), Triple(0, false, .13f)), buttons)
        send(MotionEvent.ACTION_DOWN, 1300, 100f)
        send(MotionEvent.ACTION_MOVE, 1310, 120f)
        send(MotionEvent.ACTION_CANCEL, 1320, 900f)
        send(MotionEvent.ACTION_UP, 1330, 900f)
        assertEquals(.12f, positions.last())
        assertEquals(Triple(0, false, .12f), buttons.last())
        assertEquals(4, buttons.size)
    }

    @Test fun scrollIncludesPendingAndLastCentroidButIgnoresRemainingFingerJump() {
        send(MotionEvent.ACTION_DOWN, 1000, 100f)
        send(MotionEvent.ACTION_POINTER_DOWN, 1001, 100f, 2)
        send(MotionEvent.ACTION_MOVE, 1005, 110f, 2)
        send(MotionEvent.ACTION_MOVE, 1010, 112f, 2)
        send(MotionEvent.ACTION_POINTER_UP, 1020, 124f, 2)
        send(MotionEvent.ACTION_UP, 1030, 400f)
        assertEquals(listOf(-80 to 0, -80 to 0), wheel)
        assertTrue(positions.isEmpty() && buttons.isEmpty())
    }

    @Test fun tapsAndDoubleTapDragRemainDistinct() {
        send(MotionEvent.ACTION_DOWN, 1000, 100f)
        send(MotionEvent.ACTION_UP, 1005, 102f)
        send(MotionEvent.ACTION_DOWN, 1100, 100f)
        send(MotionEvent.ACTION_UP, 1110, 120f)
        assertEquals(1, clicks)
        assertEquals(listOf(true, false, true, false), buttons.map { it.second })
        assertEquals(positions.single(), buttons.last().third)
    }

    @Test fun pendingLongPressCannotClickAfterInputAccessIsLost() {
        send(MotionEvent.ACTION_DOWN, 1000, 100f)
        mode = "view"
        checkNotNull(longPress).run()
        send(MotionEvent.ACTION_UP, 1600, 100f)
        assertTrue(buttons.isEmpty())
    }
}
