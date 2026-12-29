package com.xdesk.mobile.stream

import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack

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
            track = openTrack(lowLatency = true) ?: openTrack(lowLatency = false)
        }
    }

    private fun openTrack(lowLatency: Boolean): AudioTrack? {
        var candidate: AudioTrack? = null
        return try {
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
            if (lowLatency) builder.setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
            val audio = builder.build()
            candidate = audio
            check(audio.state == AudioTrack.STATE_INITIALIZED)
            audio.play()
            audio
        } catch (_: RuntimeException) {
            runCatching { candidate?.release() }
            null
        }
    }

    fun write(pcm16LE: ByteArray?) {
        synchronized(lock) {
            val at = track ?: return
            val restart = if (pcm16LE == null || pcm16LE.isEmpty()) {
                runCatching { at.pause(); at.flush(); at.play() }.isFailure
            } else {
                runCatching { at.write(pcm16LE, 0, pcm16LE.size, AudioTrack.WRITE_NON_BLOCKING) }
                    .getOrDefault(AudioTrack.ERROR_DEAD_OBJECT) == AudioTrack.ERROR_DEAD_OBJECT
            }
            if (restart) {
                release()
                start()
            }
        }
    }

    fun release() {
        synchronized(lock) {
            val at = track
            track = null
            if (at != null) {
                runCatching { at.pause(); at.flush(); at.stop() }
                runCatching { at.release() }
            }
        }
    }
}
