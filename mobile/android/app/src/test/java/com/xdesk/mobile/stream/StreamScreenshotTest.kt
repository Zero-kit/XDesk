package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class StreamScreenshotTest {
    @Test fun capturePreservesAspectAndOrientationWithoutUpscaling() {
        assertNull(screenshotSize(0, 0, 0))
        assertEquals(640 to 480, screenshotSize(640, 480, 180))
        assertEquals(1080 to 1920, screenshotSize(1920, 1080, 90))
        assertEquals(3840 to 2160, screenshotSize(4320, 7680, 270))
        assertEquals(3840 to 1080, screenshotSize(7680, 2160, 0))
    }
}
