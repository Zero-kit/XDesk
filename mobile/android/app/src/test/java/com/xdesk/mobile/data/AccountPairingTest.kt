package com.xdesk.mobile.data

import com.xdesk.mobile.R
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.Call
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.security.KeyFactory
import java.security.interfaces.RSAPublicKey
import java.security.spec.MGF1ParameterSpec
import java.security.spec.X509EncodedKeySpec
import java.util.Base64
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import javax.crypto.Cipher
import javax.crypto.spec.OAEPParameterSpec
import javax.crypto.spec.PSource

class AccountPairingTest {
    private val session = AuthSession("https://desk.test/base", "token", "owner", userId = "u1")
    private val device = "pc /?#"

    // Intercept at the HTTP boundary. Only the public request is available
    // to the simulated host, including when it wraps a rotated endpoint key.
    private fun client(status: Int = 200, reply: (Call) -> String) =
        OkHttpClient.Builder().addInterceptor { chain ->
            val body = try {
                reply(chain.call())
            } catch (error: Exception) {
                throw IOException(error)
            }
            Response.Builder().request(chain.request()).protocol(Protocol.HTTP_1_1)
                .code(status).message("Test").body(body.toResponseBody()).build()
        }.build()

    private fun publicKey(request: Request): String {
        val body = Buffer()
        requireNotNull(request.body).writeTo(body)
        val json = parseApiObject(body.readUtf8())
        require(json.keys == setOf("public_key"))
        return requireNotNull(json.text("public_key"))
    }

    private fun seal(publicKey: String, cleartext: String, target: String = device): String {
        require(publicKey.length == 392)
        val spec = X509EncodedKeySpec(Base64.getDecoder().decode(publicKey))
        val rsa = KeyFactory.getInstance("RSA").generatePublic(spec) as RSAPublicKey
        require(rsa.modulus.bitLength() == 2048 && rsa.publicExponent.toInt() == 65537)
        val cipher = Cipher.getInstance("RSA/ECB/OAEPPadding")
        cipher.init(Cipher.ENCRYPT_MODE, rsa, OAEPParameterSpec(
            "SHA-256", "MGF1", MGF1ParameterSpec.SHA256,
            PSource.PSpecified("XDesk account pairing v1/$target".encodeToByteArray()),
        ))
        val sealed = cipher.doFinal(cleartext.encodeToByteArray())
        return buildJsonObject { put("sealed", Base64.getEncoder().encodeToString(sealed)) }.toString()
    }

    @Test fun authenticatesAndUsesFreshKeyOnEachConnection() = runBlocking {
        val requests = mutableListOf<Request>()
        val keys = listOf(generateEndpointKey(), generateEndpointKey())
        val api = client { call ->
            val request = call.request()
            requests.add(request)
            seal(publicKey(request), keys[requests.lastIndex])
        }
        for (key in keys) assertEquals(key, api.accountPairingRequest(session, device))
        assertEquals(2, requests.size)
        for (request in requests) {
            assertEquals("Bearer token", request.header("Authorization"))
            assertEquals("POST", request.method)
            assertEquals("https://desk.test/base/api/devices/pc%20%2F%3F%23/account-pairing", request.url.toString())
        }
        assertNotEquals(publicKey(requests[0]), publicKey(requests[1]))
    }

    @Test fun unsupportedServersAndDisabledHostsCannotSelectStoredKeys() = runBlocking {
        for (status in listOf(204, 401, 403, 404, 405, 409, 426, 429, 502, 503, 504)) {
            val api = client(status) { """{"error":"account_pairing_disabled"}""" }
            val failure = runCatching { api.accountPairingRequest(session, device) }.exceptionOrNull()
            assertEquals(status, (failure as? AccountPairingHttpError)?.status)
        }
    }

    @Test fun initialConnectionAndRetryExplainUpgradeAndAccessFailures() {
        for (status in listOf(404, 405, 409, 426)) {
            assertEquals(R.string.account_pairing_update, accountPairingErrorMessage(AccountPairingHttpError(status)))
        }
        assertEquals(R.string.hosting_disabled_on_this_device, accountPairingErrorMessage(AccountPairingHttpError(403)))
        assertEquals(R.string.pairing_store_failed, accountPairingErrorMessage(EndpointStorageError(IOException())))
        assertEquals(R.string.account_pairing_failed, accountPairingErrorMessage(IOException()))
    }

    @Test fun rejectsInvalidDeviceBindingAndCorruptOrMissingKeys() = runBlocking {
        val replies = listOf<(Call) -> String>(
            { seal(publicKey(it.request()), generateEndpointKey(), "other") },
            { seal(publicKey(it.request()), "invalid") },
            { "{}" }, { """{"sealed":42}""" }, { """{"sealed":"AA=="}""" },
            { " ".repeat(4096) + seal(publicKey(it.request()), generateEndpointKey()) },
        )
        for (reply in replies) {
            val result = runCatching { client(reply = reply).accountPairingRequest(session, device) }
            assertTrue(result.isFailure)
        }
    }

    @Test fun leavingCardCancelsOutstandingCall() = runBlocking {
        val started = CompletableDeferred<Call>()
        val release = CountDownLatch(1)
        val api = client(409) {
            started.complete(it)
            release.await(10, TimeUnit.SECONDS)
            ""
        }
        val job = launch { api.accountPairingRequest(session, device) }
        try {
            val call = withTimeout(10_000) { started.await() }
            job.cancelAndJoin()
            assertTrue(call.isCanceled())
        } finally {
            release.countDown()
        }
    }
}
