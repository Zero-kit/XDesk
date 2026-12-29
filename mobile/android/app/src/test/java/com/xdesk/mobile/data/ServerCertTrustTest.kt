package com.xdesk.mobile.data

import kotlinx.coroutines.runBlocking
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.ByteString.Companion.toByteString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.net.InetAddress
import java.net.SocketException
import java.nio.file.Files
import java.security.KeyStore
import java.util.concurrent.atomic.AtomicInteger
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext
import kotlin.concurrent.thread

class ServerCertTrustTest {
    @Test fun scopesFingerprintToHttpsOriginAndPort() {
        val pin = ServerPin("https://desk.example:8443", "ab".repeat(32))
        assertTrue(pin.matches("https://DESK.EXAMPLE:8443/api/health".toHttpUrl()))
        assertFalse(pin.matches("https://desk.example:443/api/health".toHttpUrl()))
        assertFalse(pin.matches("https://other.example:8443/api/health".toHttpUrl()))
        assertFalse(pin.matches("http://desk.example:8443/api/health".toHttpUrl()))
        assertEquals(List(32) { "AB" }.joinToString(":"), pin.display)
        assertThrows(IllegalArgumentException::class.java) { pin.copy(url = "http://desk.example") }
        assertThrows(IllegalArgumentException::class.java) { pin.copy(sha256 = "g".repeat(64)) }
        assertThrows(IllegalArgumentException::class.java) { pin.copy(sha256 = "ab") }
    }

    @Test fun discoverySendsNoHttpAndOnlyTheConfirmedLeafCanReceiveRequests() {
        // Generate a disposable local fixture with the JDK running this JVM
        // test. No private key or externally hosted test certificate is needed.
        val dir = Files.createTempDirectory("xdesk-cert-test")
        val file = dir.resolve("test.p12")
        val password = "test-only"
        val store = KeyStore.getInstance("PKCS12")
        try {
            val tool = java.io.File(System.getProperty("java.home"), "bin/keytool")
            val generate = ProcessBuilder(
                tool.path, "-genkeypair", "-alias", "fixture", "-dname", "CN=desk.example",
                "-keyalg", "EC", "-storetype", "PKCS12", "-keystore", file.toString(),
                "-storepass", password, "-validity", "1", "-noprompt",
            ).redirectErrorStream(true).start()
            val output = generate.inputStream.bufferedReader().use { it.readText() }
            assertEquals(output, 0, generate.waitFor())
            Files.newInputStream(file).use { store.load(it, password.toCharArray()) }
        } finally {
            Files.deleteIfExists(file)
            Files.deleteIfExists(dir)
        }
        val managers = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm())
        managers.init(store, password.toCharArray())
        val ssl = SSLContext.getInstance("TLS")
        ssl.init(managers.keyManagers, null, null)
        val socket = ssl.serverSocketFactory.createServerSocket(0, 5, InetAddress.getByName("127.0.0.1"))
        val requests = AtomicInteger()
        val serving = thread(isDaemon = true) {
            while (!socket.isClosed) {
                val connection = try { socket.accept() } catch (_: SocketException) { break }
                connection.use {
                    it.soTimeout = 5_000
                    try {
                        val reader = it.getInputStream().bufferedReader()
                        if (reader.readLine() != null) {
                            requests.incrementAndGet()
                            while (!reader.readLine().isNullOrEmpty()) { /* consume headers */ }
                            it.getOutputStream().write("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n".toByteArray())
                        }
                    } catch (_: IOException) {
                        // Discovery and stale pins abort during TLS.
                    }
                }
            }
        }
        try {
            val url = "https://127.0.0.1:" + socket.localPort
            val digest = store.getCertificate("fixture").encoded.toByteString().sha256().hex()
            val pin = ServerPin(url, digest)
            assertEquals(pin, runBlocking { probeServerPin(url) })
            val request = Request.Builder().url(url).build()
            val base = OkHttpClient()
            val wrong = buildPinnedClient(base, pin.copy(sha256 = "00".repeat(32)))
            assertThrows(IOException::class.java) { wrong.newCall(request).execute().close() }
            assertEquals(0, requests.get())
            val trusted = buildPinnedClient(base, pin)
            trusted.newCall(request).execute().use { assertEquals(204, it.code) }
            assertEquals(1, requests.get())
        } finally {
            socket.close()
            serving.join(5_000)
        }
    }
}
