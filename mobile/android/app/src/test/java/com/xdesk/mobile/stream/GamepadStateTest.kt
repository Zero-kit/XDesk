package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Test

class GamepadStateTest {
    private val reports = mutableListOf<List<Int>>()
    private val pad = GamepadState(2) { i, buttons, lt, rt, lx, ly, rx, ry ->
        reports += listOf(i, buttons, lt, rt, lx, ly, rx, ry)
    }

    @Test fun stickIdleNoiseRespectsTheDeviceFlatRangeAndSendsOneRelease() {
        for (x in listOf(.01f, -.03f, .04f, -.1f, .02f, -.01f)) {
            pad.axes(centeredStick(x, .04f), 0f, 0f, 0f, 0f, 0f, 0f, 0f)
        }
        assertEquals(listOf(-3276, 0), reports.map { it[4] })
        assertEquals(.001f, centeredStick(.001f, 0f))
        assertEquals(.15f, centeredStick(.15f, 1f))
    }

    @Test fun integratesHatAndButtonsWithoutDuplicatingTheSameDirection() {
        pad.button(0x1000, true)
        pad.axes(0f, 0f, 0f, 0f, 0f, 0f, -1f, -1f)
        pad.button(1, true)
        pad.button(1, true)
        pad.axes(0f, 0f, 0f, 0f, 0f, 0f, 0f, 0f)
        pad.button(1, false)
        assertEquals(listOf(0x1000, 0x1005, 0x1001, 0x1000), reports.map { it[1] })
    }

    @Test fun preservesDigitalTriggerWhileMovingAndReleasesOnFocusLoss() {
        pad.digitalTrigger(true, true)
        repeat(50) { pad.axes(1f, -1f, -1f, 1f, 0f, .5f, 0f, 0f) }
        assertEquals(2, reports.size)
        assertEquals(listOf(2, 0, 255, 127, 32767, 32767, -32767, -32767), reports.last())
        pad.digitalTrigger(true, false)
        assertEquals(127, reports.last()[3])
        pad.reset()
        pad.reset()
        assertEquals(4, reports.size)
        assertEquals(listOf(2, 0, 0, 0, 0, 0, 0, 0), reports.last())
    }

    @Test fun resetReleasesButtonOnlyReports() {
        pad.button(0x8000, true)
        pad.reset()
        assertEquals(listOf(0x8000, 0), reports.map { it[1] })
    }

    @Test fun rumbleStopsOnZeroAndReleasesOnlyTheLastSharedMotor() {
        val events = mutableListOf<Pair<String, Int>>()
        val feedback = GamepadRumble<String> { motor, amplitude -> events.add(motor to amplitude) }
        feedback.update(0, 200, 100, "pad")
        feedback.update(1, 100, 100, "phone")
        feedback.update(0, 0, 0, "pad")
        feedback.update(2, 60, 60, "phone")
        feedback.stop(1)
        feedback.stop(2)
        feedback.stop(2)
        assertEquals(listOf("pad" to 170, "phone" to 100, "pad" to 0, "phone" to 60, "phone" to 0), events)
    }
}
