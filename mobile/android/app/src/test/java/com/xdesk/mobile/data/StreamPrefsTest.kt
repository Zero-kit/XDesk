package com.xdesk.mobile.data

import org.junit.Assert.assertEquals
import org.junit.Test

class StreamPrefsTest {
    @Test
    fun migratesOldQualityValuesWithoutChangingCurrentPresets() {
        assertEquals("eco", canonicalStreamQuality("low"))
        assertEquals("original", canonicalStreamQuality("high"))
        for (value in listOf("eco", "balanced", "original")) {
            assertEquals(value, canonicalStreamQuality(value))
        }
        assertEquals("balanced", canonicalStreamQuality(null))
        assertEquals("balanced", canonicalStreamQuality("invalid"))
    }
}
