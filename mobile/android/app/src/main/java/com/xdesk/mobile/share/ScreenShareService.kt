package com.xdesk.mobile.share

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.hardware.display.DisplayManager
import android.hardware.display.VirtualDisplay
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioPlaybackCaptureConfiguration
import android.media.AudioRecord
import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaCodecList
import android.media.MediaFormat
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.os.IBinder
import android.os.Process
import android.util.Log
import android.view.Surface
import androidx.core.app.NotificationCompat
import com.xdesk.core.mobilecore.Mobilecore
import com.xdesk.core.mobilecore.ScreenHost
import com.xdesk.core.mobilecore.ScreenHostConfig
import com.xdesk.core.mobilecore.ScreenHostListener
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.MainActivity
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.util.concurrent.atomic.AtomicBoolean

data class ScreenShareState(
    val sharing: Boolean = false,
    val status: String = "idle",
    val codec: String = "h264",
    val viewerCount: Int = 0,
    val error: String = "",
)

/**
 * View-only Android screen sharing service using MediaProjection + hardware MediaCodec
 * (H.264 / H.265 / AV1) + optional AudioPlaybackCaptureConfiguration (Android 10+)
 * feeding pure-Go mobilecore.ScreenHost (WebRTC + QUIC + WS-Relay).
 */
class ScreenShareService : Service() {

