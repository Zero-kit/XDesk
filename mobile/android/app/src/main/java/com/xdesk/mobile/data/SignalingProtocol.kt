package com.xdesk.mobile.data

internal const val CONTROLLER_PATH = "/ws?role=controller"

// The first text frame must bind this controller to its signaling peer.
internal fun isSignalingGreeting(type: Any?, recipient: Any?): Boolean =
    type == "ws.ready" && recipient is String && recipient.isNotBlank()
