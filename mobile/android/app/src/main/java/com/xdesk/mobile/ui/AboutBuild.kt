package com.xdesk.mobile.ui

import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.HealthInfo
import com.xdesk.mobile.ui.components.validSha256

// Only allow official version shapes, counters and complete digests across the
// diagnostic clipboard boundary. Health responses can contain arbitrary text.
private val releaseVersion = Regex("""[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}(?:-(?:dev|rc|alpha|beta)\.[0-9]{1,9})?""")

internal class AboutBuild(health: HealthInfo?) {
    val clientVersion = "v${BuildConfig.VERSION_NAME}"
    val serverVersion = health?.version?.removePrefix("v")?.takeIf(releaseVersion::matches)?.let { "v$it" }
    val schema = health?.schemaVersion?.takeIf { it > 0 }
    val rtt = health?.rttMs?.takeIf { it >= 0 }
    val serverDigest = validSha256(health?.buildSha256)

    fun diagnostics(apkDigest: String?) = buildString {
        appendLine("XDesk $clientVersion · APK #${BuildConfig.VERSION_CODE}")
        appendLine("APK SHA-256 ${validSha256(apkDigest) ?: "—"}")
        appendLine("Server ${serverVersion ?: "—"} · SQLite ${schema ?: "—"} · RTT ${rtt?.let { "$it ms" } ?: "—"}")
        append("Server SHA-256 ${serverDigest ?: "—"}")
    }
}
