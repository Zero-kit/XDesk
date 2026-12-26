package com.xdesk.mobile.share

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ScreenShareRequestTest {
    private val request = ScreenShareRequest("session", "device", "auto", shareAudio = true)

    @Test fun sharingReflectsActualRecordingEvenWhenThePreferenceIsOn() {
        val idle = ScreenShareState()
        assertTrue(idle.audioChecked(preference = true))
        val silent = idle.copy(sharing = true)
        assertFalse(silent.audioChecked(preference = true))
        assertTrue(silent.copy(audioActive = true).audioChecked(preference = false))
    }

    @Test fun audioOffOrPreAndroid10NeverRequestsOrEnablesAudio() {
        for (granted in listOf(false, true)) {
            val disabled = request.copy(shareAudio = false)
            assertFalse(disabled.needsAudioPermission(35, granted))
            assertFalse(disabled.authorized(35, granted).shareAudio)
            assertFalse(request.needsAudioPermission(28, granted))
            assertFalse(request.authorized(28, granted).shareAudio)
        }
    }

    @Test fun android10AndAboveAskOnceAndRespectTheAnswer() {
        for (sdk in listOf(29, 35)) {
            assertTrue(request.needsAudioPermission(sdk, granted = false))
            assertFalse(request.needsAudioPermission(sdk, granted = true))
            assertTrue(request.authorized(sdk, granted = true).shareAudio)
            val silent = request.authorized(sdk, granted = false)
            assertFalse(silent.shareAudio)
            assertFalse(silent.needsAudioPermission(sdk, granted = false))
        }
    }
}
