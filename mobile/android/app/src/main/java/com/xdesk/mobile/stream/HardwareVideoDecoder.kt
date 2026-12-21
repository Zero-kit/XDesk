package com.xdesk.mobile.stream

import android.media.MediaCodec
import android.media.MediaCodecList
import android.media.MediaFormat
import android.os.Build
import android.os.SystemClock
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
    initialRotation: Int,
    private val onSizeChanged: (width: Int, height: Int, rotation: Int) -> Unit,
    private val onRequestKeyframe: () -> Unit,
    private val onPresented: () -> Unit,
    private val onPreferH264: () -> Unit,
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
    @Volatile private var requestedRotation = initialRotation
    private var configuredRotation = initialRotation
    private var currentMime: String = ""
    private var waitingForKeyFrame = true
    private val bufferInfo = MediaCodec.BufferInfo()
    private var ptsUs = 0L
    private var pendingSinceMs = 0L
    private var lastRecoveryMs = -3000L
    private var inputCapacity = 2 * 1024 * 1024
    private var safeSettings = false
    private var requestedH264 = false

    private val worker = Thread({
        android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_URGENT_DISPLAY)
        while (running.get()) {
            val frame = try {
                queue.poll(25L, TimeUnit.MILLISECONDS)
            } catch (_: InterruptedException) {
                break
            }
            // Delayed output still needs draining when a static desktop stops sending.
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

    fun setRotation(degrees: Int) {
        if (requestedRotation == degrees) return
        requestedRotation = degrees
        // Surface rotation is fixed at configure time. Switch on a decodable frame.
        onRequestKeyframe()
    }

    private fun configureLocked(mime: String, rotation: Int) {
        releaseCodecLocked()
        val format = MediaFormat.createVideoFormat(mime, 1920, 1080).apply {
            setInteger(MediaFormat.KEY_ROTATION, rotation)
            setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, inputCapacity)
            if (!safeSettings) {
                setInteger(MediaFormat.KEY_PRIORITY, 0)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
                }
            }
        }
        val dec = MediaCodec.createDecoderByType(mime)
        codec = dec
        dec.configure(format, surface, null, 0)
        dec.start()
        configuredRotation = rotation
        currentMime = mime
        waitingForKeyFrame = true
        ptsUs = 0L
        Log.i(TAG, "MediaCodec started for $mime")
    }

    private fun recover(mime: String) {
        releaseCodecLocked()
        val now = SystemClock.elapsedRealtime()
        if (now - lastRecoveryMs < 1000L) return
        lastRecoveryMs = now
        if (!safeSettings) {
            safeSettings = true
        } else if (mime != MediaFormat.MIMETYPE_VIDEO_AVC && !requestedH264) {
            requestedH264 = true
            onPreferH264()
            return
        }
        onRequestKeyframe()
    }

    private fun processFrame(frame: EncodedFrame?) {
        synchronized(lock) {
            if (!running.get() || !surface.isValid) return
            val mime = frame?.mime ?: currentMime
            try {
                if (frame != null && (codec == null || currentMime != mime)) {
                    if (!frame.isKey) return
                    configureLocked(mime, requestedRotation)
                } else if (frame?.isKey == true && configuredRotation != requestedRotation) {
                    configureLocked(mime, requestedRotation)
                }
                val dec = codec ?: return
                if (frame != null) {
                    if (waitingForKeyFrame && !frame.isKey) return
                    val index = dec.dequeueInputBuffer(8_000L)
                    if (index >= 0) {
                        val input = checkNotNull(dec.getInputBuffer(index))
                        if (frame.data.size > input.capacity()) {
                            inputCapacity = maxOf(inputCapacity, frame.data.size)
                            // Never strand a dequeued input buffer.
                            recover(mime)
                            return
                        }
                        input.clear()
                        input.put(frame.data)
                        dec.queueInputBuffer(index, 0, frame.data.size, ptsUs, 0)
                        waitingForKeyFrame = false
                        ptsUs += 16_667L
                        if (pendingSinceMs == 0L) pendingSinceMs = SystemClock.elapsedRealtime()
                    } else if (frame.isKey) {
                        onRequestKeyframe()
                    }
                }
                if (drainLocked(dec) > 0) {
                    pendingSinceMs = 0L
                    onPresented()
                } else if (pendingSinceMs != 0L && SystemClock.elapsedRealtime() - pendingSinceMs >= 2500L) {
                    Log.w(TAG, "No decoder output for $mime after 2.5s")
                    recover(mime)
                }
            } catch (e: Exception) {
                Log.w(TAG, "Could not decode $mime", e)
                recover(mime)
            }
        }
    }

    private fun drainLocked(dec: MediaCodec): Int {
        var count = 0
        while (true) {
            val outIdx = dec.dequeueOutputBuffer(bufferInfo, 0L)
            when {
                outIdx >= 0 -> {
                    val render = bufferInfo.size > 0 && bufferInfo.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG == 0
                    dec.releaseOutputBuffer(outIdx, render)
                    if (render) count++
                }
                outIdx == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                    val fmt = dec.outputFormat
                    val w = if (fmt.containsKey(MediaFormat.KEY_WIDTH)) fmt.getInteger(MediaFormat.KEY_WIDTH) else 0
                    val h = if (fmt.containsKey(MediaFormat.KEY_HEIGHT)) fmt.getInteger(MediaFormat.KEY_HEIGHT) else 0
                    if (w > 0 && h > 0) {
                        onSizeChanged(w, h, configuredRotation)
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
        pendingSinceMs = 0L
        currentMime = ""
        waitingForKeyFrame = true
        if (dec != null) {
            runCatching { dec.stop() }
            runCatching { dec.release() }
        }
    }
}
