package com.xdesk.mobile.stream

import java.util.ArrayDeque
import java.util.concurrent.TimeUnit
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock

internal enum class FrameKind { DELTA, CONFIG, KEY }

internal class EncodedFrame(
    val data: ByteArray,
    val mime: String,
    av1Key: Boolean = false,
    val hdr10: Boolean = false,
    val routeId: Long = 0L,
    val receivedUs: Long = System.nanoTime() / 1000L,
) {
    val kind = when (mime) {
        AV1_MIME -> if (av1Key) FrameKind.KEY else FrameKind.DELTA
        "video/hevc" -> annexBKind(data, hevc = true)
        else -> annexBKind(data, hevc = false)
    }

    // Both Annex B start codes end with 00 00 01. Parameter sets can be
    // delivered separately and must not unblock dependent frames on their own.
    private fun annexBKind(data: ByteArray, hevc: Boolean): FrameKind {
        var result = FrameKind.DELTA
        for (i in 3 until data.size) {
            if (data[i - 1] != 1.toByte() || data[i - 2] != 0.toByte() || data[i - 3] != 0.toByte()) continue
            if (hevc) {
                when ((data[i].toInt() ushr 1) and 63) {
                    in 16..21 -> return FrameKind.KEY
                    in 32..34 -> result = FrameKind.CONFIG
                    in 0..15 -> return FrameKind.DELTA
                }
            } else {
                when (data[i].toInt() and 31) {
                    5 -> return FrameKind.KEY
                    7, 8 -> result = FrameKind.CONFIG
                    in 1..4 -> return FrameKind.DELTA
                }
            }
        }
        return result
    }
}

// MediaCodec echoes the queue-entry timestamp. Exclude time in the network
// and ignore vendor timestamps outside the local decoder's recovery window.
// The shared viewer requires sustained lateness across multiple intervals.
internal fun lateAv1Output(frameUs: Long, nowUs: Long): Boolean =
    frameUs > 0 && nowUs - frameUs in 65_000L..2_500_000L

/** Keep the decodable prefix in FIFO order. A missing reference invalidates all following deltas. */
internal class DecoderFrameQueue {
    // Keep the three-frame budget, plus room for an IDR following separate VPS/SPS/PPS.
    private val frames = ArrayDeque<EncodedFrame>(4)
    private val lock = ReentrantLock()
    private val wake = lock.newCondition()
    @Volatile var routeId = 0L
        private set
    private var waitingForKey = false
    private var lastRequestMs = -1000L
    private var dropped = 0L

    fun offer(frame: EncodedFrame) = lock.withLock {
        if (frame.routeId < routeId) return
        // A route starting on a delta has no picture to enqueue. Wake the
        // worker to request an IDR even when it was asleep on an idle desktop.
        val newRoute = frame.routeId != routeId
        if (newRoute) {
            // Never retain stale parameter sets, even for a switch between
            // two H.264 routes or a 4:4:4 -> 4:2:0 fallback within one route.
            routeId = frame.routeId
            frames.clear()
            dropped = 0L
            lastRequestMs = -1000L
            waitingForKey = frame.kind == FrameKind.DELTA
            if (waitingForKey) wake.signal()
        }
        if (waitingForKey && frame.kind == FrameKind.DELTA) {
            dropped++
            return
        }
        if (frames.size >= 3) {
            when (frame.kind) {
                FrameKind.KEY, FrameKind.CONFIG -> {
                    frames.removeIf {
                        if (it.kind != FrameKind.CONFIG) dropped++
                        it.kind != FrameKind.CONFIG || it.mime != frame.mime
                    }
                    if (frames.size >= 4) {
                        frames.clear()
                        if (frame.kind != FrameKind.CONFIG) dropped++
                        waitingForKey = true
                    } else {
                        frames.addLast(frame)
                        waitingForKey = frame.kind == FrameKind.CONFIG
                    }
                }
                FrameKind.DELTA -> {
                    dropped++
                    waitingForKey = true
                }
            }
        } else {
            frames.addLast(frame)
            if (frame.kind == FrameKind.KEY) waitingForKey = false
        }
        wake.signal()
    }

    // An input timeout inside MediaCodec also breaks the chain. A later key
    // already in the queue and its dependants remain usable.
    fun inputDropped(owner: Long = routeId, picture: Boolean = true) = lock.withLock {
        if (owner != routeId) return
        if (picture) dropped++
        while (frames.peek()?.kind == FrameKind.DELTA) {
            frames.poll()
            dropped++
        }
        waitingForKey = waitingForKey || frames.none { it.kind == FrameKind.KEY }
    }

    fun takeDropped(owner: Long): Long = lock.withLock {
        if (owner != routeId) return 0
        return dropped.also { dropped = 0 }
    }

    // Request on the decoder thread, never from a gomobile network callback.
    fun needsKeyframe(nowMs: Long): Boolean = lock.withLock {
        if (!waitingForKey || nowMs - lastRequestMs < 1000L) return false
        lastRequestMs = nowMs
        return true
    }

    val hasInput: Boolean get() = lock.withLock { frames.isNotEmpty() }

    fun poll(timeoutMs: Long): EncodedFrame? = lock.withLock {
        if (frames.isEmpty() && timeoutMs > 0 && !(waitingForKey && lastRequestMs < 0L)) {
            // The worker must retry lost IDR requests, but need not poll a
            // healthy static stream. Interrupting this wait releases the worker.
            val timeout = if (waitingForKey) minOf(timeoutMs, 1000L) else timeoutMs
            if (timeout == Long.MAX_VALUE) wake.await() else wake.await(timeout, TimeUnit.MILLISECONDS)
        }
        frames.pollFirst()
    }

    fun clear() = lock.withLock { frames.clear() }
}

// Wait on the decoder, not the *next* network frame. In the common case
// dequeueOutputBuffer wakes as soon as the picture is ready. A short timeout
// bounds input latency when a decoder needs another sample to make progress.
internal class DecoderOutputWindow {
    private var latestPtsUs = -1L
    private var pendingSince = 0L
    private var deadlineMs = 0L

    fun queued(ptsUs: Long, nowMs: Long) {
        if (latestPtsUs < 0) pendingSince = nowMs
        latestPtsUs = ptsUs
        deadlineMs = nowMs + 12L
    }

    fun presented(ptsUs: Long, nowMs: Long) {
        if (ptsUs >= latestPtsUs) clear() else pendingSince = nowMs
    }

    fun dequeueWaitUs(nowMs: Long, hasInput: Boolean): Long =
        if (!hasInput && latestPtsUs >= 0 && nowMs < deadlineMs) 2_000L else 0L

    fun stalled(nowMs: Long) = latestPtsUs >= 0 && nowMs - pendingSince >= 2500L

    // Some devices return a picture just after the 12 ms dequeue budget.
    // Keep checking briefly so the final frame won't sit for another 25 ms.
    // Back off for stalled codecs and sleep indefinitely on an idle desktop.
    fun queueWaitMs(nowMs: Long): Long = when {
        latestPtsUs < 0 -> Long.MAX_VALUE
        nowMs < deadlineMs + 32L -> 2L
        else -> 25L
    }

    fun clear() { latestPtsUs = -1L }
}
