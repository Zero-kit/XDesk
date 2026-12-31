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
    @Test
    fun sharedVersionOrdering() {
        java.io.File("../../../config/testdata/semver.tsv").forEachLine { line ->
            val (a, b, expected) = line.split('\t')
            assertEquals(line, expected.toIntOrNull(), compareSemver(a, b))
            assertEquals(line, expected.toIntOrNull()?.let { -it }, compareSemver(b, a))
        }
        assertEquals(1, compareSemver("v0.5.6", "0.5.6-rc.2"))
    }

    @get:Rule
    val temporaryFolder = TemporaryFolder()

    private val apkHash = "1".repeat(64)
    private val digest = "sha256:$apkHash"
    private val apkName = "XDesk-android-v0.5.6.apk"
    private val base = "https://github.com/${BuildConfig.GITHUB_REPO}/releases/download/v0.5.6"
    private val apk = AndroidReleaseAsset(apkName, "$base/$apkName", digest, "uploaded")
    private fun marker(code: Int = 12, hash: String = apkHash) =
        AndroidReleaseAsset("XDesk-android-build-$code-$hash.txt", "", "", "uploaded")

    private fun resolve(
        assets: List<AndroidReleaseAsset> = listOf(apk, marker()),
        code: Int? = 12,
        installed: String = "0.5.6",
        installedCode: Int = 11,
    ) = resolveAndroidUpdate("v0.5.6", code, assets, installed, installedCode)

    @Test
    fun offersNewBuildOfSameVersionAndPreventsDowngrades() {
        val update = checkNotNull(resolve())
        assertTrue(update.hasUpdate)
        assertEquals(12, update.latestBuildCode)
        assertEquals("0.5.6 (12)", update.updateVersionLabel)
        assertTrue(checkNotNull(resolve(installed = "0.5.6-rc.1")).hasUpdate)
        assertFalse(checkNotNull(resolve(installed = "0.5.7")).hasUpdate)
        assertFalse(checkNotNull(resolve(installedCode = 12)).hasUpdate)
        assertFalse(checkNotNull(resolve(installed = "0.5.5", installedCode = 13)).hasUpdate)
    }

    @Test
    fun selectsOnlyTheUploadedCanonicalApkForThisTag() {
        val other = apk.copy(name = "XDesk-android.apk", url = "$base/XDesk-android.apk")
        assertEquals(apk.url, resolve(listOf(other, marker(), apk))?.downloadUrl)
        assertNull(resolve(listOf(other, marker())))
        assertNull(resolve(listOf(apk.copy(url = other.url), marker())))
        assertNull(resolve(listOf(apk.copy(state = "starter"), marker())))
        assertNull(resolve(listOf(apk, apk, marker())))
        assertNull(resolve(listOf(marker())))
    }

    @Test
    fun acceptsSortedApkAndMarkerWithoutAmbiguousFallback() {
        val sorted = apk.copy(name = "04-$apkName", url = "$base/04-$apkName")
        val sortedMarker = marker().let { it.copy(name = "90-${it.name}") }
        val result = checkNotNull(resolve(listOf(sorted, sortedMarker)))
        assertEquals(sorted.name, result.assetName)
        assertEquals(sorted.url, result.downloadUrl)
        assertTrue(result.hasUpdate)
        assertNull(resolve(listOf(sorted, apk, sortedMarker)))
    }

    @Test
    fun requiresMatchingPositiveBuildCodeAndUnambiguousMarker() {
        assertNull(resolve(code = null))
        assertNull(resolve(code = 0))
        assertNull(resolve(code = 13))
        assertNull(resolve(listOf(apk)))
        assertNull(resolve(listOf(apk, marker().copy(state = "starter"))))
        assertNull(resolve(listOf(apk, marker(hash = "2".repeat(64)))))
        assertNull(resolve(listOf(apk, marker(), marker(13))))
        assertNull(resolve(listOf(apk, marker(), marker(hash = "2".repeat(64)))))
        assertNull(resolve(listOf(apk.copy(digest = "invalid"), marker())))
    }

    @Test
    fun onlyTheDeclaredBuildCanSupplyAMissingDigest() {
        val missing = apk.copy(digest = "")
        val unrelated = marker(13, "2".repeat(64))
        assertNull(resolve(listOf(missing, unrelated)))
        assertEquals(digest, resolve(listOf(missing, unrelated, marker()))?.apkDigest)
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
