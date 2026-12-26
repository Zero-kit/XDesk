package com.xdesk.mobile.stream

import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaFormat
import android.os.Build
import android.os.SystemClock
import android.util.Log
import android.view.Surface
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
    private val onOutputChanged: (String) -> Unit,
    private val fixedSource: Boolean,
    private val onIncompatibleSource: (String) -> Unit,
) {
    companion object {
        private const val TAG = "XDeskVideoDec"
    }

    private val running = AtomicBoolean(true)
    private val queue = DecoderFrameQueue()
    private val lock = Any()
    private var codec: MediaCodec? = null
    @Volatile private var requestedRotation = initialRotation
    private var configuredRotation = initialRotation
    private var currentMime: String = ""
    private var waitingForKeyFrame = true
    private val bufferInfo = MediaCodec.BufferInfo()
    private var ptsUs = 0L
    private val output = DecoderOutputWindow()
    private var lastRecoveryMs = -3000L
    private var inputCapacity = 2 * 1024 * 1024
    private var safeSettings = false
    @Volatile private var requestedH264 = false
    private var configuredHdr10 = false
    private var outputLabel = ""
    private var publishedLabel = ""

    private val worker = Thread({
        android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_URGENT_DISPLAY)
        while (running.get()) {
            val frame = try {
                queue.poll(output.queueWaitMs())
            } catch (_: InterruptedException) {
                break
            }
            // Delayed output still needs draining when a static desktop stops sending.
            processFrame(frame)
            if (running.get() && queue.needsKeyframe(SystemClock.elapsedRealtime())) onRequestKeyframe()
        }
        releaseCodec()
    }, "XDeskMediaCodec").apply { start() }

    // The Go callback reports AV1 random-access readiness and the actual
    // transport color flag. Neither can be inferred from the requested codec.
    fun decodeFrame(data: ByteArray, codecName: String, av1Key: Boolean, hdr10: Boolean) {
        if (!running.get() || data.isEmpty()) return
        val mime = videoMime(codecName)
        if (requestedH264 && mime != MediaFormat.MIMETYPE_VIDEO_AVC) return
        queue.offer(EncodedFrame(data, mime, av1Key, hdr10 && mime == MediaFormat.MIMETYPE_VIDEO_HEVC))
    }

    fun setRotation(degrees: Int) {
        if (requestedRotation == degrees) return
        requestedRotation = degrees
        // Surface rotation is fixed at configure time. Switch on a decodable frame.
        onRequestKeyframe()
    }

    private fun configureLocked(mime: String, rotation: Int, hdr10: Boolean) {
        releaseCodecLocked()
        val format = MediaFormat.createVideoFormat(mime, 1920, 1080).apply {
            setInteger(MediaFormat.KEY_ROTATION, rotation)
            if (hdr10) setInteger(MediaFormat.KEY_PROFILE, MediaCodecInfo.CodecProfileLevel.HEVCProfileMain10)
            setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, inputCapacity)
            if (!safeSettings) {
                setInteger(MediaFormat.KEY_PRIORITY, 0)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
                }
            }
        }
        val name = if (hdr10) hardwareVideoCodecs.main10Decoder else hardwareVideoCodecs.decoders[mime]
        // Keep the platform AVC decoder as a last resort on devices that
        // expose no named hardware decoder. Never silently use software AV1.
        val dec = when {
            name != null -> MediaCodec.createByCodecName(name)
            mime == MediaFormat.MIMETYPE_VIDEO_AVC -> MediaCodec.createDecoderByType(mime)
            else -> {
                fallbackToAvc(mime)
                return
            }
        }
        codec = dec
        dec.configure(format, surface, null, 0)
        dec.start()
        configuredRotation = rotation
        configuredHdr10 = hdr10
        outputLabel = videoName(mime)
        currentMime = mime
        waitingForKeyFrame = true
        ptsUs = 0L
        Log.i(TAG, "MediaCodec started for $mime")
    }

    private fun fallbackToAvc(mime: String) {
        if (requestedH264) return
        requestedH264 = true
        safeSettings = false
        if (fixedSource) onIncompatibleSource(videoName(mime)) else onPreferH264()
    }

    private fun recover(mime: String) {
        releaseCodecLocked()
        val now = SystemClock.elapsedRealtime()
        // A second failure may occur immediately when configuring a vendor
        // codec. Only rate-limit repeated IDR requests, never the AVC switch.
        if (safeSettings && mime != MediaFormat.MIMETYPE_VIDEO_AVC) {
            fallbackToAvc(mime)
            return
        }
        if (safeSettings && now - lastRecoveryMs < 1000L) return
        safeSettings = true
        lastRecoveryMs = now
        onRequestKeyframe()
    }

    private fun processFrame(frame: EncodedFrame?) {
        synchronized(lock) {
            if (!running.get() || !surface.isValid) return
            val mime = frame?.mime ?: currentMime
            try {
                if (frame != null && requestedH264 && mime != MediaFormat.MIMETYPE_VIDEO_AVC) return
                if (frame != null && (codec == null || currentMime != mime || configuredHdr10 != frame.hdr10)) {
                    if (frame.kind == FrameKind.DELTA) {
                        queue.inputDropped()
                        return
                    }
                    configureLocked(mime, requestedRotation, frame.hdr10)
                } else if (frame != null && frame.kind != FrameKind.DELTA && configuredRotation != requestedRotation) {
                    configureLocked(mime, requestedRotation, frame.hdr10)
                }
                val dec = codec ?: return
                if (frame != null) {
                    if (waitingForKeyFrame && frame.kind == FrameKind.DELTA) {
                        queue.inputDropped()
                        return
                    }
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
                        waitingForKeyFrame = frame.kind == FrameKind.CONFIG
                        if (!waitingForKeyFrame) output.queued(ptsUs, SystemClock.elapsedRealtime())
                        ptsUs += 16_667L
                    } else {
                        waitingForKeyFrame = true
                        queue.inputDropped()
                    }
                }
                if (drainLocked(dec) > 0) {
                    onPresented()
                } else if (output.stalled(SystemClock.elapsedRealtime())) {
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
        while (running.get()) {
            val waitUs = output.dequeueWaitUs(SystemClock.elapsedRealtime(), queue.hasInput)
            val outIdx = dec.dequeueOutputBuffer(bufferInfo, waitUs)
            when {
                outIdx >= 0 -> {
                    val render = bufferInfo.size > 0 && bufferInfo.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG == 0
                    dec.releaseOutputBuffer(outIdx, render)
                    if (render) {
                        if (publishedLabel != outputLabel) {
                            publishedLabel = outputLabel
                            onOutputChanged(outputLabel)
                        }
                        output.presented(bufferInfo.presentationTimeUs, SystemClock.elapsedRealtime())
                        count++
                    }
                }
                outIdx == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                    val fmt = dec.outputFormat
                    val pq = fmt.containsKey(MediaFormat.KEY_COLOR_TRANSFER) &&
                        fmt.getInteger(MediaFormat.KEY_COLOR_TRANSFER) == MediaFormat.COLOR_TRANSFER_ST2084
                    val bt2020 = fmt.containsKey(MediaFormat.KEY_COLOR_STANDARD) &&
                        fmt.getInteger(MediaFormat.KEY_COLOR_STANDARD) == MediaFormat.COLOR_STANDARD_BT2020
                    outputLabel = outputVideoLabel(currentMime, configuredHdr10, bt2020, pq)
                    val w = if (fmt.containsKey(MediaFormat.KEY_WIDTH)) fmt.getInteger(MediaFormat.KEY_WIDTH) else 0
                    val h = if (fmt.containsKey(MediaFormat.KEY_HEIGHT)) fmt.getInteger(MediaFormat.KEY_HEIGHT) else 0
                    if (w > 0 && h > 0) {
                        onSizeChanged(w, h, configuredRotation)
                    }
                }
                outIdx == MediaCodec.INFO_TRY_AGAIN_LATER && waitUs > 0L -> continue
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
        output.clear()
        currentMime = ""
        waitingForKeyFrame = true
        if (dec != null) {
            runCatching { dec.stop() }
            runCatching { dec.release() }
        }
    }
}
