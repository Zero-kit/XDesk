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

    @Test fun sourceSizeSelectsTheDecoderThatCanSustainHighRefresh() {
        val codecs = capable.copy(av1Rates = mapOf(
            "older" to { width, _ -> if (width > 1920) -1 else 60 },
            "faster" to { width, height -> if (width > 1920 || height > 1080) 60 else 144 },
        ))
        val hd = parseSourceDisplay("1920x1080", 120)
        assertEquals(Av1Decoder("faster", 144), codecs.av1Decoder(hd))
        assertEquals(120, hd.targetFps(144))
        assertEquals(30, hd.targetFps(30))
        val uhd = parseSourceDisplay("3840 × 2160", 60)
        assertEquals(Av1Decoder("faster", 60), codecs.av1Decoder(uhd))
        assertEquals(60, uhd.targetFps(120))
        val unknown = parseSourceDisplay(null, 0)
        assertEquals(144, unknown.targetFps(144))
        assertEquals(Av1Decoder("av1-dec", 0), codecs.av1Decoder(unknown))
        assertNull(VideoCodecs().av1Decoder(hd))
        val limited = capable.copy(av1Rates = mapOf("old" to { _, _ -> -1 }))
        assertEquals(-1, limited.av1Decoder(uhd)?.maxFps)
    }

    @Test fun realTimeDecoderLimitsCombineVendorAndMeasuredRates() {
        assertEquals(144, av1RateLimit(144, 0, null))
        assertEquals(60, av1RateLimit(144, 60, null))
        assertEquals(120, av1RateLimit(144, 120, 85.0))
        assertEquals(120, av1RateLimit(144, 60, 119.9))
        assertEquals(120, av1RateLimit(120, 144, 150.0))
        assertEquals(60, av1RateLimit(144, 0, 59.94))
        assertEquals(-1, av1RateLimit(0, 120, 120.0))
    }

    @Test fun sharingAndViewingUseSeparateHardwareCapabilities() {
        val asymmetric = capable.copy(encoders = mapOf(hevc to "hevc-enc"))
        assertTrue("av1" in asymmetric.options(share = false))
        assertFalse("av1" in asymmetric.options(share = true))
        assertEquals(listOf("h265", "h264"), asymmetric.encoderChoices("av1"))
        assertEquals(listOf("av1", "h265", "h264"), capable.encoderChoices("av1"))
        assertEquals(listOf("h264"), capable.encoderChoices("h264"))
        assertEquals("av1", asymmetric.request("av1", false, false, false).codec)
        val avcOnly = VideoCodecs().request("av1", true, true, false)
        assertEquals(VideoRequest("h264", av1 = false, hdr10 = false, disableHevc = true), avcOnly)
        val noHevc = VideoCodecs(decoders = mapOf(AV1_MIME to "av1-dec"))
        assertEquals(VideoRequest("auto", av1 = true, hdr10 = false, disableHevc = true),
            noHevc.request("auto", true, true, false))
        assertFalse(noHevc.request("auto", false, false, true).disableHevc)
    }

    @Test fun hdrPreferenceKeepsAutoAndRequiresBothHardwareCapabilities() {
        fun request(caps: VideoCodecs = capable, pref: String = "auto", display: Boolean = true,
                    fixed: Boolean = false) =
            caps.request(pref, true, display, fixed)
        assertEquals(VideoRequest("auto", av1 = true, hdr10 = true), request())
        assertEquals(VideoRequest("h265", av1 = true, hdr10 = true), request(pref = "h265"))
        assertFalse(request(display = false).hdr10)
        assertFalse(request(caps = capable.copy(main10Decoder = null)).hdr10)
        assertFalse(request(pref = "av1").hdr10)
        assertFalse(request(pref = "h264").hdr10)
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
