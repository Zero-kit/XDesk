package com.xdesk.mobile.data

import android.annotation.SuppressLint
import android.content.Context
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64

private const val ENDPOINT_KEY_PREFIX = "xdp1_"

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

// Keep the authenticated storage context of automatic controller keys.
// No manual or host record is read, even if it exists from an older build.
internal fun accountControllerSlot(session: AuthSession, device: String): String {
    val server = requireNotNull(normalizeServerUrl(session.serverUrl))
    require(session.userId.isNotBlank() && device.isNotBlank())
    val binding = listOf(server, session.userId, device, "controller")
        .joinToString("") { "${it.length}:$it" }
    val digest = MessageDigest.getInstance("SHA-256").digest(binding.encodeToByteArray())
    return "xdesk.pairing.v1." + Base64.getUrlEncoder().withoutPadding().encodeToString(digest) + ".account"
}

internal class EndpointStorageError(cause: Exception) : Exception(cause)

// StreamActivity can resume an authenticated connection without placing its
// secret in an Intent. Android Keystore binds the ciphertext to this slot.
@SuppressLint("UseKtx") // KTX edit returns Unit. Do not report success if commit() failed.
internal object EndpointPairing {
    private fun prefs(context: Context) =
        context.getSharedPreferences("endpoint_pairing", Context.MODE_PRIVATE)

    @Synchronized
    fun remote(context: Context, session: AuthSession, device: String): String? {
        val slot = accountControllerSlot(session, device)
        val sealed = prefs(context).getString(slot, null) ?: return null
        return SessionTokenStore.decrypt(slot, sealed).also { check(validEndpointKey(it)) }
    }

    suspend fun authorize(context: Context, api: XDeskApi, session: AuthSession, device: String): String {
        val fresh = api.accountPairing(session, device)
        withContext(Dispatchers.IO) {
            if (PrefsStore(context).loadSession() != session) throw CancellationException("Login changed")
            ensureActive()
            try {
                saveRemote(context, session, device, fresh)
            } catch (error: Exception) {
                throw EndpointStorageError(error)
            }
        }
        return fresh
    }

    @Synchronized
    private fun saveRemote(context: Context, session: AuthSession, device: String, key: String) {
        require(validEndpointKey(key))
        val slot = accountControllerSlot(session, device)
        val sealed = SessionTokenStore.encrypt(slot, key)
        check(prefs(context).edit().putString(slot, sealed).commit())
    }
}
