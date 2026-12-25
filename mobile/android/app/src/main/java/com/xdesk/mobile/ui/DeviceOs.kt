package com.xdesk.mobile.ui

internal fun formatOsName(raw: String): String = when (raw.trim().lowercase().replace(Regex(" +(?:amd64|arm64|386|arm|riscv64)$"), "")) {
    "darwin", "macos", "mac os x", "mac" -> "macOS"
    "windows", "win32" -> "Windows"
    "linux" -> "Linux"
    "android" -> "Android"
    "ios" -> "iOS"
    "iphone" -> "iPhone"
    "ipad" -> "iPad"
    else -> raw.trim()
}

private val mobileOs = Regex("android|ios|iphone|ipad", RegexOption.IGNORE_CASE)
internal fun isMobileOs(os: String) = mobileOs.containsMatchIn(os)
