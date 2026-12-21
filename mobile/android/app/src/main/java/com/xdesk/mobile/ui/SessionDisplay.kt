package com.xdesk.mobile.ui

internal data class SessionIdentity(val title: String, val client: String)

private val desktopInfo = Regex("""(.+?)\s+·\s+(macos|darwin|windows|linux)\s*\(([^()]+)\)""", RegexOption.IGNORE_CASE)
private val edge = Regex("""Edg(e|A|iOS)?/""", RegexOption.IGNORE_CASE)

// Keep the login formats and browser precedence aligned with web/src/lib/sessionDisplay.ts.
internal class SessionDisplay(
    genericNames: List<String>,
    private val desktop: String,
    private val mobile: String,
    private val unknown: String,
) {
    private val generic = genericNames.map { it.lowercase() }.toSet()

    fun identity(deviceName: String, userAgent: String): SessionIdentity {
        val name = deviceName.trim().takeUnless { it.lowercase() in generic }.orEmpty()
        val ua = userAgent.trim()
        desktopInfo.matchEntire(ua)?.let {
            val (host, os, arch) = it.destructured
            return SessionIdentity(name.ifBlank { host.trim() }, "$desktop · ${formatOsName(os)} (${arch.trim()})")
        }
        val summary = client(ua)
        return if (name.isBlank() || name == summary) SessionIdentity(summary, "")
        else SessionIdentity(name, summary)
    }

    private fun client(ua: String): String {
        if (ua.contains("XDesk Android", true) || ua.contains("XDesk-Android", true)) return "$mobile · Android"
        val os = when {
            "iPad" in ua -> "iPadOS"
            "iPhone" in ua || "iPod" in ua -> "iOS"
            ua.contains("Android", true) -> "Android"
            ua.contains("Windows", true) -> "Windows"
            "Macintosh" in ua || "Mac OS X" in ua || ua.contains("Darwin", true) -> "macOS"
            ua.contains("Linux", true) -> "Linux"
            else -> null
        }
        val app = when {
            ua.contains("XDesk", true) || ua.contains("Tauri", true) -> "XDesk"
            edge.containsMatchIn(ua) -> "Edge"
            "OPR/" in ua -> "Opera"
            "Firefox" in ua || "FxiOS" in ua -> "Firefox"
            "Chrome" in ua || "CriOS" in ua -> "Chrome"
            "Version/" in ua && "Safari" in ua -> "Safari"
            ua.contains("okhttp", true) -> mobile
            else -> null
        }
        return listOfNotNull(app, os).joinToString(" · ").ifBlank { unknown }
    }
}
