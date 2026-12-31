package com.xdesk.mobile.share

import com.xdesk.mobile.data.AuthSession
import com.xdesk.mobile.data.generateEndpointKey
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.hardware.display.DisplayManager
import android.hardware.display.VirtualDisplay
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioPlaybackCaptureConfiguration
import android.media.AudioRecord
import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaFormat
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.os.IBinder
import android.os.Process
import android.os.SystemClock
import android.util.Log
import android.view.Surface
import android.widget.Toast
import androidx.core.app.NotificationCompat
import com.xdesk.core.mobilecore.Mobilecore
import com.xdesk.core.mobilecore.ScreenHost
import com.xdesk.core.mobilecore.ScreenHostConfig
import com.xdesk.core.mobilecore.ScreenHostListener
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.MainActivity
import com.xdesk.mobile.stream.hardwareVideoCodecs
import com.xdesk.mobile.stream.videoMime
import com.xdesk.mobile.data.PrefsStore
import com.xdesk.mobile.data.matchingReference
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.util.concurrent.atomic.AtomicBoolean

data class ScreenShareState(
    val sharing: Boolean = false,
    val status: String = "idle",
    val codec: String = "h264",
    val quality: String = "balanced",
    val audioActive: Boolean = false,
    val viewerCount: Int = 0,
    val error: String = "",
) {
    fun audioChecked(preference: Boolean): Boolean = if (sharing) audioActive else preference
}

/**
 * View-only Android screen sharing service using MediaProjection + hardware MediaCodec
 * (H.264 / H.265 / AV1) + optional AudioPlaybackCaptureConfiguration (Android 10+)
 * feeding pure-Go mobilecore.ScreenHost (WebRTC + QUIC + WS-Relay).
 */
class ScreenShareService : Service() {

