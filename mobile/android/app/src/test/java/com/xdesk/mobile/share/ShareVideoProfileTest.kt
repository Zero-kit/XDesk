package com.xdesk.mobile.share

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ShareVideoProfileTest {
    @Test fun rotationPreservesTheSelectedLimitAndAlignment() {
        for (profile in ShareVideoProfile.entries) {
            val (width, height) = profile.encodedSize(1080, 2400)
            assertEquals(profile.maxEdge, height)
            assertEquals(0, width % 16)
            assertEquals(height to width, profile.encodedSize(2400, 1080))
            assertEquals(640 to 480, profile.encodedSize(640, 480))
        }
    }

    @Test fun consentAndEncoderUseTheSameProfile() {
        val request = ScreenShareRequest("session", "phone", "h265", shareAudio = true, quality = "original")
        val profile = ShareVideoProfile.resolve(request.authorized(35, granted = false).quality)
        assertEquals(60, profile.fps)
        assertEquals(6000, profile.bitrateKbps("h265"))
        assertTrue(profile.bitrateKbps("av1") < profile.bitrateKbps("h264"))
        assertEquals(ShareVideoProfile.Balanced, ShareVideoProfile.resolve(null))
        assertEquals(3000, ShareVideoProfile.Balanced.bitrateKbps("h265"))
        assertEquals(1500, ShareVideoProfile.Saver.bitrateKbps("av1"))
    }
}
