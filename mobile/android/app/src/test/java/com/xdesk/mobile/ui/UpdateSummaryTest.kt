package com.xdesk.mobile.ui

import com.xdesk.mobile.data.AppUpdateInfo
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class UpdateSummaryTest {
    private val update = AppUpdateInfo(
        hasUpdate = true,
        currentVersion = "0.6.4-dev.3",
        latestVersion = "0.6.4",
        latestBuildCode = 125,
        downloadUrl = "",
        releaseUrl = "",
        assetName = "",
        apkDigest = "",
    )

    @Test fun comparesVersionsForNewReleasesAndNativeCodesForRebuilds() {
        assertEquals(UpdateComparison(null, "v0.6.4-dev.3", "v0.6.4"), update.comparison(120))
        val rebuild = update.copy(latestVersion = update.currentVersion)
        assertEquals(UpdateComparison("v0.6.4-dev.3", "120", "125"), rebuild.comparison(120))
    }

    @Test fun releaseSummaryRetainsAllParagraphsAndListsAsPlainText() {
        val notes = """
            ## Changes
            **Before upgrading** Save a backup.

            - <em>First</em>
            * 第二项
            **Details**
            See [notes](https://example.com)
            **unclosed
            Last paragraph
            Verified-From: v0.6.4-dev.2
        """.trimIndent()
        assertEquals(
            listOf(
                ReleaseLine("", lead = "Changes"),
                ReleaseLine("Save a backup.", lead = "Before upgrading"),
                ReleaseLine("<em>First</em>", bullet = true),
                ReleaseLine("第二项", bullet = true),
                ReleaseLine("", lead = "Details"),
                ReleaseLine("See [notes](https://example.com)"),
                ReleaseLine("**unclosed"),
                ReleaseLine("Last paragraph"),
            ),
            releaseLines(notes),
        )
    }

    @Test fun onlyValidVerificationMetadataIsHidden() {
        assertTrue(releaseLines(" \r\n Verified-From: 0.6.4\r\nVerified-From: V0.6.4-dev.3\n").isEmpty())
        val invalid = "Verified-From: v0.6.4 with notes"
        assertEquals(listOf(ReleaseLine(invalid)), releaseLines(invalid))
    }
}