    companion object {
        private const val CHANNEL_ID = "xdesk_screen_share"
        private const val NOTIF_ID = 1002
        private const val AUDIO_FRAME_BYTES = 48_000 / 50 * 2 * 2 // 20 ms of stereo PCM16

        const val ACTION_START = "com.xdesk.mobile.action.START_SCREEN_SHARE"
        const val ACTION_STOP = "com.xdesk.mobile.action.STOP_SCREEN_SHARE"

        const val EXTRA_RESULT_CODE = "result_code"
        const val EXTRA_RESULT_DATA = "result_data"
        const val EXTRA_SESSION_REF = "session_ref"
        const val EXTRA_DEVICE_ID = "device_id"
        const val EXTRA_DEVICE_NAME = "device_name"
        const val EXTRA_CODEC = "codec"
        const val EXTRA_QUALITY = "quality"
        const val EXTRA_SHARE_AUDIO = "share_audio"

        // Stops and starts from successive service instances share one work queue.
        private val capture by lazy {
            val thread = HandlerThread("xdesk-screen-capture").apply { start() }
            Handler(thread.looper)
        }

        private val _state = MutableStateFlow(ScreenShareState())
        val state: StateFlow<ScreenShareState> = _state.asStateFlow()

        fun start(
            context: Context,
            resultCode: Int,
            resultData: Intent,
            sessionRef: String,
            deviceId: String,
            deviceName: String,
            codec: String = "auto",
            quality: String = "balanced",
            shareAudio: Boolean = false,
        ) {
            if (resultCode != android.app.Activity.RESULT_OK || sessionRef.isBlank() || deviceId.isBlank()) {
                _state.value = ScreenShareState(status = "error", error = context.getString(R.string.missing_screen_sharing_parameters))
                return
            }
            val intent = Intent(context, ScreenShareService::class.java).apply {
                action = ACTION_START
                putExtra(EXTRA_RESULT_CODE, resultCode)
                putExtra(EXTRA_RESULT_DATA, resultData)
                putExtra(EXTRA_SESSION_REF, sessionRef)
                putExtra(EXTRA_DEVICE_ID, deviceId)
                putExtra(EXTRA_DEVICE_NAME, deviceName)
                putExtra(EXTRA_CODEC, codec)
                putExtra(EXTRA_QUALITY, quality)
                putExtra(EXTRA_SHARE_AUDIO, shareAudio)
            }
            try {
                context.startForegroundService(intent)
            } catch (error: RuntimeException) {
                Log.w("XDeskShare", "Could not launch foreground service", error)
                _state.value = ScreenShareState(status = "error", error = context.getString(R.string.could_not_start_screen_sharing))
            }
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, ScreenShareService::class.java))
        }
    }

    private val running = AtomicBoolean(false)
    private val destroyed = AtomicBoolean(false)
    private var generation = 0L
    private var projection: MediaProjection? = null
    private var projectionCallback: MediaProjection.Callback? = null
    private var virtualDisplay: VirtualDisplay? = null
    private var encoder: MediaCodec? = null
    private var inputSurface: Surface? = null
    private var screenHost: ScreenHost? = null
    private var drainThread: Thread? = null
    private var audioRecord: AudioRecord? = null
    private var audioThread: Thread? = null
    private var activeCodecName = "h264"
    private var activeProfile = ShareVideoProfile.Balanced
    private var activeW = 720
    private var activeH = 1280
    private var activeDpi = 320

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                capture.post {
                    stopSharing()
                    stopSelfResult(startId)
                }
                return START_NOT_STICKY
            }
            ACTION_START -> {
                val nm = getSystemService(NotificationManager::class.java)
                nm.createNotificationChannel(
                    NotificationChannel(CHANNEL_ID, msgText(R.string.xdesk_screen_sharing), NotificationManager.IMPORTANCE_LOW)
                )
                val notification = notification(msgText(R.string.sharing_screen_view_only))
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    startForeground(NOTIF_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION)
                } else {
                    startForeground(NOTIF_ID, notification)
                }
                val resultCode = intent.getIntExtra(EXTRA_RESULT_CODE, 0)
                @Suppress("DEPRECATION")
                val resultData = intent.getParcelableExtra<Intent>(EXTRA_RESULT_DATA)
                val sessionRef = intent.getStringExtra(EXTRA_SESSION_REF)
                val deviceId = intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty()
                val deviceName = intent.getStringExtra(EXTRA_DEVICE_NAME).orEmpty().ifBlank { "Android (${Build.MODEL})" }
                val prefCodec = intent.getStringExtra(EXTRA_CODEC).orEmpty().ifBlank { "auto" }
                val profile = ShareVideoProfile.resolve(intent.getStringExtra(EXTRA_QUALITY))
                val shareAudio = intent.getBooleanExtra(EXTRA_SHARE_AUDIO, false)

                if (resultData == null || resultCode != android.app.Activity.RESULT_OK || sessionRef.isNullOrBlank() || deviceId.isBlank()) {
                    capture.post {
                        stopSharing()
                        if (!destroyed.get()) {
                            _state.value = ScreenShareState(status = "error", error = msgText(R.string.missing_screen_sharing_parameters))
                            if (stopSelfResult(startId)) stopForeground(STOP_FOREGROUND_REMOVE)
                        }
                    }
                    return START_NOT_STICKY
                }
                capture.post {
                    if (destroyed.get()) return@post
                    val session = PrefsStore(this).loadSession().matchingReference(sessionRef)
                    if (session == null) {
                        stopSharing()
                        stopSelfResult(startId)
                        return@post
                    }
                    startSharing(startId, resultCode, resultData, session, deviceId, deviceName, prefCodec, shareAudio, profile)
                }
            }
        }
        return START_NOT_STICKY
    }

    private fun notification(contentText: String): Notification {
        val openIntent = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val stopIntent = PendingIntent.getService(
            this,
            1,
            Intent(this, ScreenShareService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.presence_video_online)
            .setContentTitle(msgText(R.string.xdesk_is_sharing_this_screen))
            .setContentText(contentText)
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(0, msgText(R.string.stop_sharing), stopIntent)
            .build()

    }

    private fun startVideoEncoder(w: Int, h: Int, requestSdr: Boolean = true): Pair<MediaCodec, Surface> {
        val mime = videoMime(activeCodecName)
        val fps = activeProfile.fps
        val format = MediaFormat.createVideoFormat(mime, w, h).apply {
            setInteger(MediaFormat.KEY_COLOR_FORMAT, MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface)
            if (requestSdr) {
                setInteger(MediaFormat.KEY_COLOR_STANDARD, MediaFormat.COLOR_STANDARD_BT709)
                setInteger(MediaFormat.KEY_COLOR_RANGE, MediaFormat.COLOR_RANGE_LIMITED)
                setInteger(MediaFormat.KEY_COLOR_TRANSFER, MediaFormat.COLOR_TRANSFER_SDR_VIDEO)
            }
            setInteger(MediaFormat.KEY_BIT_RATE, activeProfile.bitrateKbps(activeCodecName) * 1000)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                setFloat(MediaFormat.KEY_MAX_FPS_TO_ENCODER, fps.toFloat())
            }
            setInteger(MediaFormat.KEY_FRAME_RATE, fps)
            setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 2)
            setInteger(MediaFormat.KEY_PRIORITY, 0)
        }
        val name = hardwareVideoCodecs.encoders[mime]
        val codec = if (name != null) MediaCodec.createByCodecName(name) else {
            check(mime == MediaFormat.MIMETYPE_VIDEO_AVC)
            MediaCodec.createEncoderByType(mime)
        }
        var surface: Surface? = null
        try {
            codec.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE)
            surface = codec.createInputSurface()
            codec.start()
            return codec to surface
        } catch (e: Exception) {
            runCatching { codec.release() }
            runCatching { surface?.release() }
            // Some vendor codecs reject optional color keys. Retry once with a fresh codec.
            if (requestSdr && (e is IllegalArgumentException || e is MediaCodec.CodecException)) {
                Log.w("XDeskShare", "Retrying encoder with device color defaults", e)
                return startVideoEncoder(w, h, requestSdr = false)
            }
            throw e
        }
    }

    private fun handleContentResize(newW: Int, newH: Int) {
        if (!running.get()) return
        if (newW <= 0 || newH <= 0) return
        val (encW, encH) = activeProfile.encodedSize(newW, newH)
        if (encW == activeW && encH == activeH) return
        val host = screenHost ?: return
        val vd = virtualDisplay ?: return

        val (newCodec, newSurface) = try {
            startVideoEncoder(encW, encH)
        } catch (e: Exception) {
            Log.w("XDeskShare", "Could not create resized encoder", e)
            return
        }
        try {
            vd.resize(encW, encH, activeDpi)
            vd.surface = newSurface
        } catch (e: Exception) {
            runCatching { vd.resize(activeW, activeH, activeDpi) }
            runCatching { vd.surface = inputSurface }
            releaseVideo(newCodec, newSurface)
            Log.w("XDeskShare", "Could not switch capture surface", e)
            return
        }
        val oldEncoder = encoder
        val oldSurface = inputSurface
        stopReader(drainThread) { releaseVideo(oldEncoder, oldSurface) }
        encoder = newCodec
        inputSurface = newSurface
        activeW = encW
        activeH = encH
        host.updateResolution(encW.toLong(), encH.toLong())
        drainThread = startDrain(newCodec, host)
    }

    private fun openPlaybackCapture(mp: MediaProjection): AudioRecord? {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q ||
            checkSelfPermission(Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED
        ) return null
        var candidate: AudioRecord? = null
        return runCatching {
            val sampleRate = 48_000
            val channelMask = AudioFormat.CHANNEL_IN_STEREO
            val encoding = AudioFormat.ENCODING_PCM_16BIT
            val minBuf = AudioRecord.getMinBufferSize(sampleRate, channelMask, encoding).coerceAtLeast(AUDIO_FRAME_BYTES * 4)

            val config = AudioPlaybackCaptureConfiguration.Builder(mp)
                .addMatchingUsage(AudioAttributes.USAGE_MEDIA)
                .addMatchingUsage(AudioAttributes.USAGE_GAME)
                .addMatchingUsage(AudioAttributes.USAGE_UNKNOWN)
                .build()

            val rec = AudioRecord.Builder()
                .setAudioFormat(
                    AudioFormat.Builder()
                        .setEncoding(encoding)
                        .setSampleRate(sampleRate)
                        .setChannelMask(channelMask)
                        .build()
                )
                .setBufferSizeInBytes(minBuf)
                .setAudioPlaybackCaptureConfig(config)
                .build()

            candidate = rec
            check(rec.state == AudioRecord.STATE_INITIALIZED)
            rec.startRecording()
            check(rec.recordingState == AudioRecord.RECORDSTATE_RECORDING)
            rec
        }.getOrElse {
            Log.w("XDeskShareAudio", "Could not start playback capture", it)
            runCatching { candidate?.release() }
            null
        }
    }

    private fun startAudioReader(rec: AudioRecord, host: ScreenHost) {
        val expectedGeneration = generation
        audioThread = Thread({
            runCatching { Process.setThreadPriority(Process.THREAD_PRIORITY_AUDIO) }
            val buf = ByteArray(AUDIO_FRAME_BYTES)
            var used = 0
            runCatching {
                while (running.get() && !Thread.currentThread().isInterrupted) {
                    val read = rec.read(buf, used, buf.size - used, AudioRecord.READ_BLOCKING)
                    if (read <= 0) {
                        if (running.get()) Log.w("XDeskShareAudio", "AudioRecord read stopped ($read)")
                        break
                    }
                    used += read
                    if (used == buf.size && running.get() && !Thread.currentThread().isInterrupted) {
                        if (host.needsAudioFrame()) host.pushAudioPCM(buf)
                        used = 0
                    }
                }
            }.onFailure {
                if (running.get()) Log.w("XDeskShareAudio", "Playback capture stopped", it)
            }
            // Do not turn a late shutdown callback into an error on a new share.
            if (running.get()) forCapture(expectedGeneration) {
                if (audioRecord === rec && screenHost === host && running.get()) {
                    audioRecord = null
                    runCatching { rec.release() }
                    host.audioCaptureStopped()
                    _state.value = _state.value.copy(audioActive = false)
                    Handler(mainLooper).post {
                        Toast.makeText(this, msgText(R.string.share_audio_unavailable), Toast.LENGTH_LONG).show()
                    }
                }
            }
        }, "xdesk-screen-audio").apply { start() }
    }

    private fun startSharing(
        startId: Int,
        resultCode: Int,
        resultData: Intent,
        session: AuthSession,
        deviceId: String,
        deviceName: String,
        prefCodec: String,
        shareAudio: Boolean,
        profile: ShareVideoProfile,
    ) {
        stopSharing()
        val currentGeneration = generation
        try {
            val metrics = resources.displayMetrics
            activeProfile = profile
            activeDpi = metrics.densityDpi.coerceAtLeast(160)

            val mgr = getSystemService(Context.MEDIA_PROJECTION_SERVICE) as MediaProjectionManager
            val mp = mgr.getMediaProjection(resultCode, resultData)
                ?: throw IllegalStateException(msgText(R.string.screen_capture_permission_denied))
            projection = mp
            val callback = object : MediaProjection.Callback() {
                override fun onStop() {
                    if (projection === mp) {
                        stopSharing()
                        stopSelfResult(startId)
                    }
                }

                override fun onCapturedContentResize(width: Int, height: Int) {
                    if (projection === mp) {
                        handleContentResize(width, height)
                    }
                }
            }
            projectionCallback = callback
            mp.registerCallback(callback, capture)

            fun startProfile(): Pair<MediaCodec, Surface> {
                val (w, h) = activeProfile.encodedSize(metrics.widthPixels, metrics.heightPixels)
                activeW = w
                activeH = h
                // Hardware capability lists can overstate the accepted frame
                // rate or size. Fall back before publishing a fixed-codec share.
                for (codec in hardwareVideoCodecs.encoderChoices(prefCodec)) {
                    activeCodecName = codec
                    try {
                        return startVideoEncoder(w, h)
                    } catch (e: Exception) {
                        if (codec == "h264") throw e
                        Log.w("XDeskShare", "Cannot encode $codec at ${w}x$h", e)
                    }
                }
                error("No video encoder candidate")
            }
            val (codec, surface) = try {
                startProfile()
            } catch (error: Exception) {
                if (profile != ShareVideoProfile.High) throw error
                activeProfile = ShareVideoProfile.Balanced
                startProfile()
            }
            val encW = activeW
            val encH = activeH
            encoder = codec
            inputSurface = surface

            virtualDisplay = mp.createVirtualDisplay(
                "XDeskScreenShare",
                encW,
                encH,
                activeDpi,
                DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                surface,
                null,
                null,
            )

            val playback = if (shareAudio) openPlaybackCapture(mp) else null
            audioRecord = playback
            if (shareAudio && playback == null) {
                Handler(mainLooper).post {
                    Toast.makeText(this, msgText(R.string.share_audio_unavailable), Toast.LENGTH_LONG).show()
                }
            }
            val cfg = ScreenHostConfig().apply {
                setServerURL(session.serverUrl)
                setToken(session.token)
                // A fresh key is valid only for this authorized view-only capture.
                setEndpointKey(generateEndpointKey())
                setAccountAccess(true)
                setDeviceID(deviceId)
                setDeviceName(deviceName)
                setOS("Android ${Build.VERSION.RELEASE}")
                setVersion(BuildConfig.VERSION_NAME)
                setWidth(encW.toLong())
                setHeight(encH.toLong())
                setFPS(activeProfile.fps.toLong())
                setQuality(activeProfile.quality)
                setBitrateKbps(activeProfile.bitrateKbps(activeCodecName).toLong())
                setCodec(activeCodecName)
                setAudioEnabled(playback != null)
            }

            val host = Mobilecore.newScreenHost(
                cfg,
                object : ScreenHostListener {
                    override fun onStatus(status: String?) = forCapture(currentGeneration) {
                        val s = status.orEmpty()
                        if (s == "stopped") {
                            val error = _state.value.error
                            stopSharing()
                            if (error.isNotBlank() && !destroyed.get()) {
                                _state.value = ScreenShareState(status = "error", error = error)
                            }
                            stopSelfResult(startId)
                            return@forCapture
                        }
                        _state.value = _state.value.copy(
                            sharing = true,
                            status = s,
                            codec = activeCodecName,
                            error = "",
                        )
                    }

                    override fun onViewerCount(count: Long) = forCapture(currentGeneration) {
                        val n = count.toInt()
                        _state.value = _state.value.copy(viewerCount = n)
                        val text = if (n > 0) msgText(R.string.viewer_count_codec, n, activeCodecName.uppercase()) else msgText(R.string.sharing_waiting_for_viewers)
                        getSystemService(NotificationManager::class.java).notify(NOTIF_ID, notification(text))
                    }

                    // One encoder serves all transports. Coalesce overlapping
                    // join, PLI and recovery requests, keeping a trailing retry.
                    private val syncPending = AtomicBoolean(false)
                    @Volatile private var nextSyncAt = 0L

                    override fun onKeyframeRequest() {
                        if (destroyed.get() || !syncPending.compareAndSet(false, true)) return
                        capture.postAtTime({
                            nextSyncAt = SystemClock.uptimeMillis() + 250L
                            syncPending.set(false)
                            if (destroyed.get() || generation != currentGeneration ||
                                screenHost?.needsVideoFrame(true) != true) return@postAtTime
                            runCatching {
                                encoder?.setParameters(Bundle().apply {
                                    putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0)
                                })
                            }
                        }, maxOf(nextSyncAt, SystemClock.uptimeMillis()))
                    }

                    override fun onError(msg: String?) = forCapture(currentGeneration) {
                        _state.value = _state.value.copy(error = msg.orEmpty())
                    }
                },
            )
            screenHost = host
            running.set(true)
            _state.value = ScreenShareState(sharing = true, status = "sharing", codec = activeCodecName,
                quality = activeProfile.quality, audioActive = playback != null)
            host.start()

            drainThread = startDrain(codec, host)
            if (playback != null) startAudioReader(playback, host)
        } catch (t: Throwable) {
            stopSharing()
            _state.value = ScreenShareState(
                sharing = false,
                status = "error",
                error = t.message ?: msgText(R.string.could_not_start_screen_sharing),
            )
            stopSelfResult(startId)
        }
    }

    private fun forCapture(expectedGeneration: Long, action: () -> Unit) {
        if (destroyed.get()) return
        capture.post {
            if (!destroyed.get() && expectedGeneration == generation) action()
        }
    }

    private fun startDrain(codec: MediaCodec, host: ScreenHost): Thread {
        val codecTag = activeCodecName
        return Thread({
            try {
                drainLoop(codec, host, codecTag)
            } catch (error: Exception) {
                capture.post {
                    if (!destroyed.get() && running.get() && encoder === codec) {
                        Log.w("XDeskShare", "Screen encoder stopped", error)
                        stopSharing(resetState = false)
                        _state.value = ScreenShareState(status = "error", error = msgText(R.string.screen_encoder_failed))
                        stopSelf()
                    }
                }
            }
        }, "xdesk-screen-encoder").apply { start() }
    }

    private fun drainLoop(codec: MediaCodec, host: ScreenHost, codecTag: String) {
        val info = MediaCodec.BufferInfo()
        while (running.get() && !Thread.currentThread().isInterrupted) {
            // A ready buffer wakes this call immediately. On a still screen
            // avoid waking 40 times per second just to check for shutdown.
            val outIdx = codec.dequeueOutputBuffer(info, 100_000L)
            if (outIdx == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED && codecTag == "av1") {
                // Some encoders publish av1C only in the format change event.
                val csd = codec.outputFormat.getByteBuffer("csd-0")?.duplicate()
                if (csd != null && csd.hasRemaining()) {
                    val bytes = ByteArray(csd.remaining())
                    csd.get(bytes)
                    host.pushCodecConfig(codecTag, bytes)
                }
            }
            if (outIdx >= 0) {
                try {
                    if (info.size > 0) {
                        val isConfig = (info.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0
                        val isKey = (info.flags and MediaCodec.BUFFER_FLAG_KEY_FRAME) != 0
                        if (!isConfig && !host.needsVideoFrame(isKey)) continue
                        val buf = codec.getOutputBuffer(outIdx) ?: continue
                        buf.position(info.offset)
                        buf.limit(info.offset + info.size)
                        val data = ByteArray(info.size)
                        buf.get(data)
                        if (!running.get() || Thread.currentThread().isInterrupted) break
                        if (isConfig) {
                            host.pushCodecConfig(codecTag, data)
                        } else {
                            host.pushEncodedFrame(codecTag, data, isKey)
                        }
                    }
                } finally {
                    runCatching { codec.releaseOutputBuffer(outIdx, false) }
                }
            }
        }
    }

    private fun stopReader(reader: Thread?, release: () -> Unit) {
        reader?.interrupt()
        reader?.join(600)
        if (reader != null && reader.isAlive) {
            // A reader can still be inside MediaCodec, AudioRecord or a Go call.
            Thread({
                reader.join()
                release()
            }, "xdesk-screen-release").start()
        } else {
            release()
        }
    }

    private fun releaseVideo(codec: MediaCodec?, surface: Surface?) {
        runCatching { codec?.stop() }
        runCatching { codec?.release() }
        runCatching { surface?.release() }
    }

    private fun stopSharing(resetState: Boolean = true) {
        generation++
        running.set(false)
        val previousHost = screenHost
        screenHost = null
        runCatching { previousHost?.stop() }
        val record = audioRecord
        runCatching { record?.stop() }
        stopReader(audioThread) { runCatching { record?.release() } }
        audioThread = null
        audioRecord = null

        runCatching { virtualDisplay?.release() }
        virtualDisplay = null
        val previousEncoder = encoder
        val previousSurface = inputSurface
        stopReader(drainThread) { releaseVideo(previousEncoder, previousSurface) }
        drainThread = null
        encoder = null
        inputSurface = null

        val previousProjection = projection
        projection = null
        projectionCallback?.let { callback ->
            runCatching { previousProjection?.unregisterCallback(callback) }
        }
        projectionCallback = null
        runCatching { previousProjection?.stop() }

        if (resetState && !destroyed.get()) _state.value = ScreenShareState()
    }

    override fun onDestroy() {
        destroyed.set(true)
        if (_state.value.status != "error") _state.value = ScreenShareState()
        capture.post { stopSharing(resetState = false) }
        super.onDestroy()
    }
}
