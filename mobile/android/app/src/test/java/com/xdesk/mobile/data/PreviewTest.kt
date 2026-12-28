package com.xdesk.mobile.data

import okhttp3.ResponseBody.Companion.asResponseBody
import okio.Buffer
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Test

class PreviewTest {
    @Test fun statusImmediatelyHidesOnlyTheTargetUntilPrivacyIsConfirmed() {
        val desktop = DeviceItem(
            id = "target", name = "desktop", os = "windows", gpu = "", resolution = "",
            refreshRate = 60, online = true, allowRemoteControl = true, privacyActive = false,
            cpuPercent = null, memPercent = null, groupName = "",
        )
        val hidden = desktop.copy(privacyActive = true)
        assertSame(desktop, desktop.withPendingPrivacy(setOf("other")))
        assertEquals(hidden, desktop.withPendingPrivacy(setOf("target")))
        assertSame(hidden, hidden.withPendingPrivacy(emptySet()))
        assertSame(desktop, desktop.withPendingPrivacy(emptySet()))
    }

    @Test fun rejectsEmptyAndOversizedResponsesEvenWhenChunked() {
        val max = 256 * 1024
        val jpeg = ByteArray(max) { 42 }
        assertArrayEquals(jpeg, Buffer().write(jpeg).asResponseBody().readPreviewBytes())
        assertNull(Buffer().asResponseBody().readPreviewBytes())
        assertNull(Buffer().write(jpeg).writeByte(0).asResponseBody().readPreviewBytes())
        val source = Buffer().writeByte(1)
        assertNull(source.asResponseBody(contentLength = max + 1L).readPreviewBytes())
        assertEquals(1L, source.size)
    }

    @Test fun normalThumbnailDoesNotResampleAndLargeImagesStayBounded() {
        assertEquals(1, previewSampleSize(480, 270))
        assertEquals(1, previewSampleSize(480, 1024))
        assertEquals(0, previewSampleSize(0, 128))
        assertEquals(0, previewSampleSize(-1, -1))
        assertEquals(2, previewSampleSize(480, 1025))
        assertEquals(4, previewSampleSize(3840, 2160))
        assertEquals(8, previewSampleSize(2160, 7680))
    }
}
