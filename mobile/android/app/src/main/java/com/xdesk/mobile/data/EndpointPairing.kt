package com.xdesk.mobile.data

import android.annotation.SuppressLint
import android.content.Context
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64

internal const val ENDPOINT_KEY_PREFIX = "xdp1_"

internal fun validEndpointKey(value: String): Boolean {
    if (value.length != ENDPOINT_KEY_PREFIX.length + 43 || !value.startsWith(ENDPOINT_KEY_PREFIX)) return false
    val encoded = value.substring(ENDPOINT_KEY_PREFIX.length)
    val bytes = runCatching { Base64.getUrlDecoder().decode(encoded) }.getOrNull() ?: return false
    return bytes.size == 32 && Base64.getUrlEncoder().withoutPadding().encodeToString(bytes) == encoded
}

internal fun generateEndpointKey(): String {
    val bytes = ByteArray(32).also { SecureRandom().nextBytes(it) }
    return ENDPOINT_KEY_PREFIX + Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)
}

// Length prefixes keep opaque account and device IDs unambiguous. A login
// refresh must preserve the binding. A role change must never reuse a key.
internal fun pairingSlot(session: AuthSession, device: String, host: Boolean): String {
    val server = requireNotNull(normalizeServerUrl(session.serverUrl))
    require(session.userId.isNotBlank() && device.isNotBlank())
    val binding = listOf(server, session.userId, device, if (host) "host" else "controller")
        .joinToString("") { "${it.length}:$it" }
    val digest = MessageDigest.getInstance("SHA-256").digest(binding.encodeToByteArray())
    return "xdesk.pairing.v1." + Base64.getUrlEncoder().withoutPadding().encodeToString(digest)
}

// Android Keystore AES-GCM binds ciphertext to the complete slot as AAD.
// The private store never participates in account or stream preference sync.
@SuppressLint("UseKtx") // KTX edit returns Unit. Do not report success if commit() failed.
internal object EndpointPairing {
    private fun prefs(context: Context) =
        context.getSharedPreferences("endpoint_pairing", Context.MODE_PRIVATE)

    private fun read(context: Context, slot: String): String? {
        val sealed = prefs(context).getString(slot, null) ?: return null
        return SessionTokenStore.decrypt(slot, sealed).also { check(validEndpointKey(it)) }
    }

    private fun save(context: Context, slot: String, key: String) {
        require(validEndpointKey(key))
        val sealed = SessionTokenStore.encrypt(slot, key)
        check(prefs(context).edit().putString(slot, sealed).commit())
    }

    // Serialize the first reveal with the foreground service starting capture.
    @Synchronized
    fun local(context: Context, session: AuthSession, device: String, rotate: Boolean = false): String {
        val slot = pairingSlot(session, device, host = true)
        if (!rotate) read(context, slot)?.let { return it }
        return generateEndpointKey().also { save(context, slot, it) }
    }

    @Synchronized
    fun remote(context: Context, session: AuthSession, device: String): String? =
        read(context, pairingSlot(session, device, host = false))

    @Synchronized
    fun importRemote(context: Context, session: AuthSession, device: String, key: String) {
        save(context, pairingSlot(session, device, host = false), key)
    }

    @Synchronized
    fun forgetRemote(context: Context, session: AuthSession, device: String) {
        val slot = pairingSlot(session, device, host = false)
        check(prefs(context).edit().remove(slot).commit())
    }
}
