package com.xdesk.mobile.stream

import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack
import android.os.Build

/**
 * Low-latency stereo 48kHz PCM16 LE playback backed by Android AudioTrack.
 */
class LowLatencyAudioPlayer {
    private val sampleRate = 48_000
    private val channelConfig = AudioFormat.CHANNEL_OUT_STEREO
    private val encoding = AudioFormat.ENCODING_PCM_16BIT
    private var track: AudioTrack? = null
    private val lock = Any()

    fun start() {
        synchronized(lock) {
            if (track != null) return
            val minBuf = AudioTrack.getMinBufferSize(sampleRate, channelConfig, encoding).coerceAtLeast(3840 * 2)
            val builder = AudioTrack.Builder()
                .setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_GAME)
                        .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE)
                        .build()
                )
                .setAudioFormat(
                    AudioFormat.Builder()
                        .setSampleRate(sampleRate)
                        .setChannelMask(channelConfig)
                        .setEncoding(encoding)
                        .build()
                )
                .setBufferSizeInBytes(minBuf)
                .setTransferMode(AudioTrack.MODE_STREAM)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                builder.setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
            }
            val at = builder.build()
            at.play()
            track = at
        }
    }

    fun write(pcm16LE: ByteArray?) {
        synchronized(lock) {
            val at = track ?: return
            if (pcm16LE == null || pcm16LE.isEmpty()) {
                runCatching { at.pause(); at.flush(); at.play() }
                return
            }
            at.write(pcm16LE, 0, pcm16LE.size, AudioTrack.WRITE_NON_BLOCKING)
        }
    }

    fun release() {
        synchronized(lock) {
            val at = track
            track = null
            if (at != null) {
                runCatching { at.pause(); at.flush(); at.stop(); at.release() }
            }
        }
    }
}
