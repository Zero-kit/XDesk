package com.xdesk.mobile.data

import android.annotation.SuppressLint
import okhttp3.ConnectionPool
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import java.security.SecureRandom
import java.security.cert.X509Certificate
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.SSLContext
import javax.net.ssl.X509TrustManager

internal fun insecureTlsMatchesUrl(insecureServerUrl: String, url: HttpUrl): Boolean {
    if (!url.isHttps || insecureServerUrl.isBlank()) return false
    val allowed = insecureServerUrl.toHttpUrlOrNull() ?: return false
    return allowed.isHttps &&
        allowed.host.equals(url.host, ignoreCase = true) &&
        allowed.port == url.port
}

internal fun buildInsecureOkHttpClient(base: OkHttpClient, insecureServerUrl: String): OkHttpClient {
    val allowed = requireNotNull(insecureServerUrl.toHttpUrlOrNull()?.takeIf { it.isHttps }) {
        "Insecure TLS override requires HTTPS URL"
    }
    val expectedHost = allowed.host
    val expectedPort = allowed.port

    @SuppressLint("CustomX509TrustManager", "TrustAllX509TrustManager")
    val trustManager = object : X509TrustManager {
        override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) {
            throw UnsupportedOperationException("Client certificates are not used")
        }

        override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
            // Explicitly opted in by the user for this single server origin only.
        }

        override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    }

    val hostnameVerifier = HostnameVerifier { hostname, session ->
        hostname.equals(expectedHost, ignoreCase = true) && session.peerPort == expectedPort
    }

    val sslContext = SSLContext.getInstance("TLS")
    sslContext.init(null, arrayOf(trustManager), SecureRandom())

    return base.newBuilder()
        .connectionPool(ConnectionPool())
        .sslSocketFactory(sslContext.socketFactory, trustManager)
        .hostnameVerifier(hostnameVerifier)
        .build()
}
