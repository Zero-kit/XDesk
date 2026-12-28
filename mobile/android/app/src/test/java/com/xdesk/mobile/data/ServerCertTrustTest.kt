package com.xdesk.mobile.data

import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.lang.reflect.Proxy
import javax.net.ssl.SSLSession

class ServerCertTrustTest {
    @Test fun scopesInsecureTlsStrictlyToOriginAndPort() {
        val allowed = "https://desk.example:8443"
        assertTrue(insecureTlsMatchesUrl(allowed, "https://DESK.EXAMPLE:8443/api/health".toHttpUrl()))
        assertFalse(insecureTlsMatchesUrl(allowed, "https://desk.example:443/api/health".toHttpUrl()))
        assertFalse(insecureTlsMatchesUrl(allowed, "https://other.example:8443/api/health".toHttpUrl()))
        assertFalse(insecureTlsMatchesUrl(allowed, "http://desk.example:8443/api/health".toHttpUrl()))
        assertFalse(insecureTlsMatchesUrl("", "https://desk.example:8443/api/health".toHttpUrl()))
        assertFalse(insecureTlsMatchesUrl("http://desk.example:8443", "https://desk.example:8443/api/health".toHttpUrl()))
    }

    @Test fun insecureHostnameVerifierAllowsProxyPeerPortForMatchingHost() {
        val client = buildInsecureOkHttpClient(OkHttpClient(), "https://desk.example:8443")
        val proxySession = Proxy.newProxyInstance(
            SSLSession::class.java.classLoader,
            arrayOf(SSLSession::class.java),
        ) { _, method, _ ->
            when (method.name) {
                "getPeerPort" -> 8888
                else -> null
            }
        } as SSLSession
        assertTrue(client.hostnameVerifier.verify("DESK.EXAMPLE", proxySession))
        assertFalse(client.hostnameVerifier.verify("other.example", proxySession))
    }
}
