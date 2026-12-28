package com.xdesk.mobile.data

import java.security.MessageDigest
import java.util.Base64

// Android can retain intents across activity recreation. Keep bearer tokens and server
// addresses out of those intents, then resolve the reference against the active login.
internal fun AuthSession.intentReference(): String {
    val bytes = (serverUrl.trimEnd('/') + '\u0000' + token).toByteArray()
    return Base64.getUrlEncoder().withoutPadding().encodeToString(
        MessageDigest.getInstance("SHA-256").digest(bytes)
    )
}

internal fun AuthSession?.matchingReference(reference: String?): AuthSession? =
    this?.takeIf { !reference.isNullOrBlank() && it.intentReference() == reference }
