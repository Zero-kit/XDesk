package com.xdesk.mobile.data

import com.xdesk.mobile.stream.VIDEO_LIMITS_KBPS
import org.junit.Assert.assertEquals
import org.junit.Test

class StreamPrefsTest {
    @Test
    fun mouseModeUsesTheAccountDefaultUnlessOverridden() {
        assertEquals("auto", StreamPrefs().smartMouseMode)
        assertEquals("relative", "".mouseModeOr("relative"))
        assertEquals("absolute", "invalid".mouseModeOr("absolute"))
        for (value in listOf("auto", "absolute", "relative")) assertEquals(value, value.mouseModeOr("absolute"))
    }

    @Test
    fun supportsAllSharedVideoLimitsAndDefaultsToTheQualityPreset() {
        assertEquals(0, StreamPrefs().videoLimitKbps)
        assertEquals(60, StreamPrefs().fpsCap)
        for (limit in VIDEO_LIMITS_KBPS) assertEquals(limit, canonicalVideoLimitKbps(limit))
        for (unsupported in listOf(-1, 0, 1, Int.MAX_VALUE)) assertEquals(0, canonicalVideoLimitKbps(unsupported))
    }

    @Test
    fun supportsCurrentPresetsAndDefaultsForUnknownValues() {
        assertEquals("balanced", canonicalStreamQuality("low"))
        assertEquals("balanced", canonicalStreamQuality("high"))
        for (value in listOf("eco", "balanced", "original")) {
            assertEquals(value, canonicalStreamQuality(value))
        }
        assertEquals("balanced", canonicalStreamQuality(null))
        assertEquals("balanced", canonicalStreamQuality("invalid"))
    }
}
