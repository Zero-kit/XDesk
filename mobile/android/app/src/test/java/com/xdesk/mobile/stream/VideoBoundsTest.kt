package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Test

class VideoBoundsTest {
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
