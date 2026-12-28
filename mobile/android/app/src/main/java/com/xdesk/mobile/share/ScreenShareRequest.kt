package com.xdesk.mobile.share

import android.os.Build
import androidx.lifecycle.ViewModel

internal data class ScreenShareRequest(
    val sessionRef: String,
    val deviceId: String,
    val codec: String,
    val shareAudio: Boolean,
    val quality: String = "balanced",
) {
    fun needsAudioPermission(sdk: Int, granted: Boolean): Boolean =
        shareAudio && sdk >= Build.VERSION_CODES.Q && !granted

    fun authorized(sdk: Int, granted: Boolean): ScreenShareRequest =
        copy(shareAudio = shareAudio && sdk >= Build.VERSION_CODES.Q && granted)
}

// Retain the request across rotation while either Android consent dialog is open.
internal class ScreenShareConsent : ViewModel() {
    var pending: ScreenShareRequest? = null
}
