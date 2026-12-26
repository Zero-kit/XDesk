package com.xdesk.mobile.stream

internal fun useRelativeMouse(mode: String, hostLocked: Boolean): Boolean = when (mode) {
    "relative" -> true
    "absolute" -> false
    else -> hostLocked
}

internal fun usesTouchPointer(touchMode: String, virtualMouseOpen: Boolean, cursorMode: String) =
    cursorMode == "local" && (touchMode == "trackpad" || virtualMouseOpen)

internal fun cursorModeAfterRemoteFailure(mode: String) = if (mode == "remote") "local" else mode
