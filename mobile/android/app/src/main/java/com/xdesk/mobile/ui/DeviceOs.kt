package com.xdesk.mobile.ui

private val architectureSuffix = Regex("\\s+(?:amd64|arm64|386|arm|riscv64)$")

internal fun formatOsName(raw: String, includeArchitecture: Boolean = false): String {
    val os = raw.trim().lowercase()
    val platform = os.replace(architectureSuffix, "")
    val name = when (platform) {
        "darwin", "macos", "mac os x", "mac" -> "macOS"
        "windows", "win32" -> "Windows"
        "linux" -> "Linux"
        "android" -> "Android"
        "ios" -> "iOS"
        "iphone" -> "iPhone"
        "ipad" -> "iPad"
        else -> return raw.trim()
    }
    return if (includeArchitecture) name + os.substring(platform.length) else name
}

private val mobileOs = Regex("android|ios|iphone|ipad", RegexOption.IGNORE_CASE)
internal fun isMobileOs(os: String) = mobileOs.containsMatchIn(os)
