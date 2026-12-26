package com.xdesk.mobile.data

import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Test

class SessionReferenceTest {
    private val login = AuthSession("https://example.test", "sample-bearer-token", "test")

    @Test fun resolvesOnlyAgainstTheCurrentLogin() {
        val ref = login.intentReference()
        assertFalse(ref.contains(login.token))
        assertFalse(ref.contains(login.serverUrl))
        assertSame(login, login.matchingReference(ref))
        assertNull(login.copy(token = "renewed").matchingReference(ref))
        assertNull(login.copy(serverUrl = "https://other.test").matchingReference(ref))
        assertNull(login.matchingReference(null))
        assertNull(login.matchingReference(""))
        val signedOut: AuthSession? = null
        assertNull(signedOut.matchingReference(ref))
    }

    @Test fun canonicalUrlAndAccountRefreshPreserveTheSameLogin() {
        val refreshed = login.copy(serverUrl = login.serverUrl + "/", userId = "123")
        assertSame(refreshed, refreshed.matchingReference(login.intentReference()))
    }
}
