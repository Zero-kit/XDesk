package com.xdesk.mobile.stream

import android.media.MediaCodecInfo
import android.media.MediaCodecList
import android.media.MediaFormat
import android.os.Build
import android.view.Display

internal const val AV1_MIME = "video/av01"
internal fun videoMime(name: String): String = when (name) {
    "AV1", "av1", AV1_MIME -> AV1_MIME
    "H.265", "H265", "h265", "HEVC", "hevc", MediaFormat.MIMETYPE_VIDEO_HEVC -> MediaFormat.MIMETYPE_VIDEO_HEVC
    else -> MediaFormat.MIMETYPE_VIDEO_AVC
}

internal fun videoName(mime: String): String = when (mime) {
    AV1_MIME -> "AV1"
    MediaFormat.MIMETYPE_VIDEO_HEVC -> "H.265"
    else -> "H.264"
}

internal data class VideoRequest(val codec: String, val av1: Boolean, val hdr10: Boolean)

// A pending request stays cancellable without reporting an active format.
internal fun chromaSwitchValue(requested: Boolean, confirmed: Boolean?): Boolean? =
    if (requested) confirmed else false

internal data class VideoCodecs(
    val decoders: Map<String, String> = emptyMap(),
    val encoders: Map<String, String> = emptyMap(),
    val main10Decoder: String? = null,
) {
    fun options(share: Boolean): List<String> {
        val available = if (share) encoders else decoders
        return buildList {
            add("auto")
            if (AV1_MIME in available) add("av1")
            if (MediaFormat.MIMETYPE_VIDEO_HEVC in available) add("h265")
            add("h264")
        }
    }

    // Sharing has one encoder for all viewers. Negotiate the codec only once,
    // before attaching the MediaProjection surface or publishing the stream.
    fun encoderChoices(preferred: String): List<String> = buildList {
        if (preferred == "av1" && AV1_MIME in encoders) add("av1")
        if (preferred != "h264" && MediaFormat.MIMETYPE_VIDEO_HEVC in encoders) add("h265")
        add("h264")
    }

    fun request(
        preferred: String, wantHdr: Boolean, displayHdr: Boolean,
        chroma444: Boolean, transport: String, fixedSource: Boolean,
    ): VideoRequest {
        val av1 = AV1_MIME in decoders
        val hevc = MediaFormat.MIMETYPE_VIDEO_HEVC in decoders
        val hdr = wantHdr && displayHdr && hevc && main10Decoder != null && !fixedSource &&
            !chroma444 && transport != "turn" && (preferred == "auto" || preferred == "h265")
        val codec = when {
            hdr -> "h265"
            preferred == "h264" -> "h264"
            preferred == "av1" && av1 -> "av1"
            !hevc -> "h264"
            preferred == "av1" || preferred == "h265" -> "h265"
            else -> "auto"
        }
        return VideoRequest(codec, av1, hdr)
    }
}

@Suppress("DEPRECATION")
internal fun Display?.supportsHdr10(): Boolean =
    this?.hdrCapabilities?.supportedHdrTypes?.contains(Display.HdrCapabilities.HDR_TYPE_HDR10) == true

// Codec capabilities are stable for the process. Enumerate once for settings,
// streaming and sharing. Never rely on createDecoderByType picking hardware.
internal val hardwareVideoCodecs: VideoCodecs by lazy {
    val decoders = mutableMapOf<String, String>()
    val encoders = mutableMapOf<String, String>()
    var main10: String? = null
    val codecs = runCatching { MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos }.getOrNull()
    codecs?.forEach { info ->
        if (!info.isVideoHardware()) return@forEach
        for (type in info.supportedTypes) {
            val mime = type.lowercase()
            if (mime != MediaFormat.MIMETYPE_VIDEO_HEVC && mime != AV1_MIME && mime != MediaFormat.MIMETYPE_VIDEO_AVC) continue
            val caps = runCatching { info.getCapabilitiesForType(type) }.getOrNull() ?: continue
            if (info.isEncoder) {
                if (MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface in caps.colorFormats) {
                    encoders.putIfAbsent(mime, info.name)
                }
            } else {
                decoders.putIfAbsent(mime, info.name)
                if (mime == MediaFormat.MIMETYPE_VIDEO_HEVC && main10 == null && caps.profileLevels.any {
                        it.profile == MediaCodecInfo.CodecProfileLevel.HEVCProfileMain10 ||
                            it.profile == MediaCodecInfo.CodecProfileLevel.HEVCProfileMain10HDR10 ||
                            (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q &&
                                it.profile == MediaCodecInfo.CodecProfileLevel.HEVCProfileMain10HDR10Plus)
                    }) main10 = info.name
            }
        }
    }
    VideoCodecs(decoders, encoders, main10)
}

private fun MediaCodecInfo.isVideoHardware(): Boolean {
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) return isHardwareAccelerated && !isSoftwareOnly && !isAlias
    val id = name.lowercase()
    return !id.startsWith("omx.google.") && !id.startsWith("c2.android.") && !id.contains(".sw.")
}

internal fun outputVideoLabel(mime: String, hdr10: Boolean, bt2020: Boolean, pq: Boolean): String {
    val name = videoName(mime)
    return when {
        hdr10 && mime == MediaFormat.MIMETYPE_VIDEO_HEVC && bt2020 && pq -> "$name · HDR10"
        hdr10 -> name // A transport flag alone cannot confirm HDR playback.
        else -> "$name · SDR"
    }
}
