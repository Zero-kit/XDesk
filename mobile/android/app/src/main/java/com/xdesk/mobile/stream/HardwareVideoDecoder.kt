package com.xdesk.mobile.stream

import android.media.MediaCodec
import android.media.MediaCodecList
import android.media.MediaFormat
import android.os.Build
import android.util.Log
import android.view.Surface
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Zero-copy hardware video decoder using Android MediaCodec bound directly to a SurfaceView Surface.
 * Decodes on a dedicated background thread backed by a small bounded frame queue (dropping stale
 * non-keyframes under decoder jitter) so Go network callbacks never stall.
 */
class HardwareVideoDecoder(
    private val surface: Surface,
    private val onSizeChanged: (width: Int, height: Int) -> Unit,
    private val onRequestKeyframe: (() -> Unit)? = null,
) {
    companion object {
        private const val TAG = "XDeskVideoDec"

        fun hasHardwareDecoder(mime: String): Boolean {
            return runCatching {
                val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
                list.codecInfos.any { info ->
                    if (info.isEncoder) return@any false
                    if (!info.supportedTypes.any { it.equals(mime, ignoreCase = true) }) return@any false
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                        info.isHardwareAccelerated && !info.isSoftwareOnly
                    } else {
                        val n = info.name.lowercase()
                        !n.startsWith("omx.google.") && !n.startsWith("c2.android.") && !n.contains(".sw.")
                    }
                }
            }.getOrDefault(false)
        }

        /**
         * Validate preferred codec against hardware decode capabilities so older devices
         * avoid falling into CPU software decode (high heat & stutter).
         */
        fun resolveBestCodec(preferred: String): String {
            val norm = preferred.trim().lowercase()
            return when (norm) {
                "h264" -> "h264"
                "av1" -> when {
                    hasHardwareDecoder("video/av01") -> "av1"
                    hasHardwareDecoder(MediaFormat.MIMETYPE_VIDEO_HEVC) -> "h265"
                    else -> "h264"
                }
                "h265", "hevc" -> if (hasHardwareDecoder(MediaFormat.MIMETYPE_VIDEO_HEVC)) "h265" else "h264"
                else -> if (hasHardwareDecoder(MediaFormat.MIMETYPE_VIDEO_HEVC)) "auto" else "h264"
            }
        }
    }

    private data class EncodedFrame(val data: ByteArray, val mime: String, val isKey: Boolean)

    private val running = AtomicBoolean(true)
    private val queue = ArrayBlockingQueue<EncodedFrame>(3)
    private val lock = Any()
    private var codec: MediaCodec? = null
    private var currentMime: String = ""
    private var waitingForKeyFrame = true
    private val bufferInfo = MediaCodec.BufferInfo()
    private var ptsUs = 0L
    private var lastOutputMs = 0L
    private var stalledSinceMs = 0L

    private val worker = Thread({
        android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_URGENT_DISPLAY)
        while (running.get()) {
            val frame = try {
                queue.poll(25L, TimeUnit.MILLISECONDS)
            } catch (_: InterruptedException) {
                break
            } ?: continue
            processFrame(frame)
        }
        releaseCodec()
    }, "XDeskMediaCodec").apply { start() }

    private fun mimeForCodec(name: String): String {
        val norm = name.lowercase()
        return when {
            norm.contains("265") || norm.contains("hevc") -> MediaFormat.MIMETYPE_VIDEO_HEVC
            norm.contains("av1") -> "video/av01"
            else -> MediaFormat.MIMETYPE_VIDEO_AVC
        }
    }

    private fun isKeyFrame(data: ByteArray, mime: String): Boolean {
        var i = 0
        while (i + 4 < data.size) {
            val startLen = when {
                data[i] == 0.toByte() && data[i + 1] == 0.toByte() && data[i + 2] == 1.toByte() -> 3
                i + 4 < data.size && data[i] == 0.toByte() && data[i + 1] == 0.toByte() &&
                    data[i + 2] == 0.toByte() && data[i + 3] == 1.toByte() -> 4
                else -> 0
            }
            if (startLen > 0) {
                val naluHdr = data[i + startLen].toInt() and 0xFF
                if (mime == MediaFormat.MIMETYPE_VIDEO_HEVC) {
                    val nalType = (naluHdr shr 1) and 0x3F
                    if (nalType in 19..21 || nalType in 32..34) return true
                } else {
                    val nalType = naluHdr and 0x1F
                    if (nalType == 5 || nalType == 7 || nalType == 8) return true
                }
                i += startLen
            }
            i++
        }
        return mime == "video/av01"
    }

    /**
     * Non-blocking enqueue called from Go network callback thread.
     */
    fun decodeFrame(annexB: ByteArray, codecName: String) {
        if (!running.get() || annexB.isEmpty()) return
        val mime = mimeForCodec(codecName)
        val key = isKeyFrame(annexB, mime)
        val item = EncodedFrame(annexB, mime, key)
        if (!queue.offer(item)) {
            // Queue full under jitter: drop oldest stale frame to keep latency minimal.
            val dropped = queue.poll()
            if (dropped != null && dropped.isKey && !key) {
                // Keep keyframe if incoming is only a P-frame
                queue.offer(dropped)
                return
            }
            queue.offer(item)
        }
    }

    private fun configureLocked(mime: String) {
        releaseCodecLocked()
        val format = MediaFormat.createVideoFormat(mime, 1920, 1080).apply {
            setInteger(MediaFormat.KEY_PRIORITY, 0)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
            }
            setInteger(MediaFormat.KEY_OPERATING_RATE, Short.MAX_VALUE.toInt())
        }
        val dec = MediaCodec.createDecoderByType(mime)
        dec.configure(format, surface, null, 0)
        dec.start()
        codec = dec
        currentMime = mime
        waitingForKeyFrame = true
        ptsUs = 0L
        Log.i(TAG, "MediaCodec started for $mime")
    }

    private fun processFrame(frame: EncodedFrame) {
        synchronized(lock) {
            if (!running.get() || !surface.isValid) return
            try {
                if (codec == null || currentMime != frame.mime) {
                    configureLocked(frame.mime)
                }
                val dec = codec ?: return
                if (waitingForKeyFrame) {
                    if (!frame.isKey) return
                    waitingForKeyFrame = false
                }

                val inIdx = dec.dequeueInputBuffer(8_000L)
                if (inIdx >= 0) {
                    val inBuf = dec.getInputBuffer(inIdx)
                    if (inBuf != null) {
                        inBuf.clear()
                        if (frame.data.size <= inBuf.capacity()) {
                            inBuf.put(frame.data)
                            dec.queueInputBuffer(inIdx, 0, frame.data.size, ptsUs, 0)
                            ptsUs += 16_667L
                        }
                    }
                }
                val emitted = drainLocked(dec)
                val now = System.currentTimeMillis()
                if (emitted > 0) {
                    lastOutputMs = now
                    stalledSinceMs = 0L
                } else if (lastOutputMs > 0L && now - lastOutputMs > 2500L) {
                    if (stalledSinceMs == 0L || now - stalledSinceMs > 2500L) {
                        Log.w(TAG, "decoder stalled >2.5s, resetting and requesting keyframe")
                        stalledSinceMs = now
                        lastOutputMs = 0L
                        releaseCodecLocked()
                        onRequestKeyframe?.invoke()
                    }
                }
            } catch (e: Exception) {
                Log.w(TAG, "decode error, resetting decoder: ${e.message}")
                releaseCodecLocked()
                onRequestKeyframe?.invoke()
            }
        }
    }

    private fun drainLocked(dec: MediaCodec): Int {
        var count = 0
        while (true) {
            val outIdx = dec.dequeueOutputBuffer(bufferInfo, 0L)
            when {
                outIdx >= 0 -> {
                    dec.releaseOutputBuffer(outIdx, true)
                    count++
                }
                outIdx == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                    val fmt = dec.outputFormat
                    val w = if (fmt.containsKey(MediaFormat.KEY_WIDTH)) fmt.getInteger(MediaFormat.KEY_WIDTH) else 0
                    val h = if (fmt.containsKey(MediaFormat.KEY_HEIGHT)) fmt.getInteger(MediaFormat.KEY_HEIGHT) else 0
                    if (w > 0 && h > 0) {
                        onSizeChanged(w, h)
                    }
                }
                else -> break
            }
        }
        return count
    }

    fun release() {
        if (!running.compareAndSet(true, false)) return
        queue.clear()
        worker.interrupt()
        runCatching { worker.join(400L) }
        releaseCodec()
    }

    private fun releaseCodec() {
        synchronized(lock) {
            releaseCodecLocked()
        }
    }

    private fun releaseCodecLocked() {
        val dec = codec
        codec = null
        currentMime = ""
        waitingForKeyFrame = true
        if (dec != null) {
            runCatching { dec.stop() }
            runCatching { dec.release() }
        }
    }
}
