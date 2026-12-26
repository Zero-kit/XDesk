package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class VideoCodecsTest {
    private val hevc = "video/hevc"
    private val capable = VideoCodecs(
        mapOf(AV1_MIME to "av1-dec", hevc to "hevc-dec"),
        mapOf(AV1_MIME to "av1-enc", hevc to "hevc-enc"), "main10-dec",
    )

    @Test fun sharingAndViewingUseSeparateHardwareCapabilities() {
        val asymmetric = capable.copy(encoders = mapOf(hevc to "hevc-enc"))
        assertTrue("av1" in asymmetric.options(share = false))
        assertFalse("av1" in asymmetric.options(share = true))
        assertEquals(listOf("h265", "h264"), asymmetric.encoderChoices("av1"))
        assertEquals(listOf("av1", "h265", "h264"), capable.encoderChoices("av1"))
        assertEquals(listOf("h264"), capable.encoderChoices("h264"))
        assertEquals("av1", asymmetric.request("av1", false, false, false, "auto", false).codec)
        val avcOnly = VideoCodecs().request("av1", true, true, false, "auto", false)
        assertEquals(VideoRequest("h264", av1 = false, hdr10 = false), avcOnly)
    }

    @Test fun hdrNeedsBothHardwareCapabilitiesAndCompatibleTransport() {
        fun request(caps: VideoCodecs = capable, pref: String = "auto", display: Boolean = true,
                    chroma: Boolean = false, mode: String = "auto", fixed: Boolean = false) =
            caps.request(pref, true, display, chroma, mode, fixed)
        assertEquals(VideoRequest("h265", av1 = true, hdr10 = true), request())
        assertTrue(request(mode = "ws-relay").hdr10)
        assertFalse(request(display = false).hdr10)
        assertFalse(request(caps = capable.copy(main10Decoder = null)).hdr10)
        assertFalse(request(pref = "av1").hdr10)
        assertFalse(request(pref = "h264").hdr10)
        assertFalse(request(chroma = true).hdr10)
        assertFalse(request(mode = "turn").hdr10)
        assertFalse(request(fixed = true).hdr10)
    }

    @Test fun chromaSwitchWaitsForActiveEncoderAndCanBeCancelled() {
        assertNull(chromaSwitchValue(requested = true, confirmed = null))
        assertEquals(true, chromaSwitchValue(requested = true, confirmed = true))
        assertEquals(false, chromaSwitchValue(requested = true, confirmed = false))
        assertEquals(false, chromaSwitchValue(requested = false, confirmed = null))
        assertEquals(false, chromaSwitchValue(requested = false, confirmed = true))
    }

    @Test fun actualHdrLabelRequiresStreamAndDecoderConfirmation() {
        assertEquals("H.265 · HDR10", outputVideoLabel(hevc, true, true, true))
        assertEquals("H.265 · SDR", outputVideoLabel(hevc, false, true, true))
        assertEquals("H.265", outputVideoLabel(hevc, true, false, true))
        assertEquals("H.265", outputVideoLabel(hevc, true, true, false))
        assertEquals("AV1 · SDR", outputVideoLabel(videoMime("AV1"), false, false, false))
    }
}
