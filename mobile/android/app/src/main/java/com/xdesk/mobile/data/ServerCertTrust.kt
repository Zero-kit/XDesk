package com.xdesk.mobile.data

import android.annotation.SuppressLint
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.ConnectionPool
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.ByteString.Companion.toByteString
import java.io.IOException
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLPeerUnverifiedException
import javax.net.ssl.X509TrustManager

// Pin the entire leaf DER certificate, matching the native HTTPS/WSS client.
data class ServerPin(val url: String, val sha256: String) {
    private val origin = url.toHttpUrl()

    init {
        require(origin.isHttps && normalizeServerUrl(url) == url)
        require(sha256.matches(Regex("[0-9a-f]{64}")))
    }

    val display: String get() = sha256.uppercase().chunked(2).joinToString(":")

    fun matches(target: HttpUrl): Boolean =
        target.isHttps && origin.host == target.host && origin.port == target.port

    internal fun matchesHost(host: String): Boolean = origin.host.equals(host, ignoreCase = true)
}

private fun X509Certificate.fingerprint(): String = encoded.toByteString().sha256().hex()

// A probe always rejects the handshake after reading the certificate. No
// HTTP request, cookie, password or token is ever sent during discovery.
@SuppressLint("CustomX509TrustManager")
private class LeafTrust(private val pin: ServerPin?) : X509TrustManager {
    var observed: String? = null
        private set

    override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) {
        throw CertificateException("Client certificates are not used")
    }

    override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
        val leaf = chain?.firstOrNull() ?: throw CertificateException("Missing leaf certificate")
        leaf.checkValidity()
        val digest = leaf.fingerprint()
        if (pin == null) observed = digest
        if (pin == null || pin.sha256 != digest) throw CertificateException("Unconfirmed server certificate")
    }

    override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
}

private fun OkHttpClient.Builder.withLeafTrust(trust: LeafTrust): OkHttpClient.Builder {
    val ssl = SSLContext.getInstance("TLS")
    ssl.init(null, arrayOf(trust), null)
    return connectionPool(ConnectionPool())
        .followRedirects(false)
        .retryOnConnectionFailure(false)
        .sslSocketFactory(ssl.socketFactory, trust)
}

internal fun buildPinnedClient(base: OkHttpClient, pin: ServerPin): OkHttpClient =
    base.newBuilder().withLeafTrust(LeafTrust(pin))
        .addInterceptor { chain ->
            if (!pin.matches(chain.request().url)) throw SSLPeerUnverifiedException("Unexpected server origin")
            chain.proceed(chain.request())
        }
        .hostnameVerifier { host, session ->
            // The port here may be a proxy port. The interceptor checks the
            // actual URL and this check binds its host to the confirmed leaf.
            pin.matchesHost(host) && runCatching {
                (session.peerCertificates.firstOrNull() as? X509Certificate)?.fingerprint() == pin.sha256
            }.getOrDefault(false)
        }
        .build()

internal suspend fun probeServerPin(url: String): ServerPin? = withContext(Dispatchers.IO) {
    if (!url.startsWith("https://") || normalizeServerUrl(url) != url) return@withContext null
    val trust = LeafTrust(null)
    val client = OkHttpClient.Builder().withLeafTrust(trust)
        .callTimeout(5, TimeUnit.SECONDS)
        .build()
    val request = Request.Builder().url(url).head().build()
    try {
        client.newCall(request).execute().close()
        null // The discovery client must never complete an HTTP request.
    } catch (_: IOException) {
        trust.observed?.let { ServerPin(url, it) }
    } finally {
        client.connectionPool.evictAll()
    }
}
