package com.xdesk.mobile.stream

import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack
import android.util.Log

/**
 * Low-latency stereo 48kHz PCM16 LE playback backed by Android AudioTrack.
 */
class LowLatencyAudioPlayer {
    private val sampleRate = 48_000
    private val channelConfig = AudioFormat.CHANNEL_OUT_STEREO
    private val encoding = AudioFormat.ENCODING_PCM_16BIT
    private var track: AudioTrack? = null
    private val lock = Any()
    private val writes = PendingPcmWrites()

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
                writes.clear()
                runCatching { at.pause(); at.flush(); at.play() }.isFailure
            } else {
                writes.offer(pcm16LE) { bytes, offset, count ->
                    runCatching { at.write(bytes, offset, count, AudioTrack.WRITE_NON_BLOCKING) }
                        .getOrDefault(AudioTrack.ERROR_DEAD_OBJECT)
                } == AudioTrack.ERROR_DEAD_OBJECT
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
            writes.clear()
            if (at != null) {
                val underruns = runCatching { at.underrunCount }.getOrDefault(0)
                if (writes.shortWrites > 0 || underruns > 0) {
                    Log.d("XDeskAudio", "shortWrites=${writes.shortWrites} zeroWrites=${writes.zeroWrites} " +
                        "droppedBytes=${writes.droppedBytes} underruns=$underruns")
                }
                runCatching { at.pause(); at.flush(); at.stop() }
                runCatching { at.release() }
            }
            writes.resetStats()
        }
    }
}

// Retain at most one packet tail. Each incoming packet gives that tail one
// nonblocking retry before newer audio takes precedence.
internal class PendingPcmWrites {
    private var pending: ByteArray? = null
    private var offset = 0
    var shortWrites = 0L
        private set
    var zeroWrites = 0L
        private set
    var droppedBytes = 0L
        private set

    fun offer(data: ByteArray, write: (ByteArray, Int, Int) -> Int): Int {
        pending?.let { old ->
            val remaining = old.size - offset
            val written = write(old, offset, remaining)
            record(written, remaining)
            droppedBytes += remaining - written.coerceIn(0, remaining)
            pending = null
            if (written < 0) {
                droppedBytes += data.size
                return written
            }
        }
        val written = write(data, 0, data.size)
        record(written, data.size)
        if (written in 0 until data.size) {
            pending = data
            offset = written
        } else if (written < 0) {
            droppedBytes += data.size
        }
        return written
    }

    private fun record(written: Int, size: Int) {
        if (written in 0 until size) shortWrites++
        if (written == 0) zeroWrites++
    }

    fun clear() {
        pending = null
        offset = 0
    }

    fun resetStats() {
        shortWrites = 0
        zeroWrites = 0
        droppedBytes = 0
    }
}