    companion object {
        private const val CHANNEL_ID = "xdesk_screen_share"
        private const val NOTIF_ID = 1002

        const val ACTION_START = "com.xdesk.mobile.action.START_SCREEN_SHARE"
        const val ACTION_STOP = "com.xdesk.mobile.action.STOP_SCREEN_SHARE"

        const val EXTRA_RESULT_CODE = "result_code"
        const val EXTRA_RESULT_DATA = "result_data"
        const val EXTRA_SERVER_URL = "server_url"
        const val EXTRA_TOKEN = "token"
        const val EXTRA_DEVICE_ID = "device_id"
        const val EXTRA_DEVICE_NAME = "device_name"
        const val EXTRA_CODEC = "codec"
        const val EXTRA_SHARE_AUDIO = "share_audio"

        private val _state = MutableStateFlow(ScreenShareState())
        val state: StateFlow<ScreenShareState> = _state.asStateFlow()

        fun hasHardwareEncoder(mime: String): Boolean {
            return runCatching {
                val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
                list.codecInfos.any { info ->
                    if (!info.isEncoder) return@any false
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

        fun resolveEncoderCodec(preferred: String): Pair<String, String> {
            return when (preferred.trim().lowercase()) {
                "h264" -> "h264" to MediaFormat.MIMETYPE_VIDEO_AVC
                "av1" -> when {
                    hasHardwareEncoder("video/av01") -> "av1" to "video/av01"
                    hasHardwareEncoder(MediaFormat.MIMETYPE_VIDEO_HEVC) -> "h265" to MediaFormat.MIMETYPE_VIDEO_HEVC
                    else -> "h264" to MediaFormat.MIMETYPE_VIDEO_AVC
                }
                "h265", "hevc" -> if (hasHardwareEncoder(MediaFormat.MIMETYPE_VIDEO_HEVC)) {
                    "h265" to MediaFormat.MIMETYPE_VIDEO_HEVC
                } else {
                    "h264" to MediaFormat.MIMETYPE_VIDEO_AVC
                }
                else -> if (hasHardwareEncoder(MediaFormat.MIMETYPE_VIDEO_HEVC)) {
                    "h265" to MediaFormat.MIMETYPE_VIDEO_HEVC
                } else {
                    "h264" to MediaFormat.MIMETYPE_VIDEO_AVC
                }
            }
        }

        fun start(
            context: Context,
            resultCode: Int,
            resultData: Intent,
            serverUrl: String,
            token: String,
            deviceId: String,
            deviceName: String,
            codec: String = "auto",
            shareAudio: Boolean = false,
        ) {
            val intent = Intent(context, ScreenShareService::class.java).apply {
                action = ACTION_START
                putExtra(EXTRA_RESULT_CODE, resultCode)
                putExtra(EXTRA_RESULT_DATA, resultData)
                putExtra(EXTRA_SERVER_URL, serverUrl)
                putExtra(EXTRA_TOKEN, token)
                putExtra(EXTRA_DEVICE_ID, deviceId)
                putExtra(EXTRA_DEVICE_NAME, deviceName)
                putExtra(EXTRA_CODEC, codec)
                putExtra(EXTRA_SHARE_AUDIO, shareAudio)
            }
            context.startForegroundService(intent)
        }

        fun stop(context: Context) {
            val intent = Intent(context, ScreenShareService::class.java).apply {
                action = ACTION_STOP
            }
            context.startService(intent)
        }
    }

    private val running = AtomicBoolean(false)
    private val destroyed = AtomicBoolean(false)
    private lateinit var captureThread: HandlerThread
    private lateinit var capture: Handler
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
    private var activeMime = MediaFormat.MIMETYPE_VIDEO_AVC
    private var activeW = 720
    private var activeH = 1280
    private var activeDpi = 320

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        captureThread = HandlerThread("xdesk-screen-capture").apply { start() }
        capture = Handler(captureThread.looper)
    }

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
                val resultCode = intent.getIntExtra(EXTRA_RESULT_CODE, 0)
                @Suppress("DEPRECATION")
                val resultData = intent.getParcelableExtra<Intent>(EXTRA_RESULT_DATA)
                val serverUrl = intent.getStringExtra(EXTRA_SERVER_URL).orEmpty()
                val token = intent.getStringExtra(EXTRA_TOKEN).orEmpty()
                val deviceId = intent.getStringExtra(EXTRA_DEVICE_ID).orEmpty()
                val deviceName = intent.getStringExtra(EXTRA_DEVICE_NAME).orEmpty().ifBlank { "Android (${Build.MODEL})" }
                val prefCodec = intent.getStringExtra(EXTRA_CODEC).orEmpty().ifBlank { "auto" }
                val shareAudio = intent.getBooleanExtra(EXTRA_SHARE_AUDIO, false)

                if (resultData == null || serverUrl.isBlank() || token.isBlank() || deviceId.isBlank()) {
                    capture.post {
                        stopSharing()
                        _state.value = ScreenShareState(status = "error", error = msgText(R.string.missing_screen_sharing_parameters))
                        stopSelfResult(startId)
                    }
                    return START_NOT_STICKY
                }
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
                capture.post {
                    if (!destroyed.get()) {
                        startSharing(startId, resultCode, resultData, serverUrl, token, deviceId, deviceName, prefCodec, shareAudio)
                    }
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

    private fun computeEncodedSize(rawW: Int, rawH: Int): Pair<Int, Int> {
        val w = rawW.coerceAtLeast(360)
        val h = rawH.coerceAtLeast(360)
        val maxEdge = 1280f
        val scale = (maxEdge / maxOf(w, h)).coerceAtMost(1f)
        val encW = ((w * scale).toInt() / 16).coerceAtLeast(20) * 16
        val encH = ((h * scale).toInt() / 16).coerceAtLeast(20) * 16
        return encW to encH
    }

    private fun startVideoEncoder(w: Int, h: Int, mime: String, fps: Int): Pair<MediaCodec, Surface> {
        val format = MediaFormat.createVideoFormat(mime, w, h).apply {
            setInteger(MediaFormat.KEY_COLOR_FORMAT, MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface)
            setInteger(MediaFormat.KEY_BIT_RATE, if (mime == MediaFormat.MIMETYPE_VIDEO_AVC) 4_000_000 else 3_000_000)
            setInteger(MediaFormat.KEY_FRAME_RATE, fps)
            setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 2)
            setInteger(MediaFormat.KEY_PRIORITY, 0)
        }
        val codec = MediaCodec.createEncoderByType(mime)
        var surface: Surface? = null
        try {
            codec.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE)
            surface = codec.createInputSurface()
            codec.start()
            return codec to surface
        } catch (e: Exception) {
            runCatching { codec.release() }
            runCatching { surface?.release() }
            throw e
        }
    }

    private fun handleContentResize(newW: Int, newH: Int) {
        if (!running.get()) return
        val (encW, encH) = computeEncodedSize(newW, newH)
        if (encW == activeW && encH == activeH) return
        val host = screenHost ?: return
        val vd = virtualDisplay ?: return

        val (newCodec, newSurface) = try {
            startVideoEncoder(encW, encH, activeMime, 30)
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

    @SuppressLint("MissingPermission")
    private fun startAudioPlaybackCapture(mp: MediaProjection, host: ScreenHost) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) return
        runCatching {
            val sampleRate = 48_000
            val channelMask = AudioFormat.CHANNEL_IN_STEREO
            val encoding = AudioFormat.ENCODING_PCM_16BIT
            val frameBytes = sampleRate / 50 * 2 * 2 // 20ms, stereo PCM16
            val minBuf = AudioRecord.getMinBufferSize(sampleRate, channelMask, encoding).coerceAtLeast(frameBytes * 4)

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

            audioRecord = rec
            rec.startRecording()
            audioThread = Thread({
                runCatching { Process.setThreadPriority(Process.THREAD_PRIORITY_AUDIO) }
                val buf = ByteArray(frameBytes)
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
                            host.pushAudioPCM(buf)
                            used = 0
                        }
                    }
                }.onFailure {
                    if (running.get()) Log.w("XDeskShareAudio", "Playback capture stopped", it)
                }
            }, "xdesk-screen-audio").apply { start() }
        }.onFailure {
            Log.w("XDeskShareAudio", "Could not start playback capture", it)
            runCatching { audioRecord?.release() }
            audioRecord = null
        }
    }

    private fun startSharing(
        startId: Int,
        resultCode: Int,
        resultData: Intent,
        serverUrl: String,
        token: String,
        deviceId: String,
        deviceName: String,
        prefCodec: String,
        shareAudio: Boolean,
    ) {
        stopSharing()
        val currentGeneration = generation
        try {
            val metrics = resources.displayMetrics
            val (encW, encH) = computeEncodedSize(metrics.widthPixels, metrics.heightPixels)
            val fps = 30
            activeW = encW
            activeH = encH
            activeDpi = metrics.densityDpi.coerceAtLeast(160)

            val (resolvedCodec, resolvedMime) = resolveEncoderCodec(prefCodec)
            activeCodecName = resolvedCodec
            activeMime = resolvedMime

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

            val (codec, surface) = startVideoEncoder(encW, encH, activeMime, fps)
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

            val cfg = ScreenHostConfig().apply {
                setServerURL(serverUrl)
                setToken(token)
                setDeviceID(deviceId)
                setDeviceName(deviceName)
                setOS("Android ${Build.VERSION.RELEASE}")
                setVersion(BuildConfig.VERSION_NAME)
                setWidth(encW.toLong())
                setHeight(encH.toLong())
                setFPS(fps.toLong())
                setCodec(activeCodecName)
                setAudioEnabled(shareAudio && Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q)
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

                    override fun onKeyframeRequest() = forCapture(currentGeneration) {
                        runCatching {
                            val b = Bundle().apply {
                                putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0)
                            }
                            encoder?.setParameters(b)
                        }
                    }

                    override fun onError(msg: String?) = forCapture(currentGeneration) {
                        _state.value = _state.value.copy(error = msg.orEmpty())
                    }
                },
            )
            screenHost = host
            running.set(true)
            _state.value = ScreenShareState(sharing = true, status = "sharing", codec = activeCodecName, viewerCount = 0)
            host.start()

            drainThread = startDrain(codec, host)
            if (shareAudio && Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                startAudioPlaybackCapture(mp, host)
            }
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
        return Thread({ drainLoop(codec, host, codecTag) }, "xdesk-screen-encoder").apply { start() }
    }

    private fun drainLoop(codec: MediaCodec, host: ScreenHost, codecTag: String) {
        val info = MediaCodec.BufferInfo()
        while (running.get() && !Thread.currentThread().isInterrupted) {
            val outIdx = try {
                codec.dequeueOutputBuffer(info, 25_000L)
            } catch (_: Throwable) {
                break
            }
            if (outIdx >= 0) {
                try {
                    val buf = codec.getOutputBuffer(outIdx)
                    if (buf != null && info.size > 0) {
                        buf.position(info.offset)
                        buf.limit(info.offset + info.size)
                        val data = ByteArray(info.size)
                        buf.get(data)
                        if (!running.get() || Thread.currentThread().isInterrupted) break
                        val isConfig = (info.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0
                        if (isConfig) {
                            host.pushCodecConfig(codecTag, data)
                        } else {
                            val isKey = (info.flags and MediaCodec.BUFFER_FLAG_KEY_FRAME) != 0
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
        runCatching { screenHost?.stop() }
        screenHost = null
    }

    override fun onDestroy() {
        destroyed.set(true)
        if (_state.value.status != "error") _state.value = ScreenShareState()
        capture.post {
            stopSharing(resetState = false)
            captureThread.quitSafely()
        }
        super.onDestroy()
    }
}
