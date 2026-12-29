package com.xdesk.mobile.data

import com.xdesk.mobile.R

internal fun passwordError(password: String, creating: Boolean): Int? = when {
    password.encodeToByteArray().size > 72 -> R.string.password_max_bytes
    creating && password.codePointCount(0, password.length) < 15 -> R.string.password_too_short
    else -> null
}
