package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Test

class VideoBoundsTest {
    @Test fun rotationControlRequiresAWindowThatAcceptsOrientationRequests() {
        assertEquals(true, canSetOrientation(35, 720, false))
        assertEquals(true, canSetOrientation(37, 599, false))
        assertEquals(false, canSetOrientation(36, 600, false))
        assertEquals(false, canSetOrientation(37, 720, false))
        assertEquals(false, canSetOrientation(34, 360, true))
    }

    @Test fun remoteCursorUsesDisplayCoordinatesWithoutRotatingTwice() {
        assertEquals(0f to 1f, TouchMath.remoteCursor(0, 65535))
        assertEquals(1f to 0f, TouchMath.remoteCursor(65535, 0))
        assertEquals(1f / 3f to 2f / 3f, TouchMath.remoteCursor(21845, 43690))
        assertEquals(null, TouchMath.remoteCursor(-1, 0))
        assertEquals(null, TouchMath.remoteCursor(0, 65536))
        assertEquals(null, TouchMath.remoteCursor(-1, -1))
    }

    @Test fun slowFpsMotionPreservesSubpixelsWithoutInflatingBatchedEvents() {
        val x = MotionRemainder()
        val gain = TouchMath.trackpadGain(.25f, 0f, 4f, 1.15f)
        val total = (1..100).sumOf { x.take(.25f * gain) }
        assertEquals((25f * gain).toInt(), total)
        assertEquals(gain, TouchMath.trackpadGain(.5f, 0f, 8f, 1.15f), .0001f)
        assertEquals(0f, TouchMath.trackpadGain(0f, 0f, 0f), 0f)
    }

    @Test fun pinchKeepsTheOriginalContentUnderTheMovingCentroid() {
        val zoomed = TouchMath.zoomAround(ViewportState(), 2f, 300f, 400f, 50f, -35f, 1200f, 900f)
        assertEquals(350f, 300f * zoomed.scale + zoomed.tx, .0001f)
        assertEquals(365f, 400f * zoomed.scale + zoomed.ty, .0001f)
    }

    @Test fun normalizesAnglesLikeWeb() {
        assertEquals(270, VideoBounds.rotation(-90))
        assertEquals(90, VideoBounds.rotation(450))
        assertEquals(0, VideoBounds.rotation(45))
        assertEquals(0, VideoBounds.rotation(360))
    }

    @Test fun portraitCaptureFitsLandscapeWithSideBars() {
        for (angle in listOf(90, 270)) {
            val bounds = VideoBounds.fit(2400, 1080, 1080, 1920, angle)
            assertEquals(VideoBounds(240, 0, 1920, 1080), bounds)
            assertEquals(0.25f to 0.75f, bounds.normalize(720f, 810f, ViewportState()))
            assertEquals(0f to 0f, bounds.normalize(20f, 0f, ViewportState()))
            assertEquals(1f to 1f, bounds.normalize(2399f, 1080f, ViewportState()))
        }
    }

    @Test fun halfTurnPreservesLogicalInputAndAspect() {
        for (angle in listOf(0, 180)) {
            val bounds = VideoBounds.fit(1600, 1200, 1920, 1080, angle)
            assertEquals(VideoBounds(0, 150, 1600, 900), bounds)
            assertEquals(0f to 1f, bounds.normalize(0f, 1050f, ViewportState()))
        }
    }

    @Test fun touchReversesZoomAndPanAfterRotation() {
        val bounds = VideoBounds.fit(1000, 1600, 1000, 1600, 90)
        assertEquals(VideoBounds(0, 487, 1000, 625), bounds)
        val vp = ViewportState(2f, -200f, -600f)
        assertEquals(0.25f to 0.5f, bounds.normalize(300f, 999f, vp))
    }
}
