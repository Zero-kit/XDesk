package com.xdesk.mobile.stream

import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.TimeUnit

internal enum class FrameKind { DELTA, CONFIG, KEY }

internal class EncodedFrame(
    val data: ByteArray,
    val mime: String,
    av1Key: Boolean = false,
    val hdr10: Boolean = false,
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

/** Keep the decodable prefix in FIFO order. A missing reference invalidates all following deltas. */
internal class DecoderFrameQueue {
    // Keep the three-frame budget, plus room for an IDR following separate VPS/SPS/PPS.
    private val frames = ArrayBlockingQueue<EncodedFrame>(4)
    private var waitingForKey = false
    private var lastRequestMs = -1000L

    @Synchronized
    fun offer(frame: EncodedFrame) {
        if (waitingForKey && frame.kind == FrameKind.DELTA) return
        if (frames.size >= 3) {
            when (frame.kind) {
                FrameKind.KEY, FrameKind.CONFIG -> {
                    frames.removeIf { it.kind != FrameKind.CONFIG || it.mime != frame.mime }
                    if (!frames.offer(frame)) {
                        frames.clear()
                        waitingForKey = true
                    } else {
                        waitingForKey = frame.kind == FrameKind.CONFIG
                    }
                }
                FrameKind.DELTA -> waitingForKey = true
            }
        } else {
            frames.offer(frame)
            if (frame.kind == FrameKind.KEY) waitingForKey = false
        }
    }

    // An input timeout inside MediaCodec also breaks the chain. A later key
    // already in the queue and its dependants remain usable.
    @Synchronized
    fun inputDropped() {
        while (frames.peek()?.kind == FrameKind.DELTA) frames.poll()
        waitingForKey = waitingForKey || frames.none { it.kind == FrameKind.KEY }
    }

    // Request on the decoder thread, never from a gomobile network callback.
    @Synchronized
    fun needsKeyframe(nowMs: Long): Boolean {
        if (!waitingForKey || nowMs - lastRequestMs < 1000L) return false
        lastRequestMs = nowMs
        return true
    }

    val hasInput: Boolean get() = frames.isNotEmpty()

    fun poll(timeoutMs: Long): EncodedFrame? = frames.poll(timeoutMs, TimeUnit.MILLISECONDS)
    fun clear() = frames.clear()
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

    // An idle desktop sleeps on the blocking input queue. Incoming frames
    // wake it immediately. Keep checking delayed codec output after startup.
    fun queueWaitMs() = if (latestPtsUs >= 0) 25L else 250L

    fun clear() { latestPtsUs = -1L }
}
