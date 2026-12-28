package com.xdesk.mobile.stream

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.os.Handler
import com.xdesk.core.mobilecore.Config
import com.xdesk.core.mobilecore.Listener
import com.xdesk.core.mobilecore.Mobilecore
import com.xdesk.core.mobilecore.Session

internal class StreamSessionController(private val mainHandler: Handler) {
    @Volatile var decoder: HardwareVideoDecoder? = null
    @Volatile var session: Session? = null
        private set

    private val audio = LowLatencyAudioPlayer()
    private var connectivityManager: ConnectivityManager? = null
    private var networkCallback: ConnectivityManager.NetworkCallback? = null
    @Volatile private var sessionGeneration = 0
    @Volatile var decoderGeneration = 0
        private set

    fun beginSession(): Int = ++sessionGeneration
    fun isSessionCurrent(generation: Int): Boolean = generation == sessionGeneration
    fun beginDecoder(): Int = ++decoderGeneration
    fun isDecoderCurrent(generation: Int): Boolean = generation == decoderGeneration

    fun open(config: Config, insecureUrl: String, listener: Listener) {
        Mobilecore.setInsecureServerTLS(insecureUrl, insecureUrl.isNotEmpty())
        session = Mobilecore.newSession(config, listener)
    }

    fun closeSession() {
        sessionGeneration++
        val previous = session
        session = null
        previous?.close()
    }

    fun releaseDecoder() {
        decoderGeneration++
        val previous = decoder
        decoder = null
        previous?.release()
    }

    fun decode(data: ByteArray, codec: String, key: Boolean, hdr10: Boolean, routeId: Long) {
        decoder?.decodeFrame(data, codec, key, hdr10, routeId)
    }

    fun startAudio() = audio.start()
    fun writeAudio(data: ByteArray?) = audio.write(data)

    fun watchNetwork(context: Context, isResumed: () -> Boolean) {
        if (networkCallback != null) return
        val cm = context.getSystemService(ConnectivityManager::class.java) ?: return
        val cb = object : ConnectivityManager.NetworkCallback() {
            private var previous: Network? = null

            override fun onAvailable(network: Network) {
                val old = previous
                previous = network
                // Registration itself reports the current network. Don't restart
                // capture during the initial handshake.
                if (old != null && old != network) mainHandler.post { if (isResumed()) session?.requestKeyframe() }
            }
        }
        runCatching { cm.registerDefaultNetworkCallback(cb) }.onSuccess {
            connectivityManager = cm
            networkCallback = cb
        }
    }

    fun close() {
        networkCallback?.let { callback ->
            runCatching { connectivityManager?.unregisterNetworkCallback(callback) }
        }
        networkCallback = null
        connectivityManager = null
        closeSession()
        releaseDecoder()
        audio.release()
    }
}
