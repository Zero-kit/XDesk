package com.xdesk.mobile.share

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.annotation.SuppressLint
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
import android.os.IBinder
import android.os.Looper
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
    private var projection: MediaProjection? = null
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

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                stopSharing()
                stopSelf()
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
                    _state.value = ScreenShareState(sharing = false, status = "error", error = msgText(R.string.missing_screen_sharing_parameters))
                    stopSelf()
                    return START_NOT_STICKY
                }
                startForegroundWithNotification(msgText(R.string.sharing_screen_view_only))
                startSharing(resultCode, resultData, serverUrl, token, deviceId, deviceName, prefCodec, shareAudio)
            }
        }
        return START_NOT_STICKY
    }

    private fun startForegroundWithNotification(contentText: String) {
        val nm = getSystemService(NotificationManager::class.java)
        nm?.createNotificationChannel(
            NotificationChannel(CHANNEL_ID, msgText(R.string.xdesk_screen_sharing), NotificationManager.IMPORTANCE_LOW)
        )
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
        val notif = NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.presence_video_online)
            .setContentTitle(msgText(R.string.xdesk_is_sharing_this_screen))
            .setContentText(contentText)
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(0, msgText(R.string.stop_sharing), stopIntent)
            .build()

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION)
        } else {
            startForeground(NOTIF_ID, notif)
        }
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
        codec.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE)
        val surface = codec.createInputSurface()
        codec.start()
        return codec to surface
    }

    private fun handleContentResize(newW: Int, newH: Int) {
        if (!running.get()) return
        val (encW, encH) = computeEncodedSize(newW, newH)
        if (encW == activeW && encH == activeH) return
        val host = screenHost ?: return
        val vd = virtualDisplay ?: return

        runCatching {
            activeW = encW
            activeH = encH
            drainThread?.interrupt()
            runCatching { drainThread?.join(300) }
            runCatching { encoder?.stop() }
            runCatching { encoder?.release() }
            runCatching { inputSurface?.release() }

            val (newCodec, newSurface) = startVideoEncoder(encW, encH, activeMime, 30)
            encoder = newCodec
            inputSurface = newSurface
            vd.resize(encW, encH, activeDpi)
            vd.surface = newSurface
            host.updateResolution(encW.toLong(), encH.toLong())

            drainThread = Thread({ drainLoop(newCodec, host) }, "xdesk-screen-encoder").apply { start() }
        }
    }

    @SuppressLint("MissingPermission")
    private fun startAudioPlaybackCapture(mp: MediaProjection, host: ScreenHost) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) return
        runCatching {
            val sampleRate = 48_000
            val channelMask = AudioFormat.CHANNEL_IN_STEREO
            val encoding = AudioFormat.ENCODING_PCM_16BIT
            val minBuf = AudioRecord.getMinBufferSize(sampleRate, channelMask, encoding).coerceAtLeast(3840 * 2)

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

            rec.startRecording()
            audioRecord = rec
            audioThread = Thread({
                val buf = ByteArray(3840) // 20ms @ 48kHz stereo PCM16
                while (running.get()) {
                    val read = try {
                        rec.read(buf, 0, buf.size)
                    } catch (_: Throwable) {
                        break
                    }
                    if (read > 0) {
                        val copy = if (read == buf.size) buf.copyOf() else buf.copyOf(read)
                        host.pushAudioPCM(copy)
                    }
                }
            }, "xdesk-screen-audio").apply { start() }
        }
    }

    private fun startSharing(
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
            mp.registerCallback(
                object : MediaProjection.Callback() {
                    override fun onStop() {
                        stopSharing()
                        stopSelf()
                    }

                    override fun onCapturedContentResize(width: Int, height: Int) {
                        handleContentResize(width, height)
                    }
                },
                Handler(Looper.getMainLooper()),
            )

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
                    override fun onStatus(status: String?) {
                        val s = status.orEmpty()
                        _state.value = _state.value.copy(
                            sharing = s != "stopped",
                            status = s,
                            codec = activeCodecName,
                            error = "",
                        )
                    }

                    override fun onViewerCount(count: Long) {
                        val n = count.toInt()
                        _state.value = _state.value.copy(viewerCount = n)
                        val text = if (n > 0) msgText(R.string.viewer_count_codec, n, activeCodecName.uppercase()) else msgText(R.string.sharing_waiting_for_viewers)
                        startForegroundWithNotification(text)
                    }

                    override fun onKeyframeRequest() {
                        runCatching {
                            val b = Bundle().apply {
                                putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0)
                            }
                            encoder?.setParameters(b)
                        }
                    }

                    override fun onError(msg: String?) {
                        _state.value = _state.value.copy(error = msg.orEmpty())
                    }
                },
            )
            screenHost = host
            running.set(true)
            _state.value = ScreenShareState(sharing = true, status = "sharing", codec = activeCodecName, viewerCount = 0)
            host.start()

            drainThread = Thread({ drainLoop(codec, host) }, "xdesk-screen-encoder").apply { start() }
            if (shareAudio && Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                startAudioPlaybackCapture(mp, host)
            }
        } catch (t: Throwable) {
            _state.value = ScreenShareState(
                sharing = false,
                status = "error",
                error = t.message ?: msgText(R.string.could_not_start_screen_sharing),
            )
            stopSharing()
            stopSelf()
        }
    }

    private fun drainLoop(codec: MediaCodec, host: ScreenHost) {
        val info = MediaCodec.BufferInfo()
        val codecTag = activeCodecName
        while (running.get()) {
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

    private fun stopSharing() {
        running.set(false)
        audioThread?.interrupt()
        runCatching { audioThread?.join(400) }
        audioThread = null
        runCatching { audioRecord?.stop() }
        runCatching { audioRecord?.release() }
        audioRecord = null

        drainThread?.interrupt()
        runCatching { drainThread?.join(600) }
        drainThread = null

        runCatching { screenHost?.stop() }
        screenHost = null

        runCatching { virtualDisplay?.release() }
        virtualDisplay = null

        runCatching { encoder?.stop() }
        runCatching { encoder?.release() }
        encoder = null

        runCatching { inputSurface?.release() }
        inputSurface = null

        runCatching { projection?.stop() }
        projection = null

        _state.value = ScreenShareState(sharing = false, status = "idle", viewerCount = 0)
    }

    override fun onDestroy() {
        stopSharing()
        super.onDestroy()
    }
}
