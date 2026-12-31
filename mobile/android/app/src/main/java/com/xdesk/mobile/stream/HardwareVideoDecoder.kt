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
    private val onPresented: (routeId: Long, dropped: Long, lateAv1: Boolean) -> Unit,
    private val onDecoderFailed: (routeId: Long) -> Boolean,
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
    private var routeId = 0L
    private var awaitingFallback = false
    private var configuredHdr10 = false
    private var outputLabel = ""
    private var publishedLabel = ""
    private data class Av1Format(val name: String, val width: Int, val height: Int)
    @Volatile private var av1Format: Av1Format? = null
    private var configuredAv1Format: Av1Format? = null
    @Volatile private var frameRate = 0

    private val worker = Thread({
        try {
            android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_URGENT_DISPLAY)
            while (running.get()) {
                val frame = try {
                    queue.poll(output.queueWaitMs(SystemClock.elapsedRealtime()))
                } catch (_: InterruptedException) {
                    break
                }
                // Delayed output still needs draining when a static desktop stops sending.
                processFrame(frame)
                if (running.get() && queue.needsKeyframe(SystemClock.elapsedRealtime())) onRequestKeyframe()
            }
        } finally {
            running.set(false)
            queue.clear()
            releaseCodec()
        }
    }, "XDeskMediaCodec").apply { start() }

    // The Go callback reports AV1 random-access readiness and the actual
    // transport color flag. Neither can be inferred from the requested codec.
    fun decodeFrame(data: ByteArray, codecName: String, kind: Int, hdr10: Boolean, routeId: Long) {
        if (!running.get() || data.isEmpty()) return
        val mime = videoMime(codecName)
        queue.offer(EncodedFrame(data, mime, FrameKind.fromBridge(kind), hdr10 && mime == MediaFormat.MIMETYPE_VIDEO_HEVC, routeId))
    }

    fun setRotation(degrees: Int) {
        if (requestedRotation == degrees) return
        requestedRotation = degrees
        // Surface rotation is fixed at configure time. Switch on a decodable frame.
        onRequestKeyframe()
    }

    internal fun setSource(display: SourceDisplay, decoder: Av1Decoder?, fpsCap: Int) {
        av1Format = decoder?.let {
            if (display.width > 0 && display.height > 0) Av1Format(it.name, display.width, display.height)
            else Av1Format(it.name, 1920, 1080)
        }
        setFrameRate(display.targetFps(fpsCap))
    }

    internal fun setFrameRate(fps: Int) {
        if (frameRate == fps || fps !in 2..144) return
        frameRate = fps
        // Hint only. Android remains free to keep its current display mode.
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R && surface.isValid) {
            runCatching { surface.setFrameRate(fps.toFloat(), Surface.FRAME_RATE_COMPATIBILITY_DEFAULT) }
        }
    }

    private fun configureLocked(mime: String, rotation: Int, hdr10: Boolean) {
        releaseCodecLocked()
        val av1 = if (mime == AV1_MIME) av1Format else null
        val format = MediaFormat.createVideoFormat(mime, av1?.width ?: 1920, av1?.height ?: 1080).apply {
            setInteger(MediaFormat.KEY_ROTATION, rotation)
            if (hdr10) setInteger(MediaFormat.KEY_PROFILE, MediaCodecInfo.CodecProfileLevel.HEVCProfileMain10)
            setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, inputCapacity)
            if (!safeSettings) {
                setInteger(MediaFormat.KEY_PRIORITY, 0)
                if (av1 != null && frameRate > 0) setFloat(MediaFormat.KEY_OPERATING_RATE, frameRate.toFloat())
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
                }
            }
        }
        val name = if (hdr10) hardwareVideoCodecs.main10Decoder else av1?.name ?: hardwareVideoCodecs.decoders[mime]
        // Keep the platform AVC decoder as a last resort on devices that
        // expose no named hardware decoder. Never silently use software AV1.
        val dec = when {
            name != null -> MediaCodec.createByCodecName(name)
            mime == MediaFormat.MIMETYPE_VIDEO_AVC -> MediaCodec.createDecoderByType(mime)
            else -> {
                fallback(mime)
                return
            }
        }
        codec = dec
        dec.configure(format, surface, null, 0)
        dec.start()
        configuredRotation = rotation
        configuredAv1Format = av1
        configuredHdr10 = hdr10
        outputLabel = videoName(mime)
        currentMime = mime
        waitingForKeyFrame = true
        ptsUs = 0L
        Log.i(TAG, "MediaCodec started for $mime")
    }

    private fun fallback(mime: String): Boolean {
        if (routeId != queue.routeId || !running.get()) return true
        awaitingFallback = if (fixedSource) {
            if (mime == MediaFormat.MIMETYPE_VIDEO_AVC) return false
            onIncompatibleSource(videoName(mime))
            true
        } else {
            // Go owns the negotiated SPS and range for this decoder instance.
            // A Main10 failure can use HEVC SDR, and AVC 4:4:4 can use 4:2:0.
            onDecoderFailed(routeId)
        }
        return awaitingFallback
    }

    private fun recover(mime: String) {
        releaseCodecLocked()
        if (routeId != queue.routeId || !running.get()) return
        val now = SystemClock.elapsedRealtime()
        // A second failure may occur immediately when configuring a vendor
        // codec. Only rate-limit repeated IDR requests, never a format change.
        if (safeSettings && fallback(mime)) return
        if (safeSettings && now - lastRecoveryMs < 1000L) return
        safeSettings = true
        lastRecoveryMs = now
        onRequestKeyframe()
    }

    private fun processFrame(frame: EncodedFrame?) {
        synchronized(lock) {
            if (!running.get() || !surface.isValid) return
            if ((frame?.routeId ?: routeId) != queue.routeId) return
            if (frame != null && frame.routeId != routeId) {
                // MediaCodec can emit delayed WS pictures even on a static
                // desktop. Never reuse its pending output on another route.
                releaseCodecLocked()
                routeId = frame.routeId
                safeSettings = false
                awaitingFallback = false
            }
            if (awaitingFallback) return
            val mime = frame?.mime ?: currentMime
            try {
                if (frame != null && (codec == null || currentMime != mime || configuredHdr10 != frame.hdr10)) {
                    if (frame.kind == FrameKind.DELTA) {
                        queue.inputDropped(routeId)
                        return
                    }
                    configureLocked(mime, requestedRotation, frame.hdr10)
                } else if (frame != null && frame.kind != FrameKind.DELTA &&
                    (configuredRotation != requestedRotation || (mime == AV1_MIME && configuredAv1Format != av1Format))) {
                    configureLocked(mime, requestedRotation, frame.hdr10)
                }
                val dec = codec ?: return
                if (frame != null) {
                    if (waitingForKeyFrame && frame.kind == FrameKind.DELTA) {
                        queue.inputDropped(routeId)
                        return
                    }
                    // A codec with all its output slots occupied can refuse
                    // input. Drain ready pictures during the same 8 ms budget
                    // instead of dropping a reference and requesting an IDR.
                    var index = dec.dequeueInputBuffer(0L)
                    for (attempt in 1..4) {
                        if (index >= 0) break
                        drainLocked(dec, waitForOutput = false)
                        if (!running.get() || routeId != queue.routeId) return
                        index = dec.dequeueInputBuffer(2_000L)
                    }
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
                        // Retain monotonic timestamps even for a network burst.
                        ptsUs = maxOf(ptsUs + 1, frame.receivedUs)
                        dec.queueInputBuffer(index, 0, frame.data.size, ptsUs, 0)
                        waitingForKeyFrame = frame.kind == FrameKind.CONFIG
                        if (!waitingForKeyFrame) output.queued(ptsUs, SystemClock.elapsedRealtime())
                    } else {
                        waitingForKeyFrame = true
                        queue.inputDropped(routeId, picture = frame.kind != FrameKind.CONFIG)
                    }
                }
                drainLocked(dec)
                if (output.stalled(SystemClock.elapsedRealtime())) {
                    Log.w(TAG, "No decoder output for $mime after 2.5s")
                    recover(mime)
                }
            } catch (e: Exception) {
                Log.w(TAG, "Could not decode $mime", e)
                recover(mime)
            }
        }
    }

    private fun drainLocked(dec: MediaCodec, waitForOutput: Boolean = true) {
        while (running.get() && routeId == queue.routeId) {
            val waitUs = if (waitForOutput) output.dequeueWaitUs(SystemClock.elapsedRealtime(), queue.hasInput) else 0L
            val outIdx = dec.dequeueOutputBuffer(bufferInfo, waitUs)
            when {
                outIdx >= 0 -> {
                    val render = routeId == queue.routeId && bufferInfo.size > 0 &&
                        bufferInfo.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG == 0
                    dec.releaseOutputBuffer(outIdx, render)
                    if (render) {
                        if (publishedLabel != outputLabel) {
                            publishedLabel = outputLabel
                            onOutputChanged(outputLabel)
                        }
                        output.presented(bufferInfo.presentationTimeUs, SystemClock.elapsedRealtime())
                        // Count every rendered picture, including multiple
                        // outputs in one drain, for live AV1 throughput.
                        val late = currentMime == AV1_MIME && !fixedSource &&
                            lateAv1Output(bufferInfo.presentationTimeUs, System.nanoTime() / 1000L)
                        onPresented(routeId, queue.takeDropped(routeId), late)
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
    }

    fun release() {
        if (!running.compareAndSet(true, false)) return
        queue.clear()
        worker.interrupt()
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
