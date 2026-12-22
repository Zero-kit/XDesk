package com.xdesk.mobile.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import com.xdesk.mobile.BuildConfig
import okhttp3.HttpUrl.Companion.toHttpUrl

class AppUpdaterTest {
    @get:Rule
    val temporaryFolder = TemporaryFolder()

    private val apkHash = "1".repeat(64)
    private val digest = "sha256:$apkHash"

    @Test
    fun offersNewBuildOfSameVersion() {
        assertEquals(
            12,
            sameVersionAndroidBuild("0.5.6", "0.5.6", 11, digest, listOf("XDesk-android-build-12-$apkHash.txt")),
        )
    }

    @Test
    fun ignoresInstalledOlderAndUnrelatedBuilds() {
        assertNull(sameVersionAndroidBuild("0.5.6", "0.5.6", 11, digest, listOf(
            "XDesk-android-build-10-$apkHash.txt",
            "XDesk-android-build-11-$apkHash.txt",
            "XDesk-android-build-12-${"2".repeat(64)}.txt",
        )))
    }

    @Test
    fun requiresMatchingVersionAndUploadedApkDigest() {
        val assets = listOf("XDesk-android-build-12-$apkHash.txt")
        assertNull(sameVersionAndroidBuild("0.5.6-rc.1", "0.5.6", 11, digest, assets))
        assertNull(sameVersionAndroidBuild("0.5.6", "0.5.6", 11, "", assets))
    }

    @Test
    fun onlyReusesAnApkWithTheExpectedDigest() {
        val apk = temporaryFolder.newFile("xdesk.apk")
        val expected = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        apk.writeText("abc")
        assertTrue(apk.matchesApkSha256(expected))
        apk.writeText("ab")
        assertFalse(apk.matchesApkSha256(expected))
        apk.delete()
        assertFalse(apk.matchesApkSha256(expected))
    }

    @Test
    fun comparesPrereleaseVersionsUsingTheSharedOrder() {
        assertTrue(compareSemver("0.5.6-rc.1", "0.5.5") > 0)
        assertTrue(compareSemver("v0.5.6", "0.5.6-rc.2") > 0)
        assertTrue(compareSemver("0.5.6-rc.2", "0.5.6-rc.10") < 0)
    }

    @Test
    fun previewChannelSelectsLatestPublishedVersion() {
        assertEquals(
            "v0.7.0-rc.10",
            newestPublishedTag(listOf("v0.7.0-rc.2" to false, "nightly" to false, "v1.0.0" to true, "v0.7.0-rc.10" to false)),
        )
        assertEquals("v0.7.0", newestPublishedTag(listOf("v0.7.0-rc.10" to false, "v0.7.0" to false)))
    }

    @Test
    fun restrictsApkUrlsToTheReleaseAndItsHttpsAssetHosts() {
        val release = "https://github.com/${BuildConfig.GITHUB_REPO}/releases/download/v1/XDesk.apk"
        val cdn = "https://release-assets.githubusercontent.com/assets/XDesk.apk".toHttpUrl()
        assertTrue(isOfficialApkUrl(release.toHttpUrl(), redirected = false))
        assertFalse(isOfficialApkUrl(release.replace("https:", "http:").toHttpUrl(), redirected = false))
        assertFalse(isOfficialApkUrl("https://github.com/other/project/releases/download/v1/app.apk".toHttpUrl(), redirected = false))
        assertFalse(isOfficialApkUrl(cdn, redirected = false))
        assertTrue(isOfficialApkUrl(cdn, redirected = true))
        assertFalse(isOfficialApkUrl("https://example.test/app.apk".toHttpUrl(), redirected = true))
    }
}
