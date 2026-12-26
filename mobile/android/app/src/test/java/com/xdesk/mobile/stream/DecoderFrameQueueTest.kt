package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class DecoderFrameQueueTest {
    private fun frame(key: Boolean = false) =
        EncodedFrame(byteArrayOf(0, 0, 1, if (key) 0x65 else 0x41, 1), "video/avc")
    private val queue = DecoderFrameQueue()

    @Test fun decoderWaitsForReadyPictureButNeverWhenInputIsQueued() {
        val window = DecoderOutputWindow()
        assertEquals(0L, window.dequeueWaitUs(0, false))
        window.queued(0, 10)
        assertEquals(0L, window.dequeueWaitUs(11, true))
        assertEquals(2_000L, window.dequeueWaitUs(11, false))
        assertEquals(0L, window.dequeueWaitUs(22, false))
        window.presented(0, 23)
        assertEquals(250L, window.queueWaitMs())
        assertFalse(window.stalled(5000))
    }

    @Test fun staleOutputCannotHideAStalledLatestFrame() {
        val window = DecoderOutputWindow()
        window.queued(0, 0)
        window.queued(16_667, 8)
        window.presented(0, 10)
        assertEquals(2_000L, window.dequeueWaitUs(11, false))
        assertEquals(25L, window.queueWaitMs())
        assertTrue(window.stalled(2510))
        window.clear()
        assertFalse(window.stalled(2511))
    }

    @Test fun overflowPreservesKeyBeforeDependentFramesAndWaitsForRecovery() {
        val prefix = listOf(frame(true), frame(), frame())
        prefix.forEach(queue::offer)
        queue.offer(frame())
        assertTrue(queue.needsKeyframe(0))
        prefix.forEach { assertSame(it, queue.poll(0)) }
        queue.offer(frame())
        assertNull(queue.poll(0))
        assertFalse(queue.needsKeyframe(999))
        assertTrue(queue.needsKeyframe(1000))
        val fresh = frame(true)
        queue.offer(fresh)
        assertFalse(queue.needsKeyframe(2000))
        assertSame(fresh, queue.poll(0))
    }

    @Test fun incomingKeyReplacesFullQueue() {
        repeat(3) { queue.offer(frame()) }
        val fresh = frame(true)
        queue.offer(fresh)
        assertSame(fresh, queue.poll(0))
        assertNull(queue.poll(0))
        assertFalse(queue.needsKeyframe(10))
    }

    @Test fun inputTimeoutDiscardsOnlyFramesThatDependOnTheMissingInput() {
        val fresh = frame(true)
        val delta = frame()
        listOf(frame(), fresh, delta).forEach(queue::offer)
        queue.inputDropped()
        assertFalse(queue.needsKeyframe(0))
        assertSame(fresh, queue.poll(0))
        assertSame(delta, queue.poll(0))
        queue.inputDropped()
        queue.offer(frame())
        assertTrue(queue.needsKeyframe(0))
        assertNull(queue.poll(0))
    }

    @Test fun separateH265HeadersDoNotEndRecoveryButAnIdrDoes() {
        val config = EncodedFrame(byteArrayOf(0, 0, 0, 1, 0x40, 1), "video/hevc")
        val delta = EncodedFrame(byteArrayOf(0, 0, 1, 0x02, 1), "video/hevc")
        val idr = EncodedFrame(byteArrayOf(0, 0, 1, 0x26, 1), "video/hevc")
        queue.inputDropped()
        queue.offer(config)
        queue.offer(delta)
        assertTrue(queue.needsKeyframe(0))
        queue.offer(idr)
        queue.offer(delta)
        assertFalse(queue.needsKeyframe(1000))
        listOf(config, idr, delta).forEach { assertSame(it, queue.poll(0)) }
    }

    @Test fun classifiesCombinedParameterSetsAndPictureByThePicture() {
        val headers = byteArrayOf(0, 0, 1, 0x67, 1, 0, 0, 0, 1, 0x68, 1)
        assertEquals(FrameKind.CONFIG, EncodedFrame(headers, "video/avc").kind)
        assertEquals(FrameKind.KEY, EncodedFrame(headers + frame(true).data, "video/avc").kind)
        assertEquals(FrameKind.DELTA, EncodedFrame(headers + frame().data, "video/avc").kind)
        assertEquals(FrameKind.DELTA, EncodedFrame(byteArrayOf(0, 0, 1), "video/avc").kind)
    }

    @Test fun fullQueueRetainsSplitHevcParameterSetsBeforePicture() {
        val accessUnit = listOf(32, 33, 34, 19).map {
            EncodedFrame(byteArrayOf(0, 0, 1, (it shl 1).toByte(), 1), "video/hevc")
        }
        accessUnit.forEach(queue::offer)
        accessUnit.forEach { assertSame(it, queue.poll(0)) }
        assertFalse(queue.needsKeyframe(0))
    }

    @Test fun av1DropsDependentFramesAfterOverloadUntilDecodableKey() {
        val delta = EncodedFrame(byteArrayOf(1), AV1_MIME)
        val key = EncodedFrame(byteArrayOf(2), AV1_MIME, av1Key = true)
        repeat(4) { queue.offer(delta) }
        assertTrue(queue.needsKeyframe(0))
        repeat(3) { assertSame(delta, queue.poll(0)) }
        queue.offer(delta)
        assertNull(queue.poll(0))
        assertTrue(queue.needsKeyframe(1000))
        queue.offer(key)
        queue.offer(delta)
        assertFalse(queue.needsKeyframe(2000))
        assertSame(key, queue.poll(0))
        assertSame(delta, queue.poll(0))
    }
}
