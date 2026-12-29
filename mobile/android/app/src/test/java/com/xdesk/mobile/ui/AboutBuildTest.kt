package com.xdesk.mobile.ui

import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.data.HealthInfo
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AboutBuildTest {
    @Test fun displayAndReportUseTheSameVersionsAndUnformattedDigests() {
        val apk = "A5".repeat(32)
        val server = "1e".repeat(32)
        for (version in listOf("v0.6.4-dev.3", "0.6.4-dev.3")) {
            val build = AboutBuild(HealthInfo("ok", version, 0, buildSha256 = server, schemaVersion = 8))
            assertEquals("v0.6.4-dev.3", build.serverVersion)
            assertEquals("v${BuildConfig.VERSION_NAME}", build.clientVersion)
            val report = build.diagnostics(apk)
            assertTrue(report.contains("APK #${BuildConfig.VERSION_CODE}"))
            assertTrue(report.contains("APK SHA-256 $apk"))
            assertTrue(report.contains("Server SHA-256 $server"))
            assertTrue(report.contains("Server v0.6.4-dev.3 · SQLite 8 · RTT 0 ms"))
        }
    }

    @Test fun redactedDiagnosticsDiscardUntrustedFieldsAndInvalidCounters() {
        val secret = "token=private.example"
        val badVersions = listOf("1.2.3+$secret", "1.2.3\n$secret", "0.6.4-dev.3-$secret", "1024".repeat(120) + ".2.3")
        for (version in badVersions) {
            val build = AboutBuild(HealthInfo(secret, version, -1, buildSha256 = "a".repeat(64) + secret, schemaVersion = -1))
            assertNull(build.serverVersion)
            assertNull(build.serverDigest)
            assertNull(build.schema)
            assertNull(build.rtt)
            assertFalse(build.diagnostics(secret).contains(secret))
        }
        assertNull(AboutBuild(null).serverVersion)
        assertNull(AboutBuild(HealthInfo("ok", "1.2.3", 10, buildSha256 = "x".repeat(64))).serverDigest)
    }
}
