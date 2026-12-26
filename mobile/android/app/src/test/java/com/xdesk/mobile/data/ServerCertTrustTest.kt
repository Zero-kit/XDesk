package com.xdesk.mobile.data

import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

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
}
