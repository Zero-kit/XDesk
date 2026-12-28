package com.xdesk.mobile.ui

import com.xdesk.mobile.R
import com.xdesk.mobile.msgText

internal val streamFrameRateOptions = listOf(30, 60, 120, 144).map { it to it.toString() }

internal fun smartMouseOptions() = listOf(
    "auto" to msgText(R.string.auto_label),
    "absolute" to msgText(R.string.mouse_absolute),
    "relative" to msgText(R.string.mouse_relative),
)

internal fun streamQualityLabel(value: String) = msgText(when (value) {
    "eco" -> R.string.data_saver
    "original" -> R.string.original
    else -> R.string.balanced
})

internal fun streamQualityOptions() =
    listOf("eco", "balanced", "original").map { it to streamQualityLabel(it) }
