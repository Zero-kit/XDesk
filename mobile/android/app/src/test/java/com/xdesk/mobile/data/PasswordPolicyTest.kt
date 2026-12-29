package com.xdesk.mobile.data

import com.xdesk.mobile.R
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PasswordPolicyTest {
    @Test fun unicodeAndLegacyLogin() {
        assertNull(passwordError("密码", false))
        assertEquals(R.string.password_too_short, passwordError("密码", true))
        assertEquals(R.string.password_too_short, passwordError("😀".repeat(14), true))
        assertNull(passwordError("😀".repeat(15), true))
        assertNull(passwordError("界".repeat(24), true))
        assertEquals(R.string.password_max_bytes, passwordError("👨‍👩‍👧‍👦".repeat(3), true))
    }
}
