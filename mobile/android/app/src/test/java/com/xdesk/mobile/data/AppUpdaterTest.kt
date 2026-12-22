package com.xdesk.mobile.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class AppUpdaterTest {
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
}
