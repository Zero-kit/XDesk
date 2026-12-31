package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class DecoderFrameQueueTest {
    private fun frame(key: Boolean = false) =
        EncodedFrame(byteArrayOf(0, 0, 1, if (key) 0x65 else 0x41, 1), "video/avc", if (key) FrameKind.KEY else FrameKind.DELTA)
    private val queue = DecoderFrameQueue()

    @Test fun droppedCountsOnlyPicturesOnTheSameRouteAndIsConsumedOnce() {
        val key = EncodedFrame(frame(true).data, "video/avc", FrameKind.KEY, routeId = 10)
        val delta = EncodedFrame(frame().data, "video/avc", routeId = 10)
        queue.offer(key)
        repeat(4) { queue.offer(delta) }
        assertEquals(0L, queue.takeDropped(9))
        assertEquals(2L, queue.takeDropped(10))
        assertEquals(0L, queue.takeDropped(10))
        queue.offer(key)
        assertEquals(3L, queue.takeDropped(10))
        queue.inputDropped(10)
        queue.offer(EncodedFrame(frame(true).data, "video/avc", FrameKind.KEY, routeId = 11))
        assertEquals(0L, queue.takeDropped(11))
    }

    @Test fun decoderReportsOnlyTrustworthyLateAv1Timestamps() {
        val now = 5_000_000L
        assertFalse(lateAv1Output(0, now))
        assertFalse(lateAv1Output(now + 1, now))
        assertFalse(lateAv1Output(now - 64_999, now))
        assertTrue(lateAv1Output(now - 65_000, now))
        assertTrue(lateAv1Output(now - 250_000, now))
        assertFalse(lateAv1Output(now - 3_000_000, now))
    }

    @Test fun newRouteEvictsOldConfigAndDelayedFramesBeforePlayback() {
        val config = byteArrayOf(0, 0, 1, 0x67, 1)
        val delayed = EncodedFrame(frame(true).data, "video/avc", FrameKind.KEY, routeId = 10)
        queue.offer(EncodedFrame(config, "video/avc", FrameKind.CONFIG, routeId = 10))
        queue.offer(delayed)
        val fresh = EncodedFrame(frame(true).data, "video/avc", FrameKind.KEY, routeId = 11)
        queue.offer(fresh)
        queue.offer(delayed)
        assertEquals(11L, queue.routeId)
        assertSame(fresh, queue.poll(0))
        assertNull(queue.poll(0))
        queue.inputDropped(delayed.routeId)
        assertFalse(queue.needsKeyframe(0))
    }

    @Test(timeout = 2000) fun idleWorkerWakesForARecoveryRequestEvenWithoutAPicture() {
        val ready = java.util.concurrent.CountDownLatch(1)
        val worker = java.util.concurrent.FutureTask {
            ready.countDown()
            queue.poll(Long.MAX_VALUE)
        }
        val thread = Thread(worker).apply { start() }
        try {
            ready.await()
            queue.offer(EncodedFrame(frame().data, "video/avc", routeId = 15))
            assertNull(worker.get(1, java.util.concurrent.TimeUnit.SECONDS))
            assertTrue(queue.needsKeyframe(10))
            assertFalse(queue.needsKeyframe(500))
        } finally {
            thread.interrupt()
        }
    }

    @Test fun returningToRelayDoesNotReuseTheDirectReferenceChain() {
        val key = frame(true).data
        queue.offer(EncodedFrame(key, "video/avc", FrameKind.KEY, routeId = 2))
        queue.offer(EncodedFrame(frame().data, "video/avc", routeId = 3))
        assertNull(queue.poll(0))
        assertTrue(queue.needsKeyframe(0))
        val resumed = EncodedFrame(key, "video/avc", FrameKind.KEY, routeId = 3)
        queue.offer(resumed)
        assertFalse(queue.needsKeyframe(1000))
        assertSame(resumed, queue.poll(0))
    }

    @Test fun decoderWaitsForReadyPictureButNeverWhenInputIsQueued() {
        val window = DecoderOutputWindow()
        assertEquals(0L, window.dequeueWaitUs(0, false))
        window.queued(0, 10)
        assertEquals(0L, window.dequeueWaitUs(11, true))
        assertEquals(2_000L, window.dequeueWaitUs(11, false))
        assertEquals(0L, window.dequeueWaitUs(22, false))
        window.presented(0, 23)
        assertEquals(Long.MAX_VALUE, window.queueWaitMs(23))
        assertFalse(window.stalled(5000))
    }

    @Test fun staleOutputCannotHideAStalledLatestFrame() {
        val window = DecoderOutputWindow()
        window.queued(0, 0)
        window.queued(16_667, 8)
        window.presented(0, 10)
        assertEquals(2_000L, window.dequeueWaitUs(11, false))
        assertEquals(2L, window.queueWaitMs(21))
        assertEquals(25L, window.queueWaitMs(52))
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
        val config = EncodedFrame(byteArrayOf(0, 0, 0, 1, 0x40, 1), "video/hevc", FrameKind.CONFIG)
        val delta = EncodedFrame(byteArrayOf(0, 0, 1, 0x02, 1), "video/hevc")
        val idr = EncodedFrame(byteArrayOf(0, 0, 1, 0x26, 1), "video/hevc", FrameKind.KEY)
        queue.inputDropped()
        queue.offer(config)
        queue.offer(delta)
        assertTrue(queue.needsKeyframe(0))
        queue.offer(idr)
        queue.offer(delta)
        assertFalse(queue.needsKeyframe(1000))
        listOf(config, idr, delta).forEach { assertSame(it, queue.poll(0)) }
    }

    @Test fun bridgeKindRecognizesOnlyKnownFrameKinds() {
        assertEquals(FrameKind.DELTA, FrameKind.fromBridge(0))
        assertEquals(FrameKind.CONFIG, FrameKind.fromBridge(1))
        assertEquals(FrameKind.KEY, FrameKind.fromBridge(2))
        assertEquals(FrameKind.DELTA, FrameKind.fromBridge(3))
    }

    @Test fun fullQueueRetainsSplitHevcParameterSetsBeforePicture() {
        val accessUnit = listOf(32, 33, 34, 19).map {
            EncodedFrame(byteArrayOf(0, 0, 1, (it shl 1).toByte(), 1), "video/hevc", if (it == 19) FrameKind.KEY else FrameKind.CONFIG)
        }
        accessUnit.forEach(queue::offer)
        accessUnit.forEach { assertSame(it, queue.poll(0)) }
        assertFalse(queue.needsKeyframe(0))
    }

    @Test fun av1DropsDependentFramesAfterOverloadUntilDecodableKey() {
        val delta = EncodedFrame(byteArrayOf(1), AV1_MIME)
        val key = EncodedFrame(byteArrayOf(2), AV1_MIME, FrameKind.KEY)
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
