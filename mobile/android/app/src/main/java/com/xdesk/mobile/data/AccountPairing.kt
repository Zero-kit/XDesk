package com.xdesk.mobile.data

import com.xdesk.mobile.R
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import java.io.IOException
import java.security.KeyPairGenerator
import java.security.spec.MGF1ParameterSpec
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.spec.OAEPParameterSpec
import javax.crypto.spec.PSource
import kotlin.coroutines.resumeWithException

internal class AccountPairingHttpError(val status: Int) : IOException("Account pairing HTTP $status")

internal fun accountPairingErrorMessage(error: Exception): Int =
    when ((error as? AccountPairingHttpError)?.status) {
        401 -> R.string.account_sync_session_expired
        403 -> R.string.hosting_disabled_on_this_device
        404, 405, 409, 426 -> R.string.account_pairing_update
        429 -> R.string.account_pairing_busy
        503 -> R.string.device_offline
        504 -> R.string.account_pairing_timeout
        else -> if (error is EndpointStorageError) R.string.pairing_store_failed else R.string.account_pairing_failed
    }

// Resolve on every new connection so that changing the host key requires no
// action on an up-to-date controller. The private key lives for one call only.
internal suspend fun OkHttpClient.accountPairingRequest(session: AuthSession, device: String): String =
    withContext(Dispatchers.Default) {
        require(session.userId.isNotBlank() && device.isNotBlank() && device != "." && device != "..")
        val keys = KeyPairGenerator.getInstance("RSA").apply { initialize(2048) }.generateKeyPair()
        val payload = buildJsonObject { put("public_key", Base64.getEncoder().encodeToString(keys.public.encoded)) }
        val url = session.serverUrl.toHttpUrl().newBuilder()
            .addPathSegments("api/devices").addPathSegment(device).addPathSegment("account-pairing").build()
        val request = Request.Builder().url(url)
            .header("Authorization", "Bearer ${session.token}")
            .post(payload.toString().toRequestBody("application/json; charset=utf-8".toMediaType()))
            .build()
        currentCoroutineContext().ensureActive()
        val sealed = fetchAccountPairing(request)
        require(sealed.length == 344)
        val bytes = Base64.getDecoder().decode(sealed)
        require(bytes.size == 256 && Base64.getEncoder().encodeToString(bytes) == sealed)

        // Android providers can default MGF1 to SHA-1. Set both digests and
        // the device-specific label explicitly to match the host.
        val cipher = Cipher.getInstance("RSA/ECB/OAEPWithSHA-256AndMGF1Padding")
        val params = OAEPParameterSpec(
            "SHA-256", "MGF1", MGF1ParameterSpec.SHA256,
            PSource.PSpecified("XDesk account pairing v1/$device".encodeToByteArray()),
        )
        cipher.init(Cipher.DECRYPT_MODE, keys.private, params)
        val plain = cipher.doFinal(bytes)
        try {
            plain.decodeToString(throwOnInvalidSequence = true).also { require(validEndpointKey(it)) }
        } finally {
            plain.fill(0)
        }
    }

private suspend fun OkHttpClient.fetchAccountPairing(request: Request): String =
    suspendCancellableCoroutine { pending ->
        val call = newCall(request)
        pending.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) = pending.resumeWithException(e)

            override fun onResponse(call: Call, response: Response) {
                pending.resumeWith(runCatching {
                    response.use {
                        if (it.code != 200) throw AccountPairingHttpError(it.code)
                        require(!it.body.source().request(4097))
                        requireNotNull(parseApiObject(it.body.string()).text("sealed"))
                    }
                })
            }
        })
    }
